//go:build linuxlab && windowslab && windows

package linuxlab

// TestWindowsHost verifies the Windows platform layer on THIS machine with real
// administrator rights. The production patrik-daemon (built from this tree) is
// installed as the PatrikVPN service and connects through Docker Desktop to two
// lab nodes (kernel WireGuard in Linux containers, UDP ports published on
// 127.0.0.1). It changes host state — a Windows service, a Wintun adapter, WFP
// filters, routes and DNS — and removes all of it at the end, also on failure.
//
// Run only through scripts/verify-windows-elevated.ps1 from an elevated
// PowerShell. Evidence goes to .cache/linuxlab/<run>/ (no keys or tokens).
//
// Lab caveats: the node endpoints are 127.0.0.1 (Docker port publishing), so
// the WireGuard transport itself never crosses a physical NIC; the service
// binary lives in the project folder for the duration of the run.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

const (
	winService   = "PatrikVPN"
	winDaemonURL = "http://127.0.0.1:47823"
	winAdapter   = "PatrikVPN"
)

type winHost struct {
	t   *testing.T
	l   *lab
	exe string
	dir string // daemon state directory (ProgramData\PatrikVPN)
}

// wfpCounts counts the kill-switch filters of the wireguard-windows firewall
// package (dynamic WFP session owned by the daemon process).
type wfpCounts struct {
	BlockAll int `json:"block_all"`
	BlockDNS int `json:"block_dns"`
}

func TestWindowsHost(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("run from an elevated PowerShell: scripts/verify-windows-elevated.ps1")
	}
	if out, err := exec.Command("sc.exe", "query", winService).CombinedOutput(); err == nil {
		t.Fatalf("a %s service already exists (installed product?) — uninstall it first:\n%s", winService, out)
	}
	l := newLab(t)
	l.publishWG = true
	w := &winHost{t: t, l: l, dir: filepath.Join(os.Getenv("ProgramData"), "PatrikVPN")}
	if c := w.wfp(); c.BlockAll > 0 {
		t.Fatalf("another WireGuard-style kill switch is already active (%+v); stop WireGuard for Windows tunnels first", c)
	}
	l.startControlPlane()
	ops := l.staffToken("ops@lab.test", "infra_operator")
	n1 := l.addNode(ops, 1)
	n2 := l.addNode(ops, 2)
	w.exe = w.buildDaemon()
	t.Cleanup(w.cleanup)

	var journal strings.Builder
	note := func(format string, args ...any) {
		line := fmt.Sprintf("%s  %s", time.Now().UTC().Format("15:04:05.000"), fmt.Sprintf(format, args...))
		journal.WriteString(line + "\n")
		t.Log(line)
	}
	t.Cleanup(func() { l.evidence("windows-journal.txt", journal.String()) })
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			t.FailNow()
		}
	}

	var pub string
	var cfg1, cfg2 map[string]any
	beforeDNS := w.ps("Get-DnsClientServerAddress | Where-Object { $_.ServerAddresses } | Format-Table -AutoSize InterfaceAlias,AddressFamily,ServerAddresses | Out-String -Width 200")
	l.evidence("windows-dns-before.txt", beforeDNS)

	step("install_service", func(t *testing.T) {
		out, err := exec.Command(w.exe, "install").CombinedOutput()
		if err != nil {
			t.Fatalf("patrik-daemon install: %v\n%s", err, out)
		}
		l.waitFor("daemon API", time.Minute, func() bool {
			code, _ := w.daemon("GET", "/v1/status", nil)
			return code == 200
		})
		qc, _ := exec.Command("sc.exe", "qc", winService).CombinedOutput()
		qf, _ := exec.Command("sc.exe", "qfailure", winService).CombinedOutput()
		qs, _ := exec.Command("sc.exe", "qsidtype", winService).CombinedOutput()
		l.evidence("windows-service.txt", string(qc)+"\n"+string(qf)+"\n"+string(qs))
		if !strings.Contains(string(qs), "UNRESTRICTED") {
			t.Fatalf("service SID type must be UNRESTRICTED (the WFP rules permit the service by SID):\n%s", qs)
		}
		note("service installed and running (auto start, unrestricted SID)")
	})

	step("connect_requires_handshake", func(t *testing.T) {
		var key struct {
			PublicKey string `json:"public_key"`
		}
		w.daemonJSON("GET", "/v1/key", nil, 200, &key)
		pub = key.PublicKey
		token := l.register("windows@lab.test", "desktop")
		var dev struct {
			ID string `json:"id"`
		}
		l.apiJSON("POST", "/v1/devices", token, map[string]any{"name": "Windows lab host", "platform": "windows", "wg_public_key": pub}, 201, &dev)
		cfg1 = withEndpoint(l.config(token, dev.ID, n1.serverID), "127.0.0.1:51821")
		cfg2 = withEndpoint(l.config(token, dev.ID, n2.serverID), "127.0.0.1:51822")
		code, body := w.daemon("POST", "/v1/connect", map[string]any{
			"candidates": []any{map[string]any{"config": cfg1}, map[string]any{"config": cfg2}},
			"settings": map[string]any{"kill_switch": true, "allow_lan": false, "dns_mode": "tunnel_strict",
				"block_ipv6_leaks": true, "auto_reconnect": true},
		})
		l.evidence("windows-connect-response.json", string(body))
		if code != 200 {
			t.Fatalf("connect: %d %s", code, body)
		}
		st := w.status()
		if st.State != "connected" {
			t.Fatalf("not connected: %+v", st)
		}
		hs := l.nodeHandshake(n1, pub)
		if hs.IsZero() {
			t.Fatal("connected without a handshake on the node")
		}
		note("connected via node 1; node handshake at %s", hs.UTC().Format(time.RFC3339))
	})

	step("kill_switch_filters_and_routes", func(t *testing.T) {
		c := w.wfp()
		if c.BlockAll < 1 || c.BlockDNS < 1 {
			t.Fatalf("expected block-all and block-DNS WFP filters, got %+v", c)
		}
		route4 := strings.TrimSpace(w.ps("(Find-NetRoute -RemoteIPAddress 1.1.1.1 | Where-Object { $_.InterfaceAlias } | Select-Object -First 1).InterfaceAlias"))
		route6 := strings.TrimSpace(w.ps("(Find-NetRoute -RemoteIPAddress 2606:4700:4700::1111 -ErrorAction SilentlyContinue | Where-Object { $_.InterfaceAlias } | Select-Object -First 1).InterfaceAlias"))
		l.evidence("windows-routes.txt", w.ps("route print")+"\n1.1.1.1 -> "+route4+"\n2606:4700:4700::1111 -> "+route6)
		if route4 != winAdapter {
			t.Fatalf("IPv4 default traffic routes via %q, want %s", route4, winAdapter)
		}
		if route6 != "" && route6 != winAdapter {
			t.Fatalf("IPv6 traffic routes via %q outside the tunnel", route6)
		}
		note("WFP filters %+v; 1.1.1.1 -> %s; IPv6 -> %q", c, route4, route6)
	})

	step("traffic_and_dns_through_tunnel", func(t *testing.T) {
		// 172.30.0.10 only exists inside Docker's lab network: reaching it
		// proves the path through the tunnel and node 1.
		body, err := httpGet("http://" + apiIP + ":8080/healthz")
		if err != nil || !strings.Contains(body, `"ok"`) {
			t.Fatalf("API not reachable through the tunnel: %v %q", err, body)
		}
		addrs, err := net.DefaultResolver.LookupHost(context.Background(), "health.patrik.internal")
		if err != nil || !contains(addrs, n1.gw4) {
			t.Fatalf("system resolver did not use the tunnel resolver: %v %v", addrs, err)
		}
		results := []string{fmt.Sprintf("health.patrik.internal via system resolver -> %v", addrs)}
		for _, server := range []string{"8.8.8.8:53", "1.1.1.1:53"} {
			if err := queryDNS(server, "example.com"); err == nil {
				t.Fatalf("DNS to %s outside the tunnel was answered (leak)", server)
			} else {
				results = append(results, fmt.Sprintf("example.com via %s -> blocked (%v)", server, err))
			}
		}
		if tcpReachable("[2606:4700:4700::1111]:443", 3*time.Second) {
			t.Fatal("IPv6 connection outside the tunnel succeeded (leak)")
		}
		results = append(results, "tcp [2606:4700:4700::1111]:443 -> no connection")
		l.evidence("windows-dns-results.txt", strings.Join(results, "\n"))
		note("API reached through the tunnel; DNS answered by the tunnel resolver; external resolvers and IPv6 blocked")
	})

	step("kill_switch_holds_during_outage_then_failover", func(t *testing.T) {
		l.mustDocker("stop", "-t", "0", "patrik-lab-node1")
		start := time.Now()
		var timeline []string
		leaked := false
		failedOver := false
		for time.Since(start) < 90*time.Second {
			st := w.status()
			c := w.wfp()
			reach := tcpReachable("1.1.1.1:443", 2*time.Second)
			timeline = append(timeline, fmt.Sprintf("+%4.1fs state=%s filters=%+v tcp 1.1.1.1:443=%v", time.Since(start).Seconds(), st.State, c, reach))
			if c.BlockAll < 1 {
				t.Errorf("kill-switch filters disappeared during the outage: %+v", c)
			}
			if reach && st.State != "connected" {
				leaked = true
			}
			if st.State == "connected" && len(st.Hops) > 0 && st.Hops[0].ServerID == n2.serverID {
				failedOver = true
				break
			}
			time.Sleep(time.Second)
		}
		l.evidence("windows-outage-timeline.txt", strings.Join(timeline, "\n"))
		if leaked {
			t.Fatal("traffic left the machine while the tunnel was down")
		}
		if !failedOver {
			t.Fatal("no fail-over to node 2 within 90 s")
		}
		if body, err := httpGet("http://" + apiIP + ":8080/healthz"); err != nil || !strings.Contains(body, `"ok"`) {
			t.Fatalf("API not reachable through node 2: %v", err)
		}
		note("node 1 stopped: filters held, nothing reached 1.1.1.1 while down; failed over to node 2 after %s", time.Since(start).Round(time.Second))
	})

	step("crash_recovery_window", func(t *testing.T) {
		// WFP filters of the wireguard-windows firewall live in a dynamic
		// session that ends with the process. Measure the fail-open window
		// between the crash and Recover() re-applying them.
		if out, err := exec.Command("taskkill.exe", "/F", "/IM", "patrik-daemon.exe").CombinedOutput(); err != nil {
			t.Fatalf("taskkill: %v\n%s", err, out)
		}
		killed := time.Now()
		var gone, back time.Time
		probes, leaks := 0, 0
		var trace []string
		for time.Since(killed) < 20*time.Second {
			c := w.wfp()
			now := time.Now()
			if c.BlockAll == 0 && gone.IsZero() {
				gone = now
			}
			if c.BlockAll > 0 && !gone.IsZero() && back.IsZero() {
				back = now
			}
			if !gone.IsZero() && back.IsZero() {
				probes++
				if tcpReachable("1.1.1.1:443", 300*time.Millisecond) {
					leaks++
				}
			}
			trace = append(trace, fmt.Sprintf("+%5.2fs filters=%+v", now.Sub(killed).Seconds(), c))
			if !back.IsZero() || (gone.IsZero() && time.Since(killed) > 5*time.Second) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		window := "never observed without filters"
		if !gone.IsZero() {
			if back.IsZero() {
				l.evidence("windows-crash-trace.txt", strings.Join(trace, "\n"))
				t.Fatal("kill-switch filters did not come back within 20 s of the crash")
			}
			window = fmt.Sprintf("%s without filters (from first sample without to first sample with them)", back.Sub(gone).Round(10*time.Millisecond))
		}
		trace = append(trace, fmt.Sprintf("fail-open window: %s; TCP probes to 1.1.1.1:443 during it: %d, succeeded: %d", window, probes, leaks))
		l.evidence("windows-crash-trace.txt", strings.Join(trace, "\n"))
		l.waitFor("daemon API after the crash", time.Minute, func() bool {
			code, _ := w.daemon("GET", "/v1/status", nil)
			return code == 200
		})
		l.waitFor("reconnected after the crash", 90*time.Second, func() bool { return w.status().State == "connected" })
		note("daemon killed: %s; %d/%d probes leaked; service restarted and reconnected", window, leaks, probes)
		if leaks > 0 {
			t.Errorf("%d of %d connections escaped during the crash window (documented limitation of dynamic WFP sessions)", leaks, probes)
		}
	})

	step("disconnect_cleans_up", func(t *testing.T) {
		w.daemonJSON("POST", "/v1/disconnect", nil, 200, nil)
		if st := w.status(); st.State != "disconnected" {
			t.Fatalf("state after disconnect: %+v", st)
		}
		time.Sleep(2 * time.Second)
		if c := w.wfp(); c.BlockAll != 0 || c.BlockDNS != 0 {
			t.Fatalf("WFP filters left after disconnect: %+v", c)
		}
		if _, err := net.InterfaceByName(winAdapter); err == nil {
			t.Fatal("the PatrikVPN adapter is still present")
		}
		route4 := strings.TrimSpace(w.ps("(Find-NetRoute -RemoteIPAddress 1.1.1.1 | Where-Object { $_.InterfaceAlias } | Select-Object -First 1).InterfaceAlias"))
		if route4 == winAdapter {
			t.Fatal("routes still point into the tunnel")
		}
		afterDNS := w.ps("Get-DnsClientServerAddress | Where-Object { $_.ServerAddresses } | Format-Table -AutoSize InterfaceAlias,AddressFamily,ServerAddresses | Out-String -Width 200")
		l.evidence("windows-dns-after.txt", afterDNS)
		if strings.TrimSpace(afterDNS) != strings.TrimSpace(beforeDNS) {
			t.Errorf("DNS server configuration differs from before the test (see windows-dns-before/after.txt)")
		}
		note("disconnected: no WFP filters, no adapter, routes and DNS restored")
	})

	step("uninstall_service", func(t *testing.T) {
		if out, err := exec.Command(w.exe, "uninstall").CombinedOutput(); err != nil {
			t.Fatalf("patrik-daemon uninstall: %v\n%s", err, out)
		}
		if out, err := exec.Command("sc.exe", "query", winService).CombinedOutput(); err == nil {
			t.Fatalf("service still registered:\n%s", out)
		}
		w.exe = "" // nothing left for cleanup
		note("service removed")
	})
}

// buildDaemon builds patrik-daemon.exe from this tree next to the signed
// wintun.dll shipped with the desktop app.
func (w *winHost) buildDaemon() string {
	dir := filepath.Join(w.l.root, ".cache", "winlab", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	exe := filepath.Join(dir, "patrik-daemon.exe")
	cmd := exec.Command("go", "build", "-trimpath", "-o", exe, "./networking/cmd/patrik-daemon")
	cmd.Dir = w.l.root
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("build daemon: %v\n%s", err, out)
	}
	dll, err := os.ReadFile(filepath.Join(w.l.root, "apps", "desktop", "src-tauri", "binaries", "wintun.dll"))
	if err != nil {
		w.t.Fatalf("wintun.dll (official signed build) expected in apps/desktop/src-tauri/binaries: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wintun.dll"), dll, 0o644); err != nil {
		w.t.Fatal(err)
	}
	return exe
}

// cleanup removes everything the test installed, even after a failure.
func (w *winHost) cleanup() {
	if w.exe != "" {
		_, _ = w.daemon("POST", "/v1/disconnect", nil)
		if out, err := exec.Command(w.exe, "uninstall").CombinedOutput(); err != nil {
			w.t.Logf("cleanup: uninstall: %v %s", err, out)
		}
	}
	if c := w.wfp(); c.BlockAll > 0 {
		w.t.Errorf("cleanup: WFP kill-switch filters still present: %+v", c)
	}
}

func (w *winHost) token() string {
	b, err := os.ReadFile(filepath.Join(w.dir, "ipc-token"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (w *winHost) daemon(method, path string, body any) (int, []byte) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, winDaemonURL+path, r)
	req.Header.Set("Authorization", "Bearer "+w.token())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 120 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func (w *winHost) daemonJSON(method, path string, body any, want int, out any) {
	w.t.Helper()
	code, b := w.daemon(method, path, body)
	if code != want {
		w.t.Fatalf("daemon %s %s: %d %s", method, path, code, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *winHost) status() status {
	var st status
	code, b := w.daemon("GET", "/v1/status", nil)
	if code == 200 {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// wfp counts the block filters of the wireguard-windows firewall in the
// current WFP state (netsh needs elevation).
func (w *winHost) wfp() wfpCounts {
	f := filepath.Join(os.TempDir(), fmt.Sprintf("patrik-wfp-%d.xml", time.Now().UnixNano()))
	defer os.Remove(f)
	if out, err := exec.Command("netsh", "wfp", "show", "filters", "file="+f).CombinedOutput(); err != nil {
		w.t.Fatalf("netsh wfp show filters: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(f)
	if err != nil {
		w.t.Fatal(err)
	}
	text := decodeText(raw)
	return wfpCounts{
		BlockAll: strings.Count(text, "Block all outbound (IPv4)"),
		BlockDNS: strings.Count(text, "Block DNS outbound (IPv4)"),
	}
}

func (w *winHost) ps(script string) string {
	out, _ := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	return string(out)
}

// withEndpoint returns a copy of cfg pointing at the published node port.
func withEndpoint(cfg map[string]any, endpoint string) map[string]any {
	c := cloneConfig(cfg)
	c["endpoint"] = endpoint
	return c
}

func httpGet(url string) (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return string(b), err
}

func tcpReachable(addr string, timeout time.Duration) bool {
	c, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// queryDNS sends one query straight to server, bypassing the system resolver.
func queryDNS(server, name string) error {
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 3 * time.Second}
		return d.DialContext(ctx, "udp", server)
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	addrs, err := r.LookupHost(ctx, name)
	if err == nil && len(addrs) == 0 {
		return errors.New("empty answer")
	}
	return err
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// decodeText handles the UTF-16 files some Windows tools write.
func decodeText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}
