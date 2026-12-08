package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"merlin-box-ui/model/resp"
)

func setupMonitorTestPaths(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	origNetDev := procNetDevPath
	origNetRoute := procNetRoutePath
	origNetTCP6 := procNetTCP6Path
	origConntrack := procConntrackPaths
	origLeases := dhcpLeasesPath
	origMeminfo := procMeminfoPath
	origProcRoot := procRootPath
	origSingboxPID := singboxPIDPath
	origSmartdnsPID := smartdnsPIDPath
	origWebuiPID := webuiPIDPath

	procNetDevPath = filepath.Join(dir, "net_dev")
	procNetRoutePath = filepath.Join(dir, "net_route")
	procNetTCP6Path = filepath.Join(dir, "net_tcp6")
	procConntrackPaths = []string{filepath.Join(dir, "nf_conntrack")}
	dhcpLeasesPath = filepath.Join(dir, "dnsmasq.leases")
	procMeminfoPath = filepath.Join(dir, "meminfo")
	procRootPath = filepath.Join(dir, "proc")
	singboxPIDPath = filepath.Join(dir, "singbox.pid")
	smartdnsPIDPath = filepath.Join(dir, "smartdns.pid")
	webuiPIDPath = filepath.Join(dir, "webui.pid")

	resetMonitorStates()
	t.Cleanup(func() {
		procNetDevPath = origNetDev
		procNetRoutePath = origNetRoute
		procNetTCP6Path = origNetTCP6
		procConntrackPaths = origConntrack
		dhcpLeasesPath = origLeases
		procMeminfoPath = origMeminfo
		procRootPath = origProcRoot
		singboxPIDPath = origSingboxPID
		smartdnsPIDPath = origSmartdnsPID
		webuiPIDPath = origWebuiPID
		resetMonitorStates()
	})
	return dir
}

func resetMonitorStates() {
	trafficState.Lock()
	trafficState.previous = trafficSample{}
	trafficState.resetAt = time.Time{}
	trafficState.baseline = nil
	trafficState.Unlock()

	conntrackState.Lock()
	conntrackState.lastAt = time.Time{}
	conntrackState.prevConns = nil
	conntrackState.deviceTotals = nil
	conntrackState.Unlock()
}

func TestGetTrafficStatsPrimaryInterfaceNoDoubleCount(t *testing.T) {
	setupMonitorTestPaths(t)

	netDev := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  ppp0: 100000 100 0 0 0 0 0 0 50000 80 0 0 0 0 0 0
  eth1: 102000 100 0 0 0 0 0 0 51000 80 0 0 0 0 0 0
   br0: 98000 100 0 0 0 0 0 0 49000 80 0 0 0 0 0 0
  lan5: 97000 100 0 0 0 0 0 0 48000 80 0 0 0 0 0 0
  imq0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0
`
	route := `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
ppp0	00000000	0101A8C0	0001	0	0	0	00000000	0	0	0
br0	0032A8C0	00000000	0001	0	0	0	00FFFFFF	0	0	0
`
	if err := os.WriteFile(procNetDevPath, []byte(netDev), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(procNetRoutePath, []byte(route), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/traffic_stats", nil)
	rec := httptest.NewRecorder()
	GetTrafficStats(rec, req)

	var envelope struct {
		Code int                       `json:"code"`
		Data resp.TrafficStatsResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != 0 || !envelope.Data.Available {
		t.Fatalf("unexpected response: %+v", envelope)
	}
	if envelope.Data.PrimaryInterface != "ppp0" {
		t.Fatalf("expected primary interface ppp0, got %q", envelope.Data.PrimaryInterface)
	}
	if envelope.Data.RxBytes != 100000 || envelope.Data.TxBytes != 50000 {
		t.Fatalf("expected primary bytes 100000/50000 without double-counting, got %d/%d", envelope.Data.RxBytes, envelope.Data.TxBytes)
	}

	var foundIMQ bool
	for _, iface := range envelope.Data.Interfaces {
		if iface.Name == "imq0" {
			foundIMQ = true
			if !iface.Idle || iface.Role != "virtual" {
				t.Fatalf("expected imq0 idle=true role=virtual, got %+v", iface)
			}
		}
	}
	if !foundIMQ {
		t.Fatal("expected imq0 in interfaces list")
	}
}

func TestConntrackDeviceTrafficWithAccounting(t *testing.T) {
	setupMonitorTestPaths(t)

	leases := `1796715000 d8:43:ae:28:71:00 192.168.50.11 Caius-PC *
1796715000 ce:72:15:3e:7f:fb 192.168.50.63 Mac *
1796715000 ea:f9:4f:c1:d2:ea 192.168.50.103 * *
`
	if err := os.WriteFile(dhcpLeasesPath, []byte(leases), 0o644); err != nil {
		t.Fatal(err)
	}

	conntrack1 := `ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.11 dst=142.250.72.14 sport=54321 dport=443 packets=10 bytes=1000 src=142.250.72.14 dst=192.168.50.1 sport=65103 dport=54321 packets=12 bytes=5000 [ASSURED] mark=0 zone=0 use=2
ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.11 dst=192.168.50.1 sport=54322 dport=65101 packets=5 bytes=400 src=192.168.50.1 dst=192.168.50.11 sport=65101 dport=54322 packets=6 bytes=2000 [ASSURED] mark=0 zone=0 use=2
ipv4     2 udp      17 179 ASSURED src=192.168.50.63 dst=1.1.1.1 sport=40000 dport=443 packets=3 bytes=300 src=1.1.1.1 dst=192.168.50.63 sport=443 dport=40000 packets=4 bytes=900 mark=168 zone=0 use=2
ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.103 dst=114.114.114.114 sport=50001 dport=443 packets=2 bytes=200 src=114.114.114.114 dst=100.69.110.99 sport=443 dport=50001 packets=2 bytes=600 [ASSURED] mark=0 zone=0 use=2
ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.103 dst=192.168.50.231 sport=50002 dport=445 packets=100 bytes=90000 src=192.168.50.231 dst=192.168.50.103 sport=445 dport=50002 packets=100 bytes=90000 [ASSURED] mark=0 zone=0 use=2
`
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack1), 0o644); err != nil {
		t.Fatal(err)
	}

	t0 := time.Unix(1700000000, 0)
	devices1, avail1, acct1, _ := collectDeviceTraffic(t0)
	if !avail1 || !acct1 {
		t.Fatalf("expected available=true accounting=true, got avail=%v acct=%v", avail1, acct1)
	}
	if len(devices1) != 3 {
		t.Fatalf("expected 3 devices, got %d (%+v)", len(devices1), devices1)
	}

	conntrack2 := `ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.11 dst=142.250.72.14 sport=54321 dport=443 packets=15 bytes=3000 src=142.250.72.14 dst=192.168.50.1 sport=65103 dport=54321 packets=22 bytes=15000 [ASSURED] mark=0 zone=0 use=2
ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.11 dst=192.168.50.1 sport=54322 dport=65101 packets=7 bytes=1400 src=192.168.50.1 dst=192.168.50.11 sport=65101 dport=54322 packets=10 bytes=6000 [ASSURED] mark=0 zone=0 use=2
ipv4     2 udp      17 179 ASSURED src=192.168.50.63 dst=1.1.1.1 sport=40000 dport=443 packets=5 bytes=800 src=1.1.1.1 dst=192.168.50.63 sport=443 dport=40000 packets=7 bytes=2900 mark=168 zone=0 use=2
ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.103 dst=114.114.114.114 sport=50001 dport=443 packets=4 bytes=700 src=114.114.114.114 dst=100.69.110.99 sport=443 dport=50001 packets=4 bytes=1600 [ASSURED] mark=0 zone=0 use=2
ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.103 dst=192.168.50.231 sport=50002 dport=445 packets=200 bytes=180000 src=192.168.50.231 dst=192.168.50.103 sport=445 dport=50002 packets=200 bytes=180000 [ASSURED] mark=0 zone=0 use=2
`
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack2), 0o644); err != nil {
		t.Fatal(err)
	}

	t1 := t0.Add(2 * time.Second)
	devices2, avail2, acct2, _ := collectDeviceTraffic(t1)
	if !avail2 || !acct2 {
		t.Fatalf("expected available=true accounting=true, got avail=%v acct=%v", avail2, acct2)
	}

	byIP := map[string]resp.TrafficDeviceResponse{}
	for _, d := range devices2 {
		byIP[d.IP] = d
	}

	pc := byIP["192.168.50.11"]
	if pc.Name != "Caius-PC" || pc.MAC != "d8:43:ae:28:71:00" || pc.ProxyConns != 2 || pc.DirectConns != 0 {
		t.Fatalf("unexpected PC device summary: %+v", pc)
	}
	if pc.ProxyTxBytes != 3000 || pc.ProxyRxBytes != 14000 {
		t.Fatalf("expected PC proxy bytes 3000/14000, got %d/%d", pc.ProxyTxBytes, pc.ProxyRxBytes)
	}
	if pc.ProxyTxRate != 1500 || pc.ProxyRxRate != 7000 {
		t.Fatalf("expected PC proxy rates 1500/7000, got %.1f/%.1f", pc.ProxyTxRate, pc.ProxyRxRate)
	}

	mac := byIP["192.168.50.63"]
	if mac.ProxyConns != 1 || mac.ProxyRxBytes != 2000 || mac.ProxyTxBytes != 500 {
		t.Fatalf("unexpected Mac device summary: %+v", mac)
	}

	iphone := byIP["192.168.50.103"]
	if iphone.Name != "" || iphone.ProxyConns != 0 || iphone.DirectConns != 1 {
		t.Fatalf("expected LAN-only SMB excluded and 1 direct conn for 192.168.50.103, got %+v", iphone)
	}
	if iphone.DirectTxBytes != 500 || iphone.DirectRxBytes != 1000 {
		t.Fatalf("expected 192.168.50.103 direct bytes 500/1000, got %d/%d", iphone.DirectTxBytes, iphone.DirectRxBytes)
	}
}

func TestConntrackDeviceTrafficWithoutAccounting(t *testing.T) {
	setupMonitorTestPaths(t)

	conntrack := `ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.11 dst=142.250.72.14 sport=54321 dport=443 src=142.250.72.14 dst=192.168.50.1 sport=65103 dport=54321 [ASSURED] mark=0 zone=0 use=2
ipv4     2 tcp      6 431999 ESTABLISHED src=192.168.50.11 dst=223.5.5.5 sport=54322 dport=443 src=223.5.5.5 dst=100.69.110.99 sport=443 dport=54322 [ASSURED] mark=0 zone=0 use=2
`
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack), 0o644); err != nil {
		t.Fatal(err)
	}

	devices, avail, acct, _ := collectDeviceTraffic(time.Unix(1700000000, 0))
	if !avail || acct {
		t.Fatalf("expected available=true accounting=false, got avail=%v acct=%v", avail, acct)
	}
	if len(devices) != 1 || devices[0].ProxyConns != 1 || devices[0].DirectConns != 1 {
		t.Fatalf("unexpected devices without accounting: %+v", devices)
	}
}

func TestReadMemorySnapshot(t *testing.T) {
	dir := setupMonitorTestPaths(t)

	meminfo := `MemTotal:         492008 kB
MemFree:           23900 kB
MemAvailable:      63020 kB
Buffers:            5576 kB
Cached:            76396 kB
Shmem:             35744 kB
Slab:              73824 kB
SReclaimable:       8308 kB
SUnreclaim:        65516 kB
`
	if err := os.WriteFile(procMeminfoPath, []byte(meminfo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(singboxPIDPath, []byte("101\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(smartdnsPIDPath, []byte("102\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(webuiPIDPath, []byte("103\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	writeProc := func(pid, rss, threads string) {
		p := filepath.Join(dir, "proc", pid)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		content := "Name:\ttest\nVmRSS:\t   " + rss + " kB\nThreads:\t" + threads + "\n"
		if err := os.WriteFile(filepath.Join(p, "status"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeProc("101", "38372", "11")
	writeProc("102", "25128", "6")
	writeProc("103", "11308", "7")

	mem := readMemorySnapshot()
	if mem == nil || !mem.Available {
		t.Fatalf("expected valid memory snapshot, got %+v", mem)
	}
	if mem.Pressure != "warn" || mem.AvailableKB != 63020 || mem.TotalKB != 492008 {
		t.Fatalf("unexpected memory stats: %+v", mem)
	}
	if len(mem.Processes) != 3 || !mem.Processes[0].Alive || mem.Processes[0].RSSKB != 38372 || mem.Processes[0].Threads != 11 {
		t.Fatalf("unexpected process memory stats: %+v", mem.Processes)
	}
	if mem.Processes[1].RSSKB != 25128 || mem.Processes[2].RSSKB != 11308 {
		t.Fatalf("unexpected smartdns/webui memory stats: %+v", mem.Processes)
	}
}

func TestConntrackIPv4TProxyWithoutCTMark(t *testing.T) {
	setupMonitorTestPaths(t)

	leases := `1796715000 d8:43:ae:28:71:00 192.168.50.11 Caius-PC *
`
	if err := os.WriteFile(dhcpLeasesPath, []byte(leases), 0o644); err != nil {
		t.Fatal(err)
	}

	conntrack1 := `ipv4     2 tcp      6 2364 ESTABLISHED src=192.168.50.11 dst=140.82.113.25 sport=65520 dport=443 packets=47 bytes=6000 src=140.82.113.25 dst=192.168.50.11 sport=443 dport=65520 packets=66 bytes=10000 [ASSURED] mark=104857647 zone=0 use=2
ipv4     2 tcp      6 2374 ESTABLISHED src=192.168.50.11 dst=58.63.233.34 sport=50559 dport=443 packets=22 bytes=4000 src=58.63.233.34 dst=100.69.110.99 sport=443 dport=50559 packets=21 bytes=5000 [ASSURED] mark=47344 zone=0 use=2
ipv4     2 udp      17 29 src=192.168.50.11 dst=142.250.72.14 sport=55555 dport=443 packets=1 bytes=1200 [UNREPLIED] src=142.250.72.14 dst=192.168.50.11 sport=443 dport=55555 packets=0 bytes=0 mark=0 zone=0 use=2
`
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack1), 0o644); err != nil {
		t.Fatal(err)
	}

	t0 := time.Unix(1700000000, 0)
	if _, avail, acct, _ := collectDeviceTraffic(t0); !avail || !acct {
		t.Fatalf("expected available=true accounting=true")
	}

	conntrack2 := `ipv4     2 tcp      6 2364 ESTABLISHED src=192.168.50.11 dst=140.82.113.25 sport=65520 dport=443 packets=50 bytes=9000 src=140.82.113.25 dst=192.168.50.11 sport=443 dport=65520 packets=80 bytes=25000 [ASSURED] mark=104857647 zone=0 use=2
ipv4     2 tcp      6 2374 ESTABLISHED src=192.168.50.11 dst=58.63.233.34 sport=50559 dport=443 packets=25 bytes=5000 src=58.63.233.34 dst=100.69.110.99 sport=443 dport=50559 packets=24 bytes=8000 [ASSURED] mark=47344 zone=0 use=2
ipv4     2 udp      17 29 src=192.168.50.11 dst=142.250.72.14 sport=55555 dport=443 packets=1 bytes=1200 [UNREPLIED] src=142.250.72.14 dst=192.168.50.11 sport=443 dport=55555 packets=0 bytes=0 mark=0 zone=0 use=2
`
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack2), 0o644); err != nil {
		t.Fatal(err)
	}

	t1 := t0.Add(3 * time.Second)
	devices, avail, acct, _ := collectDeviceTraffic(t1)
	if !avail || !acct || len(devices) != 1 {
		t.Fatalf("expected 1 device with accounting, got avail=%v acct=%v len=%d", avail, acct, len(devices))
	}
	pc := devices[0]
	if pc.ProxyConns != 1 || pc.DirectConns != 1 {
		t.Fatalf("expected proxyConns=1 directConns=1 (ignoring UNREPLIED), got %+v", pc)
	}
	if pc.ProxyTxBytes != 3000 || pc.ProxyRxBytes != 15000 {
		t.Fatalf("expected proxy bytes 3000/15000, got %d/%d", pc.ProxyTxBytes, pc.ProxyRxBytes)
	}
	if pc.ProxyTxRate != 1000 || pc.ProxyRxRate != 5000 {
		t.Fatalf("expected proxy rates 1000/5000, got %.1f/%.1f", pc.ProxyTxRate, pc.ProxyRxRate)
	}
	if pc.DirectTxBytes != 1000 || pc.DirectRxBytes != 3000 {
		t.Fatalf("expected direct bytes 1000/3000, got %d/%d", pc.DirectTxBytes, pc.DirectRxBytes)
	}
}

func TestResetTrafficStatsClearsBaselineAndDeviceTotals(t *testing.T) {
	setupMonitorTestPaths(t)

	netDev1 := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  ppp0: 100000 100 0 0 0 0 0 0 50000 80 0 0 0 0 0 0
`
	route := `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
ppp0	00000000	0101A8C0	0001	0	0	0	00000000	0	0	0
`
	conntrack1 := `ipv4     2 tcp      6 2364 ESTABLISHED src=192.168.50.11 dst=140.82.113.25 sport=65520 dport=443 packets=47 bytes=6000 src=140.82.113.25 dst=192.168.50.11 sport=443 dport=65520 packets=66 bytes=10000 [ASSURED] mark=104857647 zone=0 use=2
`
	if err := os.WriteFile(procNetDevPath, []byte(netDev1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(procNetRoutePath, []byte(route), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack1), 0o644); err != nil {
		t.Fatal(err)
	}

	callGet := func() resp.TrafficStatsResponse {
		req := httptest.NewRequest(http.MethodPost, "/api/traffic_stats", nil)
		rec := httptest.NewRecorder()
		GetTrafficStats(rec, req)
		var env struct {
			Code int                       `json:"code"`
			Data resp.TrafficStatsResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Code != 0 {
			t.Fatalf("unexpected code: %d", env.Code)
		}
		return env.Data
	}

	_ = callGet()
	conntrack2 := `ipv4     2 tcp      6 2364 ESTABLISHED src=192.168.50.11 dst=140.82.113.25 sport=65520 dport=443 packets=50 bytes=9000 src=140.82.113.25 dst=192.168.50.11 sport=443 dport=65520 packets=80 bytes=25000 [ASSURED] mark=104857647 zone=0 use=2
`
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack2), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	beforeReset := callGet()
	if len(beforeReset.Devices) != 1 || beforeReset.Devices[0].ProxyRxBytes != 15000 {
		t.Fatalf("expected pre-reset proxyRx=15000, got %+v", beforeReset.Devices)
	}

	resetReq := httptest.NewRequest(http.MethodPost, "/api/traffic_stats_reset", nil)
	resetRec := httptest.NewRecorder()
	ResetTrafficStats(resetRec, resetReq)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("unexpected reset HTTP status: %d", resetRec.Code)
	}

	time.Sleep(20 * time.Millisecond)
	afterReset := callGet()
	if afterReset.ResetAt == 0 {
		t.Fatal("expected non-zero reset_at")
	}
	if afterReset.RxBytes != 0 || afterReset.TxBytes != 0 {
		t.Fatalf("expected interface bytes reset to 0, got %d/%d", afterReset.RxBytes, afterReset.TxBytes)
	}
	if len(afterReset.Devices) != 1 || afterReset.Devices[0].ProxyRxBytes != 0 || afterReset.Devices[0].ProxyTxBytes != 0 {
		t.Fatalf("expected device totals reset to 0, got %+v", afterReset.Devices)
	}

	netDev2 := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  ppp0: 104000 110 0 0 0 0 0 0 51500 85 0 0 0 0 0 0
`
	conntrack3 := `ipv4     2 tcp      6 2364 ESTABLISHED src=192.168.50.11 dst=140.82.113.25 sport=65520 dport=443 packets=55 bytes=10200 src=140.82.113.25 dst=192.168.50.11 sport=443 dport=65520 packets=88 bytes=29000 [ASSURED] mark=104857647 zone=0 use=2
`
	if err := os.WriteFile(procNetDevPath, []byte(netDev2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(procConntrackPaths[0], []byte(conntrack3), 0o644); err != nil {
		t.Fatal(err)
	}

	time.Sleep(20 * time.Millisecond)
	afterDelta := callGet()
	if afterDelta.RxBytes != 4000 || afterDelta.TxBytes != 1500 {
		t.Fatalf("expected post-reset interface delta 4000/1500, got %d/%d", afterDelta.RxBytes, afterDelta.TxBytes)
	}
	if len(afterDelta.Devices) != 1 || afterDelta.Devices[0].ProxyRxBytes != 4000 || afterDelta.Devices[0].ProxyTxBytes != 1200 {
		t.Fatalf("expected post-reset device delta 4000/1200, got %+v", afterDelta.Devices)
	}
}
