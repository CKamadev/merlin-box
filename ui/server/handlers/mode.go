package handlers

import (
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	dbModel "merlin-box-ui/model/db"
	"merlin-box-ui/model/req"
	"net/http"
	"strings"
)

// SetRuntimeMode 设置主页快速切换的总体运行模式，并重建待生效配置。
// 运行中的 sing-box/iptables 不会被此接口强制重启，避免切换下拉框时
// 突然中断现有连接；响应会明确告知需要重启代理后生效。
func SetRuntimeMode(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateRuntimeModeRequest(w, r)
	if !ok {
		return
	}
	if err := dbHelper.SetRuntimeMode(requestData.Mode); err != nil {
		httpHelper.ResponseFailure(w, "保存总体运行模式失败: "+err.Error())
		return
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		httpHelper.ResponseSuccess(w, map[string]any{
			"mode":             requestData.Mode,
			"config_applied":   false,
			"restart_required": true,
			"warning":          err.Error(),
		})
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{
		"mode":             requestData.Mode,
		"config_applied":   true,
		"restart_required": true,
	})
}

func validateRuntimeModeRequest(w http.ResponseWriter, r *http.Request) (req.SetRuntimeModeRequest, bool) {
	requestData, ok := validateHelper.BindAndValidate[req.SetRuntimeModeRequest](w, r)
	if !ok {
		return requestData, false
	}
	requestData.Mode = strings.ToLower(strings.TrimSpace(requestData.Mode))
	if !dbModel.IsRuntimeMode(requestData.Mode) {
		httpHelper.ResponseFailure(w, "总体运行模式必须是 rule、gfw、global 或 direct")
		return requestData, false
	}
	return requestData, true
}
