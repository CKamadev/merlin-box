package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	dbHelper "merlin-box-ui/helper/db"
	httpHelper "merlin-box-ui/helper/http"
	validateHelper "merlin-box-ui/helper/validate"
	dbModel "merlin-box-ui/model/db"
	"merlin-box-ui/model/req"
	"merlin-box-ui/model/resp"
	"merlin-box-ui/tools"
	"net/http"
	"strings"
	"sync"
	"time"
)

var subscriptionSchedulerOnce sync.Once
var subscriptionRefreshMu sync.Mutex

// StartSubscriptionScheduler 启动轻量订阅定时器。服务进程随软件中心开机脚本
// 启动，因此无需依赖路由器 cron；每分钟只检查一次到期时间。
func StartSubscriptionScheduler() {
	subscriptionSchedulerOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				profiles, err := dbHelper.GetSubscriptions()
				if err != nil {
					continue
				}
				now := time.Now().Unix()
				for _, profile := range profiles {
					if !profile.Enabled || profile.URL == "" || profile.UpdateIntervalHours <= 0 {
						continue
					}
					interval := int64(profile.UpdateIntervalHours) * 3600
					if profile.LastAttempt > 0 && now-profile.LastAttempt < interval {
						continue
					}
					_, _ = refreshSubscription(profile.ID, profile.AutoApply, profile.AutoRestart)
				}
			}
		}()
	})
}

// GetSubscriptions 返回订阅列表及其节点数。
func GetSubscriptions(w http.ResponseWriter, r *http.Request) {
	profiles, err := dbHelper.GetSubscriptions()
	if err != nil {
		httpHelper.ResponseFailure(w, "读取订阅配置失败")
		return
	}
	nodes, _ := dbHelper.GetNodeList()
	counts := map[string]int{}
	for _, raw := range nodes {
		var meta struct {
			SourceID string `json:"source_id"`
		}
		if json.Unmarshal(raw, &meta) == nil && meta.SourceID != "" {
			counts[meta.SourceID]++
		}
	}
	views := make([]resp.SubscriptionProfileView, 0, len(profiles))
	for _, profile := range profiles {
		views = append(views, subscriptionView(profile, counts[profile.ID]))
	}
	httpHelper.ResponseSuccess(w, views)
}

// GetSubscriptionCapabilities 返回当前内置转换器明确支持的订阅格式、协议和传输。
// 该列表与 tools.Sub2Box 的实现保持一致，避免用户在导入前猜测“链接转换”是否可用。
func GetSubscriptionCapabilities(w http.ResponseWriter, r *http.Request) {
	httpHelper.ResponseSuccess(w, resp.SubscriptionCapabilitiesResponse{
		Formats: []string{
			"URI 链接（每行一条）",
			"Base64 编码的 URI 列表",
			"Clash YAML（proxies）",
		},
		Protocols: []resp.SubscriptionProtocolCapability{
			{Name: "Shadowsocks", URI: []string{"ss://"}, Clash: []string{"ss"}, Transports: []string{"TCP"}, Description: "支持常见加密方法和插件字段。"},
			{Name: "VMess", URI: []string{"vmess://"}, Clash: []string{"vmess"}, Transports: []string{"TCP", "WebSocket", "gRPC"}, Description: "支持 TLS、WebSocket 和 gRPC 传输。"},
			{Name: "VLESS", URI: []string{"vless://"}, Clash: []string{"vless"}, Transports: []string{"TCP", "WebSocket", "gRPC", "Reality"}, Description: "支持 TLS/Reality，以及 WebSocket/gRPC 传输。"},
			{Name: "Trojan", URI: []string{"trojan://"}, Clash: []string{"trojan"}, Transports: []string{"TCP", "WebSocket", "gRPC"}, Description: "支持 TLS、WebSocket 和 gRPC 传输。"},
			{Name: "AnyTLS", URI: []string{"anytls://"}, Clash: []string{"anytls"}, Transports: []string{"TLS"}, Description: "支持 AnyTLS URI 和 Clash 节点字段。"},
			{Name: "Hysteria 2", URI: []string{"hysteria2://", "hy2://"}, Clash: []string{"hysteria2", "hy2"}, Transports: []string{"QUIC"}, Description: "支持 hysteria2/hy2 链接和 Clash 类型。"},
			{Name: "TUIC", URI: []string{"tuic://"}, Clash: []string{"tuic"}, Transports: []string{"QUIC"}, Description: "支持 TUIC 链接和 Clash 类型。"},
		},
		Notes: []string{
			"链接转换由路由器本地执行，未知协议或不支持的传输会逐条跳过。",
			"当前不支持 SSR、ShadowsocksR 或需要额外外部转换器的格式。",
			"同步会替换对应订阅来源的节点；保存或同步不会自动重启正在运行的代理。",
		},
	})
}

// SaveSubscription 新增或更新订阅配置，不会立即访问网络或重启服务。
func SaveSubscription(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[req.SaveSubscriptionRequest](w, r)
	if !ok {
		return
	}
	if err := tools.ValidateSubscriptionURL(requestData.URL); err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	enabled := true
	if requestData.Enabled != nil {
		enabled = *requestData.Enabled
	}
	profile := dbModel.SubscriptionProfile{
		ID:                  strings.TrimSpace(requestData.ID),
		Name:                requestData.Name,
		URL:                 requestData.URL,
		Enabled:             enabled,
		UpdateIntervalHours: requestData.UpdateIntervalHours,
		FetchMode:           requestData.FetchMode,
		AutoApply:           requestData.AutoApply,
		AutoRestart:         requestData.AutoRestart,
	}
	if profile.ID != "" {
		if existing, err := dbHelper.GetSubscription(profile.ID); err == nil {
			if requestData.Enabled == nil {
				profile.Enabled = existing.Enabled
			}
			if requestData.UpdateIntervalHours == 0 {
				profile.UpdateIntervalHours = existing.UpdateIntervalHours
			}
			if requestData.FetchMode == "" {
				profile.FetchMode = existing.FetchMode
			}
		}
	}
	saved, err := dbHelper.SaveSubscription(profile)
	if err != nil {
		httpHelper.ResponseFailure(w, "保存订阅配置失败: "+err.Error())
		return
	}
	httpHelper.ResponseSuccess(w, subscriptionView(saved, len(saved.NodeTags)))
}

// DeleteSubscription 删除订阅及其节点，并同步生成剩余节点配置。
func DeleteSubscription(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[req.SubscriptionIDRequest](w, r)
	if !ok {
		return
	}
	if err := dbHelper.DeleteSubscription(requestData.ID); err != nil {
		httpHelper.ResponseFailure(w, "删除订阅失败: "+err.Error())
		return
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		httpHelper.ResponseSuccess(w, map[string]any{"message": "订阅及其节点已删除", "config_applied": false, "warning": err.Error()})
		return
	}
	httpHelper.ResponseSuccess(w, map[string]any{"message": "订阅及其节点已删除", "config_applied": true, "restart_required": true})
}

// RefreshSubscription 拉取、转换并替换订阅节点。默认只写入新配置，不重启服务。
func RefreshSubscription(w http.ResponseWriter, r *http.Request) {
	requestData, ok := validateHelper.BindAndValidate[req.RefreshSubscriptionRequest](w, r)
	if !ok {
		return
	}
	apply := true
	if requestData.ApplyConfig != nil {
		apply = *requestData.ApplyConfig
	}
	result, err := refreshSubscription(requestData.ID, apply, requestData.Restart)
	if err != nil {
		httpHelper.ResponseFailure(w, err.Error())
		return
	}
	httpHelper.ResponseSuccess(w, result)
}

func refreshSubscription(id string, apply, restart bool) (resp.SubscriptionRefreshResponse, error) {
	// 定时器和手动按钮可能同时触发同一订阅；串行化可以避免后完成的旧响应
	// 覆盖较新的节点列表和同步状态。
	subscriptionRefreshMu.Lock()
	defer subscriptionRefreshMu.Unlock()
	if !tryAcquireHeavyTask() {
		return resp.SubscriptionRefreshResponse{}, fmt.Errorf("规则/订阅任务正在执行，请稍后重试")
	}
	defer releaseHeavyTask()
	profile, err := dbHelper.GetSubscription(id)
	if err != nil {
		return resp.SubscriptionRefreshResponse{}, err
	}
	now := time.Now().Unix()
	_ = dbHelper.UpdateSubscriptionStatus(id, now, 0, "")
	config, err := tools.ConvertSubscriptionWithMode(profile.URL, profile.FetchMode)
	if err != nil {
		_ = dbHelper.UpdateSubscriptionStatus(id, now, 0, err.Error())
		return resp.SubscriptionRefreshResponse{}, fmt.Errorf("订阅刷新失败: %w", err)
	}
	outbounds := extractOutbounds(config)
	if len(outbounds) == 0 {
		err = fmt.Errorf("订阅没有解析出可用节点")
		_ = dbHelper.UpdateSubscriptionStatus(id, now, 0, err.Error())
		return resp.SubscriptionRefreshResponse{}, err
	}
	nodes := make([]json.RawMessage, 0, len(outbounds))
	seenTags := map[string]int{}
	for index, outbound := range outbounds {
		tag := strings.TrimSpace(asString(outbound["tag"]))
		if tag == "" {
			tag = fmt.Sprintf("%s-%d", profile.ID, index+1)
		}
		if count := seenTags[tag]; count > 0 {
			seenTags[tag] = count + 1
			tag = fmt.Sprintf("%s-%d", tag, count+1)
		} else {
			seenTags[tag] = 1
		}
		outbound["tag"] = tag
		if strings.TrimSpace(asString(outbound["name"])) == "" {
			outbound["name"] = tag
		}
		outbound["source_id"] = profile.ID
		outbound["source_name"] = profile.Name
		outbound["node_id"] = stableNodeID(profile.ID, outbound)
		outbound["enabled"] = true
		outbound["is_default"] = false
		raw, marshalErr := json.Marshal(outbound)
		if marshalErr != nil {
			continue
		}
		nodes = append(nodes, raw)
	}
	if len(nodes) == 0 {
		err = fmt.Errorf("订阅节点序列化失败")
		_ = dbHelper.UpdateSubscriptionStatus(id, now, 0, err.Error())
		return resp.SubscriptionRefreshResponse{}, err
	}
	added, removed, err := dbHelper.ReplaceSubscriptionNodes(id, nodes)
	if err != nil {
		_ = dbHelper.UpdateSubscriptionStatus(id, now, 0, err.Error())
		return resp.SubscriptionRefreshResponse{}, fmt.Errorf("替换订阅节点失败: %w", err)
	}
	updated := time.Now().Unix()
	_ = dbHelper.UpdateSubscriptionStatus(id, now, updated, "")
	configApplied := false
	if apply {
		if _, err := rebuildRuntimeConfig(); err != nil {
			_ = dbHelper.UpdateSubscriptionStatus(id, now, updated, err.Error())
			return resp.SubscriptionRefreshResponse{}, fmt.Errorf("节点已更新，但生成配置失败: %w", err)
		}
		configApplied = true
	}
	restarted := false
	if restart && configApplied {
		if err := restartServiceAsync(); err != nil {
			return resp.SubscriptionRefreshResponse{}, fmt.Errorf("配置已更新，但重启服务失败: %w", err)
		}
		restarted = true
	}
	profile, _ = dbHelper.GetSubscription(id)
	return resp.SubscriptionRefreshResponse{
		Profile: subscriptionView(profile, len(nodes)), Added: added, Removed: removed,
		ConfigApplied: configApplied, Restarted: restarted, RestartRequired: configApplied && !restarted,
	}, nil
}

// stableNodeID is independent of the display tag.  Providers often reorder
// nodes or change their translated name; preserving this identity lets a
// refresh retain the user's enabled/default preference instead of silently
// resetting it.
func stableNodeID(sourceID string, outbound map[string]any) string {
	clone := cloneMap(outbound)
	for _, key := range []string{"tag", "name", "source_id", "source_name", "node_id", "enabled", "is_default", "last_error", "latency", "domain_resolver", "subscription_stale", "subscription_stale_reason"} {
		delete(clone, key)
	}
	data, _ := json.Marshal(clone)
	hash := sha256.Sum256(append([]byte(strings.TrimSpace(sourceID)+":"), data...))
	return "node-" + hex.EncodeToString(hash[:8])
}

func extractOutbounds(config map[string]any) []map[string]any {
	result := make([]map[string]any, 0)
	switch list := config["outbounds"].(type) {
	case []map[string]any:
		for _, item := range list {
			if item != nil {
				result = append(result, cloneMap(item))
			}
		}
	case []any:
		for _, item := range list {
			if mapped, ok := item.(map[string]any); ok && mapped != nil {
				result = append(result, cloneMap(mapped))
			}
		}
	}
	return result
}

func cloneMap(source map[string]any) map[string]any {
	result := make(map[string]any, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func subscriptionView(profile dbModel.SubscriptionProfile, nodeCount int) resp.SubscriptionProfileView {
	return resp.SubscriptionProfileView{
		ID: profile.ID, Name: profile.Name, URL: profile.URL, Enabled: profile.Enabled,
		UpdateIntervalHours: profile.UpdateIntervalHours, FetchMode: profile.FetchMode,
		AutoApply: profile.AutoApply, AutoRestart: profile.AutoRestart,
		LastAttempt: profile.LastAttempt, LastUpdated: profile.LastUpdated,
		LastError: profile.LastError, NodeCount: nodeCount,
	}
}

func asString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case fmt.Stringer:
		return typed.String()
	case float64:
		return fmt.Sprintf("%v", typed)
	case int:
		return fmt.Sprintf("%d", typed)
	default:
		return ""
	}
}
