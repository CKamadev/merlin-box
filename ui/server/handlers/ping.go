package handlers

import (
	"encoding/json"
	"fmt"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	"merlin-box-ui/model/req"
	"merlin-box-ui/model/resp"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const nodePingTimeout = 5 * time.Second

// PingNode 从路由器本机对已保存节点做 TCP 建连测试。
// 这比 ICMP ping 更贴近代理节点实际端口可达性；它不发送协议认证数据，
// 因而不会改变节点状态，也不会把密码暴露给测试逻辑。
func PingNode(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[req.PingNodeRequest](w, r)
	if !ok {
		return
	}

	raw, err := dbHelper.GetNodeByTag(strings.TrimSpace(requestData.Tag))
	if err != nil {
		httpHelper.ResponseFailure(w, "读取节点失败: "+err.Error())
		return
	}
	var node struct {
		Tag        string `json:"tag"`
		Server     string `json:"server"`
		ServerPort int    `json:"server_port"`
	}
	if err := json.Unmarshal(raw, &node); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	server, err := normalizePingHost(node.Server)
	if err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	if node.ServerPort < 1 || node.ServerPort > 65535 {
		httpHelper.ResponseFailure(w, "节点服务器端口不合法")
		return
	}

	target := net.JoinHostPort(server, strconv.Itoa(node.ServerPort))
	started := time.Now()
	dialer := net.Dialer{Timeout: nodePingTimeout}
	conn, err := dialer.DialContext(r.Context(), "tcp", target)
	latency := int(time.Since(started).Milliseconds())
	if latency < 1 {
		latency = 1
	}
	if err != nil {
		httpHelper.ResponseFailure(w, fmt.Sprintf("TCP 建连失败（%s）", pingErrorMessage(err)))
		return
	}
	_ = conn.Close()
	httpHelper.ResponseSuccess(w, resp.PingNodeResponse{
		Tag:     node.Tag,
		Latency: latency,
		Success: true,
		Method:  "tcp-connect",
	})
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
