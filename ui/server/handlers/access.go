package handlers

import (
	"fmt"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	dbModel "merlin-box-ui/model/db"
	"merlin-box-ui/model/req"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// GetAccessControl 返回 fancyss 风格的默认访问策略和例外规则。
func GetAccessControl(w http.ResponseWriter, r *http.Request) {
	access, err := dbHelper.GetAccessControl()
	if err != nil {
		httpHelper.ResponseFailure(w, "读取访问控制配置失败")
		return
	}
	httpHelper.ResponseSuccess(w, access)
}

// SaveAccessControl 保存访问控制配置。配置仅写入文件，不自动重启服务。
func SaveAccessControl(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[req.SaveAccessControlRequest](w, r)
	if !ok {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(requestData.DefaultMode))
	if mode == "" {
		mode = "proxy"
	}
	if mode != "proxy" && mode != "direct" {
		httpHelper.ResponseFailure(w, "默认访问策略必须是 proxy 或 direct")
		return
	}
	runtimeMode := strings.ToLower(strings.TrimSpace(requestData.Mode))
	if runtimeMode != "" && !dbModel.IsRuntimeMode(runtimeMode) {
		httpHelper.ResponseFailure(w, "总体运行模式必须是 rule、gfw、global 或 direct")
		return
	}
	if runtimeMode == "" {
		current, err := dbHelper.GetAccessControl()
		if err != nil {
			httpHelper.ResponseFailure(w, "读取总体运行模式失败")
			return
		}
		runtimeMode = current.Mode
	}
	rules := make([]dbModel.AccessRule, 0, len(requestData.Rules))
	seenIDs := map[string]bool{}
	for index, item := range requestData.Rules {
		rule, err := normalizeAccessRule(item, index+1)
		if err != nil {
			httpHelper.ResponseFailure(w, err.Error())
			return
		}
		if seenIDs[rule.ID] {
			httpHelper.ResponseFailure(w, "访问控制规则 ID 重复: "+rule.ID)
			return
		}
		seenIDs[rule.ID] = true
		rules = append(rules, rule)
	}
	if err := dbHelper.SaveAccessControl(dbModel.AccessControlInfo{Mode: runtimeMode, DefaultMode: mode, Rules: rules}); err != nil {
		httpHelper.ResponseFailure(w, "保存访问控制配置失败: "+err.Error())
		return
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		httpHelper.ResponseSuccess(w, map[string]any{"message": "访问控制已保存", "config_applied": false, "warning": err.Error()})
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"message": "访问控制已保存", "config_applied": true, "restart_required": true})
}

func normalizeAccessRule(item req.AccessControlRule, index int) (dbModel.AccessRule, error) {
	rule := dbModel.AccessRule{
		ID: strings.TrimSpace(item.ID), Name: strings.TrimSpace(item.Name),
		Source: strings.TrimSpace(item.Source), Mode: strings.ToLower(strings.TrimSpace(item.Mode)),
		Ports: strings.ToLower(strings.TrimSpace(item.Ports)), Enabled: item.Enabled,
	}
	if rule.ID == "" {
		rule.ID = fmt.Sprintf("rule-%d", index)
	}
	if strings.ContainsAny(rule.ID+rule.Name+rule.Source+rule.Mode+rule.Ports, "\r\n|") {
		return rule, fmt.Errorf("访问控制规则包含换行或 | 字符")
	}
	if len([]rune(rule.ID)) > 64 || len([]rune(rule.Name)) > 64 {
		return rule, fmt.Errorf("访问控制规则名称或 ID 不能超过 64 个字符")
	}
	if rule.Mode != "proxy" && rule.Mode != "direct" {
		return rule, fmt.Errorf("访问控制规则 %s 的模式必须是 proxy 或 direct", rule.ID)
	}
	if rule.Source == "" {
		return rule, fmt.Errorf("访问控制规则 %s 的来源不能为空", rule.ID)
	}
	if err := validateAccessSource(rule.Source); err != nil {
		return rule, fmt.Errorf("访问控制规则 %s: %w", rule.ID, err)
	}
	ports, err := normalizePorts(rule.Ports)
	if err != nil {
		return rule, fmt.Errorf("访问控制规则 %s: %w", rule.ID, err)
	}
	rule.Ports = ports
	return rule, nil
}

func validateAccessSource(source string) error {
	if mac, err := net.ParseMAC(source); err == nil {
		if len(mac) == 6 {
			return nil
		}
		return fmt.Errorf("MAC 地址必须是 6 字节")
	}
	if ip := net.ParseIP(source); ip != nil {
		return nil
	}
	if _, _, err := net.ParseCIDR(source); err == nil {
		return nil
	}
	return fmt.Errorf("来源必须是 MAC、IP 或 CIDR")
}

func normalizePorts(raw string) (string, error) {
	if raw == "" || raw == "all" {
		return "all", nil
	}
	parts := strings.Split(raw, ",")
	seen := map[int]bool{}
	normalized := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		port, err := strconv.Atoi(part)
		if err != nil || port < 1 || port > 65535 {
			return "", fmt.Errorf("端口列表不合法: %s", raw)
		}
		if seen[port] {
			continue
		}
		seen[port] = true
		normalized = append(normalized, strconv.Itoa(port))
	}
	if len(normalized) == 0 {
		return "", fmt.Errorf("端口列表不能为空")
	}
	return strings.Join(normalized, ","), nil
}
