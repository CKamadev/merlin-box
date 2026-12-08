package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"merlin-box-ui/global"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	iprule "merlin-box-ui/helper/iprule"
	dbModel "merlin-box-ui/model/db"
	"merlin-box-ui/tools"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var runtimeConfigMu sync.Mutex

// RebuildConfig 仅重建配置文件，不启动/重启任何服务。
func RebuildConfig(w http.ResponseWriter, r *http.Request) {
	if _, err := rebuildRuntimeConfig(); err != nil {
		httpHelper.ResponseFailure(w, "生成配置失败: "+err.Error())
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"config_applied": true, "restart_required": true})
}

// rebuildRuntimeConfig 从数据库中的全部启用节点生成 sing-box 配置。
// 节点元数据（enabled/source_id/node_id/name/is_default 等）不会泄露给 sing-box。
func rebuildRuntimeConfig() (string, error) {
	runtimeConfigMu.Lock()
	defer runtimeConfigMu.Unlock()

	file, err := dbHelper.ReadFile()
	if err != nil {
		return "", err
	}
	outbounds := make([]map[string]any, 0, len(file.Nodes))
	defaultTag := ""
	for _, raw := range file.Nodes {
		var node map[string]any
		if err := json.Unmarshal(raw, &node); err != nil {
			continue
		}
		if enabled, ok := node["enabled"].(bool); ok && !enabled {
			continue
		}
		tag, _ := node["tag"].(string)
		typ, _ := node["type"].(string)
		if strings.TrimSpace(tag) == "" || strings.TrimSpace(typ) == "" {
			continue
		}
		if isDefault, _ := node["is_default"].(bool); isDefault {
			defaultTag = tag
		}
		for _, key := range []string{"name", "node_id", "is_default", "enabled", "source_id", "source_name", "last_error", "latency", "subscription_stale", "subscription_stale_reason"} {
			delete(node, key)
		}
		outbounds = append(outbounds, node)
		if defaultTag == "" {
			defaultTag = tag
		}
	}
	if len(outbounds) == 0 {
		// 停用/删除最后一个节点时仍生成一个仅直连的有效配置，避免
		// 服务重启后继续使用旧节点，或因配置不存在而启动失败。
		outbounds = append(outbounds, map[string]any{"type": "direct", "tag": "direct"})
	}
	config, err := tools.BuildSingboxConfig(outbounds)
	if err != nil {
		return "", err
	}

	// 统一增加直连出站，便于黑白名单、访问控制和 SOCKS 客户端使用。
	// BuildSingboxConfig 使用 []map[string]any 生成接口，但经过 map[string]any
	// 反序列化时仍可能落为 []any；通过通用转换保持兼容。
	var normalized []any
	switch list := config["outbounds"].(type) {
	case []map[string]any:
		for _, item := range list {
			normalized = append(normalized, item)
		}
	case []any:
		normalized = append(normalized, list...)
	default:
		normalized = []any{}
	}
	if !containsOutboundTag(normalized, "direct") {
		normalized = append(normalized, map[string]any{"type": "direct", "tag": "direct"})
	}
	domainBlock := parseRuleLines(file.Domain.Blocklist)
	if len(domainBlock) > 0 && !containsOutboundTag(normalized, "block") {
		normalized = append(normalized, map[string]any{"type": "block", "tag": "block"})
	}
	config["outbounds"] = normalized

	route, _ := config["route"].(map[string]any)
	if route == nil {
		route = map[string]any{}
		config["route"] = route
	}
	if defaultTag == "" || !containsOutboundTag(normalized, defaultTag) {
		defaultTag = firstNodeTag(normalized)
	}
	runtimeMode := dbModel.NormalizeRuntimeMode(file.Access.Mode)
	switch runtimeMode {
	case dbModel.RuntimeModeGlobal:
		route["final"] = defaultTag
	case dbModel.RuntimeModeDirect:
		route["final"] = "direct"
	case dbModel.RuntimeModeGFW:
		// GFW 黑名单模式只代理显式命中的 GFW/黑名单，未命中流量直连。
		route["final"] = "direct"
	default:
		if file.Access.DefaultMode == "direct" {
			route["final"] = "direct"
		} else {
			route["final"] = defaultTag
		}
	}
	rules := make([]any, 0)
	if len(domainBlock) > 0 {
		rules = append(rules, map[string]any{"domain_suffix": domainBlock, "outbound": "block"})
	}
	if runtimeMode == dbModel.RuntimeModeRule || runtimeMode == dbModel.RuntimeModeGFW {
		// 用户自定义直连/代理规则仍优先于导入的 SS-ID 规则，保留用户明确配置。
		domainWhitelist := readRuleFileLines(filepath.Join(global.ResDir, "site-whitelist-custom.txt"))
		if len(domainWhitelist) > 0 {
			rules = append(rules, map[string]any{"domain_suffix": domainWhitelist, "outbound": "direct"})
		}
		// 用户显式配置的域名黑名单优先于 SS-ID 快照，避免导入的国内域名规则
		// 改变用户已设置为强制代理的站点（例如 Apple 服务域名）。
		customDomainProxy := parseRuleLines(file.Domain.Blacklist)
		if len(customDomainProxy) > 0 {
			rules = append(rules, map[string]any{"domain_suffix": customDomainProxy, "outbound": defaultTag})
		}
		// SS-ID 的 cn-domain.mrs 已转换为紧凑的 sing-box 二进制规则集。
		// 放在 LandDuck/GFW 代理规则之前，使 SS-ID 国内规则优先匹配，且避免
		// 把 11 万条域名展开到主配置中增加路由器常驻内存。
		ssidRuleSetPath := filepath.Join(global.ResDir, "ssid-cn-domain.srs")
		if info, statErr := os.Stat(ssidRuleSetPath); statErr == nil && info.Size() > 0 {
			ruleSets := make([]any, 0)
			switch existing := route["rule_set"].(type) {
			case []any:
				ruleSets = append(ruleSets, existing...)
			case []map[string]any:
				for _, ruleSet := range existing {
					ruleSets = append(ruleSets, ruleSet)
				}
			}
			route["rule_set"] = append(ruleSets, map[string]any{
				"type": "local", "tag": "ssid-cn-domain", "format": "binary", "path": ssidRuleSetPath,
			})
			rules = append(rules, map[string]any{"rule_set": []string{"ssid-cn-domain"}, "outbound": "direct"})
		}
		if runtimeMode == dbModel.RuntimeModeGFW {
			// GFW 列表只保留作 SS-ID 国内直连规则之后的代理兜底。
			gfwDomains := readRuleFileLines(filepath.Join(global.ResDir, "gfw-site.txt"))
			if len(gfwDomains) > 0 {
				rules = append(rules, map[string]any{"domain_suffix": gfwDomains, "outbound": defaultTag})
			}
		}
		if ipRules := buildIPRules(file.IP4, false, defaultTag); len(ipRules) > 0 {
			rules = append(rules, ipRules...)
		}
		if ip6Rules := buildIPRules(file.IP6, true, defaultTag); len(ip6Rules) > 0 {
			rules = append(rules, ip6Rules...)
		}
		for _, rule := range file.Access.Rules {
			if !rule.Enabled {
				continue
			}
			// source_ip_cidr 规则只处理 IP；MAC 规则由 shell 的 mangle 链处理。
			source := strings.TrimSpace(rule.Source)
			if source == "" || strings.Contains(source, ":") && strings.Count(source, ":") > 1 {
				// IPv6 地址和 CIDR 均可直接交给 sing-box；MAC 地址含冒号但不是 IP。
				if _, _, err := net.ParseCIDR(source); err != nil {
					if net.ParseIP(source) == nil {
						continue
					}
				}
			}
			if _, _, err := net.ParseCIDR(source); err != nil {
				if ip := net.ParseIP(source); ip != nil {
					if ip.To4() != nil {
						source += "/32"
					} else {
						source += "/128"
					}
				} else {
					continue
				}
			}
			outbound := defaultTag
			if rule.Mode == "direct" {
				outbound = "direct"
			}
			ruleConfig := map[string]any{"source_ip_cidr": []string{source}, "outbound": outbound}
			if ports := parsePortList(rule.Ports); len(ports) > 0 {
				ruleConfig["port"] = ports
			}
			rules = append(rules, ruleConfig)
		}
	}
	route["rules"] = rules

	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(global.ConfDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(global.ConfDir, "config.json")
	temporary, err := os.CreateTemp(global.ConfDir, ".merlinbox-config-*")
	if err != nil {
		return "", err
	}
	tmp := temporary.Name()
	defer os.Remove(tmp)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return "", err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return "", err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return "", err
	}
	if err := temporary.Close(); err != nil {
		return "", err
	}
	if err := validateSingboxConfig(tmp); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Linux/MTK uses atomic rename and must retain the previous config on
		// failure.  Only the Windows development fallback removes the target.
		if runtime.GOOS != "windows" {
			return "", err
		}
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return "", err
		}
		if renameErr := os.Rename(tmp, path); renameErr != nil {
			return "", renameErr
		}
	}
	return string(data), nil
}

// validateSingboxConfig runs the installed core's parser before replacing the
// active generation.  Development/unit-test builds intentionally skip the
// check when no local ARM binary exists; production builds fail closed.
func validateSingboxConfig(configPath string) error {
	root := global.WorkingDir
	if root == "" {
		root = global.CoreDir
	}
	corePath := filepath.Join(root, "bin", "sing-box")
	if _, err := os.Stat(corePath); err != nil {
		if global.CurrentEnv == global.EnvDev && os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("未找到 sing-box 内核，无法校验候选配置: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, corePath, "check", "-c", configPath)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if len(message) > 240 {
			message = message[:240] + "…"
		}
		if message == "" {
			message = err.Error()
		}
		return fmt.Errorf("sing-box 配置检查失败: %s", message)
	}
	return nil
}

func containsOutboundTag(outbounds []any, tag string) bool {
	for _, raw := range outbounds {
		if item, ok := raw.(map[string]any); ok {
			if value, _ := item["tag"].(string); value == tag {
				return true
			}
		}
	}
	return false
}

func firstNodeTag(outbounds []any) string {
	for _, raw := range outbounds {
		if item, ok := raw.(map[string]any); ok {
			if tag, _ := item["tag"].(string); tag != "" && tag != "direct" && tag != "block" {
				return tag
			}
		}
	}
	return "direct"
}

func parseRuleLines(content string) []string {
	seen := map[string]bool{}
	result := make([]string, 0)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		line = strings.TrimPrefix(line, "*.")
		line = strings.TrimSuffix(line, ".")
		line = strings.ToLower(line)
		if line == "" || !strings.Contains(line, ".") || seen[line] {
			continue
		}
		seen[line] = true
		result = append(result, line)
	}
	return result
}

func readRuleFileLines(path string) []string {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseRuleLines(string(content))
}

func appendUniqueRuleLines(base []string, extra ...string) []string {
	seen := make(map[string]bool, len(base)+len(extra))
	for _, line := range base {
		seen[line] = true
	}
	for _, line := range extra {
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		base = append(base, line)
	}
	return base
}

func buildIPRules(info dbModel.IPControlInfo, ipv6 bool, defaultTag string) []any {
	result := make([]any, 0)
	if list := parseCIDRLines(info.Blacklist, ipv6); len(list) > 0 {
		result = append(result, map[string]any{"ip_cidr": list, "outbound": defaultTag})
	}
	if list := parseCIDRLines(info.Whitelist, ipv6); len(list) > 0 {
		result = append(result, map[string]any{"ip_cidr": list, "outbound": "direct"})
	}
	return result
}

func parseCIDRLines(content string, ipv6 bool) []string {
	result, _ := iprule.Parse(content, ipv6)
	return result
}

func parsePortList(content string) []int {
	content = strings.TrimSpace(strings.ToLower(content))
	if content == "" || content == "all" {
		return nil
	}
	seen := map[int]bool{}
	result := make([]int, 0)
	for _, item := range strings.Split(content, ",") {
		port, err := strconv.Atoi(strings.TrimSpace(item))
		if err != nil || port < 1 || port > 65535 {
			return nil
		}
		if seen[port] {
			continue
		}
		seen[port] = true
		result = append(result, port)
	}
	return result
}
