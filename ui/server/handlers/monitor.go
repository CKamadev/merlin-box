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
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRuntimeLogBytes = 96 * 1024
	procNetDevPath     = "/proc/net/dev"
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
}

// GetTrafficStats 返回 Linux /proc/net/dev 中所有非 lo 接口的累计计数和
// 相邻采样的速率。这样不依赖 ss、netstat、iftop 等 MTK 固件可能没有的命令。
func GetTrafficStats(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	interfaces, err := readInterfaceCounters()
	if err != nil {
		httpHelper.ResponseSuccess(w, resp.TrafficStatsResponse{
			Available:   false,
			GeneratedAt: now.UnixMilli(),
			Interfaces:  []resp.TrafficInterfaceResponse{},
			Scope:       "router_interfaces",
			Note:        "当前固件未提供 /proc/net/dev，暂时无法读取接口计数。",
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

	result := make([]resp.TrafficInterfaceResponse, 0, len(interfaces))
	var totalRx, totalTx uint64
	var totalRxRate, totalTxRate float64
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
		result = append(result, resp.TrafficInterfaceResponse{
			Name: item.name, RxBytes: item.rxBytes, TxBytes: item.txBytes,
			RxRate: rxRate, TxRate: txRate,
		})
		totalRx += item.rxBytes
		totalTx += item.txBytes
		totalRxRate += rxRate
		totalTxRate += txRate
	}

	httpHelper.ResponseSuccess(w, resp.TrafficStatsResponse{
		Available:   true,
		GeneratedAt: now.UnixMilli(),
		IntervalMs:  intervalMs,
		RxBytes:     totalRx,
		TxBytes:     totalTx,
		RxRate:      totalRxRate,
		TxRate:      totalTxRate,
		Interfaces:  result,
		Scope:       "router_interfaces",
		Note:        "统计所有非 lo 网络接口，包含直连与代理流量；不是按网站或节点拆分。",
	})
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
