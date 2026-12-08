package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	dbModel "merlin-box-ui/model/db"
)

func TestRebuildRuntimeConfigAppliesAccessRules(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("db", 0o755); err != nil {
		t.Fatal(err)
	}
	node := json.RawMessage(`{"type":"anytls","tag":"node-1","server":"1.1.1.1","server_port":443,"password":"secret","tls":{"enabled":true,"server_name":"example.com"},"is_default":true}`)
	database := dbModel.Database{
		Nodes: []json.RawMessage{node},
		Access: dbModel.AccessControlInfo{
			DefaultMode: "direct",
			Rules:       []dbModel.AccessRule{{ID: "lan", Source: "192.168.50.20/32", Mode: "proxy", Ports: "443", Enabled: true}},
		},
	}
	content, err := json.Marshal(database)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("db", "db.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	configBytes, err := os.ReadFile(filepath.Join("conf", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	route, ok := config["route"].(map[string]any)
	if !ok || route["final"] != "direct" {
		t.Fatalf("unexpected route final: %#v", route)
	}
	rules, ok := route["rules"].([]any)
	if !ok || len(rules) != 1 {
		t.Fatalf("unexpected route rules: %#v", route["rules"])
	}
	rule, ok := rules[0].(map[string]any)
	if !ok || rule["outbound"] != "node-1" {
		t.Fatalf("unexpected access rule: %#v", rules[0])
	}
	ports, ok := rule["port"].([]any)
	if !ok || len(ports) != 1 || ports[0].(float64) != 443 {
		t.Fatalf("unexpected access ports: %#v", rule["port"])
	}
}

func TestRebuildRuntimeConfigFallsBackToDirectWithoutNodes(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("db", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("db", "db.json"), []byte(`{"nodes":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	configBytes, err := os.ReadFile(filepath.Join("conf", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	route := config["route"].(map[string]any)
	if route["final"] != "direct" {
		t.Fatalf("expected direct fallback, got %#v", route["final"])
	}
}

func TestRebuildRuntimeConfigGlobalModeUsesDefaultNode(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("db", 0o755); err != nil {
		t.Fatal(err)
	}
	node := json.RawMessage(`{"type":"anytls","tag":"node-global","server":"1.1.1.1","server_port":443,"password":"secret","is_default":true}`)
	database := dbModel.Database{
		Nodes:  []json.RawMessage{node},
		Access: dbModel.AccessControlInfo{Mode: dbModel.RuntimeModeGlobal, DefaultMode: "direct"},
	}
	content, err := json.Marshal(database)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("db", "db.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	configBytes, err := os.ReadFile(filepath.Join("conf", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	route := config["route"].(map[string]any)
	if route["final"] != "node-global" {
		t.Fatalf("global mode should use default node, got %#v", route["final"])
	}
	if rules := route["rules"].([]any); len(rules) != 0 {
		t.Fatalf("global mode should skip access rules, got %#v", rules)
	}
}

func TestRebuildRuntimeConfigStripsSubscriptionStaleMetadata(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("db", 0o755); err != nil {
		t.Fatal(err)
	}
	node := json.RawMessage(`{"type":"anytls","tag":"pinned-node","name":"Pinned node","server":"1.1.1.1","server_port":443,"password":"secret","tls":{"enabled":true,"server_name":"example.com"},"source_id":"sub-1","node_id":"old-node","enabled":true,"is_default":true,"subscription_stale":true,"subscription_stale_reason":"not_found_in_subscription","last_error":"订阅刷新后未找到同名节点"}`)
	database := dbModel.Database{
		Nodes: []json.RawMessage{node},
		Access: dbModel.AccessControlInfo{
			Mode:        dbModel.RuntimeModeGlobal,
			DefaultMode: "direct",
		},
	}
	content, err := json.Marshal(database)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("db", "db.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	configBytes, err := os.ReadFile(filepath.Join("conf", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	route := config["route"].(map[string]any)
	if route["final"] != "pinned-node" {
		t.Fatalf("stale node should remain the selected runtime node, got %#v", route["final"])
	}
	outbounds, ok := config["outbounds"].([]any)
	if !ok || len(outbounds) == 0 {
		t.Fatalf("runtime outbounds missing: %#v", config["outbounds"])
	}
	outbound, ok := outbounds[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected runtime outbound: %#v", outbounds[0])
	}
	for _, key := range []string{"name", "source_id", "node_id", "is_default", "enabled", "subscription_stale", "subscription_stale_reason", "last_error"} {
		if _, exists := outbound[key]; exists {
			t.Fatalf("metadata %q leaked into sing-box outbound: %#v", key, outbound)
		}
	}
}

func TestRebuildRuntimeConfigDirectModeSkipsProxyRules(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("db", 0o755); err != nil {
		t.Fatal(err)
	}
	node := json.RawMessage(`{"type":"anytls","tag":"node-direct","server":"1.1.1.1","server_port":443,"password":"secret","is_default":true}`)
	database := dbModel.Database{
		Nodes: []json.RawMessage{node},
		Access: dbModel.AccessControlInfo{
			Mode:        dbModel.RuntimeModeDirect,
			DefaultMode: "proxy",
			Rules:       []dbModel.AccessRule{{ID: "proxy-one", Source: "192.168.50.20/32", Mode: "proxy", Enabled: true}},
		},
	}
	content, err := json.Marshal(database)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("db", "db.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	configBytes, err := os.ReadFile(filepath.Join("conf", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	route := config["route"].(map[string]any)
	if route["final"] != "direct" {
		t.Fatalf("direct mode should use direct final, got %#v", route["final"])
	}
	if rules := route["rules"].([]any); len(rules) != 0 {
		t.Fatalf("direct mode should skip access rules, got %#v", rules)
	}
}

func TestRebuildRuntimeConfigGFWModeUsesGFWListAndDirectFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("db", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("res", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("res", "gfw-site.txt"), []byte("google.com\n# comment\nsub.example.net\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("res", "ssid-cn-domain.srs"), []byte("fixture binary ruleset"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("res", "site-whitelist.txt"), []byte("intranet.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("res", "site-blacklist-upstream.txt"), []byte("stale-upstream.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("res", "site-whitelist-custom.txt"), []byte("*.custom-direct.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	node := json.RawMessage(`{"type":"anytls","tag":"node-gfw","server":"1.1.1.1","server_port":443,"password":"secret","is_default":true}`)
	database := dbModel.Database{
		Nodes: []json.RawMessage{node},
		Access: dbModel.AccessControlInfo{
			Mode:        dbModel.RuntimeModeGFW,
			DefaultMode: "proxy",
		},
		Domain: dbModel.DomainControlInfo{Blacklist: "custom.example\napple.com\n"},
	}
	content, err := json.Marshal(database)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("db", "db.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rebuildRuntimeConfig(); err != nil {
		t.Fatal(err)
	}
	configBytes, err := os.ReadFile(filepath.Join("conf", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	route := config["route"].(map[string]any)
	if route["final"] != "direct" {
		t.Fatalf("gfw mode should use direct fallback, got %#v", route["final"])
	}
	rules := route["rules"].([]any)
	var foundGFW, foundCustom, foundCustomWhitelist bool
	var foundStaleFancyssDirect, foundStaleFancyssProxy bool
	firstAppleOutbound := ""
	customProxyIndex, ssidRuleIndex, gfwProxyIndex := -1, -1, -1
	ruleSets, ok := route["rule_set"].([]any)
	if !ok || len(ruleSets) == 0 {
		t.Fatalf("SS-ID binary rule-set was not added to route config: %#v", route["rule_set"])
	}
	for index, raw := range rules {
		rule, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if tags, ok := rule["rule_set"].([]any); ok && len(tags) == 1 && tags[0] == "ssid-cn-domain" && rule["outbound"] == "direct" {
			ssidRuleIndex = index
		}
		values, _ := rule["domain_suffix"].([]any)
		outbound, _ := rule["outbound"].(string)
		for _, value := range values {
			domain, _ := value.(string)
			if domain == "apple.com" && firstAppleOutbound == "" {
				firstAppleOutbound = outbound
			}
			switch domain {
			case "google.com":
				foundGFW = foundGFW || outbound == "node-gfw"
			case "custom.example":
				foundCustom = outbound == "node-gfw"
				if customProxyIndex < 0 {
					customProxyIndex = index
				}
			case "custom-direct.example":
				foundCustomWhitelist = outbound == "direct"
			case "sub.example.net":
				if outbound == "node-gfw" {
					gfwProxyIndex = index
				}
			case "intranet.example":
				foundStaleFancyssDirect = true
			case "stale-upstream.example":
				foundStaleFancyssProxy = true
			}
		}
	}
	if !foundGFW || !foundCustom || !foundCustomWhitelist || firstAppleOutbound != "node-gfw" ||
		customProxyIndex < 0 || ssidRuleIndex <= customProxyIndex || gfwProxyIndex <= ssidRuleIndex ||
		foundStaleFancyssDirect || foundStaleFancyssProxy {
		t.Fatalf("gfw rules missing expected entries: %#v", rules)
	}
}

func TestSSIDRuleSetSnapshotExists(t *testing.T) {
	path := filepath.Join("..", "..", "..", "res", "ssid-cn-domain.srs")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("imported SS-ID binary rule-set is empty")
	}
}
