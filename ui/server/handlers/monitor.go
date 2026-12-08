/*
 * # merlin-box - A sing-box + smartdns routing and proxy script solution for ASUSWRT-Merlin routers.
 * # Copyright (C) 2026 LandDuck <https://github.com/LandDuck/>
 * #
 * # This program is free software: you can redistribute it and/or modify
 * # it under the terms of the GNU General Public License as published by
 * # the Free Software Foundation, either version 3 of the License, or
 * # (at your option) any later version.
 */

package handlers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"merlin-box-ui/global"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	"merlin-box-ui/model/req"
	"merlin-box-ui/model/resp"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRuntimeLogBytes   = 96 * 1024
	maxTrackedConns      = 4096
	maxTrackedDevices    = 256
	maxConntrackLines    = 20000
	maxConntrackInterval = 30.0
	memoryWarnKB         = 65536
	memoryCriticalKB     = 32768
	proxyFWMark          = 168
)

var (
	procNetDevPath     = "/proc/net/dev"
	procNetRoutePath   = "/proc/net/route"
	procNetTCP6Path    = "/proc/net/tcp6"
	procConntrackPaths = []string{"/proc/net/nf_conntrack", "/proc/net/ip_conntrack"}
	dhcpLeasesPath     = "/var/lib/misc/dnsmasq.leases"
	procMeminfoPath    = "/proc/meminfo"
	procRootPath       = "/proc"
	singboxPIDPath     = "/tmp/merlin-box-singbox.pid"
	smartdnsPIDPath    = "/tmp/merlin-box-smartdns.pid"
	webuiPIDPath       = "/tmp/merlin-box-webui.pid"
)

// GetRuntimeLog 返回脚本和核心日志的尾部。日志文件属于本地运行目录，
// 不接受客户端提供的路径，避免把接口变成任意文件读取器。
func GetRuntimeLog(w http.ResponseWriter, r *http.Request) {
	entries := []resp.RuntimeLogEntry{
		{
			Source:    "service",
			Label:     "merlin-box 操作",
			Content:   trimLogTail(global.GetServiceLog(), maxRuntimeLogBytes),
			Available: strings.TrimSpace(global.GetServiceLog()) != "",
		},
	}

	for _, item := range []struct {
		source string
		label  string
		path   string
	}{
		{source: "singbox", label: "sing-box 运行输出", path: filepath.Join(global.WorkingDir, "logs", "sing-box.log")},
		{source: "singbox-config", label: "sing-box 连接日志", path: filepath.Join(global.WorkingDir, "logs", "singbox-bin.log")},
		{source: "smartdns", label: "SmartDNS 运行输出", path: filepath.Join(global.WorkingDir, "logs", "smartdns.log")},
		{source: "smartdns-config", label: "SmartDNS 连接日志", path: filepath.Join(global.WorkingDir, "logs", "smartdns-bin.log")},
		{source: "start-operation", label: "最近一次启动输出", path: "/tmp/merlinbox-start.log"},
		{source: "server-operation", label: "最近一次 WebUI 输出", path: "/tmp/merlinbox-server.log"},
		{source: "watchdog", label: "watchdog 运行日志", path: "/tmp/merlin-box-watchdog.log"},
		{source: "memory", label: "低频内存采样", path: "/tmp/merlin-box-memory.log"},
	} {
		content, available := readLogTail(item.path, maxRuntimeLogBytes)
		entries = append(entries, resp.RuntimeLogEntry{
			Source:    item.source,
			Label:     item.label,
			Content:   content,
			Available: available,
		})
	}

	enabled, level := readSingboxLogConfig()
	httpHelper.ResponseSuccess(w, resp.RuntimeLogResponse{
		GeneratedAt:       time.Now().UnixMilli(),
		ServiceRunning:    global.IsServiceRunning(),
		SingboxLogEnabled: enabled,
		SingboxLogLevel:   level,
		Entries:           entries,
	})
}

func trimLogTail(content string, maxBytes int) string {
	if maxBytes <= 0 || len(content) <= maxBytes {
		return content
	}
	trimmed := content[len(content)-maxBytes:]
	if index := strings.IndexByte(trimmed, '\n'); index >= 0 && index+1 < len(trimmed) {
		trimmed = trimmed[index+1:]
	}
	return trimmed
}

func readLogTail(path string, maxBytes int) (string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil || info.Size() <= 0 {
		return "", false
	}
	start := int64(0)
	if info.Size() > int64(maxBytes) {
		start = info.Size() - int64(maxBytes)
	}
	if _, err := file.Seek(start, 0); err != nil {
		return "", false
	}
	content, err := ioReadAllLimit(file, int64(maxBytes)+1)
	if err != nil {
		return "", false
	}
	return trimLogTail(string(content), maxBytes), true
}

// ioReadAllLimit 使用固定上限读取日志，兼容路由器上资源受限的运行环境。
func ioReadAllLimit(reader *os.File, limit int64) ([]byte, error) {
	var buffer bytes.Buffer
	if limit < 1 {
		return nil, nil
	}
	_, err := buffer.ReadFrom(io.LimitReader(reader, limit))
	return buffer.Bytes(), err
}

func readSingboxLogConfig() (bool, string) {
	path := filepath.Join(global.ConfDir, "config.json")
	content, err := os.ReadFile(path)
	if err != nil {
		return false, ""
	}
	var config struct {
		Log struct {
			Disabled *bool  `json:"disabled"`
			Level    string `json:"level"`
		} `json:"log"`
	}
	if err := json.Unmarshal(content, &config); err != nil {
		return false, ""
	}
	return config.Log.Disabled != nil && !*config.Log.Disabled, strings.TrimSpace(config.Log.Level)
}

type interfaceCounter struct {
	name    string
	rxBytes uint64
	txBytes uint64
}

type trafficSample struct {
	at         time.Time
	interfaces map[string]interfaceCounter
}

var trafficState struct {
	sync.Mutex
	previous trafficSample
	resetAt  time.Time
	baseline map[string]interfaceCounter
}

type conntrackCounters struct {
	txBytes uint64
	rxBytes uint64
}

type deviceTrafficTotal struct {
	proxyTx  uint64
	proxyRx  uint64
	directTx uint64
	directRx uint64
}

var conntrackState struct {
	sync.Mutex
	lastAt       time.Time
	prevConns    map[string]conntrackCounters
	deviceTotals map[string]*deviceTrafficTotal
}

// GetTrafficStats 返回路由器主出口流量、全部非 lo 接口统计、局域网设备代理流量与实时内存占用。
// 全程只按需流式读取 /proc 与 DHCP 租约文件，不依赖外部工具也不新增常驻进程。
func GetTrafficStats(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	memSnapshot := readMemorySnapshot()
	interfaces, err := readInterfaceCounters()
	if err != nil {
		httpHelper.ResponseSuccess(w, resp.TrafficStatsResponse{
			Available:   false,
			GeneratedAt: now.UnixMilli(),
			Interfaces:  []resp.TrafficInterfaceResponse{},
			Scope:       "primary_interface",
			Note:        "当前固件未提供 /proc/net/dev，暂时无法读取接口计数。",
			Memory:      memSnapshot,
		})
		return
	}

	current := make(map[string]interfaceCounter, len(interfaces))
	for _, item := range interfaces {
		current[item.name] = item
	}

	trafficState.Lock()
	previous := trafficState.previous
	trafficState.previous = trafficSample{at: now, interfaces: current}
	resetAt := trafficState.resetAt
	baseline := trafficState.baseline
	trafficState.Unlock()

	interval := now.Sub(previous.at)
	intervalMs := interval.Milliseconds()
	if previous.at.IsZero() || intervalMs <= 0 {
		intervalMs = 0
	}
	seconds := interval.Seconds()
	if seconds <= 0 {
		seconds = 0
	}

	defaultRoute := readDefaultRouteInterface()
	result := make([]resp.TrafficInterfaceResponse, 0, len(interfaces))
	for _, item := range interfaces {
		var rxRate, txRate float64
		if old, ok := previous.interfaces[item.name]; ok && seconds > 0 {
			if item.rxBytes >= old.rxBytes {
				rxRate = float64(item.rxBytes-old.rxBytes) / seconds
			}
			if item.txBytes >= old.txBytes {
				txRate = float64(item.txBytes-old.txBytes) / seconds
			}
		}
		displayRx := item.rxBytes
		displayTx := item.txBytes
		if base, ok := baseline[item.name]; ok {
			if displayRx >= base.rxBytes {
				displayRx -= base.rxBytes
			}
			if displayTx >= base.txBytes {
				displayTx -= base.txBytes
			}
		}
		role, label := classifyInterface(item.name, defaultRoute)
		result = append(result, resp.TrafficInterfaceResponse{
			Name:    item.name,
			Role:    role,
			Label:   label,
			Idle:    item.rxBytes == 0 && item.txBytes == 0,
			RxBytes: displayRx,
			TxBytes: displayTx,
			RxRate:  rxRate,
			TxRate:  txRate,
		})
	}

	primary, hasPrimary := selectPrimaryInterface(result, defaultRoute)
	primaryName := ""
	primaryLabel := ""
	var totalRx, totalTx uint64
	var totalRxRate, totalTxRate float64
	note := "未检测到活跃网络接口。"
	if hasPrimary {
		primaryName = primary.Name
		primaryLabel = primary.Label
		totalRx = primary.RxBytes
		totalTx = primary.TxBytes
		totalRxRate = primary.RxRate
		totalTxRate = primary.TxRate
		note = fmt.Sprintf("顶部统计使用主出口 %s（%s），包含直连与代理流量，已避免多网卡重复叠加。", primary.Name, primary.Label)
	}

	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.Idle != b.Idle {
			return !a.Idle
		}
		aPrimary := a.Name == primaryName
		bPrimary := b.Name == primaryName
		if aPrimary != bPrimary {
			return aPrimary
		}
		aRate := a.RxRate + a.TxRate
		bRate := b.RxRate + b.TxRate
		if aRate != bRate {
			return aRate > bRate
		}
		aTotal := a.RxBytes + a.TxBytes
		bTotal := b.RxBytes + b.TxBytes
		if aTotal != bTotal {
			return aTotal > bTotal
		}
		return a.Name < b.Name
	})

	devices, devAvail, devAcct, devNote := collectDeviceTraffic(now)

	var resetAtMs int64
	if !resetAt.IsZero() {
		resetAtMs = resetAt.UnixMilli()
	}

	httpHelper.ResponseSuccess(w, resp.TrafficStatsResponse{
		Available:        true,
		GeneratedAt:      now.UnixMilli(),
		IntervalMs:       intervalMs,
		ResetAt:          resetAtMs,
		PrimaryInterface: primaryName,
		PrimaryLabel:     primaryLabel,
		RxBytes:          totalRx,
		TxBytes:          totalTx,
		RxRate:           totalRxRate,
		TxRate:           totalTxRate,
		Interfaces:       result,
		Scope:            "primary_interface",
		Note:             note,
		DevicesAvailable: devAvail,
		DeviceAccounting: devAcct,
		DeviceNote:       devNote,
		Devices:          devices,
		Memory:           memSnapshot,
	})
}

// ResetTrafficStats 重置网卡累计统计基准与局域网设备代理流量累计值。
// 当前活跃 conntrack 连接会同步记录基线，避免老连接历史字节在重置后被重新计入。
func ResetTrafficStats(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	if interfaces, err := readInterfaceCounters(); err == nil {
		current := make(map[string]interfaceCounter, len(interfaces))
		for _, item := range interfaces {
			current[item.name] = item
		}
		trafficState.Lock()
		trafficState.baseline = current
		trafficState.previous = trafficSample{at: now, interfaces: current}
		trafficState.resetAt = now
		trafficState.Unlock()
	} else {
		trafficState.Lock()
		trafficState.baseline = nil
		trafficState.previous = trafficSample{at: now}
		trafficState.resetAt = now
		trafficState.Unlock()
	}

	entries, _, _, scanErr := scanConntrackEntries()
	nextConns := make(map[string]conntrackCounters, len(entries))
	if scanErr == nil {
		for _, entry := range entries {
			if entry.hasBytes {
				nextConns[entry.key] = conntrackCounters{txBytes: entry.origBytes, rxBytes: entry.replyBytes}
			}
		}
	}

	conntrackState.Lock()
	conntrackState.lastAt = now
	conntrackState.prevConns = nextConns
	conntrackState.deviceTotals = make(map[string]*deviceTrafficTotal, 32)
	conntrackState.Unlock()

	httpHelper.ResponseSuccess(w, map[string]any{
		"reset_at": now.UnixMilli(),
	})
}

func readDefaultRouteInterface() string {
	file, err := os.Open(procNetRoutePath)
	if err != nil {
		return ""
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	first := true
	for scanner.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue
		}
		if fields[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(fields[3], 16, 64)
		if err != nil || flags&1 == 0 {
			continue
		}
		return fields[0]
	}
	return ""
}

func classifyInterface(name, defaultRoute string) (string, string) {
	if (defaultRoute != "" && name == defaultRoute) || strings.HasPrefix(name, "ppp") || strings.HasPrefix(name, "wan") {
		return "wan", "WAN 出口"
	}
	if name == "br0" {
		return "lan", "LAN 桥接"
	}
	if strings.HasPrefix(name, "rax") || strings.HasPrefix(name, "wl1") || strings.HasPrefix(name, "eth6") {
		return "wifi", "5G 无线"
	}
	if strings.HasPrefix(name, "ra") || strings.HasPrefix(name, "wl0") {
		return "wifi", "2.4G 无线"
	}
	if strings.HasPrefix(name, "lan") || strings.HasPrefix(name, "eth") {
		return "wired", "有线接口"
	}
	for _, prefix := range []string{"imq", "ip_vti", "ip6_vti", "ip6tnl", "sit", "gre", "tun", "apcli", "bond", "dummy"} {
		if strings.HasPrefix(name, prefix) {
			return "virtual", "虚拟接口"
		}
	}
	return "other", "网络接口"
}

func selectPrimaryInterface(items []resp.TrafficInterfaceResponse, defaultRoute string) (resp.TrafficInterfaceResponse, bool) {
	if len(items) == 0 {
		return resp.TrafficInterfaceResponse{}, false
	}
	if defaultRoute != "" {
		for _, item := range items {
			if item.Name == defaultRoute {
				return item, true
			}
		}
	}
	for _, item := range items {
		if item.Role == "wan" && !item.Idle {
			return item, true
		}
	}
	for _, item := range items {
		if item.Name == "br0" && !item.Idle {
			return item, true
		}
	}
	bestIdx := -1
	var bestTotal uint64
	for i, item := range items {
		if item.Role == "virtual" {
			continue
		}
		total := item.RxBytes + item.TxBytes
		if bestIdx < 0 || total > bestTotal {
			bestIdx = i
			bestTotal = total
		}
	}
	if bestIdx >= 0 {
		return items[bestIdx], true
	}
	return items[0], true
}

type dhcpLease struct {
	mac  string
	name string
}

func readDHCPLeases() map[string]dhcpLease {
	result := make(map[string]dhcpLease)
	file, err := os.Open(dhcpLeasesPath)
	if err != nil {
		return result
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 || fields[0] == "duid" {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(fields[1]))
		ip := strings.TrimSpace(fields[2])
		name := strings.TrimSpace(fields[3])
		if name == "*" {
			name = ""
		}
		if ip != "" {
			result[ip] = dhcpLease{mac: mac, name: name}
		}
	}
	return result
}

func openConntrackFile() (*os.File, error) {
	var lastErr error
	for _, path := range procConntrackPaths {
		file, err := os.Open(path)
		if err == nil {
			return file, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = os.ErrNotExist
	}
	return nil, lastErr
}

type parsedConntrackEntry struct {
	key        string
	origSrc    string
	origDst    string
	origSport  int
	origDport  int
	replyDst   string
	replySport int
	mark       int
	origBytes  uint64
	replyBytes uint64
	hasBytes   bool
	unreplied  bool
	closing    bool
}

func parseConntrackLine(line string) (parsedConntrackEntry, bool) {
	var entry parsedConntrackEntry
	fields := strings.Fields(line)
	if len(fields) < 6 {
		return entry, false
	}

	proto := ""
	tupleIndex := 0
	var hasOrigBytes, hasReplyBytes bool

	for _, token := range fields {
		if proto == "" && (token == "tcp" || token == "udp") {
			proto = token
			continue
		}
		if token == "[UNREPLIED]" {
			entry.unreplied = true
			continue
		}
		if token == "TIME_WAIT" || token == "CLOSE" {
			entry.closing = true
			continue
		}
		eq := strings.IndexByte(token, '=')
		if eq <= 0 {
			continue
		}
		key := token[:eq]
		val := token[eq+1:]
		switch key {
		case "src":
			if tupleIndex == 0 && entry.origSrc == "" {
				entry.origSrc = val
			} else {
				tupleIndex = 1
			}
		case "dst":
			if tupleIndex == 0 && entry.origDst == "" {
				entry.origDst = val
			} else if tupleIndex > 0 && entry.replyDst == "" {
				entry.replyDst = val
			}
		case "sport":
			port, err := strconv.Atoi(val)
			if err == nil {
				if tupleIndex == 0 {
					entry.origSport = port
				} else if entry.replySport == 0 {
					entry.replySport = port
				}
			}
		case "dport":
			if tupleIndex == 0 && entry.origDport == 0 {
				if port, err := strconv.Atoi(val); err == nil {
					entry.origDport = port
				}
			}
		case "bytes":
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				if tupleIndex == 0 && !hasOrigBytes {
					entry.origBytes = n
					hasOrigBytes = true
				} else if tupleIndex > 0 && !hasReplyBytes {
					entry.replyBytes = n
					hasReplyBytes = true
				}
			}
		case "mark":
			if m, err := strconv.Atoi(val); err == nil {
				entry.mark = m
			}
		}
	}

	if proto == "" || entry.origSrc == "" || entry.origDst == "" {
		return entry, false
	}
	entry.hasBytes = hasOrigBytes || hasReplyBytes
	entry.key = fmt.Sprintf("%s|%s:%d->%s:%d|%d|%d", proto, entry.origSrc, entry.origSport, entry.origDst, entry.origDport, entry.replySport, entry.mark)
	return entry, true
}

func isProxyConntrack(origDport, replySport, mark int) bool {
	if replySport == global.RedirectPort || replySport == global.RedirectPortV6 {
		return true
	}
	if origDport == global.SocksPort || origDport == global.SocksPortV6 {
		return true
	}
	if replySport == global.TProxyPort || replySport == global.TProxyPortV6 {
		return true
	}
	return mark == proxyFWMark
}

func parseProcHexIPv6Addr(token string) (string, int, bool) {
	colon := strings.IndexByte(token, ':')
	if colon != 32 || len(token) <= colon+1 {
		return "", 0, false
	}
	ipHex := token[:32]
	portHex := token[colon+1:]
	port64, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return "", 0, false
	}
	var ipBytes [16]byte
	for word := 0; word < 4; word++ {
		chunk := ipHex[word*8 : word*8+8]
		v, err := strconv.ParseUint(chunk, 16, 32)
		if err != nil {
			return "", 0, false
		}
		// /proc/net/tcp6 stores each 32-bit word in host (little-endian) byte order on ARM64/x86_64.
		ipBytes[word*4+0] = byte(v)
		ipBytes[word*4+1] = byte(v >> 8)
		ipBytes[word*4+2] = byte(v >> 16)
		ipBytes[word*4+3] = byte(v >> 24)
	}
	ip := net.IP(ipBytes[:])
	return ip.String(), int(port64), true
}

func readLocalTCP6TProxySet() map[string]struct{} {
	file, err := os.Open(procNetTCP6Path)
	if err != nil {
		return nil
	}
	defer file.Close()

	result := make(map[string]struct{})
	scanner := bufio.NewScanner(file)
	first := true
	for scanner.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 || fields[3] != "01" {
			continue
		}
		localIP, localPort, okLocal := parseProcHexIPv6Addr(fields[1])
		remIP, remPort, okRem := parseProcHexIPv6Addr(fields[2])
		if !okLocal || !okRem {
			continue
		}
		if isPrivateLANIP(remIP) && !isLocalOrPrivateDst(localIP) {
			result[fmt.Sprintf("%s:%d->%s:%d", remIP, remPort, localIP, localPort)] = struct{}{}
			if len(result) >= maxTrackedConns {
				break
			}
		}
	}
	return result
}

func isProxyConntrackEntry(entry parsedConntrackEntry, tcp6TProxy map[string]struct{}) bool {
	if isProxyConntrack(entry.origDport, entry.replySport, entry.mark) {
		return true
	}
	srcIP := net.ParseIP(strings.TrimSpace(entry.origSrc))
	if srcIP == nil || entry.origDport == 53 || isLocalOrPrivateDst(entry.origDst) {
		return false
	}
	// IPv4 TPROXY leaves origDst untouched in nf_conntrack and skips WAN SNAT,
	// so replyDst stays equal to the LAN client's origSrc instead of the router's WAN IP.
	if srcIP.To4() != nil {
		return !entry.unreplied && entry.replyDst == entry.origSrc
	}
	if len(tcp6TProxy) > 0 {
		key := fmt.Sprintf("%s:%d->%s:%d", entry.origSrc, entry.origSport, entry.origDst, entry.origDport)
		_, ok := tcp6TProxy[key]
		return ok
	}
	return false
}

func isPrivateLANIP(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4[0] == 10 ||
			(ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) ||
			(ip4[0] == 192 && ip4[1] == 168)
	}
	return (ip[0] & 0xfe) == 0xfc
}

func isLocalOrPrivateDst(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4.Equal(net.IPv4bcast) {
			return true
		}
		return ip4[0] == 10 ||
			(ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) ||
			(ip4[0] == 192 && ip4[1] == 168)
	}
	return (ip[0] & 0xfe) == 0xfc
}

type deviceAgg struct {
	proxyConns    int
	directConns   int
	deltaProxyTx  uint64
	deltaProxyRx  uint64
	deltaDirectTx uint64
	deltaDirectRx uint64
}

func scanConntrackEntries() ([]parsedConntrackEntry, bool, bool, error) {
	file, err := openConntrackFile()
	if err != nil {
		return nil, false, false, err
	}
	defer file.Close()

	entries := make([]parsedConntrackEntry, 0, 128)
	accounting := false
	hasIPv6Entry := false

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 8*1024), 64*1024)
	linesRead := 0
	for scanner.Scan() {
		linesRead++
		if linesRead > maxConntrackLines {
			break
		}
		entry, ok := parseConntrackLine(scanner.Text())
		if !ok || !isPrivateLANIP(entry.origSrc) {
			continue
		}
		explicitProxy := isProxyConntrack(entry.origDport, entry.replySport, entry.mark)
		if !explicitProxy && (entry.origDport == 53 || isLocalOrPrivateDst(entry.origDst)) {
			continue
		}
		if srcIP := net.ParseIP(entry.origSrc); srcIP != nil && srcIP.To4() == nil {
			hasIPv6Entry = true
		}
		if entry.hasBytes {
			accounting = true
		}
		if len(entries) < maxTrackedConns {
			entries = append(entries, entry)
		}
	}
	if err := scanner.Err(); err != nil && len(entries) == 0 {
		return nil, false, false, err
	}
	return entries, accounting, hasIPv6Entry, nil
}

func collectDeviceTraffic(now time.Time) ([]resp.TrafficDeviceResponse, bool, bool, string) {
	entries, accounting, hasIPv6Entry, err := scanConntrackEntries()
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, false, "当前固件未提供 /proc/net/nf_conntrack，暂时无法识别单机代理流量。"
		}
		return nil, false, false, "读取内核连接跟踪表失败，暂时无法统计单机代理流量。"
	}

	leases := readDHCPLeases()

	var tcp6TProxy map[string]struct{}
	if hasIPv6Entry {
		tcp6TProxy = readLocalTCP6TProxySet()
	}

	conntrackState.Lock()
	defer conntrackState.Unlock()

	if conntrackState.prevConns == nil {
		conntrackState.prevConns = make(map[string]conntrackCounters, len(entries))
	}
	if conntrackState.deviceTotals == nil {
		conntrackState.deviceTotals = make(map[string]*deviceTrafficTotal, 32)
	}

	elapsed := now.Sub(conntrackState.lastAt).Seconds()
	allowDelta := !conntrackState.lastAt.IsZero() && elapsed > 0 && elapsed <= maxConntrackInterval

	nextConns := make(map[string]conntrackCounters, len(entries))
	perDevice := make(map[string]*deviceAgg, 32)

	for _, entry := range entries {
		agg := perDevice[entry.origSrc]
		if agg == nil {
			if len(perDevice) >= maxTrackedDevices {
				continue
			}
			agg = &deviceAgg{}
			perDevice[entry.origSrc] = agg
		}

		proxy := isProxyConntrackEntry(entry, tcp6TProxy)
		if !entry.closing && !entry.unreplied {
			if proxy {
				agg.proxyConns++
			} else {
				agg.directConns++
			}
		}

		if !entry.hasBytes {
			continue
		}
		nextConns[entry.key] = conntrackCounters{txBytes: entry.origBytes, rxBytes: entry.replyBytes}
		if !allowDelta {
			continue
		}

		var deltaTx, deltaRx uint64
		if prev, exists := conntrackState.prevConns[entry.key]; exists {
			if entry.origBytes >= prev.txBytes {
				deltaTx = entry.origBytes - prev.txBytes
			} else {
				deltaTx = entry.origBytes
			}
			if entry.replyBytes >= prev.rxBytes {
				deltaRx = entry.replyBytes - prev.rxBytes
			} else {
				deltaRx = entry.replyBytes
			}
		} else {
			deltaTx = entry.origBytes
			deltaRx = entry.replyBytes
		}

		totals := conntrackState.deviceTotals[entry.origSrc]
		if totals == nil && len(conntrackState.deviceTotals) < maxTrackedDevices {
			totals = &deviceTrafficTotal{}
			conntrackState.deviceTotals[entry.origSrc] = totals
		}
		if proxy {
			agg.deltaProxyTx += deltaTx
			agg.deltaProxyRx += deltaRx
			if totals != nil {
				totals.proxyTx += deltaTx
				totals.proxyRx += deltaRx
			}
		} else {
			agg.deltaDirectTx += deltaTx
			agg.deltaDirectRx += deltaRx
			if totals != nil {
				totals.directTx += deltaTx
				totals.directRx += deltaRx
			}
		}
	}

	conntrackState.lastAt = now
	conntrackState.prevConns = nextConns

	devices := make([]resp.TrafficDeviceResponse, 0, len(perDevice))
	for ip, agg := range perDevice {
		lease := leases[ip]
		item := resp.TrafficDeviceResponse{
			IP:          ip,
			MAC:         lease.mac,
			Name:        lease.name,
			ProxyConns:  agg.proxyConns,
			DirectConns: agg.directConns,
		}
		if totals := conntrackState.deviceTotals[ip]; totals != nil {
			item.ProxyRxBytes = totals.proxyRx
			item.ProxyTxBytes = totals.proxyTx
			item.DirectRxBytes = totals.directRx
			item.DirectTxBytes = totals.directTx
		}
		if accounting && allowDelta && elapsed > 0 {
			item.ProxyRxRate = float64(agg.deltaProxyRx) / elapsed
			item.ProxyTxRate = float64(agg.deltaProxyTx) / elapsed
		}
		devices = append(devices, item)
	}

	sort.Slice(devices, func(i, j int) bool {
		a, b := devices[i], devices[j]
		aRate := a.ProxyRxRate + a.ProxyTxRate
		bRate := b.ProxyRxRate + b.ProxyTxRate
		if aRate != bRate {
			return aRate > bRate
		}
		if a.ProxyConns != b.ProxyConns {
			return a.ProxyConns > b.ProxyConns
		}
		aTotal := a.ProxyRxBytes + a.ProxyTxBytes
		bTotal := b.ProxyRxBytes + b.ProxyTxBytes
		if aTotal != bTotal {
			return aTotal > bTotal
		}
		if a.DirectConns != b.DirectConns {
			return a.DirectConns > b.DirectConns
		}
		return a.IP < b.IP
	})

	note := "已识别局域网设备活跃连接；暂无设备产生外网连接。"
	if len(devices) > 0 {
		if accounting {
			note = "基于内核 conntrack 与 DHCP 租约统计，显示当前每台局域网设备的代理速率、累计流量及活跃连接。"
		} else {
			note = "已识别活跃代理连接；内核尚未输出连接字节计数（重启代理服务或固件支持 nf_conntrack_acct 后可显示单机速率）。"
		}
	} else if !accounting {
		note = "已读取内核 conntrack，当前暂无活跃外网连接；内核尚未输出字节计数。"
	}
	return devices, true, accounting, note
}

func readMemorySnapshot() *resp.TrafficMemoryResponse {
	file, err := os.Open(procMeminfoPath)
	if err != nil {
		return nil
	}
	defer file.Close()

	mem := &resp.TrafficMemoryResponse{
		Available:  true,
		WarnKB:     memoryWarnKB,
		CriticalKB: memoryCriticalKB,
	}

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		val, convErr := strconv.ParseUint(fields[1], 10, 64)
		if convErr != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			mem.TotalKB = val
		case "MemFree:":
			mem.FreeKB = val
		case "MemAvailable:":
			mem.AvailableKB = val
		case "Shmem:":
			mem.ShmemKB = val
		case "Slab:":
			mem.SlabKB = val
		case "SUnreclaim:":
			mem.SUnreclaimKB = val
		}
	}
	if mem.TotalKB == 0 {
		return nil
	}
	if mem.AvailableKB == 0 && mem.FreeKB > 0 {
		mem.AvailableKB = mem.FreeKB
	}
	switch {
	case mem.AvailableKB < memoryCriticalKB:
		mem.Pressure = "critical"
	case mem.AvailableKB < memoryWarnKB:
		mem.Pressure = "warn"
	default:
		mem.Pressure = "normal"
	}

	mem.Processes = []resp.TrafficMemoryProcessResponse{
		readProcessMemory("sing-box", singboxPIDPath, 0),
		readProcessMemory("SmartDNS", smartdnsPIDPath, 0),
		readProcessMemory("WebUI", webuiPIDPath, os.Getpid()),
	}
	return mem
}

func readProcessMemory(name, pidPath string, fallbackPID int) resp.TrafficMemoryProcessResponse {
	item := resp.TrafficMemoryProcessResponse{Name: name}
	pid := readPIDFile(pidPath)
	if pid <= 0 && fallbackPID > 0 {
		pid = fallbackPID
	}
	if pid <= 0 {
		return item
	}

	statusPath := filepath.Join(procRootPath, strconv.Itoa(pid), "status")
	file, err := os.Open(statusPath)
	if err != nil {
		return item
	}
	defer file.Close()

	item.Alive = true
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "VmRSS:":
			if v, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				item.RSSKB = v
			}
		case "Threads:":
			if t, err := strconv.Atoi(fields[1]); err == nil {
				item.Threads = t
			}
		}
	}
	return item
}

func readPIDFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	lines := strings.Fields(string(data))
	if len(lines) == 0 {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func readInterfaceCounters() ([]interfaceCounter, error) {
	file, err := os.Open(procNetDevPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	result := make([]interfaceCounter, 0)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		name := strings.TrimSpace(line[:colon])
		if name == "" || name == "lo" {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		if len(fields) < 9 {
			continue
		}
		rxBytes, rxErr := strconv.ParseUint(fields[0], 10, 64)
		txBytes, txErr := strconv.ParseUint(fields[8], 10, 64)
		if rxErr != nil || txErr != nil {
			continue
		}
		result = append(result, interfaceCounter{name: name, rxBytes: rxBytes, txBytes: txBytes})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// ProxyCheck 根据当前总体模式和已生成的 sing-box route.rules 预判域名去向。
// 由于 LAN 侧还可能经过 MAC/IP/iptables 规则，响应会带上明确的“预判”说明。
func ProxyCheck(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[req.ProxyCheckRequest](w, r)
	if !ok {
		return
	}
	domain, err := normalizeCheckDomain(requestData.Domain)
	if err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}

	access, err := dbHelper.GetAccessControl()
	if err != nil {
		httpHelper.ResponseFailure(w, "读取访问控制配置失败")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(access.Mode))
	if mode == "" {
		mode = "rule"
	}

	decision, outbound, reason := fallbackProxyDecision(mode, access.DefaultMode)
	if config, readErr := readRuntimeConfig(); readErr == nil {
		decision, outbound, reason = routeDomainDecision(config, domain, decision, outbound, reason)
	}

	httpHelper.ResponseSuccess(w, resp.ProxyCheckResponse{
		Domain: domain, Decision: decision, Outbound: outbound, Mode: mode,
		Reason:     reason,
		Confidence: "rule-preview",
	})
}

func normalizeCheckDomain(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("请输入网站域名或 URL")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("无法识别网站域名")
	}
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Hostname()), "."))
	if net.ParseIP(domain) == nil && (len(domain) > 253 || strings.ContainsAny(domain, " /\\")) {
		return "", fmt.Errorf("网站域名格式不合法")
	}
	return domain, nil
}

func fallbackProxyDecision(mode, defaultMode string) (string, string, string) {
	switch mode {
	case "direct":
		return "direct", "direct", "当前总体模式为全局直连。"
	case "global":
		return "proxy", "", "当前总体模式为全局代理，未命中阻断规则的流量交给当前节点。"
	case "gfw":
		return "direct", "direct", "当前为 GFW 黑名单模式，只有 GFW/黑名单命中流量走代理，其余直连。"
	default:
		if strings.ToLower(strings.TrimSpace(defaultMode)) == "direct" {
			return "direct", "direct", "当前为规则分流，未命中规则的默认策略为直连。"
		}
		return "proxy", "", "当前为规则分流，未命中规则的默认策略为代理。"
	}
}

func readRuntimeConfig() (map[string]any, error) {
	content, err := os.ReadFile(filepath.Join(global.ConfDir, "config.json"))
	if err != nil {
		return nil, err
	}
	var config map[string]any
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, err
	}
	return config, nil
}

func routeDomainDecision(config map[string]any, domain, defaultDecision, defaultOutbound, defaultReason string) (string, string, string) {
	route, _ := config["route"].(map[string]any)
	if route == nil {
		return defaultDecision, defaultOutbound, defaultReason
	}
	if rules, ok := route["rules"].([]any); ok {
		for _, raw := range rules {
			rule, ok := raw.(map[string]any)
			if !ok || !domainMatchesRule(rule, domain) {
				continue
			}
			outbound, _ := rule["outbound"].(string)
			if outbound == "" {
				continue
			}
			if outbound == "direct" {
				return "direct", outbound, "域名命中了 sing-box 直连规则。"
			}
			if outbound == "block" {
				return "block", outbound, "域名命中了 sing-box 屏蔽规则。"
			}
			return "proxy", outbound, "域名命中了 sing-box 代理规则。"
		}
	}
	final, _ := route["final"].(string)
	if final == "direct" {
		return "direct", final, "域名未命中显式规则，使用 sing-box 直连兜底。"
	}
	if final == "block" {
		return "block", final, "域名未命中显式规则，使用 sing-box 屏蔽兜底。"
	}
	if final != "" {
		return "proxy", final, "域名未命中显式规则，使用 sing-box 代理节点兜底。"
	}
	return defaultDecision, defaultOutbound, defaultReason
}

func domainMatchesRule(rule map[string]any, domain string) bool {
	for _, key := range []string{"domain_suffix", "domain"} {
		values, ok := rule[key].([]any)
		if !ok {
			if single, ok := rule[key].(string); ok {
				values = []any{single}
			}
		}
		for _, raw := range values {
			value, _ := raw.(string)
			value = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), "*."), "."))
			if value == "" {
				continue
			}
			if key == "domain" && domain == value {
				return true
			}
			if key == "domain_suffix" && (domain == value || strings.HasSuffix(domain, "."+value)) {
				return true
			}
		}
	}
	if values, ok := rule["domain_keyword"].([]any); ok {
		for _, raw := range values {
			if value, _ := raw.(string); value != "" && strings.Contains(domain, strings.ToLower(value)) {
				return true
			}
		}
	}
	return false
}
