/*
 * # merlin-box - A sing-box + smartdns routing and proxy script solution for ASUSWRT-Merlin routers.
 * # Copyright (C) 2026 LandDuck <https://github.com/LandDuck/>
 * #
 * # This program is free software: you can redistribute it and/or modify
 * # it under the terms of the GNU General Public License as published by
 * # the Free Software Foundation, either version 3 of the License, or
 * # (at your option) any later version.
 * #
 * # This program is distributed in the hope that it will be useful,
 * # but WITHOUT ANY WARRANTY; without even the implied warranty of
 * # MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * # GNU General Public License for more details.
 * #
 * # You should have received a copy of the GNU General Public License
 * # along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package tools

import (
	"bufio"
	"context"
	"merlin-box-ui/global"
	logger "merlin-box-ui/helper/log"

	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	xproxy "golang.org/x/net/proxy"
	"gopkg.in/yaml.v3"
)

const (
	// Subscription payloads are intentionally bounded before any recursive
	// decoding or YAML unmarshalling.  These limits protect the WebUI process
	// from a provider returning an unexpectedly large envelope while still
	// leaving room for normal multi-node Clash subscriptions.
	maxSubscriptionPayloadBytes = 8 << 20
	maxSubscriptionDecodedBytes = 16 << 20
	maxSubscriptionCandidates   = 8
	maxSubscriptionNodes        = 2000
	maxSubscriptionLineBytes    = 64 << 10
)

func singboxInbounds() []map[string]any {
	// Do not rely on an IPv6 wildcard socket accepting IPv4.  ASUSWRT/MTK
	// images commonly set net.ipv6.bindv6only=1, which makes the old "::"
	// listeners unreachable from IPv4 LAN clients and from the WebUI's local
	// SOCKS checks.  Use separate, stable ports for each address family so the
	// configuration works with either bindv6only setting.
	return []map[string]any{
		{
			"type":        "socks",
			"tag":         "socks-in-v4",
			"listen":      "0.0.0.0",
			"listen_port": global.SocksPort,
		},
		{
			"type":        "tproxy",
			"tag":         "tproxy-in-v4",
			"listen":      "0.0.0.0",
			"listen_port": global.TProxyPort,
		},
		{
			"type":        "redirect",
			"tag":         "redirect-in-v4",
			"listen":      "0.0.0.0",
			"listen_port": global.RedirectPort,
		},
		map[string]any{
			"type":        "socks",
			"tag":         "socks-in-v6",
			"listen":      "::",
			"listen_port": global.SocksPortV6,
		},
		map[string]any{
			"type":        "tproxy",
			"tag":         "tproxy-in-v6",
			"listen":      "::",
			"listen_port": global.TProxyPortV6,
		},
		map[string]any{
			"type":        "redirect",
			"tag":         "redirect-in-v6",
			"listen":      "::",
			"listen_port": global.RedirectPortV6,
		},
	}
}

// isLocalIP 判断节点地址是否属于本地/私网/回环等应跳过的地址。
func isLocalIP(server string) bool {
	if strings.TrimSpace(server) == "" {
		return false
	}

	host := strings.TrimSpace(server)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	if host == "" {
		return false
	}
	switch strings.ToLower(host) {
	case "localhost", "localhost.localdomain":
		return true
	}

	if ip := net.ParseIP(host); ip != nil {
		return isPrivateLikeIP(ip)
	}

	ips, err := net.LookupIP(host)
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if isPrivateLikeIP(ip) {
			return true
		}
	}
	return false
}

// isPrivateLikeIP 判断 IP 是否为私网、回环、链路本地、多播或未指定地址。
func isPrivateLikeIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		privateCIDRs := []string{
			"10.0.0.0/8",
			"172.16.0.0/12",
			"192.0.0.0/8",
		}
		for _, cidr := range privateCIDRs {
			_, n, _ := net.ParseCIDR(cidr)
			if n.Contains(ip4) {
				return true
			}
		}
		return false
	}
	privateV6CIDRs := []string{
		"fc00::/7",
	}
	for _, cidr := range privateV6CIDRs {
		_, n, _ := net.ParseCIDR(cidr)
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ValidateSubscriptionURL 校验订阅地址，只允许 HTTP(S) 公网地址，避免把本地管理接口
// 当作订阅源读取。路由器上的订阅服务仍可通过显式 localhost 代理模式访问。
func ValidateSubscriptionURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("订阅地址格式错误: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("订阅地址必须使用 http 或 https")
	}
	if u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("订阅地址缺少有效主机名")
	}
	if isLocalIP(u.Hostname()) {
		return fmt.Errorf("订阅地址不能指向本机或内网地址")
	}
	return nil
}

func subscriptionLogURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<invalid-url>"
	}
	// 订阅地址的 token 既可能位于 query，也可能位于 path。日志只保留
	// 协议和主机，避免把凭据写入 ServiceLog、文件或 WebSocket。
	return u.Scheme + "://" + u.Host
}

// safeURIForLog returns a deliberately small URI summary.  Parser errors must
// never echo userinfo, query parameters, fragments or a provider token.
func safeURIForLog(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return "<redacted-uri>"
	}
	return u.Scheme + "://" + u.Host
}

func fetchSubscription(rawURL string, timeout time.Duration) (string, error) {
	return fetchSubscriptionWithMode(rawURL, timeout, "auto")
}

// SS-ID can serve different protocols for the same subscription according to
// the client identifier. Request AnyTLS explicitly rather than interpreting an
// SS response as AnyTLS. Keep explicit flags and all unrelated providers intact.
func subscriptionRequestURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "get.ssidwork.com") || u.Path != "/api/v1/message" || u.Query().Has("flag") {
		return rawURL
	}
	// Preserve the original query bytes, including encoded tokens and names.
	if u.RawQuery != "" && !strings.HasSuffix(u.RawQuery, "&") {
		u.RawQuery += "&"
	}
	u.RawQuery += "flag=anytls"
	return u.String()
}

// fetchSubscriptionWithMode 拉取订阅内容。auto 模式先尝试本机 SOCKS5，再回退直连，
// 适配订阅服务对路由器出口地址的限制，同时在服务未启动时仍可直连。
func fetchSubscriptionWithMode(rawURL string, timeout time.Duration, mode string) (string, error) {
	if err := ValidateSubscriptionURL(rawURL); err != nil {
		return "", err
	}
	requestURL := subscriptionRequestURL(rawURL)
	if requestURL != rawURL {
		logger.Success("SS-ID 订阅未指定协议，使用 AnyTLS 格式获取")
	}
	headers := map[string]string{
		"User-Agent": "clash.meta",
	}
	logger.Success("正在拉取订阅: " + subscriptionLogURL(rawURL))

	fetch := func(throughProxy bool) (string, error) {
		transport := &http.Transport{
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 12 * time.Second,
			IdleConnTimeout:       30 * time.Second,
			MaxIdleConnsPerHost:   1,
			MaxConnsPerHost:       1,
			ForceAttemptHTTP2:     true,
		}
		if throughProxy {
			dialer, err := xproxy.SOCKS5("tcp", "127.0.0.1:"+strconv.Itoa(global.SocksPort), nil, &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second})
			if err != nil {
				return "", fmt.Errorf("创建本机代理连接失败: %w", err)
			}
			transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				safeAddress, err := publicDialAddress(ctx, address)
				if err != nil {
					return nil, err
				}
				return dialProxyContext(ctx, dialer, network, safeAddress)
			}
		} else {
			transport.DialContext = dialValidatedAddress
		}
		client := &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("订阅重定向次数超过限制")
			}
			if err := ValidateSubscriptionURL(req.URL.String()); err != nil {
				return fmt.Errorf("重定向目标被拒绝: %w", err)
			}
			return nil
		}}
		req, err := http.NewRequest(http.MethodGet, requestURL, nil)
		if err != nil {
			return "", err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("HTTP 请求失败: %s", resp.Status)
		}
		if resp.ContentLength > maxSubscriptionPayloadBytes {
			return "", fmt.Errorf("订阅内容超过 8 MiB 限制")
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionPayloadBytes+1))
		if err != nil {
			return "", err
		}
		if len(body) > maxSubscriptionPayloadBytes {
			return "", fmt.Errorf("订阅内容超过 8 MiB 限制")
		}
		return strings.TrimSpace(string(body)), nil
	}

	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case "direct":
		return fetch(false)
	case "proxy":
		return fetch(true)
	case "", "auto":
		if content, err := fetch(true); err == nil {
			return content, nil
		} else if directContent, directErr := fetch(false); directErr == nil {
			return directContent, nil
		} else {
			return "", fmt.Errorf("代理和直连均失败（代理: %v；直连: %v）", err, directErr)
		}
	default:
		return "", fmt.Errorf("不支持的订阅拉取方式: %s", mode)
	}
}

// dialProxyContext adapts the legacy proxy.Dialer interface to request
// cancellation.  The SOCKS5 handshake is allowed to finish in a bounded
// goroutine when the concrete dialer has no ContextDialer implementation.
func dialProxyContext(ctx context.Context, dialer xproxy.Dialer, network, address string) (net.Conn, error) {
	if contextDialer, ok := dialer.(xproxy.ContextDialer); ok {
		return contextDialer.DialContext(ctx, network, address)
	}
	type result struct {
		conn net.Conn
		err  error
	}
	resultCh := make(chan result, 1)
	go func() {
		conn, err := dialer.Dial(network, address)
		resultCh <- result{conn: conn, err: err}
	}()
	select {
	case result := <-resultCh:
		return result.conn, result.err
	case <-ctx.Done():
		go func() {
			result := <-resultCh
			if result.conn != nil {
				_ = result.conn.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func validPortNumber(port int) bool {
	return port >= 1 && port <= 65535
}

func validUUID(value string) bool {
	return uuidPattern.MatchString(strings.TrimSpace(value))
}

// parseURLPort distinguishes an omitted port (which uses the protocol
// default) from an explicitly malformed port.  url.URL.Port silently returns
// an empty string for some malformed inputs, so validating Host is important
// before a node is accepted.
func parseURLPort(u *url.URL, fallback int) (int, error) {
	if u == nil {
		return 0, errors.New("missing URL")
	}
	portText := u.Port()
	if portText == "" {
		if strings.Contains(u.Host, ":") && !strings.HasPrefix(u.Host, "[") && strings.Count(u.Host, ":") == 1 {
			// A single colon without a valid numeric port is an invalid host,
			// not an omitted port.
			if strings.LastIndex(u.Host, ":") > 0 {
				return 0, errors.New("invalid port")
			}
		}
		if validPortNumber(fallback) {
			return fallback, nil
		}
		return 0, errors.New("invalid default port")
	}
	n, err := strconv.Atoi(portText)
	if err != nil || !validPortNumber(n) {
		return 0, errors.New("invalid port")
	}
	return n, nil
}

func addTLSQueryOptions(tls map[string]any, query url.Values) {
	if tls == nil {
		return
	}
	if alpn := splitStringList(firstNonEmpty(query.Get("alpn"), query.Get("ALPN"))); len(alpn) > 0 {
		tls["alpn"] = alpn
	}
	if fingerprint := firstNonEmpty(query.Get("fp"), query.Get("fingerprint")); fingerprint != "" {
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": fingerprint}
	}
}

func transportType(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "raw" {
		return "tcp"
	}
	return value
}

func addWSEarlyData(transport map[string]any, maxValue, headerName string) {
	if transport == nil {
		return
	}
	if value, err := strconv.Atoi(strings.TrimSpace(maxValue)); err == nil && value > 0 && value <= 1<<20 {
		transport["max_early_data"] = value
	}
	if strings.TrimSpace(headerName) != "" {
		transport["early_data_header_name"] = strings.TrimSpace(headerName)
	}
}

func publicDialAddress(ctx context.Context, address string) (string, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", err
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateLikeIP(ip) {
			return "", fmt.Errorf("目标地址属于本机或内网")
		}
		return net.JoinHostPort(ip.String(), port), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return "", err
	}
	for _, ip := range ips {
		if ip == nil || isPrivateLikeIP(ip) {
			continue
		}
		return net.JoinHostPort(ip.String(), port), nil
	}
	return "", fmt.Errorf("目标地址未解析到公网 IP")
}

func dialValidatedAddress(ctx context.Context, network, address string) (net.Conn, error) {
	safeAddress, err := publicDialAddress(ctx, address)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	return dialer.DialContext(ctx, network, safeAddress)
}

// isBase64 粗略判断字符串是否为合法 Base64 文本。
func isBase64(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	_, err := base64.StdEncoding.Strict().DecodeString(s)
	return err == nil
}

// decodeBase64Sub 解码 Base64 订阅并拆分为逐行 URI 列表。
func decodeBase64Sub(content string) ([]string, error) {
	content = strings.ReplaceAll(content, "\n", "")
	content = strings.ReplaceAll(content, "\r", "")
	content = strings.TrimSpace(content)
	if m := len(content) % 4; m != 0 {
		content += strings.Repeat("=", 4-m)
	}
	if len(content) > maxSubscriptionDecodedBytes {
		return nil, fmt.Errorf("Base64 订阅超过解码预算")
	}
	decoded, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		return nil, fmt.Errorf("Base64 解码失败: %w", err)
	}
	if len(decoded) > maxSubscriptionPayloadBytes {
		return nil, fmt.Errorf("解码后的订阅超过 8 MiB 限制")
	}
	lines := strings.Split(string(decoded), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

// normalizeSubscriptionText removes transport-only prefixes that are common
// in responses from subscription panels.  In particular, a UTF-8 BOM is
// enough to make a valid Clash document fail the old prefix check.
func normalizeSubscriptionText(content string) string {
	content = strings.TrimSpace(strings.TrimPrefix(content, "\ufeff"))
	return content
}

// isSubscriptionText reports whether a decoded value looks like a supported
// subscription payload.  It deliberately does not require a particular
// protocol so that newly added URI parsers can be used without changing the
// envelope decoder.
func isSubscriptionText(content string) bool {
	content = normalizeSubscriptionText(content)
	if content == "" {
		return false
	}
	if strings.Contains(content, "://") || strings.Contains(content, "proxies:") || strings.Contains(content, "proxy-groups:") {
		return true
	}
	return strings.HasPrefix(strings.ToUpper(content), "STATUS=")
}

// decodeBase64Text decodes the variants used by SSR/Clash subscription
// endpoints.  Some providers omit padding or use the URL-safe alphabet.
// The second return value is false when the input is not a plausible encoded
// subscription, which keeps ordinary YAML/HTML text out of the decoder.
func decodeBase64Text(content string) (string, bool) {
	compact := strings.Join(strings.Fields(content), "")
	if len(compact) < 8 || len(compact) > maxSubscriptionDecodedBytes || !regexp.MustCompile(`^[A-Za-z0-9+/=_-]+$`).MatchString(compact) {
		return "", false
	}
	padding := strings.Repeat("=", (4-len(compact)%4)%4)
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, encoding := range encodings {
		candidate := compact
		if encoding == base64.StdEncoding || encoding == base64.URLEncoding {
			candidate += padding
		}
		decoded, err := encoding.DecodeString(candidate)
		if err != nil || len(decoded) > maxSubscriptionPayloadBytes || !isSubscriptionText(string(decoded)) {
			continue
		}
		return normalizeSubscriptionText(string(decoded)), true
	}
	return "", false
}

// appendJSONSubscriptionValues extracts strings from the small set of JSON
// envelopes emitted by subscription panels (data/content/message/sub/text).
// Recursion is bounded so an accidental JSON document cannot become an
// unbounded traversal or turn unrelated fields into node text.
func appendJSONSubscriptionValues(value any, depth int, out *[]string) {
	if depth > 4 || value == nil {
		return
	}
	switch item := value.(type) {
	case string:
		if isSubscriptionText(item) || isBase64(item) {
			*out = append(*out, normalizeSubscriptionText(item))
		} else if _, ok := decodeBase64Text(item); ok {
			*out = append(*out, normalizeSubscriptionText(item))
		}
	case []any:
		for _, child := range item {
			appendJSONSubscriptionValues(child, depth+1, out)
		}
	case map[string]any:
		for key, child := range item {
			switch strings.ToLower(strings.TrimSpace(key)) {
			case "data", "content", "message", "subscription", "sub", "body", "text", "result", "payload", "nodes", "proxies":
				appendJSONSubscriptionValues(child, depth+1, out)
			}
		}
	}
}

// subscriptionPayloadCandidates returns the raw payload plus decoded values
// found in JSON/Base64 wrappers.  Candidates are de-duplicated while keeping
// the provider's original order.
func subscriptionPayloadCandidates(content string) []string {
	content = normalizeSubscriptionText(content)
	if content == "" || len(content) > maxSubscriptionPayloadBytes {
		return nil
	}
	seen := make(map[string]struct{})
	queue := []string{content}
	result := make([]string, 0, 4)
	var candidateBytes int
	for len(queue) > 0 {
		current := normalizeSubscriptionText(queue[0])
		queue = queue[1:]
		if current == "" {
			continue
		}
		if len(current) > maxSubscriptionPayloadBytes || candidateBytes+len(current) > maxSubscriptionDecodedBytes {
			continue
		}
		if _, exists := seen[current]; exists {
			continue
		}
		seen[current] = struct{}{}
		result = append(result, current)
		candidateBytes += len(current)
		if len(result) >= maxSubscriptionCandidates {
			break
		}

		if decoded, ok := decodeBase64Text(current); ok {
			queue = append(queue, decoded)
		}
		var envelope any
		if json.Unmarshal([]byte(current), &envelope) == nil {
			values := make([]string, 0, 4)
			appendJSONSubscriptionValues(envelope, 0, &values)
			queue = append(queue, values...)
		}
		if strings.Contains(current, "%3A%2F%2F") || strings.Contains(current, "%3a%2f%2f") {
			if decoded, err := url.QueryUnescape(current); err == nil {
				queue = append(queue, decoded)
			}
		}
	}
	return result
}

func looksLikeClashYAML(content string) bool {
	return regexp.MustCompile(`(?m)^\s*(proxies|proxy-groups)\s*:`).MatchString(normalizeSubscriptionText(content))
}

func parseSubscriptionURIs(content string) []map[string]any {
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 1024), maxSubscriptionLineBytes)
	outbounds := make([]map[string]any, 0, 16)
	for scanner.Scan() {
		if len(outbounds) >= maxSubscriptionNodes {
			break
		}
		line := scanner.Text()
		line = strings.TrimSpace(strings.Trim(line, "\"'`"))
		if line == "" || strings.HasPrefix(strings.ToUpper(line), "STATUS=") {
			continue
		}
		if !strings.Contains(line, "://") {
			continue
		}
		if ob := parseURI(line); ob != nil {
			outbounds = append(outbounds, ob)
		}
	}
	if err := scanner.Err(); err != nil {
		logger.Warn("订阅 URI 行过长，已停止解析")
	}
	return outbounds
}

// parseSS 解析 ss:// URI 并转换为 sing-box 的 shadowsocks outbound。
func parseSS(uri string) map[string]any {
	raw := uri
	defer func() {
		if recover() != nil {
			logger.Warn("跳过无法解析的 Shadowsocks URI: " + safeURIForLog(raw))
		}
	}()

	uri = strings.TrimPrefix(uri, "ss://")
	name := ""
	if idx := strings.LastIndex(uri, "#"); idx >= 0 {
		name, _ = url.QueryUnescape(uri[idx+1:])
		uri = uri[:idx]
	}

	if !strings.Contains(uri, "@") {
		logger.Warn("跳过无法解析的 Shadowsocks URI: " + safeURIForLog(uri))
		return nil
	}

	parts := strings.SplitN(uri, "@", 2)
	userinfo := parts[0]
	serverPart := parts[1]
	host, portText, err := net.SplitHostPort(serverPart)
	if err != nil {
		// ss:// historically appears as host:port without brackets for IPv4
		// and domains.  Keep that form, but require a numeric bounded port.
		i := strings.LastIndex(serverPart, ":")
		if i <= 0 || i == len(serverPart)-1 {
			logger.Warn("跳过无法解析的 Shadowsocks URI: " + safeURIForLog(raw))
			return nil
		}
		host, portText = serverPart[:i], serverPart[i+1:]
	}
	if strings.TrimSpace(host) == "" || strings.TrimSpace(portText) == "" {
		logger.Warn("跳过无法解析的 Shadowsocks URI: " + safeURIForLog(raw))
		return nil
	}
	server := strings.Trim(host, "[]")
	port, err := strconv.Atoi(portText)
	if err != nil || !validPortNumber(port) {
		logger.Warn("跳过无法解析的 Shadowsocks URI: " + safeURIForLog(raw))
		return nil
	}

	if isLocalIP(server) {
		nodeName := name
		if nodeName == "" {
			nodeName = fmt.Sprintf("%s:%d", server, port)
		}
		logger.Warn(fmt.Sprintf("跳过本地 IP 节点: %s (%s)", nodeName, server))
		return nil
	}

	var method, password string
	if decoded, err := base64.RawURLEncoding.DecodeString(userinfo); err == nil && strings.Contains(string(decoded), ":") {
		mp := strings.SplitN(string(decoded), ":", 2)
		method, password = mp[0], mp[1]
	} else if decoded, err := base64.URLEncoding.DecodeString(userinfo); err == nil && strings.Contains(string(decoded), ":") {
		mp := strings.SplitN(string(decoded), ":", 2)
		method, password = mp[0], mp[1]
	} else {
		mp := strings.SplitN(userinfo, ":", 2)
		if len(mp) != 2 {
			logger.Warn("跳过无法解析的 Shadowsocks URI: " + safeURIForLog(raw))
			return nil
		}
		method, password = mp[0], mp[1]
	}

	tag := name
	if tag == "" {
		tag = fmt.Sprintf("ss-%s:%d", server, port)
	}
	return map[string]any{
		"type":        "shadowsocks",
		"tag":         tag,
		"server":      server,
		"server_port": port,
		"method":      method,
		"password":    password,
	}
}

// parseVMess 解析 vmess:// URI 并转换为 sing-box 的 vmess outbound。
func parseVMess(uri string) map[string]any {
	raw := uri
	b64 := strings.TrimPrefix(uri, "vmess://")
	var decoded []byte
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		candidate := b64
		if encoding == base64.StdEncoding || encoding == base64.URLEncoding {
			if m := len(candidate) % 4; m != 0 {
				candidate += strings.Repeat("=", 4-m)
			}
		}
		if value, decodeErr := encoding.DecodeString(candidate); decodeErr == nil {
			decoded = value
			break
		}
	}
	if len(decoded) == 0 {
		logger.Warn("跳过无法解析的 VMess URI: " + safeURIForLog(raw))
		return nil
	}

	var data map[string]any
	if err := json.Unmarshal(decoded, &data); err != nil {
		logger.Warn("跳过无法解析的 VMess URI: " + safeURIForLog(raw))
		return nil
	}

	server := asString(data["add"])
	if server == "" {
		logger.Warn("跳过无法解析的 VMess URI: " + safeURIForLog(raw))
		return nil
	}
	if isLocalIP(server) {
		name := asString(data["ps"])
		if name == "" {
			name = server
		}
		logger.Warn(fmt.Sprintf("跳过本地 IP 节点: %s (%s)", name, server))
		return nil
	}

	port, err := toInt(data["port"])
	if err != nil || !validPortNumber(port) {
		logger.Warn("跳过无法解析的 VMess URI: " + safeURIForLog(raw))
		return nil
	}
	uuid := strings.TrimSpace(asString(data["id"]))
	if !validUUID(uuid) {
		logger.Warn("跳过缺少有效 UUID 的 VMess URI: " + safeURIForLog(raw))
		return nil
	}
	tag := asString(data["ps"])
	if tag == "" {
		tag = "vmess-" + server
	}
	outbound := map[string]any{
		"type":        "vmess",
		"tag":         tag,
		"server":      server,
		"server_port": port,
		"uuid":        uuid,
		"security":    withDefault(asString(data["scy"]), "auto"),
		"alter_id":    mustIntDefault(data["aid"], 0),
	}

	if asString(data["tls"]) == "tls" {
		serverName := withDefault(asString(data["sni"]), withDefault(asString(data["host"]), server))
		tls := map[string]any{
			"enabled":     true,
			"server_name": serverName,
		}
		if alpn := asStringList(data["alpn"]); len(alpn) > 0 {
			tls["alpn"] = alpn
		}
		if fingerprint := firstNonEmpty(asString(data["fp"]), asString(data["fingerprint"])); fingerprint != "" {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": fingerprint}
		}
		outbound["tls"] = tls
	}

	switch transportType(withDefault(asString(data["net"]), "tcp")) {
	case "ws":
		transport := map[string]any{
			"type": "ws",
			"path": withDefault(asString(data["path"]), "/"),
		}
		if host := asString(data["host"]); host != "" {
			transport["headers"] = map[string]any{"Host": host}
		} else {
			transport["headers"] = map[string]any{}
		}
		addWSEarlyData(transport, asString(data["ed"]), asString(data["eh"]))
		outbound["transport"] = transport
	case "grpc":
		outbound["transport"] = map[string]any{
			"type":         "grpc",
			"service_name": firstNonEmpty(asString(data["serviceName"]), asString(data["service_name"]), strings.TrimPrefix(asString(data["path"]), "/")),
		}
	case "tcp":
		// Raw TCP is represented by the absence of a transport object in
		// sing-box.  Do not emit a synthetic transport.type=tcp.
	default:
		logger.Warn("跳过使用不支持传输层的 VMess URI: " + safeURIForLog(raw))
		return nil
	}

	return outbound
}

// parseTrojan 解析 trojan:// URI 并转换为 sing-box 的 trojan outbound。
func parseTrojan(uri string) map[string]any {
	u, err := url.Parse(uri)
	if err != nil {
		logger.Warn("跳过无法解析的 Trojan URI: " + safeURIForLog(uri))
		return nil
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
	}
	server := u.Hostname()
	if server == "" {
		logger.Warn("跳过无法解析的 Trojan URI: " + safeURIForLog(uri))
		return nil
	}
	port, err := parseURLPort(u, 443)
	if err != nil {
		logger.Warn("跳过端口不合法的 Trojan URI: " + safeURIForLog(uri))
		return nil
	}
	name := u.Fragment
	if decoded, err := url.QueryUnescape(name); err == nil {
		name = decoded
	}
	if name == "" {
		name = "trojan-" + server
	}
	if isLocalIP(server) {
		logger.Warn(fmt.Sprintf("跳过本地 IP 节点: %s (%s)", name, server))
		return nil
	}
	sni := u.Query().Get("sni")
	if sni == "" {
		sni = server
	}
	query := u.Query()
	tls := map[string]any{
		"enabled":     true,
		"server_name": sni,
	}
	addTLSQueryOptions(tls, query)
	outbound := map[string]any{
		"type":        "trojan",
		"tag":         name,
		"server":      server,
		"server_port": port,
		"password":    password,
		"tls":         tls,
	}
	switch transportType(firstNonEmpty(query.Get("type"), query.Get("network"), "tcp")) {
	case "tcp":
	case "ws":
		transport := map[string]any{"type": "ws", "path": withDefault(query.Get("path"), "/")}
		if host := query.Get("host"); host != "" {
			transport["headers"] = map[string]any{"Host": host}
		}
		addWSEarlyData(transport, query.Get("ed"), query.Get("eh"))
		outbound["transport"] = transport
	case "grpc":
		outbound["transport"] = map[string]any{
			"type":         "grpc",
			"service_name": firstNonEmpty(query.Get("serviceName"), query.Get("service_name"), strings.TrimPrefix(query.Get("path"), "/")),
		}
	default:
		logger.Warn("跳过使用不支持传输层的 Trojan URI: " + safeURIForLog(uri))
		return nil
	}
	return outbound
}

// parseAnyTLS 解析 anytls:// URI 并转换为 sing-box 的 AnyTLS outbound。
// AnyTLS 的认证密码位于 URI userinfo（password@server）中。
func parseAnyTLS(uri string) map[string]any {
	u, err := url.Parse(uri)
	if err != nil {
		logger.Warn("跳过无法解析的 AnyTLS URI: " + safeURIForLog(uri))
		return nil
	}
	server := u.Hostname()
	if server == "" {
		logger.Warn("跳过无法解析的 AnyTLS URI: " + safeURIForLog(uri))
		return nil
	}
	if isLocalIP(server) {
		logger.Warn(fmt.Sprintf("跳过本地 IP 节点: %s (%s)", server, server))
		return nil
	}

	port, err := parseURLPort(u, 443)
	if err != nil {
		logger.Warn("跳过端口不合法的 AnyTLS URI: " + safeURIForLog(uri))
		return nil
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
	}
	if password == "" {
		logger.Warn("跳过缺少认证密码的 AnyTLS URI: " + safeURIForLog(uri))
		return nil
	}

	name := u.Fragment
	if decoded, err := url.QueryUnescape(name); err == nil {
		name = decoded
	}
	if name == "" {
		name = "anytls-" + server
	}

	query := u.Query()
	sni := query.Get("sni")
	if sni == "" {
		sni = server
	}
	insecureValue := strings.ToLower(strings.TrimSpace(query.Get("insecure")))
	insecure := insecureValue == "1" || insecureValue == "true" || insecureValue == "yes" || insecureValue == "on"

	return map[string]any{
		"type":        "anytls",
		"tag":         name,
		"server":      server,
		"server_port": port,
		"password":    password,
		"tls": map[string]any{
			"enabled":     true,
			"server_name": sni,
			"insecure":    insecure,
		},
	}
}

// parseHysteria2 解析 hysteria2://（兼容 hy2://）URI 并转换为 sing-box
// hysteria2 outbound。Hysteria2 始终使用 TLS；上行/下行带宽和 salamander
// 混淆参数按 URI 查询字段读取。
func parseHysteria2(uri string) map[string]any {
	u, err := url.Parse(uri)
	if err != nil {
		logger.Warn("跳过无法解析的 Hysteria2 URI: " + safeURIForLog(uri))
		return nil
	}
	server := u.Hostname()
	if server == "" {
		logger.Warn("跳过无法解析的 Hysteria2 URI: " + safeURIForLog(uri))
		return nil
	}
	if isLocalIP(server) {
		logger.Warn(fmt.Sprintf("跳过本地 IP 节点: %s (%s)", server, server))
		return nil
	}
	port, err := parseURLPort(u, 443)
	if err != nil {
		logger.Warn("跳过端口不合法的 Hysteria2 URI: " + safeURIForLog(uri))
		return nil
	}
	password := ""
	if u.User != nil {
		password = u.User.Username()
	}
	query := u.Query()
	if password == "" {
		password = query.Get("auth")
	}
	if password == "" {
		logger.Warn("跳过缺少认证密码的 Hysteria2 URI: " + safeURIForLog(uri))
		return nil
	}

	name := u.Fragment
	if decoded, decodeErr := url.QueryUnescape(name); decodeErr == nil {
		name = decoded
	}
	if name == "" {
		name = "hysteria2-" + server
	}
	tls := map[string]any{
		"enabled":     true,
		"server_name": withDefault(query.Get("sni"), server),
		"insecure":    parseBoolQuery(query.Get("insecure")),
	}
	if alpn := splitStringList(query.Get("alpn")); len(alpn) > 0 {
		tls["alpn"] = alpn
	}
	outbound := map[string]any{
		"type":        "hysteria2",
		"tag":         name,
		"server":      server,
		"server_port": port,
		"password":    password,
		"tls":         tls,
	}
	if up := parseBandwidthMbps(firstNonEmpty(query.Get("up_mbps"), query.Get("up"))); up > 0 {
		outbound["up_mbps"] = up
	}
	if down := parseBandwidthMbps(firstNonEmpty(query.Get("down_mbps"), query.Get("down"))); down > 0 {
		outbound["down_mbps"] = down
	}
	obfsType := strings.ToLower(strings.TrimSpace(query.Get("obfs")))
	obfsPassword := query.Get("obfs-password")
	if obfsType != "" || obfsPassword != "" {
		if obfsType == "" {
			obfsType = "salamander"
		}
		outbound["obfs"] = map[string]any{"type": obfsType, "password": obfsPassword}
	}
	return outbound
}

func parseBoolQuery(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func splitStringList(value string) []string {
	items := make([]string, 0)
	for _, item := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' }) {
		item = strings.TrimSpace(item)
		if item != "" {
			items = append(items, item)
		}
	}
	return items
}

// parseBandwidthMbps 接受 URI 常见的 10、10Mbps、1Gbps 等写法。
func parseBandwidthMbps(value string) int {
	value = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), " ", ""))
	if value == "" {
		return 0
	}
	multiplier := 1
	for _, suffix := range []string{"gbps", "gbit", "gb"} {
		if strings.HasSuffix(value, suffix) {
			value = strings.TrimSuffix(value, suffix)
			multiplier = 1000
			break
		}
	}
	if multiplier == 1 {
		for _, suffix := range []string{"mbps", "mbit", "mb"} {
			if strings.HasSuffix(value, suffix) {
				value = strings.TrimSuffix(value, suffix)
				break
			}
		}
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0
	}
	return n * multiplier
}

// parseVLess 解析 vless:// URI 并转换为 sing-box 的 vless outbound。
func parseVLess(uri string) map[string]any {
	u, err := url.Parse(uri)
	if err != nil {
		logger.Warn("跳过无法解析的 Vless URI: " + safeURIForLog(uri))
		return nil
	}
	uuid := ""
	if u.User != nil {
		uuid = u.User.Username()
	}
	if !validUUID(uuid) {
		logger.Warn("跳过缺少有效 UUID 的 Vless URI: " + safeURIForLog(uri))
		return nil
	}
	server := u.Hostname()
	if server == "" {
		logger.Warn("跳过无法解析的 Vless URI: " + safeURIForLog(uri))
		return nil
	}
	port, err := parseURLPort(u, 443)
	if err != nil {
		logger.Warn("跳过端口不合法的 Vless URI: " + safeURIForLog(uri))
		return nil
	}
	name := u.Fragment
	if decoded, err := url.QueryUnescape(name); err == nil {
		name = decoded
	}
	if name == "" {
		name = "vless-" + server
	}
	if isLocalIP(server) {
		logger.Warn(fmt.Sprintf("跳过本地 IP 节点: %s (%s)", name, server))
		return nil
	}

	query := u.Query()
	security := strings.ToLower(withDefault(query.Get("security"), "none"))
	if security != "none" && security != "tls" && security != "reality" {
		logger.Warn("跳过使用不支持 TLS 安全模式的 Vless URI: " + safeURIForLog(uri))
		return nil
	}
	sni := withDefault(query.Get("sni"), server)
	flow := query.Get("flow")
	typ := transportType(withDefault(query.Get("type"), "tcp"))
	path := withDefault(query.Get("path"), "/")
	host := query.Get("host")

	outbound := map[string]any{
		"type":        "vless",
		"tag":         name,
		"server":      server,
		"server_port": port,
		"uuid":        uuid,
		"flow":        flow,
	}

	if security == "tls" || security == "reality" {
		tls := map[string]any{
			"enabled":     true,
			"server_name": sni,
		}
		if security == "reality" {
			if strings.TrimSpace(query.Get("pbk")) == "" || strings.TrimSpace(query.Get("sid")) == "" {
				logger.Warn("跳过缺少 Reality public key/short id 的 Vless URI: " + safeURIForLog(uri))
				return nil
			}
			fingerprint := withDefault(firstNonEmpty(query.Get("fp"), query.Get("fingerprint")), "chrome")
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": fingerprint}
			tls["reality"] = map[string]any{
				"enabled":    true,
				"public_key": query.Get("pbk"),
				"short_id":   query.Get("sid"),
			}
			logger.Warn("检测到 Reality 配置，已为节点启用 uTLS: " + asString(outbound["tag"]))
		}
		addTLSQueryOptions(tls, query)
		outbound["tls"] = tls
	}

	switch typ {
	case "ws":
		transport := map[string]any{
			"type": "ws",
			"path": path,
		}
		if host != "" {
			transport["headers"] = map[string]any{"Host": host}
		} else {
			transport["headers"] = map[string]any{}
		}
		addWSEarlyData(transport, query.Get("ed"), query.Get("eh"))
		outbound["transport"] = transport
	case "grpc":
		outbound["transport"] = map[string]any{
			"type":         "grpc",
			"service_name": firstNonEmpty(query.Get("serviceName"), query.Get("service_name"), strings.TrimPrefix(path, "/")),
		}
	case "tcp":
		// Raw TCP is the sing-box default and must not be represented as an
		// unsupported transport object.
	default:
		logger.Warn("跳过使用不支持传输层的 Vless URI: " + safeURIForLog(uri))
		return nil
	}

	return outbound
}

// parseTUIC 解析常见 tuic:// UUID:password@host:port URI。TUIC 依赖
// sing-box 原生 QUIC/TLS 出站；不把它误降级成普通 TCP。
func parseTUIC(uri string) map[string]any {
	u, err := url.Parse(uri)
	if err != nil {
		logger.Warn("跳过无法解析的 TUIC URI: " + safeURIForLog(uri))
		return nil
	}
	server := u.Hostname()
	if server == "" || isLocalIP(server) {
		logger.Warn("跳过无法解析的 TUIC URI: " + safeURIForLog(uri))
		return nil
	}
	port, err := parseURLPort(u, 443)
	if err != nil {
		logger.Warn("跳过端口不合法的 TUIC URI: " + safeURIForLog(uri))
		return nil
	}
	uuid := ""
	password := ""
	if u.User != nil {
		uuid = u.User.Username()
		password, _ = u.User.Password()
	}
	if !validUUID(uuid) || password == "" {
		logger.Warn("跳过缺少有效凭据的 TUIC URI: " + safeURIForLog(uri))
		return nil
	}
	query := u.Query()
	congestion := withDefault(query.Get("congestion_control"), "cubic")
	if congestion != "cubic" && congestion != "new_reno" && congestion != "bbr" {
		logger.Warn("跳过使用不支持拥塞控制的 TUIC URI: " + safeURIForLog(uri))
		return nil
	}
	relay := withDefault(query.Get("udp_relay_mode"), "native")
	if relay != "native" && relay != "quic" {
		logger.Warn("跳过使用不支持 UDP relay 的 TUIC URI: " + safeURIForLog(uri))
		return nil
	}
	tag, _ := url.QueryUnescape(u.Fragment)
	if tag == "" {
		tag = "tuic-" + server
	}
	tls := map[string]any{"enabled": true, "server_name": withDefault(query.Get("sni"), server)}
	addTLSQueryOptions(tls, query)
	outbound := map[string]any{
		"type":               "tuic",
		"tag":                tag,
		"server":             server,
		"server_port":        port,
		"uuid":               uuid,
		"password":           password,
		"congestion_control": congestion,
		"udp_relay_mode":     relay,
		"tls":                tls,
	}
	if heartbeat := query.Get("heartbeat"); heartbeat != "" {
		outbound["heartbeat"] = heartbeat
	}
	return outbound
}

// parseURI 按协议分发 URI 到对应解析函数。
func parseURI(uri string) map[string]any {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return nil
	}
	scheme := ""
	if index := strings.Index(uri, "://"); index > 0 {
		scheme = strings.ToLower(uri[:index])
		uri = scheme + uri[index:]
	}
	switch scheme {
	case "ss":
		return parseSS(uri)
	case "vmess":
		return parseVMess(uri)
	case "trojan":
		return parseTrojan(uri)
	case "anytls":
		return parseAnyTLS(uri)
	case "hysteria2", "hy2":
		return parseHysteria2(uri)
	case "vless":
		return parseVLess(uri)
	case "tuic":
		return parseTUIC(uri)
	}

	proto := uri
	if i := strings.Index(uri, "://"); i > 0 {
		proto = strings.ToUpper(uri[:i])
	}
	logger.Warn("跳过未实现的转换协议: " + proto)
	return nil
}

// parseClashYAML 解析 Clash YAML 的 proxies 并转换为 sing-box outbounds。
func parseClashYAML(content string) []map[string]any {
	if len(content) > maxSubscriptionPayloadBytes {
		logger.Warn("Clash YAML 超过 8 MiB 限制")
		return nil
	}
	var data map[string]any
	if err := yaml.Unmarshal([]byte(content), &data); err != nil {
		logger.Warn("Clash YAML 解析失败: " + err.Error())
		return nil
	}

	proxiesAny, ok := data["proxies"]
	if !ok {
		return nil
	}
	proxies, ok := proxiesAny.([]any)
	if !ok {
		return nil
	}

	outbounds := make([]map[string]any, 0, minInt(len(proxies), maxSubscriptionNodes))
	for _, item := range proxies {
		if len(outbounds) >= maxSubscriptionNodes {
			break
		}
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		t := strings.ToLower(asString(p["type"]))
		tag := withDefault(asString(p["name"]), "unnamed")
		server := firstNonEmpty(asString(p["server"]), asString(p["host"]), asString(p["address"]))
		if strings.TrimSpace(server) == "" {
			continue
		}

		if server != "" && isLocalIP(server) {
			logger.Warn(fmt.Sprintf("跳过本地 IP 节点: %s (%s)", tag, server))
			continue
		}

		switch t {
		case "ss":
			port, err := toInt(p["port"])
			if err != nil || !validPortNumber(port) {
				continue
			}
			outbounds = append(outbounds, map[string]any{
				"type":        "shadowsocks",
				"tag":         tag,
				"server":      server,
				"server_port": port,
				"method":      withDefault(asString(p["cipher"]), "aes-256-gcm"),
				"password":    asString(p["password"]),
			})
		case "vmess":
			port, err := toInt(p["port"])
			uuid := strings.TrimSpace(asString(p["uuid"]))
			if err != nil || !validPortNumber(port) || !validUUID(uuid) {
				continue
			}
			ob := map[string]any{
				"type":        "vmess",
				"tag":         tag,
				"server":      server,
				"server_port": port,
				"uuid":        uuid,
				"security":    withDefault(asString(p["cipher"]), "auto"),
				"alter_id":    mustIntDefault(p["alterId"], 0),
			}
			if asBool(p["tls"]) {
				tls := map[string]any{
					"enabled":     true,
					"server_name": firstNonEmpty(asString(p["servername"]), server),
				}
				if alpn := asStringList(p["alpn"]); len(alpn) > 0 {
					tls["alpn"] = alpn
				}
				if fingerprint := firstNonEmpty(asString(p["client-fingerprint"]), asString(p["fingerprint"])); fingerprint != "" {
					tls["utls"] = map[string]any{"enabled": true, "fingerprint": fingerprint}
				}
				ob["tls"] = tls
			}
			switch transportType(withDefault(asString(p["network"]), "tcp")) {
			case "ws":
				wsOpts := asMap(p["ws-opts"])
				headers := asMap(wsOpts["headers"])
				if headers == nil {
					headers = map[string]any{}
				}
				transport := map[string]any{
					"type":    "ws",
					"path":    withDefault(asString(wsOpts["path"]), "/"),
					"headers": headers,
				}
				addWSEarlyData(transport, firstNonEmpty(asString(wsOpts["max-early-data"]), asString(wsOpts["max_early_data"])), firstNonEmpty(asString(wsOpts["early-data-header-name"]), asString(wsOpts["early_data_header_name"])))
				ob["transport"] = transport
			case "grpc":
				grpcOpts := asMap(p["grpc-opts"])
				ob["transport"] = map[string]any{
					"type":         "grpc",
					"service_name": firstNonEmpty(asString(grpcOpts["service-name"]), asString(grpcOpts["service_name"])),
				}
			case "tcp":
			default:
				continue
			}
			outbounds = append(outbounds, ob)
		case "trojan":
			port, err := toInt(p["port"])
			if err != nil || !validPortNumber(port) || strings.TrimSpace(asString(p["password"])) == "" {
				continue
			}
			tls := map[string]any{
				"enabled":     true,
				"server_name": firstNonEmpty(asString(p["sni"]), asString(p["servername"]), server),
				"insecure":    asBool(p["skip-cert-verify"]) || asBool(p["insecure"]),
			}
			if alpn := asStringList(p["alpn"]); len(alpn) > 0 {
				tls["alpn"] = alpn
			}
			ob := map[string]any{
				"type":        "trojan",
				"tag":         tag,
				"server":      server,
				"server_port": port,
				"password":    asString(p["password"]),
				"tls":         tls,
			}
			switch transportType(withDefault(asString(p["network"]), "tcp")) {
			case "tcp":
			case "ws":
				wsOpts := asMap(p["ws-opts"])
				transport := map[string]any{"type": "ws", "path": withDefault(asString(wsOpts["path"]), "/")}
				if headers := asMap(wsOpts["headers"]); len(headers) > 0 {
					transport["headers"] = headers
				}
				addWSEarlyData(transport, firstNonEmpty(asString(wsOpts["max-early-data"]), asString(wsOpts["max_early_data"])), firstNonEmpty(asString(wsOpts["early-data-header-name"]), asString(wsOpts["early_data_header_name"])))
				ob["transport"] = transport
			case "grpc":
				grpcOpts := asMap(p["grpc-opts"])
				ob["transport"] = map[string]any{"type": "grpc", "service_name": firstNonEmpty(asString(grpcOpts["service-name"]), asString(grpcOpts["service_name"]))}
			default:
				continue
			}
			outbounds = append(outbounds, ob)
		case "anytls":
			port, err := toInt(p["port"])
			if err != nil || !validPortNumber(port) || strings.TrimSpace(asString(p["password"])) == "" {
				continue
			}
			insecure := asBool(p["skip-cert-verify"]) || asBool(p["insecure"])
			outbounds = append(outbounds, map[string]any{
				"type":        "anytls",
				"tag":         tag,
				"server":      server,
				"server_port": port,
				"password":    asString(p["password"]),
				"tls": map[string]any{
					"enabled":     true,
					"server_name": firstNonEmpty(asString(p["sni"]), asString(p["servername"]), server),
					"insecure":    insecure,
				},
			})
		case "hysteria2", "hy2":
			port, err := toInt(p["port"])
			if err != nil || !validPortNumber(port) || strings.TrimSpace(asString(p["password"])) == "" {
				continue
			}
			tls := map[string]any{
				"enabled":     true,
				"server_name": firstNonEmpty(asString(p["sni"]), asString(p["servername"]), server),
				"insecure":    asBool(p["skip-cert-verify"]) || asBool(p["insecure"]),
			}
			if alpn := asStringList(p["alpn"]); len(alpn) > 0 {
				tls["alpn"] = alpn
			}
			ob := map[string]any{
				"type":        "hysteria2",
				"tag":         tag,
				"server":      server,
				"server_port": port,
				"password":    asString(p["password"]),
				"tls":         tls,
			}
			if up := mustBandwidthMbps(p["up"]); up > 0 {
				ob["up_mbps"] = up
			}
			if down := mustBandwidthMbps(p["down"]); down > 0 {
				ob["down_mbps"] = down
			}
			obfsType := strings.ToLower(strings.TrimSpace(asString(p["obfs"])))
			obfsPassword := asString(p["obfs-password"])
			if obfsType != "" || obfsPassword != "" {
				if obfsType == "" {
					obfsType = "salamander"
				}
				ob["obfs"] = map[string]any{"type": obfsType, "password": obfsPassword}
			}
			outbounds = append(outbounds, ob)
		case "tuic":
			port, err := toInt(p["port"])
			uuid := strings.TrimSpace(asString(p["uuid"]))
			password := asString(p["password"])
			if err != nil || !validPortNumber(port) || !validUUID(uuid) || password == "" {
				continue
			}
			congestion := withDefault(asString(p["congestion-control"]), withDefault(asString(p["congestion_control"]), "cubic"))
			relay := withDefault(asString(p["udp-relay-mode"]), withDefault(asString(p["udp_relay_mode"]), "native"))
			if (congestion != "cubic" && congestion != "new_reno" && congestion != "bbr") || (relay != "native" && relay != "quic") {
				continue
			}
			tls := map[string]any{
				"enabled":     true,
				"server_name": firstNonEmpty(asString(p["sni"]), asString(p["servername"]), server),
				"insecure":    asBool(p["skip-cert-verify"]) || asBool(p["insecure"]),
			}
			if alpn := asStringList(p["alpn"]); len(alpn) > 0 {
				tls["alpn"] = alpn
			}
			ob := map[string]any{
				"type":               "tuic",
				"tag":                tag,
				"server":             server,
				"server_port":        port,
				"uuid":               uuid,
				"password":           password,
				"congestion_control": congestion,
				"udp_relay_mode":     relay,
				"tls":                tls,
			}
			if heartbeat := firstNonEmpty(asString(p["heartbeat"]), asString(p["heartbeat-interval"])); heartbeat != "" {
				ob["heartbeat"] = heartbeat
			}
			outbounds = append(outbounds, ob)
		case "vless":
			port, err := toInt(p["port"])
			uuid := strings.TrimSpace(asString(p["uuid"]))
			if err != nil || !validPortNumber(port) || !validUUID(uuid) {
				continue
			}
			ob := map[string]any{
				"type":        "vless",
				"tag":         tag,
				"server":      server,
				"server_port": port,
				"uuid":        uuid,
				"flow":        asString(p["flow"]),
			}
			if asBool(p["tls"]) {
				tls := map[string]any{
					"enabled":     true,
					"server_name": firstNonEmpty(asString(p["servername"]), server),
				}
				reality := asMap(p["reality"])
				if len(reality) == 0 {
					reality = asMap(p["reality-opts"])
				}
				if len(reality) > 0 {
					tls["utls"] = map[string]any{
						"enabled":     true,
						"fingerprint": withDefault(firstNonEmpty(asString(p["client-fingerprint"]), asString(p["fingerprint"])), "chrome"),
					}
					tls["reality"] = map[string]any{
						"enabled":    true,
						"public_key": firstNonEmpty(asString(reality["public_key"]), asString(reality["public-key"])),
						"short_id":   firstNonEmpty(asString(reality["short_id"]), asString(reality["short-id"])),
					}
					logger.Warn("检测到 Reality 配置，已为节点启用 uTLS: " + asString(ob["tag"]))
				}
				if alpn := asStringList(p["alpn"]); len(alpn) > 0 {
					tls["alpn"] = alpn
				}
				ob["tls"] = tls
			}
			switch transportType(withDefault(asString(p["network"]), "tcp")) {
			case "tcp":
			case "ws":
				wsOpts := asMap(p["ws-opts"])
				transport := map[string]any{"type": "ws", "path": withDefault(asString(wsOpts["path"]), "/")}
				if headers := asMap(wsOpts["headers"]); len(headers) > 0 {
					transport["headers"] = headers
				}
				addWSEarlyData(transport, firstNonEmpty(asString(wsOpts["max-early-data"]), asString(wsOpts["max_early_data"])), firstNonEmpty(asString(wsOpts["early-data-header-name"]), asString(wsOpts["early_data_header_name"])))
				ob["transport"] = transport
			case "grpc":
				grpcOpts := asMap(p["grpc-opts"])
				ob["transport"] = map[string]any{"type": "grpc", "service_name": firstNonEmpty(asString(grpcOpts["service-name"]), asString(grpcOpts["service_name"]))}
			default:
				continue
			}
			outbounds = append(outbounds, ob)
		default:
			logger.Warn("跳过不支持的 Clash 协议: " + t)
		}
	}
	return outbounds
}

// buildSingboxConfig 将解析后的 outbounds 组装成完整 sing-box 配置。
func buildSingboxConfig(outbounds []map[string]any) (map[string]any, error) {
	filtered := make([]map[string]any, 0, len(outbounds))
	for _, ob := range outbounds {
		if ob != nil {
			filtered = append(filtered, ob)
		}
	}
	if len(filtered) == 0 {
		return nil, errors.New("没有成功解析出任何节点")
	}
	if len(filtered) > maxSubscriptionNodes {
		return nil, fmt.Errorf("节点数量超过 %d 条限制", maxSubscriptionNodes)
	}

	// Use independent direct DNS so node IP changes do not require a rebuild.
	for _, outbound := range filtered {
		server := strings.Trim(strings.TrimSpace(asString(outbound["server"])), "[]")
		if server != "" && net.ParseIP(server) == nil {
			resolver, exists := outbound["domain_resolver"]
			legacy := resolver == "hosts-dns"
			if options, ok := resolver.(map[string]any); ok && options["server"] == "hosts-dns" {
				legacy = true
			}
			if !exists || legacy {
				outbound["domain_resolver"] = map[string]any{"server": "bootstrap-dns", "strategy": "prefer_ipv4"}
			}
		}
	}

	config := map[string]any{
		"log": map[string]any{
			// Keep only error-level core diagnostics.  The UI's runtime-log page
			// must be able to explain protocol/route failures, while the low
			// level avoids the memory and flash pressure of debug tracing.
			"disabled":  false,
			"level":     "error",
			"output":    "logs/singbox-bin.log",
			"timestamp": true,
		},
		"dns": map[string]any{
			// Prefer IPv4 on MTK firmware where IPv6 may be advertised by DNS
			// but is not actually usable for outbound proxy connections.
			"strategy": "prefer_ipv4",
			"servers": []any{
				map[string]any{
					"type":   "udp",
					"tag":    "bootstrap-dns",
					"server": "223.5.5.5",
				},
			},
		},
		"inbounds": func() []any {
			items := singboxInbounds()
			result := make([]any, 0, len(items))
			for _, item := range items {
				result = append(result, item)
			}
			return result
		}(),
		"outbounds": filtered,
		"route": map[string]any{
			"rules": []any{},
			"final": filtered[0]["tag"],
		},
	}
	return config, nil
}

// preferredBootstrapIP chooses a stable bootstrap address for a node domain.
// ASUSWRT MTK firmware may return AAAA before A even when the router's IPv6
// path is unavailable.  Pinning that first answer makes VMess/WS nodes fail
// from the router while the same subscription still works in desktop clients
// that implement Happy Eyeballs.  Prefer a public IPv4 address and only fall
// back to IPv6 when the node is genuinely IPv6-only.
func preferredBootstrapIP(ips []net.IP) string {
	var firstIPv6 string
	for _, ip := range ips {
		if ip == nil || isPrivateLikeIP(ip) {
			continue
		}
		if ip4 := ip.To4(); ip4 != nil {
			return ip4.String()
		}
		if firstIPv6 == "" {
			firstIPv6 = ip.String()
		}
	}
	return firstIPv6
}

// BuildSingboxConfig 将出站节点组装为标准 sing-box 配置，供 Web API 在节点
// 管理和订阅刷新后复用同一套 DNS 引导逻辑。
func BuildSingboxConfig(outbounds []map[string]any) (map[string]any, error) {
	return buildSingboxConfig(outbounds)
}

// convert 执行完整转换流程：拉取订阅、识别格式、解析节点并生成配置。
func convert(subscriptionURL string) (map[string]any, error) {
	return convertWithMode(subscriptionURL, "auto")
}

func convertWithMode(subscriptionURL, fetchMode string) (map[string]any, error) {
	content, err := fetchSubscriptionWithMode(subscriptionURL, 15*time.Second, fetchMode)
	if err != nil {
		return nil, err
	}

	outbounds := make([]map[string]any, 0)
	for _, candidate := range subscriptionPayloadCandidates(content) {
		if looksLikeClashYAML(candidate) {
			logger.Success("检测到 Clash YAML 格式")
			outbounds = parseClashYAML(candidate)
		} else if decoded, ok := decodeBase64Text(candidate); ok {
			logger.Success("检测到 Base64 格式")
			outbounds = parseSubscriptionURIs(decoded)
		} else {
			logger.Success("尝试按行解析 URI")
			outbounds = parseSubscriptionURIs(candidate)
		}
		if len(outbounds) > 0 {
			break
		}
	}

	logger.Success(fmt.Sprintf("成功转换 %d 个节点", len(outbounds)))
	return buildSingboxConfig(outbounds)
}

// ConvertSubscription 将订阅转换为 sing-box 配置。该 API 供 Web 服务复用，
// 不会调用 os.Exit；命令行入口仍由 Sub2box 负责退出和打印日志。
func ConvertSubscription(rawURL string) (map[string]any, error) {
	return convert(rawURL)
}

// ConvertSubscriptionWithMode 将订阅转换为 sing-box 配置，并允许选择直连/本机代理。
func ConvertSubscriptionWithMode(rawURL, fetchMode string) (map[string]any, error) {
	return convertWithMode(rawURL, fetchMode)
}

// left 返回字符串前 n 个字符，不足 n 则原样返回。
func left(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// minInt 返回两个整数中的较小值。
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// firstNonEmpty 返回参数中第一个非空字符串。
func firstNonEmpty(items ...string) string {
	for _, item := range items {
		if item != "" {
			return item
		}
	}
	return ""
}

// withDefault 在 value 为空时返回 fallback。
func withDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// asString 将常见类型尽量转换为字符串表示。
func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

// asBool 将常见值转换为布尔值。
func asBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "yes", "on":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func asStringList(v any) []string {
	switch value := v.(type) {
	case []string:
		result := make([]string, 0, len(value))
		for _, item := range value {
			if item = strings.TrimSpace(item); item != "" {
				result = append(result, item)
			}
		}
		return result
	case []any:
		result := make([]string, 0, len(value))
		for _, item := range value {
			normalized := strings.TrimSpace(asString(item))
			if normalized != "" {
				result = append(result, normalized)
			}
		}
		return result
	case string:
		return splitStringList(value)
	default:
		return nil
	}
}

func mustBandwidthMbps(value any) int {
	return parseBandwidthMbps(asString(value))
}

// asMap 将 interface{} 安全转换为 map[string]any。
func asMap(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	if m, ok := v.(map[any]any); ok {
		out := make(map[string]any, len(m))
		for k, val := range m {
			out[asString(k)] = val
		}
		return out
	}
	return nil
}

// toInt 将常见数值类型或数字字符串转换为 int。
func toInt(v any) (int, error) {
	switch x := v.(type) {
	case int:
		return x, nil
	case int64:
		return int(x), nil
	case float64:
		return int(x), nil
	case string:
		if x == "" {
			return 0, errors.New("empty")
		}
		n, err := strconv.Atoi(x)
		return n, err
	default:
		return 0, fmt.Errorf("unsupported int type %T", v)
	}
}

// mustIntDefault 尝试转 int，失败时返回默认值。
func mustIntDefault(v any, fallback int) int {
	if v == nil {
		return fallback
	}
	if n, err := toInt(v); err == nil {
		return n
	}
	return fallback
}

// Sub2box 处理命令行参数并输出转换后的 sing-box JSON。
func Sub2box(rawURL string, outputFile string) {

	config, err := convert(rawURL)

	if err != nil {
		logger.Error("转换失败: " + err.Error())
		os.Exit(1)
	}

	result, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		logger.Error("转换失败: " + err.Error())
		os.Exit(1)
	}

	if outputFile != "" {
		if err := os.WriteFile(outputFile, result, 0o644); err != nil {
			logger.Error("转换失败: " + err.Error())
			os.Exit(1)
		}
		logger.Success("已保存到 " + outputFile)
		return
	}

	fmt.Println(string(result))
	logger.Success("已完成转换，复制上面的 JSON 配置到 sing-box 即可使用")
}
