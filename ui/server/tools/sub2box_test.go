package tools

import (
	"encoding/base64"
	"net"
	"strings"
	"testing"
)

func TestSubscriptionRequestURLNegotiatesSSIDAnyTLS(t *testing.T) {
	const base = "https://get.ssidwork.com/api/v1/message?token=test%2Btoken&name=SS-ID"
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"implicit SS-ID protocol", base, base + "&flag=anytls"},
		{"explicit SS", base + "&flag=ss", base + "&flag=ss"},
		{"explicit AnyTLS", base + "&flag=anytls", base + "&flag=anytls"},
		{"explicit empty flag", base + "&flag=", base + "&flag="},
		{"other provider", "https://example.com/api/v1/message?token=test", "https://example.com/api/v1/message?token=test"},
		{"lookalike hostname", "https://get.ssidwork.com.example.com/api/v1/message", "https://get.ssidwork.com.example.com/api/v1/message"},
		{"other endpoint", "https://get.ssidwork.com/other?token=test", "https://get.ssidwork.com/other?token=test"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := subscriptionRequestURL(test.input); got != test.want {
				t.Fatalf("request URL = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseSSIDAnyTLSCredentials(t *testing.T) {
	node := parseAnyTLS("anytls://test%2Bpassword%3Avalue@198.51.100.10:443?sni=edge.example.com#SS-ID")
	if node == nil || node["type"] != "anytls" || node["password"] != "test+password:value" {
		t.Fatalf("AnyTLS credentials or protocol were not preserved: %#v", node)
	}
	tls, ok := node["tls"].(map[string]any)
	if !ok || tls["enabled"] != true || tls["server_name"] != "edge.example.com" || tls["insecure"] != false {
		t.Fatalf("unexpected AnyTLS TLS config: %#v", node["tls"])
	}
}

func TestSingboxInboundsSeparateAddressFamilies(t *testing.T) {
	inbounds := singboxInbounds()
	if len(inbounds) != 6 {
		t.Fatalf("expected IPv6 plus IPv4 inbounds, got %d: %#v", len(inbounds), inbounds)
	}
	if inbounds[0]["listen"] != "0.0.0.0" || inbounds[0]["listen_port"] != 65101 {
		t.Fatalf("unexpected IPv4 SOCKS inbound: %#v", inbounds[0])
	}
	if inbounds[4]["listen"] != "::" || inbounds[4]["listen_port"] != 65112 {
		t.Fatalf("unexpected IPv6 TPROXY inbound: %#v", inbounds[4])
	}
}

func TestNodeDomainUsesDynamicDirectDNS(t *testing.T) {
	node := map[string]any{"type": "anytls", "tag": "test", "server": "node.example.com", "server_port": 443, "domain_resolver": map[string]any{"server": "hosts-dns"}}
	config, err := buildSingboxConfig([]map[string]any{node})
	if err != nil {
		t.Fatal(err)
	}
	resolver := node["domain_resolver"].(map[string]any)
	if resolver["server"] != "bootstrap-dns" || resolver["strategy"] != "prefer_ipv4" {
		t.Fatalf("unexpected resolver: %#v", resolver)
	}
	dns := config["dns"].(map[string]any)["servers"].([]any)[0].(map[string]any)
	if dns["type"] != "udp" || dns["detour"] != nil || dns["server"] != "223.5.5.5" {
		t.Fatalf("unexpected bootstrap DNS: %#v", dns)
	}
}

func TestPreferredBootstrapIPPrefersIPv4(t *testing.T) {
	ips := []net.IP{
		net.ParseIP("2001:db8::10"),
		net.ParseIP("198.51.100.10"),
	}
	if got := preferredBootstrapIP(ips); got != "198.51.100.10" {
		t.Fatalf("expected public IPv4 bootstrap address, got %q", got)
	}
	if got := preferredBootstrapIP([]net.IP{net.ParseIP("2001:db8::11")}); got != "2001:db8::11" {
		t.Fatalf("expected IPv6 fallback for IPv6-only node, got %q", got)
	}
}

func TestParseHysteria2URI(t *testing.T) {
	node := parseHysteria2("hysteria2://secret@198.51.100.1:8443?sni=edge.example.com&insecure=1&obfs=salamander&obfs-password=obfs&up=1Gbps&down=100Mbps&alpn=h3,h2#edge%20hy2")
	if node == nil {
		t.Fatal("expected Hysteria2 node")
	}
	if node["type"] != "hysteria2" || node["tag"] != "edge hy2" || node["server_port"] != 8443 {
		t.Fatalf("unexpected node identity: %#v", node)
	}
	if node["up_mbps"] != 1000 || node["down_mbps"] != 100 {
		t.Fatalf("unexpected bandwidth values: %#v", node)
	}
	tls, ok := node["tls"].(map[string]any)
	if !ok || tls["server_name"] != "edge.example.com" || tls["insecure"] != true {
		t.Fatalf("unexpected TLS config: %#v", node["tls"])
	}
	if _, ok := node["obfs"].(map[string]any); !ok {
		t.Fatalf("expected obfs config: %#v", node["obfs"])
	}
}

func TestParseClashHysteria2(t *testing.T) {
	content := `proxies:
  - name: hy2
    type: hysteria2
    server: 198.51.100.2
    port: 443
    password: secret
    sni: edge.example.com
    obfs: salamander
    obfs-password: obfs
    skip-cert-verify: true
    alpn: [h3, h2]
`
	nodes := parseClashYAML(content)
	if len(nodes) != 1 || nodes[0]["type"] != "hysteria2" {
		t.Fatalf("unexpected Clash conversion: %#v", nodes)
	}
	if tls, ok := nodes[0]["tls"].(map[string]any); !ok || tls["insecure"] != true {
		t.Fatalf("unexpected Clash TLS conversion: %#v", nodes[0]["tls"])
	}
}

func TestParseClashYAMLWithLeadingConfig(t *testing.T) {
	content := `port: 7890
mode: rule
dns:
  enable: true
proxies:
  - name: edge
    type: anytls
    server: 198.51.100.10
    port: 443
    password: secret
    sni: edge.example.com
`
	if !looksLikeClashYAML(content) {
		t.Fatal("expected full Clash config to be detected")
	}
	nodes := parseClashYAML(content)
	if len(nodes) != 1 || nodes[0]["type"] != "anytls" {
		t.Fatalf("unexpected Clash conversion: %#v", nodes)
	}
}

func TestSubscriptionPayloadCandidatesJSONAndBase64(t *testing.T) {
	plain := "STATUS=OK\r\nanytls://secret@198.51.100.11:443?sni=edge.example.com#edge"
	encoded := base64.StdEncoding.EncodeToString([]byte(plain))
	content := `{"code":0,"data":"` + encoded + `"}`
	candidates := subscriptionPayloadCandidates(content)
	var nodes []map[string]any
	for _, candidate := range candidates {
		if decoded, ok := decodeBase64Text(candidate); ok {
			nodes = parseSubscriptionURIs(decoded)
		} else {
			nodes = parseSubscriptionURIs(candidate)
		}
		if len(nodes) > 0 {
			break
		}
	}
	if len(nodes) != 1 || nodes[0]["type"] != "anytls" {
		t.Fatalf("expected one AnyTLS node, candidates=%#v nodes=%#v", candidates, nodes)
	}
}

func TestParseSubscriptionURIsSkipsStatusMetadata(t *testing.T) {
	content := "STATUS=OK\nexpires=2099-01-01\nanytls://secret@198.51.100.12:443#edge\n"
	nodes := parseSubscriptionURIs(content)
	if len(nodes) != 1 || nodes[0]["tag"] != "edge" {
		t.Fatalf("unexpected URI parsing: %#v", nodes)
	}
}

func TestParseVLessGRPCServiceNameAndTLSOptions(t *testing.T) {
	node := parseVLess("vless://123e4567-e89b-12d3-a456-426614174000@198.51.100.20:443?security=tls&sni=edge.example.com&type=grpc&serviceName=svc&fp=firefox&alpn=h2,http%2F1.1#grpc")
	if node == nil {
		t.Fatal("expected VLESS node")
	}
	transport, ok := node["transport"].(map[string]any)
	if !ok || transport["type"] != "grpc" || transport["service_name"] != "svc" {
		t.Fatalf("unexpected gRPC transport: %#v", node["transport"])
	}
	tls, ok := node["tls"].(map[string]any)
	if !ok {
		t.Fatalf("expected TLS options: %#v", node["tls"])
	}
	if tls["alpn"] == nil || tls["utls"] == nil {
		t.Fatalf("expected ALPN and uTLS options: %#v", tls)
	}
}

func TestParseVLessRejectsUnknownTransportAndBadUUID(t *testing.T) {
	if node := parseVLess("vless://not-a-uuid@198.51.100.21:443?type=mKCP"); node != nil {
		t.Fatalf("expected invalid VLESS to be rejected: %#v", node)
	}
	if node := parseVLess("vless://123e4567-e89b-12d3-a456-426614174000@198.51.100.21:443?type=mKCP"); node != nil {
		t.Fatalf("expected unsupported transport to be rejected: %#v", node)
	}
}

func TestParseTUICURI(t *testing.T) {
	node := parseTUIC("tuic://123e4567-e89b-12d3-a456-426614174000:secret@198.51.100.22:443?congestion_control=bbr&udp_relay_mode=quic&sni=edge.example.com#edge")
	if node == nil || node["type"] != "tuic" || node["congestion_control"] != "bbr" || node["udp_relay_mode"] != "quic" {
		t.Fatalf("unexpected TUIC node: %#v", node)
	}
}

func TestSubscriptionPayloadCandidateLimitsAndRedaction(t *testing.T) {
	if candidates := subscriptionPayloadCandidates(strings.Repeat("A", maxSubscriptionPayloadBytes+1)); len(candidates) != 0 {
		t.Fatalf("expected oversized payload to be rejected")
	}
	redacted := safeURIForLog("vless://user:password@example.com:443?token=secret#name")
	if strings.Contains(redacted, "password") || strings.Contains(redacted, "secret") || strings.Contains(redacted, "name") {
		t.Fatalf("URI log summary leaked credentials: %s", redacted)
	}
}
