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

package req

// Login 登录请求结构体，包含用户名和密码
type Login struct {
	// Username 用户名
	Username string `json:"username" validate:"required,min=5,max=16,usernamefmt"`
	// Password 密码
	Password string `json:"password" validate:"required,min=6,max=32,passwordfmt"`
}

// ChangePassword 修改密码请求结构体
type ChangePassword struct {
	// OldPassword 旧密码（用于验证身份）
	OldPassword string `json:"old_password" validate:"required,min=6,max=32,passwordfmt"`
	// Password 新密码
	Password string `json:"password" validate:"required,min=6,max=32,passwordfmt"`
}

// SaveDeviceControlConfig 保存设备控制配置请求结构体
type SaveDeviceControlConfig struct {
	// Blacklist 黑名单 MAC 地址, 一行一个
	Blacklist string `json:"blacklist"`
	// Whitelist 白名单 MAC 地址, 一行一个
	Whitelist string `json:"whitelist"`
	Mode      string `json:"mode,omitempty"`
}

// SaveIP4ControlConfig 保存 IPv4 控制配置请求结构体
type SaveIP4ControlConfig struct {
	// Blacklist 黑名单 IPv4 地址, 一行一个
	Blacklist string `json:"blacklist"`
	// Whitelist 白名单 IPv4 地址, 一行一个
	Whitelist string `json:"whitelist"`
	Mode      string `json:"mode,omitempty"`
}

// SaveIP6ControlConfig 保存 IPv6 控制配置请求结构体
type SaveIP6ControlConfig struct {
	// Blacklist 黑名单 IPv6 地址, 一行一个
	Blacklist string `json:"blacklist"`
	// Whitelist 白名单 IPv6 地址, 一行一个
	Whitelist string `json:"whitelist"`
	Mode      string `json:"mode,omitempty"`
}

// SaveDomainControlConfig 保存域名控制配置请求结构体
type SaveDomainControlConfig struct {
	// Blocklist 域名屏蔽列表, 一行一个
	Blocklist string `json:"blocklist"`
	// Blacklist 域名黑名单列表, 一行一个
	Blacklist string `json:"blacklist"`
	// Whitelist 用户自定义域名直连白名单, 一行一个。
	// 使用指针兼容旧版客户端：未提供字段时保留已有自定义白名单，显式传空字符串才会清空。
	Whitelist *string `json:"whitelist"`
}

// AddNode 添加节点请求结构体
type AddNode struct {
	// Type 节点类型，如 naive、shadowsocks 等
	Type string `json:"type" validate:"required"`
	// Data 节点数据，前端序列化后的 JSON 字符串
	Data string `json:"data" validate:"required"`
}

// NodeTagRequest 节点 tag 请求结构体，用于删除、设为默认等单节点操作
type NodeTagRequest struct {
	// Tag 节点唯一标识
	Tag string `json:"tag" validate:"required"`
}

// SetRuntimeModeRequest 设置主页快速切换的总体运行模式。
type SetRuntimeModeRequest struct {
	// Mode 可选 rule、gfw、global、direct。
	Mode string `json:"mode" validate:"required"`
}

// ProxyCheckRequest 请求按当前路由规则预判一个网站域名的出站方式。
type ProxyCheckRequest struct {
	Domain string `json:"domain" validate:"required,max=2048"`
}

// PingNodeRequest 请求从路由器测试指定节点的 TCP 连接延迟。
type PingNodeRequest struct {
	Tag string `json:"tag" validate:"required"`
}

// PingNodesRequest 批量请求从路由器测试多个节点的 TCP 连接延迟。
// Tags 为空时由后端测试当前数据库中的全部节点；前端通常只传当前筛选页中的节点。
type PingNodesRequest struct {
	Tags []string `json:"tags,omitempty"`
}

// WebLatencyRequest 请求通过当前运行中的代理测试一个网站的 HTTP 首包延迟。
// Tag 仅用于校验当前默认节点，避免把“当前代理”的结果误显示为任意未连接节点的结果。
type WebLatencyRequest struct {
	Tag      string `json:"tag,omitempty"`
	URL      string `json:"url,omitempty" validate:"omitempty,max=2048"`
	UseProxy *bool  `json:"use_proxy,omitempty"`
}

// SetNodeEnabledRequest 启用或停用单个节点。
type SetNodeEnabledRequest struct {
	Tag     string `json:"tag" validate:"required"`
	Enabled bool   `json:"enabled"`
}

// UpdateNodeRequest 更新节点原始配置。保留原始 JSON 可兼容订阅转换产生的协议。
type UpdateNodeRequest struct {
	OldTag string `json:"old_tag" validate:"required"`
	Data   string `json:"data" validate:"required"`
}

// SaveSubscriptionRequest 新增或更新订阅配置。
type SaveSubscriptionRequest struct {
	ID                  string `json:"id,omitempty"`
	Name                string `json:"name" validate:"required,min=1,max=64"`
	URL                 string `json:"url" validate:"required,max=2048"`
	Enabled             *bool  `json:"enabled,omitempty"`
	UpdateIntervalHours int    `json:"update_interval_hours,omitempty"`
	FetchMode           string `json:"fetch_mode,omitempty"`
	AutoApply           bool   `json:"auto_apply"`
	AutoRestart         bool   `json:"auto_restart"`
}

// SubscriptionIDRequest 订阅 ID 请求。
type SubscriptionIDRequest struct {
	ID string `json:"id" validate:"required"`
}

// RefreshSubscriptionRequest 手动刷新订阅。
type RefreshSubscriptionRequest struct {
	ID          string `json:"id" validate:"required"`
	ApplyConfig *bool  `json:"apply_config,omitempty"`
	Restart     bool   `json:"restart"`
}

// SaveAccessControlRequest 保存默认访问策略和规则。
type SaveAccessControlRequest struct {
	// Mode 可选 rule、gfw、global、direct；为空时保留现有总体模式。
	Mode        string              `json:"mode,omitempty"`
	DefaultMode string              `json:"default_mode"`
	Rules       []AccessControlRule `json:"rules"`
}

// AccessControlRule API 视图，字段与 db.AccessRule 相同但避免 req 包依赖数据库包。
type AccessControlRule struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Source  string `json:"source"`
	Mode    string `json:"mode"`
	Ports   string `json:"ports,omitempty"`
	Enabled bool   `json:"enabled"`
}
