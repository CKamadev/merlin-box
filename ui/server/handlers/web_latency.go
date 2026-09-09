package handlers

import (
	"encoding/json"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	reqModel "merlin-box-ui/model/req"
	respModel "merlin-box-ui/model/resp"
	"merlin-box-ui/tools"
	"net/http"
	"strings"
)

const defaultWebLatencyURL = "https://www.google.com/generate_204"

// WebLatency tests an HTTP endpoint through the running local SOCKS5 proxy.
// The optional tag is only a consistency check for the selected default node;
// sing-box exposes one active proxy, so a non-default node cannot be tested
// independently without starting a separate client instance.
func WebLatency(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[reqModel.WebLatencyRequest](w, r)
	if !ok {
		return
	}
	target := strings.TrimSpace(requestData.URL)
	if target == "" {
		target = defaultWebLatencyURL
	}
	if err := tools.ValidateSubscriptionURL(target); err != nil {
		httpHelper.ResponseFailure(w, "测试地址不合法: "+err.Error())
		return
	}

	useProxy := true
	if requestData.UseProxy != nil {
		useProxy = *requestData.UseProxy
	}
	tag := strings.TrimSpace(requestData.Tag)
	if tag != "" {
		raw, err := dbHelper.GetNodeByTag(tag)
		if err != nil {
			httpHelper.ResponseFailure(w, "读取测试节点失败")
			return
		}
		var node struct {
			IsDefault bool `json:"is_default"`
		}
		if err := json.Unmarshal(raw, &node); err != nil {
			httpHelper.ResponseFailure(w, "测试节点数据解析失败")
			return
		}
		if useProxy && !node.IsDefault {
			httpHelper.ResponseFailure(w, "网页延迟测试使用当前默认节点，请先确认连接到该节点")
			return
		}
	}

	latency := httpHelper.TestDelay(target, useProxy)
	if latency < 0 {
		message := "网页延迟测试失败"
		if useProxy {
			message += "，请确认代理已启动且默认节点可用"
		}
		httpHelper.ResponseFailure(w, message)
		return
	}
	note := "通过路由器直连测试"
	if useProxy {
		note = "通过当前运行中的 SOCKS5 代理测试"
	}
	httpHelper.ResponseSuccess(w, respModel.WebLatencyResponse{
		Tag: tag, URL: target, Latency: latency, Success: true,
		UseProxy: useProxy, Method: "http-head", Note: note,
	})
}
