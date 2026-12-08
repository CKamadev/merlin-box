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

package handlers

import (
	"encoding/json"
	"fmt"
	"merlin-box-ui/global"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	dbModel "merlin-box-ui/model/db"
	reqModel "merlin-box-ui/model/req"
	"merlin-box-ui/model/singbox"
	"net/http"
	"strings"
)

// AddNode 添加节点
func AddNode(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[reqModel.AddNode](w, r)
	if !ok {
		return
	}
	switch requestData.Type {
	case "naive":
		addNaiveNode(w, requestData.Data)
	case "shadowsocks":
		addShadowsocksNode(w, requestData.Data)
	case "anytls":
		addAnytlsNode(w, requestData.Data)
	case "hysteria2":
		addHysteria2Node(w, requestData.Data)
	case "trojan":
		addTrojanNode(w, requestData.Data)
	case "vmess", "vless", "tuic":
		addGenericNode(w, requestData.Type, requestData.Data)
	default:
		httpHelper.ResponseFailure(w, "不支持的节点类型: "+requestData.Type)
	}
}

// addGenericNode 保存转换器已支持、但暂时没有完整结构体映射的 VMess/VLESS/TUIC 节点。
// 仍校验核心连接字段，避免把任意 JSON 当成可运行节点写入数据库。
func addGenericNode(w http.ResponseWriter, expectedType, data string) {
	var node map[string]any
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	typ, _ := node["type"].(string)
	if strings.ToLower(strings.TrimSpace(typ)) != expectedType {
		httpHelper.ResponseFailure(w, "节点类型与请求不一致")
		return
	}
	tag, _ := node["tag"].(string)
	name, _ := node["name"].(string)
	server, _ := node["server"].(string)
	if strings.TrimSpace(tag) == "" || strings.TrimSpace(name) == "" || strings.TrimSpace(server) == "" {
		httpHelper.ResponseFailure(w, "节点必须包含 tag、name 和 server")
		return
	}
	port, ok := node["server_port"].(float64)
	if !ok || port < 1 || port > 65535 || port != float64(int(port)) {
		httpHelper.ResponseFailure(w, "服务器端口不合法，有效范围 1-65535")
		return
	}
	if uuid, _ := node["uuid"].(string); strings.TrimSpace(uuid) == "" {
		httpHelper.ResponseFailure(w, "节点 UUID 不能为空")
		return
	}
	if network, _ := node["network"].(string); network != "" && network != "tcp" && network != "udp" {
		httpHelper.ResponseFailure(w, "网络协议不合法，可选值为空（ALL）、tcp、udp")
		return
	}
	// 旧版手动表单把 TCP/UDP 当作通用 network 字段发送，但这些出站
	// 使用各自的 transport/relay 字段，且不接受 network=udp。TCP 是
	// 默认 raw 传输，删除兼容字段可避免候选配置被核心拒绝。
	if network, _ := node["network"].(string); network == "tcp" || network == "" {
		delete(node, "network")
	} else {
		httpHelper.ResponseFailure(w, expectedType+" 不支持 network=udp，请使用协议专用的传输字段")
		return
	}
	if expectedType == "tuic" {
		if password, _ := node["password"].(string); strings.TrimSpace(password) == "" {
			httpHelper.ResponseFailure(w, "TUIC 密码不能为空")
			return
		}
		congestionControl, _ := node["congestion_control"].(string)
		if congestionControl != "cubic" && congestionControl != "new_reno" && congestionControl != "bbr" {
			httpHelper.ResponseFailure(w, "TUIC 拥塞控制不合法，可选值为 cubic、new_reno、bbr")
			return
		}
		udpRelayMode, _ := node["udp_relay_mode"].(string)
		if udpRelayMode != "native" && udpRelayMode != "quic" {
			httpHelper.ResponseFailure(w, "TUIC UDP Relay Mode 不合法，可选值为 native、quic")
			return
		}
		tls, _ := node["tls"].(map[string]any)
		tlsEnabled, _ := tls["enabled"].(bool)
		serverName, _ := tls["server_name"].(string)
		if !tlsEnabled || strings.TrimSpace(serverName) == "" {
			httpHelper.ResponseFailure(w, "TUIC 必须启用 TLS 并填写 Server Name")
			return
		}
	}
	node["server_port"] = int(port)
	saveNode(w, tag, node)
}

// saveNode 通用节点保存逻辑：检查 tag 唯一性 → 序列化 → 持久化
func saveNode(w http.ResponseWriter, tag string, node any) {
	exists, err := dbHelper.NodeTagExists(tag)
	if err != nil {
		httpHelper.ResponseFailure(w, "读取节点数据失败")
		return
	}
	if exists {
		httpHelper.ResponseFailure(w, "节点 tag 已存在，请勿重复添加")
		return
	}
	raw, err := json.Marshal(node)
	if err != nil {
		httpHelper.ResponseFailure(w, "节点数据序列化失败")
		return
	}
	if err := dbHelper.AppendNode(raw); err != nil {
		httpHelper.ResponseFailure(w, "添加节点失败")
		return
	}
	if _, rebuildErr := rebuildRuntimeConfig(); rebuildErr != nil {
		// 数据已经保存，即使当前没有足够节点生成配置也不回滚；页面会提示
		// 用户补充节点后再次重建。
		httpHelper.ResponseSuccess(w, map[string]any{"message": "添加成功", "config_applied": false, "warning": rebuildErr.Error()})
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"message": "添加成功", "config_applied": true, "restart_required": true})
}

// addNaiveNode 处理 Naive 节点添加逻辑
func addNaiveNode(w http.ResponseWriter, data string) {
	var node dbModel.NaiveNode
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	if err := validateNaiveNode(node); err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	saveNode(w, node.Tag, node)
}

// validateNaiveNode 校验 Naive 节点各必填字段
func validateNaiveNode(node dbModel.NaiveNode) error {
	if strings.TrimSpace(node.Tag) == "" {
		return fmt.Errorf("节点 tag 不能为空")
	}
	if strings.TrimSpace(node.Name) == "" {
		return fmt.Errorf("节点名称不能为空")
	}
	if strings.TrimSpace(node.Server) == "" {
		return fmt.Errorf("服务器地址不能为空")
	}
	if node.ServerPort < 1 || node.ServerPort > 65535 {
		return fmt.Errorf("服务器端口不合法，有效范围 1-65535")
	}
	if strings.TrimSpace(node.Username) == "" {
		return fmt.Errorf("用户名不能为空")
	}
	if strings.TrimSpace(node.Password) == "" {
		return fmt.Errorf("密码不能为空")
	}
	if strings.TrimSpace(node.Tls.ServerName) == "" {
		return fmt.Errorf("TLS Server Name 不能为空")
	}
	return nil
}

// validShadowsocksMethods 合法的 Shadowsocks 加密方式集合
var validShadowsocksMethods = map[string]struct{}{
	"none": {}, "2022-blake3-aes-128-gcm": {}, "2022-blake3-aes-256-gcm": {},
	"2022-blake3-chacha20-poly1305": {}, "aes-128-gcm": {}, "aes-192-gcm": {},
	"aes-256-gcm": {}, "chacha20-ietf-poly1305": {}, "xchacha20-ietf-poly1305": {},
	"aes-128-ctr": {}, "aes-192-ctr": {}, "aes-256-ctr": {},
	"aes-128-cfb": {}, "aes-192-cfb": {}, "aes-256-cfb": {},
	"rc4-md5": {}, "chacha20-ietf": {}, "xchacha20": {},
}

// addShadowsocksNode 处理 Shadowsocks 节点添加逻辑
func addShadowsocksNode(w http.ResponseWriter, data string) {
	var node dbModel.ShadowsocksNode
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	if err := validateShadowsocksNode(node); err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	saveNode(w, node.Tag, node)
}

// validateShadowsocksNode 校验 Shadowsocks 节点各必填字段
func validateShadowsocksNode(node dbModel.ShadowsocksNode) error {
	if strings.TrimSpace(node.Tag) == "" {
		return fmt.Errorf("节点 tag 不能为空")
	}
	if strings.TrimSpace(node.Name) == "" {
		return fmt.Errorf("节点名称不能为空")
	}
	if strings.TrimSpace(node.Server) == "" {
		return fmt.Errorf("服务器地址不能为空")
	}
	if node.ServerPort < 1 || node.ServerPort > 65535 {
		return fmt.Errorf("服务器端口不合法，有效范围 1-65535")
	}
	if strings.TrimSpace(node.Password) == "" {
		return fmt.Errorf("密码不能为空")
	}
	if _, ok := validShadowsocksMethods[node.Method]; !ok {
		return fmt.Errorf("不支持的加密方式: %s", node.Method)
	}
	if node.Network != "" && node.Network != "tcp" && node.Network != "udp" {
		return fmt.Errorf("网络协议不合法，可选值为空（ALL）、tcp、udp")
	}
	return nil
}

// addAnytlsNode 处理 Anytls 节点添加逻辑
func addAnytlsNode(w http.ResponseWriter, data string) {
	var node dbModel.AnytlsNode
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	if err := validateAnytlsNode(node); err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	saveNode(w, node.Tag, node)
}

// validateAnytlsNode 校验 Anytls 节点各必填字段
func validateAnytlsNode(node dbModel.AnytlsNode) error {
	if strings.TrimSpace(node.Tag) == "" {
		return fmt.Errorf("节点 tag 不能为空")
	}
	if strings.TrimSpace(node.Name) == "" {
		return fmt.Errorf("节点名称不能为空")
	}
	if strings.TrimSpace(node.Server) == "" {
		return fmt.Errorf("服务器地址不能为空")
	}
	if node.ServerPort < 1 || node.ServerPort > 65535 {
		return fmt.Errorf("服务器端口不合法，有效范围 1-65535")
	}
	if strings.TrimSpace(node.Password) == "" {
		return fmt.Errorf("密码不能为空")
	}
	if strings.TrimSpace(node.Tls.ServerName) == "" {
		return fmt.Errorf("TLS Server Name 不能为空")
	}
	return nil
}

// addHysteria2Node 处理 Hysteria2 节点添加逻辑
func addHysteria2Node(w http.ResponseWriter, data string) {
	var node dbModel.Hysteria2Node
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	if err := validateHysteria2Node(node); err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	saveNode(w, node.Tag, node)
}

// validateHysteria2Node 校验 Hysteria2 节点各必填字段
func validateHysteria2Node(node dbModel.Hysteria2Node) error {
	if strings.TrimSpace(node.Tag) == "" {
		return fmt.Errorf("节点 tag 不能为空")
	}
	if strings.TrimSpace(node.Name) == "" {
		return fmt.Errorf("节点名称不能为空")
	}
	if strings.TrimSpace(node.Server) == "" {
		return fmt.Errorf("服务器地址不能为空")
	}
	if node.ServerPort < 1 || node.ServerPort > 65535 {
		return fmt.Errorf("服务器端口不合法，有效范围 1-65535")
	}
	if strings.TrimSpace(node.Obfs.Password) == "" {
		return fmt.Errorf("混淆密码不能为空")
	}
	if strings.TrimSpace(node.Password) == "" {
		return fmt.Errorf("密码不能为空")
	}
	if strings.TrimSpace(node.Tls.ServerName) == "" {
		return fmt.Errorf("TLS Server Name 不能为空")
	}
	return nil
}

// addTrojanNode 处理 Trojan 节点添加逻辑
func addTrojanNode(w http.ResponseWriter, data string) {
	var node dbModel.TrojanNode
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	if err := validateTrojanNode(node); err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	saveNode(w, node.Tag, node)
}

// validateTrojanNode 校验 Trojan 节点各必填字段
func validateTrojanNode(node dbModel.TrojanNode) error {
	if strings.TrimSpace(node.Tag) == "" {
		return fmt.Errorf("节点 tag 不能为空")
	}
	if strings.TrimSpace(node.Name) == "" {
		return fmt.Errorf("节点名称不能为空")
	}
	if strings.TrimSpace(node.Server) == "" {
		return fmt.Errorf("服务器地址不能为空")
	}
	if node.ServerPort < 1 || node.ServerPort > 65535 {
		return fmt.Errorf("服务器端口不合法，有效范围 1-65535")
	}
	if strings.TrimSpace(node.Password) == "" {
		return fmt.Errorf("密码不能为空")
	}
	if strings.TrimSpace(node.Tls.ServerName) == "" {
		return fmt.Errorf("TLS Server Name 不能为空")
	}
	return nil
}

// GetNodeList 获取节点列表（默认节点排第一）
func GetNodeList(w http.ResponseWriter, r *http.Request) {
	nodes, err := dbHelper.GetNodeList()
	if err != nil {
		httpHelper.ResponseFailure(w, "读取节点列表失败")
		return
	}
	if nodes == nil {
		nodes = []json.RawMessage{}
	}
	httpHelper.ResponseSuccess(w, nodes)
}

// DeleteNode 删除节点（按 tag）
func DeleteNode(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[reqModel.NodeTagRequest](w, r)
	if !ok {
		return
	}
	if err := dbHelper.DeleteNode(requestData.Tag); err != nil {
		httpHelper.ResponseFailure(w, "删除节点失败")
		return
	}
	// 删除节点后同步生成配置；若已删除最后一个节点，仅保留数据库变更并提示
	// 用户稍后添加节点，不让删除操作因为配置暂时为空而回滚。
	_, rebuildErr := rebuildRuntimeConfig()
	if rebuildErr != nil {
		httpHelper.ResponseSuccess(w, map[string]any{"message": "删除成功", "config_applied": false, "warning": rebuildErr.Error()})
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"message": "删除成功", "config_applied": true, "restart_required": true})
}

// SetDefaultNode 设置默认节点（按 tag）
func SetDefaultNode(w http.ResponseWriter, r *http.Request) {

	requestData, ok := validateHelper.BindAndValidate[reqModel.NodeTagRequest](w, r)
	if !ok {
		return
	}
	if err := dbHelper.SetDefaultNode(requestData.Tag); err != nil {
		httpHelper.ResponseFailure(w, "设置默认节点失败")
		return
	}

	if _, err := rebuildRuntimeConfig(); err != nil {
		httpHelper.ResponseFailure(w, "生成配置失败: "+err.Error())
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"message": "设置成功", "config_applied": true, "restart_required": true})
}

// SetNodeEnabled 启用或停用节点，并重新生成配置文件。
func SetNodeEnabled(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[reqModel.SetNodeEnabledRequest](w, r)
	if !ok {
		return
	}
	if err := dbHelper.SetNodeEnabled(requestData.Tag, requestData.Enabled); err != nil {
		httpHelper.ResponseFailure(w, "更新节点状态失败: "+err.Error())
		return
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		httpHelper.ResponseFailure(w, "节点状态已保存，但生成配置失败: "+err.Error())
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"message": "节点状态已更新", "restart_required": true})
}

// UpdateNode 更新节点配置。订阅节点也以原始 JSON 保存，因而可兼容 vmess/vless 等
// 转换器支持但手工表单尚未提供的协议。
func UpdateNode(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[reqModel.UpdateNodeRequest](w, r)
	if !ok {
		return
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(requestData.Data), &raw); err != nil {
		httpHelper.ResponseFailure(w, "节点数据解析失败")
		return
	}
	if typ, _ := raw["type"].(string); strings.TrimSpace(typ) == "" {
		httpHelper.ResponseFailure(w, "节点类型不能为空")
		return
	}
	if tag, _ := raw["tag"].(string); strings.TrimSpace(tag) == "" {
		httpHelper.ResponseFailure(w, "节点 tag 不能为空")
		return
	}
	normalized, err := json.Marshal(raw)
	if err != nil {
		httpHelper.ResponseFailure(w, "节点数据序列化失败")
		return
	}
	if err := dbHelper.UpdateNodeRaw(requestData.OldTag, normalized); err != nil {
		httpHelper.ResponseFailure(w, "更新节点失败: "+err.Error())
		return
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		httpHelper.ResponseFailure(w, "节点已保存，但生成配置失败: "+err.Error())
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"message": "节点已更新", "restart_required": true})
}

// parseNode 根据节点配置信息解析并生成 singbox 配置 JSON 字符串
func parseNode(data json.RawMessage, tag string) (string, error) {

	//解析类型
	var nodeType struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &nodeType); err != nil {
		return "{}", err
	}

	//组织config
	config := singbox.Config{
		Log: singbox.LogConfig{
			Disabled:  true,
			Level:     "error",
			Output:    "logs/singbox-bin.log",
			Timestamp: true,
		},
		Inbounds: []singbox.Inbound{
			{
				Type:       "socks",
				Tag:        "socks-in-v4",
				Listen:     "0.0.0.0",
				ListenPort: global.SocksPort,
			},
			{
				Type:       "tproxy",
				Tag:        "tproxy-in-v4",
				Listen:     "0.0.0.0",
				ListenPort: global.TProxyPort,
			},
			{
				Type:       "redirect",
				Tag:        "redirect-in-v4",
				Listen:     "0.0.0.0",
				ListenPort: global.RedirectPort,
			},
			{
				Type:       "socks",
				Tag:        "socks-in-v6",
				Listen:     "::",
				ListenPort: global.SocksPortV6,
			},
			{
				Type:       "tproxy",
				Tag:        "tproxy-in-v6",
				Listen:     "::",
				ListenPort: global.TProxyPortV6,
			},
			{
				Type:       "redirect",
				Tag:        "redirect-in-v6",
				Listen:     "::",
				ListenPort: global.RedirectPortV6,
			},
		},
		Outbounds: []any{},
		Route: singbox.RouteConfig{
			Rules: []any{},
			Final: tag,
		},
	}

	//按不同类型处理
	switch nodeType.Type {
	case "naive":
		node := &dbModel.NaiveNode{}
		if err := json.Unmarshal(data, node); err != nil {
			return "{}", err
		}
		outbound := naiveNodeToOutbound(*node)
		config.Outbounds = append(config.Outbounds, outbound)

	case "hysteria2":
		node := &dbModel.Hysteria2Node{}
		if err := json.Unmarshal(data, node); err != nil {
			return "{}", err
		}
		outbound := hysteria2NodeToOutbound(*node)
		config.Outbounds = append(config.Outbounds, outbound)
	case "shadowsocks":
		node := &dbModel.ShadowsocksNode{}
		if err := json.Unmarshal(data, node); err != nil {
			return "{}", err
		}
		outbound := shadowsocksNodeToOutbound(*node)
		config.Outbounds = append(config.Outbounds, outbound)
	case "anytls":
		node := &dbModel.AnytlsNode{}
		if err := json.Unmarshal(data, node); err != nil {
			return "{}", err
		}
		outbound := anytlsNodeToOutbound(*node)
		config.Outbounds = append(config.Outbounds, outbound)
	case "trojan":
		node := &dbModel.TrojanNode{}
		if err := json.Unmarshal(data, node); err != nil {
			return "{}", err
		}
		outbound := trojanNodeToOutbound(*node)
		config.Outbounds = append(config.Outbounds, outbound)

	default:
		return "{}", fmt.Errorf("unsupported node type: %s", nodeType.Type)
	}

	//转换为 JSON 字符串
	data, err := json.Marshal(config)
	if err != nil {
		return "{}", err
	}

	return string(data), nil
}

// naiveNodeToOutbound 将 Naive 节点转换为 Singbox 出站配置
func naiveNodeToOutbound(n dbModel.NaiveNode) singbox.NaiveOutbound {
	return singbox.NaiveOutbound{
		Type:        n.Type,
		Server:      n.Server,
		ServerPort:  n.ServerPort,
		Username:    n.Username,
		Password:    n.Password,
		Quic:        n.Quic,
		UdpOverTCP:  n.UdpOverTCP,
		TLS:         n.Tls,
		Tag:         n.Tag,
		RoutingMark: 169,
	}
}

// shadowsocksNodeToOutbound 将 Shadowsocks 节点转换为 Singbox 出站配置
func shadowsocksNodeToOutbound(n dbModel.ShadowsocksNode) singbox.ShadowsocksOutbound {
	return singbox.ShadowsocksOutbound{
		Type:        n.Type,
		Server:      n.Server,
		ServerPort:  n.ServerPort,
		Method:      n.Method,
		Password:    n.Password,
		Network:     n.Network,
		UdpOverTCP:  n.UdpOverTCP,
		Tag:         n.Tag,
		RoutingMark: 169,
	}
}

// hysteria2NodeToOutbound 将 Hysteria2 节点转换为 Singbox 出站配置
func hysteria2NodeToOutbound(n dbModel.Hysteria2Node) singbox.Hysteria2Outbound {
	return singbox.Hysteria2Outbound{
		Type:        n.Type,
		Server:      n.Server,
		ServerPort:  n.ServerPort,
		Password:    n.Password,
		UpMbps:      n.UpMbps,
		DownMbps:    n.DownMbps,
		Network:     n.Network,
		Obfs:        n.Obfs,
		Tls:         n.Tls,
		Tag:         n.Tag,
		RoutingMark: 169,
	}
}

// anytlsNodeToOutbound 将 Anytls 节点转换为 Singbox 出站配置
func anytlsNodeToOutbound(n dbModel.AnytlsNode) singbox.AnytlsOutbound {
	return singbox.AnytlsOutbound{
		Type:        n.Type,
		Server:      n.Server,
		ServerPort:  n.ServerPort,
		Password:    n.Password,
		Tls:         n.Tls,
		Tag:         n.Tag,
		RoutingMark: 169,
	}
}

// trojanNodeToOutbound 将 Trojan 节点转换为 Singbox 出站配置
func trojanNodeToOutbound(n dbModel.TrojanNode) singbox.TrojanOutbound {
	return singbox.TrojanOutbound{
		Type:        n.Type,
		Server:      n.Server,
		ServerPort:  n.ServerPort,
		Password:    n.Password,
		Network:     n.Network,
		Tls:         n.Tls,
		Tag:         n.Tag,
		RoutingMark: 169,
	}
}
