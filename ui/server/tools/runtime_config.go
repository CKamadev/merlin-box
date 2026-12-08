package tools

import (
	"encoding/json"
	"fmt"
	"merlin-box-ui/global"
	"os"
	"path/filepath"
)

// MigrateRuntimeConfigInbounds updates only the sing-box inbound section of
// an existing runtime config.  Upgrades deliberately preserve config.json so
// that user nodes and routing rules are not lost; this small migration lets a
// running service pick up the explicit IPv4/IPv6 listeners without requiring
// the WebUI to rebuild the whole configuration first.
func MigrateRuntimeConfigInbounds() error {
	path := filepath.Join(global.ConfDir, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取运行配置失败: %w", err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("解析运行配置失败: %w", err)
	}

	items := singboxInbounds()
	inbounds := make([]any, 0, len(items))
	for _, item := range items {
		inbounds = append(inbounds, item)
	}
	config["inbounds"] = inbounds
	output, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化运行配置失败: %w", err)
	}

	temporary, err := os.CreateTemp(filepath.Dir(path), ".merlinbox-config-migrate-*")
	if err != nil {
		return fmt.Errorf("创建运行配置临时文件失败: %w", err)
	}
	tmp := temporary.Name()
	defer os.Remove(tmp)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("设置运行配置权限失败: %w", err)
	}
	if _, err := temporary.Write(output); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("写入运行配置失败: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("关闭运行配置临时文件失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("替换运行配置失败: %w", err)
	}
	return nil
}
