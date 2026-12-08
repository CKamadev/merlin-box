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

package resp

// BaseResponse 统一的响应结构体，包含状态码、消息和数据
// T 是一个具体的业务数据，当code为0时，应该返回Data
type BaseResponse[T any] struct {
	// Code 状态码，0表示成功，非0表示失败
	Code int `json:"code"`
	// Msg 消息，通常用于描述错误信息或提示信息
	Msg string `json:"msg"`
	// Data 具体的业务数据，类型为泛型T
	Data T `json:"data"`
}

// StatusResponse 系统状态响应结构体，包含请求耗时、状态码和请求路径
type StatusResponse struct {
	// Duration 系统运行时间，s
	Duration int `json:"duration"`
	// Status 状态码，0 未启动，1 正在运行
	Status int `json:"status"`
	// WorkingDir merlin-box 的路径
	WorkingDir string `json:"workingDir"`
	// DomesticDelay 国内延迟 ms
	DomesticDelay int `json:"domesticDelay"`
	// InternationalDelay 国际延迟 ms
	InternationalDelay int `json:"internationalDelay"`
}

// RuntimeLogEntry 是运行时日志源的最近尾部内容。Content 只返回有限长度，
// 防止日志文件增长后一次请求占用过多路由器内存。
type RuntimeLogEntry struct {
	Source    string `json:"source"`
	Label     string `json:"label"`
	Content   string `json:"content"`
	Available bool   `json:"available"`
}

// RuntimeLogResponse 汇总脚本、sing-box 和 SmartDNS 的实时日志尾部。
type RuntimeLogResponse struct {
	GeneratedAt       int64             `json:"generated_at"`
	ServiceRunning    bool              `json:"service_running"`
	SingboxLogEnabled bool              `json:"singbox_log_enabled"`
	SingboxLogLevel   string            `json:"singbox_log_level"`
	Entries           []RuntimeLogEntry `json:"entries"`
}

// TrafficInterfaceResponse 是单个 Linux 网络接口的累计收发字节和速率。
type TrafficInterfaceResponse struct {
	Name    string  `json:"name"`
	Role    string  `json:"role,omitempty"`
	Label   string  `json:"label,omitempty"`
	Idle    bool    `json:"idle"`
	RxBytes uint64  `json:"rx_bytes"`
	TxBytes uint64  `json:"tx_bytes"`
	RxRate  float64 `json:"rx_rate"`
	TxRate  float64 `json:"tx_rate"`
}

// TrafficDeviceResponse 描述局域网单台设备的代理/直连活跃状态与流量统计。
type TrafficDeviceResponse struct {
	IP            string  `json:"ip"`
	MAC           string  `json:"mac,omitempty"`
	Name          string  `json:"name,omitempty"`
	ProxyConns    int     `json:"proxy_conns"`
	DirectConns   int     `json:"direct_conns"`
	ProxyRxBytes  uint64  `json:"proxy_rx_bytes"`
	ProxyTxBytes  uint64  `json:"proxy_tx_bytes"`
	ProxyRxRate   float64 `json:"proxy_rx_rate"`
	ProxyTxRate   float64 `json:"proxy_tx_rate"`
	DirectRxBytes uint64  `json:"direct_rx_bytes"`
	DirectTxBytes uint64  `json:"direct_tx_bytes"`
}

// TrafficMemoryProcessResponse 描述核心进程的内存和线程占用。
type TrafficMemoryProcessResponse struct {
	Name    string `json:"name"`
	RSSKB   uint64 `json:"rss_kb"`
	Threads int    `json:"threads"`
	Alive   bool   `json:"alive"`
}

// TrafficMemoryResponse 返回路由器实时内存占用与压力状态。
type TrafficMemoryResponse struct {
	Available    bool                           `json:"available"`
	TotalKB      uint64                         `json:"total_kb"`
	FreeKB       uint64                         `json:"free_kb"`
	AvailableKB  uint64                         `json:"available_kb"`
	ShmemKB      uint64                         `json:"shmem_kb"`
	SlabKB       uint64                         `json:"slab_kb"`
	SUnreclaimKB uint64                         `json:"sunreclaim_kb"`
	Pressure     string                         `json:"pressure"`
	WarnKB       uint64                         `json:"warn_kb"`
	CriticalKB   uint64                         `json:"critical_kb"`
	Processes    []TrafficMemoryProcessResponse `json:"processes,omitempty"`
}

// TrafficStatsResponse 返回路由器主出口接口流量、网卡明细、单机代理统计与实时内存快照。
type TrafficStatsResponse struct {
	Available        bool                       `json:"available"`
	GeneratedAt      int64                      `json:"generated_at"`
	IntervalMs       int64                      `json:"interval_ms"`
	ResetAt          int64                      `json:"reset_at,omitempty"`
	PrimaryInterface string                     `json:"primary_interface,omitempty"`
	PrimaryLabel     string                     `json:"primary_label,omitempty"`
	RxBytes          uint64                     `json:"rx_bytes"`
	TxBytes          uint64                     `json:"tx_bytes"`
	RxRate           float64                    `json:"rx_rate"`
	TxRate           float64                    `json:"tx_rate"`
	Interfaces       []TrafficInterfaceResponse `json:"interfaces"`
	Scope            string                     `json:"scope"`
	Note             string                     `json:"note"`
	DevicesAvailable bool                       `json:"devices_available"`
	DeviceAccounting bool                       `json:"device_accounting"`
	DeviceNote       string                     `json:"device_note,omitempty"`
	Devices          []TrafficDeviceResponse    `json:"devices,omitempty"`
	Memory           *TrafficMemoryResponse     `json:"memory,omitempty"`
}

// RuleSourceStatus 描述一个远程规则源最近一次检查/下载结果。
// URL 和 Target 均来自服务端固定白名单，不接受客户端传入地址。
type RuleSourceStatus struct {
	Key       string `json:"key"`
	Group     string `json:"group"`
	Label     string `json:"label"`
	URL       string `json:"url"`
	Target    string `json:"target"`
	Method    string `json:"method"`
	Available bool   `json:"available"`
	Lines     int    `json:"lines"`
	Bytes     int64  `json:"bytes"`
	CheckedAt int64  `json:"checked_at"`
	Message   string `json:"message"`
}

// RuleSourcesResponse 返回所有受支持规则源的可用性检查结果。
type RuleSourcesResponse struct {
	GeneratedAt int64              `json:"generated_at"`
	Sources     []RuleSourceStatus `json:"sources"`
	Note        string             `json:"note"`
}

// RuleUpdateResponse 返回一次规则更新的文件和配置应用状态。
// 更新只写文件/重建配置，不启动或重启代理。
type RuleUpdateResponse struct {
	Group           string             `json:"group"`
	UpdatedFiles    []string           `json:"updated_files"`
	Sources         []RuleSourceStatus `json:"sources"`
	ConfigApplied   bool               `json:"config_applied"`
	RestartRequired bool               `json:"restart_required"`
	Warning         string             `json:"warning,omitempty"`
	Note            string             `json:"note"`
}

// ProxyCheckResponse 是对输入域名按当前总体模式和 sing-box 配置的规则预判。
// 该结果不替代设备/MAC/IP 规则和实际链路验证。
type ProxyCheckResponse struct {
	Domain     string `json:"domain"`
	Decision   string `json:"decision"`
	Outbound   string `json:"outbound"`
	Mode       string `json:"mode"`
	Reason     string `json:"reason"`
	Confidence string `json:"confidence"`
}

// PingNodeResponse 节点连通性测试结果。latency 为 TCP 建连耗时（毫秒）。
type PingNodeResponse struct {
	Tag     string `json:"tag"`
	Latency int    `json:"latency"`
	Success bool   `json:"success"`
	Method  string `json:"method"`
	Error   string `json:"error,omitempty"`
}

// PingNodesResponse 批量节点延迟测试结果。
type PingNodesResponse struct {
	Results []PingNodeResponse `json:"results"`
}

// WebLatencyResponse 网站 HTTP 延迟测试结果。
type WebLatencyResponse struct {
	Tag      string `json:"tag,omitempty"`
	URL      string `json:"url"`
	Latency  int    `json:"latency"`
	Success  bool   `json:"success"`
	UseProxy bool   `json:"use_proxy"`
	Method   string `json:"method"`
	Note     string `json:"note,omitempty"`
	Error    string `json:"error,omitempty"`
}

// BaseConfigFull 基础配置（含DNS）的 API 视图，用于接口请求和响应
type BaseConfigFull struct {
	// EnableIPv6 是否启用 IPv6，1 启用，0 禁用
	EnableIPv6 int `json:"enableIPv6"`
	// EnableUDP 是否启用 UDP，1 启用，0 禁用
	EnableUDP int `json:"enableUDP"`
	// DisableQUIC 是否禁用 QUIC，1 禁用，0 不禁用
	DisableQUIC int `json:"disableQUIC"`
	// RouteSelfProxy 是否路由自身代理，1 启用，0 禁用
	RouteSelfProxy int `json:"routeSelfProxy"`
	// DnsChina 大陆 DNS，固定两个
	DnsChina []string `json:"dnsChina"`
	// DnsForeign 国际 DNS，固定两个
	DnsForeign []string `json:"dnsForeign"`
}

// SubscriptionProfileView 订阅配置及最近一次同步状态。
type SubscriptionProfileView struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	URL                 string `json:"url"`
	Enabled             bool   `json:"enabled"`
	UpdateIntervalHours int    `json:"update_interval_hours"`
	FetchMode           string `json:"fetch_mode"`
	AutoApply           bool   `json:"auto_apply"`
	AutoRestart         bool   `json:"auto_restart"`
	LastAttempt         int64  `json:"last_attempt,omitempty"`
	LastUpdated         int64  `json:"last_updated,omitempty"`
	LastError           string `json:"last_error,omitempty"`
	NodeCount           int    `json:"node_count"`
}

// SubscriptionProtocolCapability 描述订阅转换器接受的 URI 和 Clash 类型。
type SubscriptionProtocolCapability struct {
	Name        string   `json:"name"`
	URI         []string `json:"uri"`
	Clash       []string `json:"clash"`
	Transports  []string `json:"transports,omitempty"`
	Description string   `json:"description"`
}

// SubscriptionCapabilitiesResponse 订阅输入格式和协议转换能力。
type SubscriptionCapabilitiesResponse struct {
	Formats   []string                         `json:"formats"`
	Protocols []SubscriptionProtocolCapability `json:"protocols"`
	Notes     []string                         `json:"notes"`
}

// SubscriptionRefreshResponse 订阅刷新结果。
type SubscriptionRefreshResponse struct {
	Profile         SubscriptionProfileView `json:"profile"`
	Added           int                     `json:"added"`
	Removed         int                     `json:"removed"`
	ConfigApplied   bool                    `json:"config_applied"`
	Restarted       bool                    `json:"restarted"`
	RestartRequired bool                    `json:"restart_required"`
}
