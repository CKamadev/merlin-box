package db

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"merlin-box-ui/global"
	dbModel "merlin-box-ui/model/db"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// writeMu 串行化订阅/访问控制等后台写操作。旧版 API 仍可直接写数据库，
// 但新功能的所有复合更新都会通过该锁，避免定时刷新与手动操作互相覆盖。
var writeMu sync.Mutex

func writeDatabase(file dbModel.Database) error {
	content, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(global.DbPath), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(global.DbPath), ".merlinbox-db-*")
	if err != nil {
		return err
	}
	tmp := temporary.Name()
	defer os.Remove(tmp)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, global.DbPath); err != nil {
		// Linux rename is atomic and must retain the old database on failure.
		// Only Windows development builds need the remove-and-retry fallback.
		if runtime.GOOS != "windows" {
			return err
		}
		if removeErr := os.Remove(global.DbPath); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		if renameErr := os.Rename(tmp, global.DbPath); renameErr != nil {
			return renameErr
		}
	}
	return nil
}

// saveDatabase serializes every database mutation through the same critical
// section.  Callers that already hold writeMu use writeDatabase directly.
func saveDatabase(file dbModel.Database) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	return writeDatabase(file)
}

func newID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("sub-%d", os.Getpid())
	}
	return hex.EncodeToString(buf)
}

// NormalizeSubscriptionProfile 填充订阅默认值并校验枚举字段。
func NormalizeSubscriptionProfile(profile dbModel.SubscriptionProfile) (dbModel.SubscriptionProfile, error) {
	profile.ID = strings.TrimSpace(profile.ID)
	if profile.ID == "" {
		profile.ID = newID()
	}
	profile.Name = strings.TrimSpace(profile.Name)
	profile.URL = strings.TrimSpace(profile.URL)
	if profile.Name == "" || profile.URL == "" {
		return profile, fmt.Errorf("订阅名称和地址不能为空")
	}
	if profile.UpdateIntervalHours <= 0 {
		profile.UpdateIntervalHours = 24
	}
	if profile.UpdateIntervalHours < 1 || profile.UpdateIntervalHours > 24*30 {
		return profile, fmt.Errorf("更新间隔应为 1-%d 小时", 24*30)
	}
	profile.FetchMode = strings.ToLower(strings.TrimSpace(profile.FetchMode))
	if profile.FetchMode == "" {
		profile.FetchMode = "auto"
	}
	if profile.FetchMode != "auto" && profile.FetchMode != "direct" && profile.FetchMode != "proxy" {
		return profile, fmt.Errorf("订阅拉取方式必须是 auto、direct 或 proxy")
	}
	return profile, nil
}

// GetSubscriptions 获取全部订阅配置。
func GetSubscriptions() ([]dbModel.SubscriptionProfile, error) {
	file, err := ReadFile()
	if err != nil {
		return nil, err
	}
	profiles := file.Subscriptions
	if profiles == nil {
		profiles = []dbModel.SubscriptionProfile{}
	}
	return profiles, nil
}

// GetSubscription 按 ID 获取订阅配置。
func GetSubscription(id string) (dbModel.SubscriptionProfile, error) {
	profiles, err := GetSubscriptions()
	if err != nil {
		return dbModel.SubscriptionProfile{}, err
	}
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, nil
		}
	}
	return dbModel.SubscriptionProfile{}, fmt.Errorf("订阅不存在: %s", id)
}

// SaveSubscription 新增或更新订阅配置。更新时保留同步状态和节点归属。
func SaveSubscription(profile dbModel.SubscriptionProfile) (dbModel.SubscriptionProfile, error) {
	profile, err := NormalizeSubscriptionProfile(profile)
	if err != nil {
		return profile, err
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return profile, err
	}
	if file.Subscriptions == nil {
		file.Subscriptions = []dbModel.SubscriptionProfile{}
	}
	found := false
	for i := range file.Subscriptions {
		if file.Subscriptions[i].ID != profile.ID {
			continue
		}
		profile.LastAttempt = file.Subscriptions[i].LastAttempt
		profile.LastUpdated = file.Subscriptions[i].LastUpdated
		profile.LastError = file.Subscriptions[i].LastError
		profile.NodeTags = file.Subscriptions[i].NodeTags
		file.Subscriptions[i] = profile
		found = true
		break
	}
	if !found {
		file.Subscriptions = append(file.Subscriptions, profile)
	}
	if err := writeDatabase(file); err != nil {
		return profile, err
	}
	return profile, nil
}

// DeleteSubscription 删除订阅及其产生的节点。
func DeleteSubscription(id string) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return err
	}
	found := false
	profiles := make([]dbModel.SubscriptionProfile, 0, len(file.Subscriptions))
	for _, profile := range file.Subscriptions {
		if profile.ID == id {
			found = true
			continue
		}
		profiles = append(profiles, profile)
	}
	if !found {
		return fmt.Errorf("订阅不存在: %s", id)
	}
	file.Subscriptions = profiles
	filtered := make([]json.RawMessage, 0, len(file.Nodes))
	for _, raw := range file.Nodes {
		var meta struct {
			SourceID string `json:"source_id"`
		}
		if json.Unmarshal(raw, &meta) == nil && meta.SourceID == id {
			continue
		}
		filtered = append(filtered, raw)
	}
	file.Nodes = filtered
	return writeDatabase(file)
}

// ReplaceSubscriptionNodes 用一次原子数据库写入替换订阅产生的节点。
// nodes 必须已包含 source_id、enabled 等 UI 元数据。
func ReplaceSubscriptionNodes(id string, nodes []json.RawMessage) (added, removed int, err error) {
	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return 0, 0, err
	}
	oldDefaultRemoved := false
	type nodePreference struct {
		enabled    *bool
		isDefault  bool
	}
	preferences := make(map[string]nodePreference)
	filtered := make([]json.RawMessage, 0, len(file.Nodes)+len(nodes))
	for _, raw := range file.Nodes {
		var meta struct {
			SourceID  string `json:"source_id"`
			NodeID    string `json:"node_id"`
			Tag       string `json:"tag"`
			Enabled   *bool  `json:"enabled"`
			IsDefault bool   `json:"is_default"`
		}
		if json.Unmarshal(raw, &meta) == nil && meta.SourceID == id {
			key := meta.NodeID
			if key == "" {
				key = "tag:" + meta.Tag
			}
			preferences[key] = nodePreference{enabled: meta.Enabled, isDefault: meta.IsDefault}
			removed++
			oldDefaultRemoved = oldDefaultRemoved || meta.IsDefault
			continue
		}
		filtered = append(filtered, raw)
	}
	for i, raw := range nodes {
		var node map[string]any
		if json.Unmarshal(raw, &node) != nil {
			filtered = append(filtered, raw)
			continue
		}
		key, _ := node["node_id"].(string)
		if key == "" {
			if tag, _ := node["tag"].(string); tag != "" {
				key = "tag:" + tag
			}
		}
		if preference, ok := preferences[key]; ok {
			if preference.enabled != nil {
				node["enabled"] = *preference.enabled
			}
			if preference.isDefault {
				node["is_default"] = true
			}
		}
		nodes[i], _ = json.Marshal(node)
		filtered = append(filtered, nodes[i])
	}
	added = len(nodes)
	hasDefault := false
	for _, raw := range filtered {
		var meta struct {
			IsDefault bool `json:"is_default"`
		}
		if json.Unmarshal(raw, &meta) == nil && meta.IsDefault {
			hasDefault = true
			break
		}
	}
	if oldDefaultRemoved || !hasDefault {
		// 新订阅成功后若旧默认节点被替换，或数据库没有默认节点，
		// 让第一条新节点接替默认节点。
		for i := range filtered {
			var meta map[string]any
			if json.Unmarshal(filtered[i], &meta) != nil {
				continue
			}
			if tag, ok := meta["source_id"].(string); ok && tag == id {
				meta["is_default"] = true
				filtered[i], _ = json.Marshal(meta)
				break
			}
		}
	}
	file.Nodes = filtered
	profileFound := false
	for i := range file.Subscriptions {
		if file.Subscriptions[i].ID != id {
			continue
		}
		profileFound = true
		file.Subscriptions[i].NodeTags = make([]string, 0, len(nodes))
		for _, raw := range nodes {
			var meta struct {
				Tag string `json:"tag"`
			}
			if json.Unmarshal(raw, &meta) == nil && meta.Tag != "" {
				file.Subscriptions[i].NodeTags = append(file.Subscriptions[i].NodeTags, meta.Tag)
			}
		}
		break
	}
	if !profileFound {
		return 0, 0, fmt.Errorf("订阅不存在: %s", id)
	}
	if err := writeDatabase(file); err != nil {
		return 0, 0, err
	}
	return added, removed, nil
}

// UpdateNodeRaw 更新节点原始 JSON，同时保留旧节点的默认状态（除非新数据明确指定）。
func UpdateNodeRaw(oldTag string, raw json.RawMessage) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return err
	}
	var replacement map[string]any
	if err := json.Unmarshal(raw, &replacement); err != nil {
		return err
	}
	newTag, _ := replacement["tag"].(string)
	newTag = strings.TrimSpace(newTag)
	if oldTag == "" || newTag == "" {
		return fmt.Errorf("节点 tag 不能为空")
	}
	for i, existing := range file.Nodes {
		var meta map[string]any
		if json.Unmarshal(existing, &meta) != nil {
			continue
		}
		tag, _ := meta["tag"].(string)
		if tag == newTag && tag != oldTag {
			return fmt.Errorf("节点 tag 已存在: %s", newTag)
		}
		if tag != oldTag {
			continue
		}
		if _, exists := replacement["is_default"]; !exists {
			replacement["is_default"] = meta["is_default"]
		}
		if _, exists := replacement["enabled"]; !exists {
			replacement["enabled"] = meta["enabled"]
		}
		if _, exists := replacement["source_id"]; !exists {
			replacement["source_id"] = meta["source_id"]
		}
		if _, exists := replacement["node_id"]; !exists {
			replacement["node_id"] = meta["node_id"]
		}
		file.Nodes[i], err = json.Marshal(replacement)
		if err != nil {
			return err
		}
		return writeDatabase(file)
	}
	return fmt.Errorf("节点不存在: %s", oldTag)
}

// SetNodeEnabled 更新节点启用状态。
func SetNodeEnabled(tag string, enabled bool) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return err
	}
	found := false
	disabledDefault := false
	for i, raw := range file.Nodes {
		var node map[string]any
		if json.Unmarshal(raw, &node) != nil {
			continue
		}
		if value, _ := node["tag"].(string); value == tag {
			found = true
			isDefault, _ := node["is_default"].(bool)
			disabledDefault = !enabled && isDefault
			node["enabled"] = enabled
			if disabledDefault {
				node["is_default"] = false
			}
			file.Nodes[i], err = json.Marshal(node)
			if err != nil {
				return err
			}
			break
		}
	}
	if !found {
		return fmt.Errorf("节点不存在: %s", tag)
	}
	// 停用默认节点，或历史数据库没有默认节点时，选择第一条启用节点。
	hasDefault := false
	for _, raw := range file.Nodes {
		var node struct {
			IsDefault bool  `json:"is_default"`
			Enabled   *bool `json:"enabled"`
		}
		if json.Unmarshal(raw, &node) == nil && node.IsDefault && (node.Enabled == nil || *node.Enabled) {
			hasDefault = true
			break
		}
	}
	if !hasDefault {
		for i, raw := range file.Nodes {
			var node map[string]any
			if json.Unmarshal(raw, &node) != nil {
				continue
			}
			isEnabled := true
			if value, ok := node["enabled"].(bool); ok {
				isEnabled = value
			}
			if !isEnabled {
				continue
			}
			if _, ok := node["tag"].(string); !ok {
				continue
			}
			node["is_default"] = true
			file.Nodes[i], _ = json.Marshal(node)
			break
		}
	}
	return writeDatabase(file)
}

// UpdateSubscriptionStatus 更新同步状态，不改变节点列表。
func UpdateSubscriptionStatus(id string, attempt, updated int64, lastError string) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return err
	}
	for i := range file.Subscriptions {
		if file.Subscriptions[i].ID == id {
			file.Subscriptions[i].LastAttempt = attempt
			file.Subscriptions[i].LastUpdated = updated
			file.Subscriptions[i].LastError = lastError
			return writeDatabase(file)
		}
	}
	return fmt.Errorf("订阅不存在: %s", id)
}

// GetAccessControl 获取访问控制配置，缺省为全部设备代理。
func GetAccessControl() (dbModel.AccessControlInfo, error) {
	file, err := ReadFile()
	if err != nil {
		return dbModel.AccessControlInfo{}, err
	}
	file.Access.Mode = dbModel.NormalizeRuntimeMode(file.Access.Mode)
	if file.Access.DefaultMode == "" {
		file.Access.DefaultMode = "proxy"
	}
	if file.Access.Rules == nil {
		file.Access.Rules = []dbModel.AccessRule{}
	}
	return file.Access, nil
}

// SaveAccessControl 保存访问控制，并同步给 shell 使用的轻量规则文件。
func SaveAccessControl(access dbModel.AccessControlInfo) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return err
	}
	mode := strings.ToLower(strings.TrimSpace(access.Mode))
	if mode == "" {
		mode = dbModel.NormalizeRuntimeMode(file.Access.Mode)
	}
	if !dbModel.IsRuntimeMode(mode) {
		return fmt.Errorf("不支持的总体运行模式: %s", mode)
	}
	access.Mode = mode
	file.Access = access
	if file.Access.DefaultMode == "" {
		file.Access.DefaultMode = "proxy"
	}
	if err := writeDatabase(file); err != nil {
		return err
	}
	if err := os.MkdirAll(global.ResDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(global.ResDir, "proxy-mode"), []byte(mode+"\n"), 0o644); err != nil {
		return err
	}
	modePath := filepath.Join(global.ResDir, "access-default-mode")
	if err := os.WriteFile(modePath, []byte(access.DefaultMode+"\n"), 0o644); err != nil {
		return err
	}
	rulePath := filepath.Join(global.ResDir, "access-rules.conf")
	if len(access.Rules) == 0 {
		_ = os.Remove(rulePath)
		return nil
	}
	var builder strings.Builder
	for _, rule := range access.Rules {
		if !rule.Enabled {
			continue
		}
		// 格式由 handler 严格校验；这里再次限制换行/分隔符，防止 shell 解析歧义。
		if strings.ContainsAny(rule.Source+rule.Mode+rule.Ports+rule.ID, "\r\n|") {
			return fmt.Errorf("访问控制规则包含非法字符")
		}
		builder.WriteString(rule.Mode)
		builder.WriteByte('|')
		builder.WriteString(rule.Source)
		builder.WriteByte('|')
		builder.WriteString(rule.Ports)
		builder.WriteByte('|')
		builder.WriteString(rule.ID)
		builder.WriteByte('\n')
	}
	if strings.TrimSpace(builder.String()) == "" {
		_ = os.Remove(rulePath)
		return nil
	}
	return os.WriteFile(rulePath, []byte(builder.String()), 0o644)
}

// SetRuntimeMode 只更新主页快速切换的总体运行模式，保留访问控制默认策略和规则。
func SetRuntimeMode(mode string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !dbModel.IsRuntimeMode(mode) {
		return fmt.Errorf("不支持的总体运行模式: %s", mode)
	}

	writeMu.Lock()
	defer writeMu.Unlock()
	file, err := ReadFile()
	if err != nil {
		return err
	}
	file.Access.Mode = mode
	if file.Access.DefaultMode == "" {
		file.Access.DefaultMode = "proxy"
	}
	if err := writeDatabase(file); err != nil {
		return err
	}
	if err := os.MkdirAll(global.ResDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(global.ResDir, "proxy-mode"), []byte(mode+"\n"), 0o644)
}
