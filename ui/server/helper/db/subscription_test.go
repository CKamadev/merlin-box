package db

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	dbModel "merlin-box-ui/model/db"
)

func initTestDatabase(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("db", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("db", "db.json"), []byte(`{"nodes":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSubscriptionAndAccessControlPersistence(t *testing.T) {
	initTestDatabase(t)
	profile, err := SaveSubscription(dbModel.SubscriptionProfile{Name: "test", URL: "https://example.com/sub"})
	if err != nil {
		t.Fatal(err)
	}
	if profile.ID == "" || profile.UpdateIntervalHours != 24 || profile.FetchMode != "auto" {
		t.Fatalf("unexpected normalized profile: %#v", profile)
	}
	nodes := []json.RawMessage{
		json.RawMessage(`{"type":"trojan","tag":"sub-node","source_id":"` + profile.ID + `","enabled":true}`),
	}
	added, removed, err := ReplaceSubscriptionNodes(profile.ID, nodes)
	if err != nil || added != 1 || removed != 0 {
		t.Fatalf("unexpected replace result: added=%d removed=%d err=%v", added, removed, err)
	}
	stored, err := GetSubscription(profile.ID)
	if err != nil || len(stored.NodeTags) != 1 || stored.NodeTags[0] != "sub-node" {
		t.Fatalf("unexpected stored subscription: %#v err=%v", stored, err)
	}
	if err := SaveAccessControl(dbModel.AccessControlInfo{
		DefaultMode: "direct",
		Rules:       []dbModel.AccessRule{{ID: "lan", Source: "192.168.50.20", Mode: "proxy", Ports: "443", Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if mode, err := os.ReadFile(filepath.Join("res", "access-default-mode")); err != nil || string(mode) != "direct\n" {
		t.Fatalf("unexpected access mode file: %q err=%v", mode, err)
	}
	rules, err := os.ReadFile(filepath.Join("res", "access-rules.conf"))
	if err != nil || string(rules) != "proxy|192.168.50.20|443|lan\n" {
		t.Fatalf("unexpected access rules file: %q err=%v", rules, err)
	}
}

func TestDomainControlPersistenceKeepsCustomWhitelistSeparate(t *testing.T) {
	initTestDatabase(t)
	if err := os.MkdirAll("res", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveDomainControlConfig(dbModel.DomainControlInfo{
		Blacklist: "proxy.example\n",
		Blocklist: "blocked.example\n",
		Whitelist: "direct.example\n*.lan.example\n",
	}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join("res", "site-whitelist-custom.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "direct.example\n*.lan.example\n" {
		t.Fatalf("unexpected custom whitelist file: %q", content)
	}
	file, err := ReadFile()
	if err != nil {
		t.Fatal(err)
	}
	if file.Domain.Whitelist != "direct.example\n*.lan.example\n" {
		t.Fatalf("custom whitelist was not persisted in db: %#v", file.Domain)
	}
	if _, err := os.Stat(filepath.Join("res", "site-whitelist.txt")); !os.IsNotExist(err) {
		t.Fatalf("retired fancyss whitelist file should not be generated, stat err=%v", err)
	}
}

func TestReplaceSubscriptionNodesKeepsMissingDefault(t *testing.T) {
	initTestDatabase(t)
	profile, err := SaveSubscription(dbModel.SubscriptionProfile{Name: "test", URL: "https://example.com/sub"})
	if err != nil {
		t.Fatal(err)
	}
	first := json.RawMessage(`{"type":"trojan","tag":"old","name":"Pinned node","server":"old.example","server_port":443,"source_id":"` + profile.ID + `","enabled":true,"is_default":true}`)
	if _, _, err := ReplaceSubscriptionNodes(profile.ID, []json.RawMessage{first}); err != nil {
		t.Fatal(err)
	}
	second := json.RawMessage(`{"type":"trojan","tag":"new","name":"New node","server":"new.example","server_port":443,"source_id":"` + profile.ID + `","enabled":true}`)
	if _, _, err := ReplaceSubscriptionNodes(profile.ID, []json.RawMessage{second}); err != nil {
		t.Fatal(err)
	}
	file, err := ReadFile()
	if err != nil {
		t.Fatal(err)
	}
	var node struct {
		Tag       string `json:"tag"`
		IsDefault bool   `json:"is_default"`
		Stale     bool   `json:"subscription_stale"`
	}
	if len(file.Nodes) != 2 {
		t.Fatalf("missing default should be retained alongside refreshed nodes: %#v", file.Nodes)
	}
	var foundOld, foundNew bool
	for _, raw := range file.Nodes {
		node = struct {
			Tag       string `json:"tag"`
			IsDefault bool   `json:"is_default"`
			Stale     bool   `json:"subscription_stale"`
		}{}
		if err := json.Unmarshal(raw, &node); err != nil {
			t.Fatal(err)
		}
		switch node.Tag {
		case "old":
			foundOld = node.IsDefault && node.Stale
		case "new":
			foundNew = !node.IsDefault && !node.Stale
		}
	}
	if !foundOld || !foundNew {
		t.Fatalf("missing default retention was not applied: %#v", file.Nodes)
	}
}

func TestReplaceSubscriptionNodesMatchesByNameAndUpdatesConnection(t *testing.T) {
	initTestDatabase(t)
	profile, err := SaveSubscription(dbModel.SubscriptionProfile{Name: "test", URL: "https://example.com/sub"})
	if err != nil {
		t.Fatal(err)
	}
	old := json.RawMessage(`{"type":"trojan","tag":"old-tag","name":"Tokyo 01","node_id":"old-node","server":"old.example","server_port":443,"source_id":"` + profile.ID + `","enabled":true,"is_default":true}`)
	if _, _, err := ReplaceSubscriptionNodes(profile.ID, []json.RawMessage{old}); err != nil {
		t.Fatal(err)
	}
	refreshed := json.RawMessage(`{"type":"trojan","tag":"new-tag","name":" Tokyo 01 ","node_id":"new-node","server":"new.example","server_port":8443,"source_id":"` + profile.ID + `","enabled":true}`)
	if _, _, err := ReplaceSubscriptionNodes(profile.ID, []json.RawMessage{refreshed}); err != nil {
		t.Fatal(err)
	}
	file, err := ReadFile()
	if err != nil {
		t.Fatal(err)
	}
	var node struct {
		Tag        string `json:"tag"`
		Name       string `json:"name"`
		NodeID     string `json:"node_id"`
		Server     string `json:"server"`
		ServerPort int    `json:"server_port"`
		IsDefault  bool   `json:"is_default"`
		Stale      bool   `json:"subscription_stale"`
	}
	if len(file.Nodes) != 1 || json.Unmarshal(file.Nodes[0], &node) != nil {
		t.Fatalf("same-name refresh unexpectedly changed node count: %#v", file.Nodes)
	}
	if node.Tag != "new-tag" || node.Name != " Tokyo 01 " || node.NodeID != "new-node" || node.Server != "new.example" || node.ServerPort != 8443 || !node.IsDefault || node.Stale {
		t.Fatalf("same-name node did not inherit current selection: %#v", node)
	}
}

func TestReplaceSubscriptionNodesRetainsStablePreferences(t *testing.T) {
	initTestDatabase(t)
	profile, err := SaveSubscription(dbModel.SubscriptionProfile{Name: "test", URL: "https://example.com/sub"})
	if err != nil {
		t.Fatal(err)
	}
	old := json.RawMessage(`{"type":"vless","tag":"old-name","node_id":"node-stable","source_id":"` + profile.ID + `","enabled":false,"is_default":false}`)
	if _, _, err := ReplaceSubscriptionNodes(profile.ID, []json.RawMessage{old}); err != nil {
		t.Fatal(err)
	}
	refreshed := json.RawMessage(`{"type":"vless","tag":"renamed-by-provider","node_id":"node-stable","source_id":"` + profile.ID + `","enabled":true,"is_default":false}`)
	if _, _, err := ReplaceSubscriptionNodes(profile.ID, []json.RawMessage{refreshed}); err != nil {
		t.Fatal(err)
	}
	file, err := ReadFile()
	if err != nil {
		t.Fatal(err)
	}
	var node struct {
		Tag     string `json:"tag"`
		Enabled bool   `json:"enabled"`
	}
	if len(file.Nodes) != 1 || json.Unmarshal(file.Nodes[0], &node) != nil || node.Tag != "renamed-by-provider" || node.Enabled {
		t.Fatalf("stable node preference was not retained: %#v", file.Nodes)
	}
}
