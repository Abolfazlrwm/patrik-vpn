package e2e

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrikvpn/patrik-vpn/backend/internal/nodeagent"
	"github.com/patrikvpn/patrik-vpn/backend/internal/testutil"
	pdns "github.com/patrikvpn/patrik-vpn/networking/dns"
	"github.com/patrikvpn/patrik-vpn/networking/engine"
	"github.com/patrikvpn/patrik-vpn/networking/xray"
)

// TestRealTunnelLifecycle is the mission's core user journey: register,
// authenticate, add a device, list servers, request a configuration, establish
// a real WireGuard tunnel, verify traffic and DNS through it, disconnect and
// revoke the device.
func TestRealTunnelLifecycle(t *testing.T) {
	h := newHarness(t)
	n := h.startNode(nodeSpec{name: "Amsterdam", country: "NL", tier: "free", subnet4: "10.70.0.0/24", subnet6: "fd70::/64"})
	c := h.customer("journey@patrik.test")

	var servers struct {
		Servers []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"servers"`
	}
	h.must(h.api("GET", "/v1/vpn/servers", c.token, nil, &servers), 200, "servers")
	if len(servers.Servers) != 1 || servers.Servers[0].Status != "online" {
		t.Fatalf("expected one online server, got %+v", servers.Servers)
	}
	resp := h.config(c, map[string]any{"server_id": n.serverID, "protocol": "wireguard"})
	if strings.Contains(fmt.Sprint(resp), c.key.String()) {
		t.Fatal("private key must never appear in API responses")
	}

	p := &recordingPlatform{}
	eng := newEngine(p, c.key)
	if st := eng.Status(); st.State != engine.StateDisconnected {
		t.Fatalf("initial state %s", st.State)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	settings := engine.Settings{AutoReconnect: true, BlockIPv6Leaks: true, AllowLAN: false, HandshakeTimeout: 5 * time.Second}
	if err := eng.Connect(ctx, engine.ConnectRequest{Candidates: []engine.Candidate{{Config: resp.Config}}, Settings: settings}); err != nil {
		t.Fatalf("connect: %v", err)
	}
	st := eng.Status()
	if st.State != engine.StateConnected || st.LastHandshake == nil || len(st.Hops) != 1 || st.Hops[0].Transport != "udp" {
		t.Fatalf("unexpected status %+v", st)
	}

	// Traffic through the tunnel: the node sees the client's tunnel address.
	tun := p.last()
	body, err := echo(t, tun, n.gateway)
	if err != nil {
		t.Fatalf("http through tunnel: %v", err)
	}
	if !strings.HasPrefix(body, "10.70.0.2:") {
		t.Fatalf("node saw source %q, want the assigned tunnel address 10.70.0.2", body)
	}
	// DNS through the tunnel resolver, forwarded upstream by the node.
	ips, err := pdns.LookupA(ctx, pdns.Upstream{Kind: "udp", Address: net.JoinHostPort(n.gateway.String(), "53"), Dial: tun.DialContext}, "example.test")
	if err != nil || len(ips) != 1 || ips[0].String() != "192.0.2.10" {
		t.Fatalf("dns through tunnel: %v %v", ips, err)
	}

	stats := eng.Statistics()
	if stats.RxBytes == 0 || stats.TxBytes == 0 || stats.LastHandshake == nil {
		t.Fatalf("counters not moving: %+v", stats)
	}
	diag := eng.Diagnostics(ctx)
	results := map[string]string{}
	for _, c := range diag.Checks {
		results[c.ID] = c.Status
	}
	if results["handshake"] != "pass" || results["dns_tunnel"] != "pass" || results["ipv6"] != "pass" {
		t.Fatalf("diagnostics: %+v", diag.Checks)
	}

	// Usage is reported by the node (per-peer counters) and accounted per user.
	if err := n.agent.Heartbeat(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var limits struct {
		UsedBytes int64 `json:"used_bytes"`
	}
	h.must(h.api("GET", "/v1/vpn/limits", c.token, nil, &limits), 200, "limits")
	if limits.UsedBytes <= 0 {
		t.Fatal("node-reported usage not accounted")
	}

	// Disconnect: state and connectivity.
	if err := eng.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if st := eng.Status(); st.State != engine.StateDisconnected {
		t.Fatalf("state after disconnect %s", st.State)
	}
	if _, err := echo(t, tun, n.gateway); err == nil {
		t.Fatal("traffic still flows after disconnect")
	}

	// Revoke the device: the node drops the peer and new handshakes fail.
	h.must(h.api("DELETE", "/v1/devices/"+c.deviceID, c.token, nil, nil), 204, "revoke")
	waitFor(t, 10*time.Second, "node to remove revoked peer", func() bool { return !n.hasPeer(c.key) })
	err = eng.Connect(ctx, engine.ConnectRequest{Candidates: []engine.Candidate{{Config: resp.Config}},
		Settings: engine.Settings{HandshakeTimeout: 3 * time.Second}})
	if err == nil || !strings.Contains(err.Error(), "handshake_timeout") {
		t.Fatalf("revoked device connected or wrong error: %v", err)
	}
	if st := eng.Status(); st.State != engine.StateError || st.Error == nil || st.Error.Code != "handshake_timeout" {
		t.Fatalf("expected error state, got %+v", st)
	}
}

// TestFailoverToSecondServer kills the active node and expects the engine to
// detect it and reconnect to the next candidate on its own.
func TestFailoverToSecondServer(t *testing.T) {
	h := newHarness(t)
	a := h.startNode(nodeSpec{name: "Paris", country: "FR", tier: "free", subnet4: "10.71.0.0/24", subnet6: "fd71::/64"})
	b := h.startNode(nodeSpec{name: "Madrid", country: "ES", tier: "free", subnet4: "10.72.0.0/24", subnet6: "fd72::/64"})
	c := h.customer("failover@patrik.test")
	ra := h.config(c, map[string]any{"server_id": a.serverID})
	rb := h.config(c, map[string]any{"server_id": b.serverID})

	p := &recordingPlatform{}
	eng := newEngine(p, c.key)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req := engine.ConnectRequest{Candidates: []engine.Candidate{{Config: ra.Config}, {Config: rb.Config}},
		Settings: engine.Settings{AutoReconnect: true, BlockIPv6Leaks: true, HandshakeTimeout: 3 * time.Second}}
	if err := eng.Connect(ctx, req); err != nil {
		t.Fatal(err)
	}
	if got := eng.Status().Hops[0].ServerName; got != "Paris" {
		t.Fatalf("connected to %s, want Paris", got)
	}
	updates, unsubscribe := eng.Subscribe()
	defer unsubscribe()
	sawReconnecting := false
	a.stop() // the Paris node disappears
	deadline := time.After(30 * time.Second)
	for {
		select {
		case st := <-updates:
			if st.State == engine.StateReconnecting {
				sawReconnecting = true
			}
			if st.State == engine.StateConnected && len(st.Hops) == 1 && st.Hops[0].ServerName == "Madrid" {
				if !sawReconnecting {
					t.Fatal("engine never reported Reconnecting during failover")
				}
				body, err := echo(t, p.last(), b.gateway)
				if err != nil || !strings.HasPrefix(body, "10.72.0.2:") {
					t.Fatalf("traffic after failover: %q %v", body, err)
				}
				_ = eng.Disconnect(ctx)
				return
			}
		case <-deadline:
			t.Fatalf("no failover to Madrid; status %+v", eng.Status())
		}
	}
}

// TestMultihopDoubleTunnel verifies entry -> exit chaining: the inner tunnel
// to the exit node runs inside the outer tunnel to the entry node, and the
// exit node never sees the client's own socket.
func TestMultihopDoubleTunnel(t *testing.T) {
	h := newHarness(t)
	entry := h.startNode(nodeSpec{name: "Zurich", country: "CH", tier: "premium", entry: true, subnet4: "10.73.0.0/24", subnet6: "fd73::/64"})
	exit := h.startNode(nodeSpec{name: "Stockholm", country: "SE", tier: "premium", subnet4: "10.74.0.0/24", subnet6: "fd74::/64"})
	c := h.customer("multihop@patrik.test")
	h.grantPremium("multihop@patrik.test")
	resp := h.config(c, map[string]any{"server_id": exit.serverID, "entry_server_id": entry.serverID})
	if resp.Entry == nil || !strings.HasPrefix(resp.Config.Peer.Endpoint, "10.73.0.1:") {
		t.Fatalf("multi-hop config should route the exit endpoint through the entry gateway: %+v", resp.Config.Peer)
	}

	p := &recordingPlatform{}
	eng := newEngine(p, c.key)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := eng.Connect(ctx, engine.ConnectRequest{Candidates: []engine.Candidate{{Config: resp.Config, Entry: resp.Entry}},
		Settings: engine.Settings{BlockIPv6Leaks: true, HandshakeTimeout: 5 * time.Second}}); err != nil {
		t.Fatalf("multi-hop connect: %v", err)
	}
	st := eng.Status()
	if !st.Multihop || len(st.Hops) != 2 || st.Hops[0].ServerName != "Zurich" || st.Hops[1].ServerName != "Stockholm" {
		t.Fatalf("hops: %+v", st.Hops)
	}
	body, err := echo(t, p.last(), exit.gateway)
	if err != nil || !strings.HasPrefix(body, "10.74.0.2:") {
		t.Fatalf("traffic via exit: %q %v", body, err)
	}
	// The exit node's view of the peer endpoint is the entry relay's socket,
	// not the client's socket that the entry node sees.
	exitEP := endpointOf(t, exit, c)
	entryEP := endpointOf(t, entry, c)
	if exitEP == "" || entryEP == "" || exitEP == entryEP {
		t.Fatalf("exit endpoint %q must differ from client endpoint %q", exitEP, entryEP)
	}
	_ = eng.Disconnect(ctx)
}

func endpointOf(t *testing.T, n *node, c customer) string {
	t.Helper()
	peers, err := n.backend.Peers()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range peers {
		if p.PublicKey == c.key.Public() {
			return p.Endpoint
		}
	}
	return ""
}

// TestVLESSObfuscatedTransport carries WireGuard inside VLESS+TLS through two
// real Xray processes (client and node side).
func TestVLESSObfuscatedTransport(t *testing.T) {
	bin, err := xray.FindBinary(testutil.Env("PATRIK_XRAY_BIN"))
	if err != nil {
		if os.Getenv("PATRIK_REQUIRE_INTEGRATION") == "1" {
			t.Fatal(err)
		}
		t.Skip("xray binary not available: ", err)
	}
	h := newHarness(t)
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "node.crt"), filepath.Join(dir, "node.key")
	caPEM := writeCert(t, certFile, keyFile)
	vlessPort := freeTCPPort(t)
	id := newUUID()

	n := h.startNode(nodeSpec{name: "Vienna", country: "AT", tier: "premium", subnet4: "10.75.0.0/24", subnet6: "fd75::/64",
		offers: []nodeagent.ProtocolOffer{{ID: "wireguard-vless-tls", Port: vlessPort,
			Params: map[string]any{"uuid": id, "server_name": "node.test", "ca_certificate_pem": caPEM}}}})
	serverCfg, err := xray.ServerConfig(xray.ServerOptions{Listen: "127.0.0.1", Port: vlessPort, UUID: id, Security: "tls", Network: "tcp",
		WGPort: n.wgPort, CertFile: certFile, KeyFile: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	proc, err := xray.Start(bin, serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Stop()
	wctx, wcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wcancel()
	if err := proc.WaitListening(wctx, "tcp", vlessPort); err != nil {
		t.Fatal(err)
	}

	c := h.customer("vless@patrik.test")
	// Obfuscated transports are a premium feature.
	h.must(h.api("POST", "/v1/vpn/config", c.token, map[string]any{"device_id": c.deviceID, "server_id": n.serverID, "protocol": "wireguard-vless-tls"}, nil), 403, "free plan")
	h.grantPremium("vless@patrik.test")
	resp := h.config(c, map[string]any{"server_id": n.serverID, "protocol": "wireguard-vless-tls"})
	if resp.Config.Transport.VLESS == nil || resp.Config.Transport.VLESS.Port != vlessPort {
		t.Fatalf("transport: %+v", resp.Config.Transport)
	}

	p := &recordingPlatform{}
	eng := newEngine(p, c.key)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if err := eng.Connect(ctx, engine.ConnectRequest{Candidates: []engine.Candidate{{Config: resp.Config}},
		Settings: engine.Settings{BlockIPv6Leaks: true, HandshakeTimeout: 10 * time.Second}}); err != nil {
		t.Fatalf("vless connect: %v", err)
	}
	if hop := eng.Status().Hops[0]; hop.Transport != "vless" {
		t.Fatalf("transport %s", hop.Transport)
	}
	body, err := echo(t, p.last(), n.gateway)
	if err != nil || !strings.HasPrefix(body, "10.75.0.2:") {
		t.Fatalf("traffic over vless: %q %v", body, err)
	}
	// The node receives WireGuard from the local xray server, not the client socket.
	if ep := endpointOf(t, n, c); !strings.HasPrefix(ep, "127.0.0.1:") {
		t.Fatalf("unexpected node-side endpoint %q", ep)
	}
	_ = eng.Disconnect(ctx)
}

func freeTCPPort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
