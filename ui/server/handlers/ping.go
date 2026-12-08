package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	reqModel "merlin-box-ui/model/req"
	respModel "merlin-box-ui/model/resp"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const nodePingTimeout = 5 * time.Second

// PingNode 从路由器本机对已保存节点做 TCP 建连测试。
// 这比 ICMP ping 更贴近代理节点实际端口可达性；它不发送协议认证数据，
// 因而不会改变节点状态，也不会把密码暴露给测试逻辑。
func PingNode(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[reqModel.PingNodeRequest](w, r)
	if !ok {
		return
	}
	result, err := pingNodeLatency(r.Context(), strings.TrimSpace(requestData.Tag))
	if err != nil {
		httpHelper.ResponseFailure(w, result.Error)
		return
	}
	httpHelper.ResponseSuccess(w, result)
}

// PingNodes 批量测试节点 TCP 建连延迟。采用固定并发上限，避免一键测试在
// MTK 路由器上同时创建过多连接和 goroutine。
func PingNodes(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[reqModel.PingNodesRequest](w, r)
	if !ok {
		return
	}
	tags := make([]string, 0, len(requestData.Tags))
	seen := make(map[string]struct{})
	for _, rawTag := range requestData.Tags {
		tag := strings.TrimSpace(rawTag)
		if tag == "" {
			continue
		}
		if _, exists := seen[tag]; exists {
			continue
		}
		seen[tag] = struct{}{}
		tags = append(tags, tag)
	}
	if len(tags) == 0 {
		nodes, err := dbHelper.GetNodeList()
		if err != nil {
			httpHelper.ResponseFailure(w, "读取节点列表失败")
			return
		}
		for _, raw := range nodes {
			var meta struct {
				Tag string `json:"tag"`
			}
			if json.Unmarshal(raw, &meta) != nil {
				continue
			}
			tag := strings.TrimSpace(meta.Tag)
			if tag == "" {
				continue
			}
			if _, exists := seen[tag]; exists {
				continue
			}
			seen[tag] = struct{}{}
			tags = append(tags, tag)
		}
	}
	if len(tags) > 128 {
		httpHelper.ResponseFailure(w, "一次最多测试 128 个节点")
		return
	}

	results := make([]respModel.PingNodeResponse, len(tags))
	semaphore := make(chan struct{}, 4)
	var waitGroup sync.WaitGroup
	for index, tag := range tags {
		waitGroup.Add(1)
		go func(index int, tag string) {
			defer waitGroup.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			result, err := pingNodeLatency(r.Context(), tag)
			if err != nil && result.Error == "" {
				result.Error = err.Error()
			}
			results[index] = result
		}(index, tag)
	}
	waitGroup.Wait()
	httpHelper.ResponseSuccess(w, respModel.PingNodesResponse{Results: results})
}

// pingNodeLatency 执行单节点 TCP 建连测试，并返回适合批量接口展示的失败结果。
func pingNodeLatency(ctx context.Context, tag string) (respModel.PingNodeResponse, error) {
	result := respModel.PingNodeResponse{Tag: tag, Method: "tcp-connect"}
	if tag == "" {
		result.Error = "节点 tag 不能为空"
		return result, fmt.Errorf("%s", result.Error)
	}

	raw, err := dbHelper.GetNodeByTag(tag)
	if err != nil {
		result.Error = "读取节点失败: " + err.Error()
		return result, err
	}
	var node struct {
		Tag        string `json:"tag"`
		Server     string `json:"server"`
		ServerPort int    `json:"server_port"`
	}
	if err := json.Unmarshal(raw, &node); err != nil {
		result.Error = "节点数据解析失败"
		return result, err
	}
	server, err := normalizePingHost(node.Server)
	if err != nil {
		result.Error = err.Error()
		return result, err
	}
	if node.ServerPort < 1 || node.ServerPort > 65535 {
		result.Error = "节点服务器端口不合法"
		return result, fmt.Errorf("%s", result.Error)
	}

	// The router's resolver can return an unusable AAAA record before a valid
	// A record.  Desktop Clash clients generally race both families, while a
	// single DialContext may spend the whole timeout on IPv6.  Resolve the
	// node host once and prefer IPv4 for this TCP reachability check so the UI
	// measures the same path the MTK fallback can actually use.
	dialHost, err := preferredPingIP(ctx, server)
	if err != nil {
		result.Error = "节点地址解析失败: " + err.Error()
		return result, err
	}
	target := net.JoinHostPort(dialHost, strconv.Itoa(node.ServerPort))
	started := time.Now()
	dialer := net.Dialer{Timeout: nodePingTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", target)
	latency := int(time.Since(started).Milliseconds())
	if latency < 1 {
		latency = 1
	}
	if err != nil {
		result.Error = fmt.Sprintf("TCP 建连失败（%s）", pingErrorMessage(err))
		return result, err
	}
	_ = conn.Close()
	result.Tag = node.Tag
	result.Latency = latency
	result.Success = true
	return result, nil
}

func preferredPingIP(ctx context.Context, host string) (string, error) {
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), nil
	}

	lookupCtx, cancel := context.WithTimeout(ctx, nodePingTimeout)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(lookupCtx, "ip", host)
	if err != nil {
		return "", err
	}
	var firstIPv6 string
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		if ip4 := ip.To4(); ip4 != nil {
			return ip4.String(), nil
		}
		if firstIPv6 == "" {
			firstIPv6 = ip.String()
		}
	}
	if firstIPv6 != "" {
		return firstIPv6, nil
	}
	return "", fmt.Errorf("未找到可用地址")
}

func normalizePingHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", fmt.Errorf("节点服务器地址不能为空")
	}
	// 兼容误填的完整 URL，但仍只取 hostname，不允许通过该接口指定任意端口。
	if strings.Contains(host, "://") {
		u, err := url.Parse(host)
		if err != nil || u.Hostname() == "" {
			return "", fmt.Errorf("节点服务器地址格式不合法")
		}
		host = u.Hostname()
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	if strings.ContainsAny(host, "\r\n/\\") {
		return "", fmt.Errorf("节点服务器地址格式不合法")
	}
	return host, nil
}

func pingErrorMessage(err error) string {
	if err == nil {
		return "unknown"
	}
	if timeoutErr, ok := err.(net.Error); ok && timeoutErr.Timeout() {
		return "超时"
	}
	return err.Error()
}
