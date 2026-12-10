package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/patrikvpn/patrik-vpn/networking/engine"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
)

// labServer starts a userspace WireGuard server on loopback that accepts
// clientPub (optionally requiring psk) and returns its UDP port.
func labServer(t *testing.T, serverKey wgkeys.Key, clientPub wgkeys.Key, psk *wgkeys.Key) int {
	t.Helper()
	tunDev, _, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.90.0.1")}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := wireguard.New(tunDev, wireguard.NewAddrBind(loopback), log, "lab-server")
	t.Cleanup(server.Close)
	port := 0
	if err := server.Configure(wireguard.Config{PrivateKey: &serverKey, ListenPort: &port, Peers: []wireguard.PeerConfig{
		{PublicKey: clientPub, PresharedKey: psk, AllowedIPs: []netip.Prefix{netip.MustParsePrefix("10.90.0.2/32")}}}}); err != nil {
		t.Fatal(err)
	}
	if err := server.Up(); err != nil {
		t.Fatal(err)
	}
	return serverPort(t, server)
}

func confFile(client, server wgkeys.Key, psk *wgkeys.Key, endpoint string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nAddress = 10.90.0.2/32\nPostUp = echo never-run\n\n[Peer]\nPublicKey = %s\n",
		client, server.Public())
	if psk != nil {
		fmt.Fprintf(&b, "PresharedKey = %s\n", psk)
	}
	fmt.Fprintf(&b, "Endpoint = %s\nAllowedIPs = 0.0.0.0/0\nPersistentKeepalive = 25\n", endpoint)
	return b.String()
}

func TestImportedProfileConnectsWithRealHandshake(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := New(dir, loopbackNetstack{}, log, "")
	if err != nil {
		t.Fatal(err)
	}
	// Host names resolve through the injected resolver (no network needed).
	d.Resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "lab.example.test" {
			return []netip.Addr{netip.MustParseAddr("::1"), loopback}, nil
		}
		return nil, errors.New("no such host")
	}
	if _, err := d.WriteToken(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(d.Handler("127.0.0.1:0"))
	defer srv.Close()

	client, _ := wgkeys.GeneratePrivate()
	serverKey, _ := wgkeys.GeneratePrivate()
	psk, _ := wgkeys.GeneratePrivate()
	port := labServer(t, serverKey, client.Public(), &psk)

	conf := confFile(client, serverKey, &psk, fmt.Sprintf("lab.example.test:%d", port))
	code, out := call(t, srv, d.Token, "POST", "/v1/profiles", map[string]string{"name": "My server", "config": conf})
	if code != 201 {
		t.Fatalf("import: %d %v", code, out)
	}
	id := out["id"].(string)
	if out["has_preshared_key"] != true || out["public_key"] != client.Public().String() || out["full_tunnel"] != true {
		t.Fatalf("profile info: %v", out)
	}
	if ign := fmt.Sprint(out["ignored"]); !strings.Contains(ign, "PostUp") {
		t.Fatalf("PostUp must be reported as ignored: %v", ign)
	}

	// Secrets never leave the daemon and are not stored in plaintext on Windows.
	_, list := call(t, srv, d.Token, "GET", "/v1/profiles", nil)
	all := fmt.Sprint(list)
	if strings.Contains(all, client.String()) || strings.Contains(all, psk.String()) {
		t.Fatal("profile list leaks key material")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "profiles.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && (bytes.Contains(raw, []byte(client.String())) || bytes.Contains(raw, []byte(psk.String()))) {
		t.Fatal("profile keys stored in plaintext on Windows (DPAPI expected)")
	}

	// Connected is reported only after the WireGuard handshake (with PSK).
	code, out = call(t, srv, d.Token, "POST", "/v1/profiles/"+id+"/connect", map[string]any{"settings": map[string]any{}})
	if code != 200 || out["state"] != "connected" {
		t.Fatalf("connect: %d %v", code, out)
	}
	hops := out["hops"].([]any)
	if hop := hops[0].(map[string]any); hop["server_name"] != "My server" {
		t.Fatalf("hop: %v", hop)
	}
	if code, out = call(t, srv, d.Token, "DELETE", "/v1/profiles/"+id, nil); code != 409 {
		t.Fatalf("deleting the profile in use must be refused: %d %v", code, out)
	}
	if code, out = call(t, srv, d.Token, "POST", "/v1/disconnect", nil); code != 200 || out["state"] != "disconnected" {
		t.Fatalf("disconnect: %d %v", code, out)
	}

	// A request the engine refuses must not re-key the current profile.
	if err := d.connect(context.Background(), engine.ConnectRequest{}, nil); err == nil {
		t.Fatal("empty request must be rejected")
	}
	if k, _ := d.privateKey(); k != client {
		t.Fatal("a rejected request must not switch keys")
	}

	// The last address is remembered for when DNS is unavailable.
	d.Resolve = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("dns blocked") }
	if code, out = call(t, srv, d.Token, "POST", "/v1/profiles/"+id+"/connect", map[string]any{"settings": map[string]any{}}); code != 200 || out["state"] != "connected" {
		t.Fatalf("connect with cached address: %d %v", code, out)
	}
	call(t, srv, d.Token, "POST", "/v1/disconnect", nil)

	// Profiles survive a restart; deletion works when not connected.
	d2, err := New(dir, loopbackNetstack{}, log, "")
	if err != nil {
		t.Fatal(err)
	}
	if l, err := d2.Profiles.List(); err != nil || len(l) != 1 || l[0].Name != "My server" {
		t.Fatalf("profiles not persisted: %v %v", l, err)
	}
	if code, _ = call(t, srv, d.Token, "DELETE", "/v1/profiles/"+id, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ = call(t, srv, d.Token, "POST", "/v1/profiles/"+id+"/connect", map[string]any{"settings": map[string]any{}}); code != 404 {
		t.Fatalf("connect to deleted profile: %d", code)
	}
}

func TestImportedProfileWrongPresharedKeyNeverConnects(t *testing.T) {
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
	client, _ := wgkeys.GeneratePrivate()
	serverKey, _ := wgkeys.GeneratePrivate()
	psk, _ := wgkeys.GeneratePrivate()
	wrong, _ := wgkeys.GeneratePrivate()
	port := labServer(t, serverKey, client.Public(), &psk)
	conf := confFile(client, serverKey, &wrong, fmt.Sprintf("127.0.0.1:%d", port))
	code, out := call(t, srv, d.Token, "POST", "/v1/profiles", map[string]string{"config": conf})
	if code != 201 || out["name"] != "127.0.0.1" {
		t.Fatalf("import: %d %v", code, out)
	}
	code, out = call(t, srv, d.Token, "POST", "/v1/profiles/"+out["id"].(string)+"/connect", map[string]any{"settings": map[string]any{}})
	if code == 200 || out["error"].(map[string]any)["code"] != "handshake_timeout" {
		t.Fatalf("a wrong preshared key must fail the handshake: %d %v", code, out)
	}
	if _, st := call(t, srv, d.Token, "GET", "/v1/status", nil); st["state"] == "connected" {
		t.Fatal("must not report connected")
	}
}

func TestImportRejectsInvalidConfiguration(t *testing.T) {
	d, err := New(t.TempDir(), loopbackNetstack{}, slog.New(slog.NewTextHandler(io.Discard, nil)), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteToken(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(d.Handler("127.0.0.1:0"))
	defer srv.Close()
	code, out := call(t, srv, d.Token, "POST", "/v1/profiles", map[string]string{"config": "[Interface]\nPrivateKey = nope\n"})
	if code != 422 || out["error"].(map[string]any)["code"] != "invalid_configuration" {
		t.Fatalf("%d %v", code, out)
	}
	client, _ := wgkeys.GeneratePrivate()
	serverKey, _ := wgkeys.GeneratePrivate()
	long := strings.Repeat("x", 65)
	code, _ = call(t, srv, d.Token, "POST", "/v1/profiles", map[string]string{"name": long, "config": confFile(client, serverKey, nil, "127.0.0.1:1")})
	if code != 422 {
		t.Fatalf("over-long name accepted: %d", code)
	}
}
