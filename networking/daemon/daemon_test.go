package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/patrikvpn/patrik-vpn/networking/engine"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
)

var loopback = netip.MustParseAddr("127.0.0.1")

type loopbackNetstack struct{ platform.Netstack }

func (loopbackNetstack) Bind() conn.Bind { return wireguard.NewAddrBind(loopback) }

func call(t *testing.T, srv *httptest.Server, token, method, path string, body any, headers ...string) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestDaemonAPI(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := New(dir, loopbackNetstack{}, log, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteToken(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(d.Handler("127.0.0.1:0"))
	defer srv.Close()

	if code, _ := call(t, srv, "", "GET", "/v1/status", nil); code != 401 {
		t.Fatalf("missing token: %d", code)
	}
	if code, _ := call(t, srv, "wrong", "GET", "/v1/status", nil); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	if code, _ := call(t, srv, d.Token, "GET", "/v1/status", nil, "Origin", "https://evil.example"); code != 403 {
		t.Fatalf("browser origin must be rejected: %d", code)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/v1/status", nil)
	req.Host = "evil.example:47823" // DNS rebinding
	req.Header.Set("Authorization", "Bearer "+d.Token)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Fatalf("rebinding host must be rejected: %v %v", res.StatusCode, err)
	}

	code, keyResp := call(t, srv, d.Token, "GET", "/v1/key", nil)
	if code != 200 {
		t.Fatal(code)
	}
	pubStr := keyResp["public_key"].(string)
	priv, _ := d.Keys.Private()
	raw, _ := os.ReadFile(filepath.Join(dir, "device-key.json"))
	if runtime.GOOS == "windows" && bytes.Contains(raw, []byte(priv.String())) {
		t.Fatal("private key stored in plaintext on Windows (DPAPI expected)")
	}
	if strings.Contains(pubStr, priv.String()) {
		t.Fatal("private key leaked through the API")
	}

	// A WireGuard "server" built directly with wireguard-go.
	serverKey, _ := wgkeys.GeneratePrivate()
	tunDev, _, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.80.0.1")}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	server := wireguard.New(tunDev, wireguard.NewAddrBind(loopback), log, "server")
	defer server.Close()
	port := 0
	clientPub, _ := wgkeys.Parse(pubStr)
	if err := server.Configure(wireguard.Config{PrivateKey: &serverKey, ListenPort: &port, Peers: []wireguard.PeerConfig{
		{PublicKey: clientPub, AllowedIPs: []netip.Prefix{netip.MustParsePrefix("10.80.0.2/32")}}}}); err != nil {
		t.Fatal(err)
	}
	if err := server.Up(); err != nil {
		t.Fatal(err)
	}
	listenPort := serverPort(t, server)
	cfg := vpnconfig.TunnelConfig{ServerName: "Lab", Protocol: "wireguard",
		Interface: vpnconfig.Interface{Addresses: []string{"10.80.0.2/32"}, MTU: 1380},
		Peer: vpnconfig.Peer{PublicKey: serverKey.Public().String(), Endpoint: netip.AddrPortFrom(loopback, uint16(listenPort)).String(),
			AllowedIPs: []string{"0.0.0.0/0"}, PersistentKeepalive: 25}}

	code, out := call(t, srv, d.Token, "POST", "/v1/connect", engine.ConnectRequest{Candidates: []engine.Candidate{{Config: cfg}}})
	if code != 200 || out["state"] != "connected" {
		t.Fatalf("connect: %d %v", code, out)
	}
	code, out = call(t, srv, d.Token, "POST", "/v1/connect", engine.ConnectRequest{Candidates: []engine.Candidate{{Config: cfg}},
		Settings: engine.Settings{KillSwitch: true}})
	if code != 422 || out["error"].(map[string]any)["code"] != "unsupported_feature" {
		t.Fatalf("kill switch on netstack must be refused: %d %v", code, out)
	}
	if code, out = call(t, srv, d.Token, "POST", "/v1/disconnect", nil); code != 200 || out["state"] != "disconnected" {
		t.Fatalf("disconnect: %d %v", code, out)
	}

	// Key rotation is two-phase.
	_, rot := call(t, srv, d.Token, "POST", "/v1/key/rotate", nil)
	pending := rot["pending_public_key"].(string)
	if _, k := call(t, srv, d.Token, "GET", "/v1/key", nil); k["public_key"] != pubStr {
		t.Fatal("pending key must not be active before commit")
	}
	if _, k := call(t, srv, d.Token, "POST", "/v1/key/commit", nil); k["public_key"] != pending {
		t.Fatal("commit did not activate the pending key")
	}
	if code, _ := call(t, srv, d.Token, "POST", "/v1/key/commit", nil); code != 409 {
		t.Fatal("double commit must fail")
	}
	if code, _ := call(t, srv, d.Token, "PUT", "/v1/settings", Settings{AlwaysRequireVPN: true}); code != 422 {
		t.Fatal("always-require-VPN needs a kill-switch capable platform")
	}
	if code, caps := call(t, srv, d.Token, "GET", "/v1/capabilities", nil); code != 200 || caps["system_wide"] != false {
		t.Fatalf("netstack must report system_wide=false: %v", caps)
	}
	// Keys survive a restart.
	d2, err := New(dir, loopbackNetstack{}, log, "")
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := d2.Keys.Public(); p.String() != pending {
		t.Fatal("device key not persisted")
	}
}

func serverPort(t *testing.T, d *wireguard.Device) int {
	t.Helper()
	p, err := d.ListenPort()
	if err != nil {
		t.Fatal(err)
	}
	return p
}
