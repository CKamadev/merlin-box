package db

import "strings"

// RuntimeMode 是主页快速切换的总体代理模式。
const (
	RuntimeModeRule   = "rule"
	RuntimeModeGFW    = "gfw"
	RuntimeModeGlobal = "global"
	RuntimeModeDirect = "direct"
)

// NormalizeRuntimeMode 将旧版空值和未知值安全地降级为规则分流。
func NormalizeRuntimeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case RuntimeModeGFW:
		return RuntimeModeGFW
	case RuntimeModeGlobal:
		return RuntimeModeGlobal
	case RuntimeModeDirect:
		return RuntimeModeDirect
	default:
		return RuntimeModeRule
	}
}

// IsRuntimeMode 判断是否为明确支持的总体代理模式。
func IsRuntimeMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case RuntimeModeRule, RuntimeModeGFW, RuntimeModeGlobal, RuntimeModeDirect:
		return true
	default:
		return false
	}
}
