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

package db

import "encoding/json"

// Database 数据库结构体，包含管理员列表
type Database struct {
	// Managers 管理员列表
	Managers []Manager `json:"managers"`
	// BaseConfig 基础选项配置
	BaseConfig BaseConfigInfo `json:"baseConfig"`
	// DNS DNS 配置
	DNS DNSInfo `json:"dns"`
	// Device 设备信息
	Device DeviceInfo `json:"device"`
	// IP4 IPv4 控制信息
	IP4 IPControlInfo `json:"ip4"`
	// IP6 IPv6 控制信息
	IP6 IPControlInfo `json:"ip6"`
	// Domain 域名控制信息
	Domain DomainControlInfo `json:"domain"`
	// Nodes 节点列表，每个元素为原始 JSON（支持多种节点类型）
	Nodes []json.RawMessage `json:"nodes"`
	// Subscriptions 订阅配置列表。订阅地址仅保存在路由器本地数据库中。
	Subscriptions []SubscriptionProfile `json:"subscriptions,omitempty"`
	// Access 访问控制配置（默认值保持与旧版本一致：全部设备代理）。
	Access AccessControlInfo `json:"access,omitempty"`
}

// DeviceInfo 设备信息结构体，包含设备名称和版本号
type DeviceInfo struct {
	// Blacklist 黑名单 MAC 地址, 一行一个
	Blacklist string `json:"blacklist"`
	// Whitelist 白名单 MAC 地址, 一行一个
	Whitelist string `json:"whitelist"`
	// Mode 设备代理模式：all、whitelist、blacklist。为空时兼容旧版按文件存在性判断。
	Mode string `json:"mode,omitempty"`
}

// IPControlInfo IP 白名单/黑名单控制信息
type IPControlInfo struct {
	// Blacklist 黑名单 IP 地址, 一行一个
	Blacklist string `json:"blacklist"`
	// Whitelist 白名单 IP 地址, 一行一个
	Whitelist string `json:"whitelist"`
	// Mode 可选的显式模式：all、whitelist、blacklist。为空时兼容旧版。
	Mode string `json:"mode,omitempty"`
}

// DomainControlInfo 域名黑名单/屏蔽/直连列表控制信息
type DomainControlInfo struct {
	// Blocklist 域名屏蔽列表, 一行一个
	Blocklist string `json:"blocklist"`
	// Blacklist 域名黑名单列表, 一行一个
	Blacklist string `json:"blacklist"`
	// Whitelist 用户自定义域名直连白名单, 一行一个。
	// 与 res/site-whitelist.txt 中的自动更新列表分开保存，避免更新规则时被覆盖。
	Whitelist string `json:"whitelist"`
}

// SubscriptionProfile 订阅配置。NodeTags 用于替换同一订阅上一次产生的节点。
type SubscriptionProfile struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	URL                 string   `json:"url"`
	Enabled             bool     `json:"enabled"`
	UpdateIntervalHours int      `json:"update_interval_hours"`
	FetchMode           string   `json:"fetch_mode,omitempty"` // auto、direct、proxy
	AutoApply           bool     `json:"auto_apply"`
	AutoRestart         bool     `json:"auto_restart"`
	LastAttempt         int64    `json:"last_attempt,omitempty"`
	LastUpdated         int64    `json:"last_updated,omitempty"`
	LastError           string   `json:"last_error,omitempty"`
	NodeTags            []string `json:"node_tags,omitempty"`
}

// AccessRule 单条访问控制规则。Source 可填写 MAC、IPv4/IPv6 地址或 CIDR。
type AccessRule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Source  string `json:"source"`
	Mode    string `json:"mode"`            // proxy 或 direct
	Ports   string `json:"ports,omitempty"` // all 或逗号分隔端口
	Enabled bool   `json:"enabled"`
}

// AccessControlInfo 对应 fancyss 风格的默认访问策略和例外规则。
type AccessControlInfo struct {
	// Mode 总体运行模式：rule（大陆白名单）、gfw（GFW 黑名单）、global（全局代理）、direct（全局直连）。
	// 为空时兼容旧版配置，按 rule 处理。
	Mode        string       `json:"mode,omitempty"`
	DefaultMode string       `json:"default_mode,omitempty"` // proxy 或 direct
	Rules       []AccessRule `json:"rules,omitempty"`
}
