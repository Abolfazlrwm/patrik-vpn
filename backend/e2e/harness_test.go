// Package e2e runs end-to-end tests across the real control plane (HTTP API +
// PostgreSQL), real node agents and the real client connection engine. All
// tunnels are genuine WireGuard (wireguard-go) sessions; the only substitution
// is that tunnel interfaces live in a userspace TCP/IP stack (gVisor netstack)
// so the tests need no administrator rights and do not touch host routing.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	mdns "github.com/miekg/dns"

	"github.com/patrikvpn/patrik-vpn/backend/internal/app"
	"github.com/patrikvpn/patrik-vpn/backend/internal/nodeagent"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/testutil"
	"github.com/patrikvpn/patrik-vpn/networking/engine"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
	"golang.zx2c4.com/wireguard/conn"
)

type harness struct {
	t        *testing.T
	ctx      context.Context
	app      *app.App
	srv      *httptest.Server
	mailer   *notify.CaptureMailer
	ops      string // infra operator token
	admin    string // admin token
	upstream string // fake upstream DNS for node resolvers
	mu       sync.Mutex
	ip       int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dbURL := testutil.NewDatabase(t)
	cfg := testutil.Config(t, dbURL, map[string]string{"PATRIK_TRUSTED_PROXIES": "127.0.0.1/32"})
	mailer := &notify.CaptureMailer{}
	noMFA := false
	a, err := app.Build(ctx, cfg, app.Options{Mailer: mailer, AllowPrivateNodeIPs: true, PeerReadyTimeout: 3 * time.Second,
		LongPollMaxWait: 5 * time.Second, AdminRequireMFA: &noMFA})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(func() { srv.Close(); a.Close() })
	h := &harness{t: t, ctx: ctx, app: a, srv: srv, mailer: mailer}
	h.ops = h.staff("ops@patrik.test", "infra_operator")
	h.admin = h.staff("admin@patrik.test", "admin")
	h.upstream = startUpstreamDNS(t)
	return h
}

func (h *harness) clientIP() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ip++
	return fmt.Sprintf("198.51.100.%d", h.ip%250+1)
}

// api performs a request and decodes JSON into out (if non-nil).
func (h *harness) api(method, path, token string, body, out any) int {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(h.ctx, method, h.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("X-Forwarded-For", h.clientIP())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			h.t.Fatalf("%s %s: decode %q: %v", method, path, raw, err)
		}
	}
	if res.StatusCode >= 400 {
		h.t.Logf("%s %s -> %d %s", method, path, res.StatusCode, raw)
	}
	return res.StatusCode
}

func (h *harness) must(status, want int, what string) {
	h.t.Helper()
	if status != want {
		h.t.Fatalf("%s: status %d, want %d", what, status, want)
	}
}

type authResp struct {
	AccessToken string `json:"access_token"`
}

func (h *harness) register(email, client string) string {
	var r authResp
	h.must(h.api("POST", "/v1/auth/register", "", map[string]any{"email": email, "password": "end-to-end passphrase 1", "client": client}, &r), 201, "register")
	return r.AccessToken
}

func (h *harness) staff(email, role string) string {
	h.register(email, "web")
	if _, err := h.app.Pool.Exec(h.ctx, `INSERT INTO user_roles (user_id, role_id) SELECT id, $2 FROM users WHERE email = $1`, email, role); err != nil {
		h.t.Fatal(err)
	}
	var r authResp
	h.must(h.api("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "end-to-end passphrase 1", "client": "admin"}, &r), 200, "staff login")
	return r.AccessToken
}

// verify confirms the e-mail address using the link that was "sent".
func (h *harness) verify(email string) {
	m, ok := h.mailer.Last(email)
	if !ok {
		h.t.Fatalf("no mail for %s", email)
	}
	i := strings.Index(m.Text, "token=")
	tok := strings.Fields(m.Text[i+6:])[0]
	h.must(h.api("POST", "/v1/auth/verify-email", "", map[string]any{"token": tok}, nil), 204, "verify")
}

type customer struct {
	token    string
	deviceID string
	key      wgkeys.Key
}

// customer registers a verified desktop user with one device.
func (h *harness) customer(email string) customer {
	c := customer{token: h.register(email, "desktop")}
	h.verify(email)
	var err error
	if c.key, err = wgkeys.GeneratePrivate(); err != nil {
		h.t.Fatal(err)
	}
	var dev struct {
		ID string `json:"id"`
	}
	h.must(h.api("POST", "/v1/devices", c.token, map[string]any{"name": "e2e device", "platform": "linux",
		"wg_public_key": c.key.Public().String()}, &dev), 201, "device")
	c.deviceID = dev.ID
	return c
}

func (h *harness) grantPremium(email string) {
	var users struct {
		Users []struct {
			ID string `json:"id"`
		} `json:"users"`
	}
	h.must(h.api("GET", "/v1/admin/users?query="+email, h.admin, nil, &users), 200, "find user")
	h.must(h.api("PUT", "/v1/admin/users/"+users.Users[0].ID+"/subscription", h.admin,
		map[string]any{"plan_id": "premium_monthly", "period_days": 30}, nil), 200, "grant premium")
}

func (h *harness) config(c customer, body map[string]any) vpnconfig.Response {
	body["device_id"] = c.deviceID
	var r vpnconfig.Response
	h.must(h.api("POST", "/v1/vpn/config", c.token, body, &r), 200, "config")
	if !r.PeerReady {
		h.t.Fatalf("node did not acknowledge the peer in time")
	}
	return r
}

// node is a running node agent with an in-tunnel echo service.
type node struct {
	serverID string
	gateway  netip.Addr
	wgPort   int
	agent    *nodeagent.Agent
	backend  *nodeagent.Userspace
	cancel   context.CancelFunc
	done     chan struct{}
}

type nodeSpec struct {
	name, country, tier string
	entry               bool
	subnet4, subnet6    string
	offers              []nodeagent.ProtocolOffer
}

func freeUDPPort(t *testing.T) int {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func (h *harness) startNode(s nodeSpec) *node {
	h.t.Helper()
	var srv struct {
		ID string `json:"id"`
	}
	h.must(h.api("POST", "/v1/admin/servers", h.ops, map[string]any{"name": s.name, "country_code": s.country, "city": s.name,
		"tier": s.tier, "multihop_entry": s.entry, "multihop_exit": true}, &srv), 201, "create server")
	port := freeUDPPort(h.t)
	var created struct {
		EnrollmentToken string `json:"enrollment_token"`
	}
	h.must(h.api("POST", "/v1/admin/servers/"+srv.ID+"/nodes", h.ops, map[string]any{"hostname": strings.ToLower(s.name) + ".e2e.test",
		"public_ipv4": "127.0.0.1", "wg_port": port, "tunnel_ipv4_cidr": s.subnet4, "tunnel_ipv6_cidr": s.subnet6, "capacity": 50}, &created), 201, "create node")

	n := &node{serverID: srv.ID, wgPort: port, done: make(chan struct{})}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	agent, err := nodeagent.New(nodeagent.Config{
		APIBaseURL: h.srv.URL, StateDir: h.t.TempDir(), EnrollmentToken: created.EnrollmentToken, WGPort: port,
		DNSUpstreams: []string{"udp://" + h.upstream}, Protocols: s.offers, HeartbeatEvery: time.Second, Logger: logger,
		NewBackend: func(st *nodeagent.State) (nodeagent.Backend, error) {
			key, err := wgkeys.Parse(st.PrivateKey)
			if err != nil {
				return nil, err
			}
			gws, err := st.Gateways()
			if err != nil {
				return nil, err
			}
			u, err := nodeagent.NewUserspace(key, port, gws, wireguard.NewAddrBind(loopback), logger)
			n.backend = u
			return u, err
		},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(h.ctx)
	if err := agent.Start(ctx); err != nil {
		cancel()
		h.t.Fatalf("agent start: %v", err)
	}
	if err := agent.Heartbeat(ctx, nil); err != nil {
		cancel()
		h.t.Fatalf("first heartbeat: %v", err)
	}
	n.agent, n.cancel = agent, cancel
	gws, _ := agent.State().Gateways()
	n.gateway = gws[0]
	// In-tunnel echo service: reports the client's tunnel source address.
	l, err := n.backend.ListenTCP(netip.AddrPortFrom(n.gateway, 80))
	if err != nil {
		h.t.Fatal(err)
	}
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.RemoteAddr) }))
	}()
	go func() {
		agent.Run(ctx)
		close(n.done)
	}()
	h.t.Cleanup(n.stop)
	return n
}

func (n *node) stop() {
	if n.cancel != nil {
		n.cancel()
		<-n.done
		n.cancel = nil
	}
}

// hasPeer reports whether the node currently accepts key.
func (n *node) hasPeer(key wgkeys.Key) bool {
	stats, err := n.backend.Stats()
	if err != nil {
		return false
	}
	for _, s := range stats {
		if s.PublicKey == key.Public().String() {
			return true
		}
	}
	return false
}

// startUpstreamDNS serves example.test -> 192.0.2.10 as the nodes' upstream.
func startUpstreamDNS(t *testing.T) string {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &mdns.Server{PacketConn: pc, Handler: mdns.HandlerFunc(func(w mdns.ResponseWriter, r *mdns.Msg) {
		m := new(mdns.Msg)
		m.SetReply(r)
		if len(r.Question) == 1 && strings.EqualFold(r.Question[0].Name, "example.test.") {
			m.Answer = append(m.Answer, &mdns.A{Hdr: mdns.RR_Header{Name: "example.test.", Rrtype: mdns.TypeA, Class: mdns.ClassINET, Ttl: 60},
				A: net.ParseIP("192.0.2.10")})
		} else {
			m.Rcode = mdns.RcodeNameError
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String()
}

// recordingPlatform is the netstack platform that remembers opened tunnels so
// tests can send traffic through them.
type recordingPlatform struct {
	platform.Netstack
	mu      sync.Mutex
	tunnels []*platform.NetstackTunnel
}

func (p *recordingPlatform) OpenTunnel(cfg platform.TunnelConfig) (platform.Tunnel, error) {
	tun, err := platform.OpenNetstack(cfg)
	if err == nil {
		p.mu.Lock()
		p.tunnels = append(p.tunnels, tun)
		p.mu.Unlock()
	}
	return tun, err
}

// Bind keeps client sockets on loopback (no firewall prompts, no exposure).
func (p *recordingPlatform) Bind() conn.Bind { return wireguard.NewAddrBind(loopback) }

var loopback = netip.MustParseAddr("127.0.0.1")

func (p *recordingPlatform) last() *platform.NetstackTunnel {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tunnels[len(p.tunnels)-1]
}

func newEngine(p *recordingPlatform, key wgkeys.Key) *engine.Engine {
	return engine.New(engine.Options{Platform: p, PrivateKey: func() (wgkeys.Key, error) { return key, nil },
		XrayBinary: testutil.Env("PATRIK_XRAY_BIN"), MonitorInterval: 200 * time.Millisecond, HealthInterval: 500 * time.Millisecond,
		MaxBackoff: time.Second, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))})
}

// echo performs an HTTP request through the tunnel to the node's echo service.
func echo(t *testing.T, tun *platform.NetstackTunnel, gw netip.Addr) (string, error) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: tun.Net.DialContext, DisableKeepAlives: true}}
	resp, err := client.Get("http://" + gw.String() + "/")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func waitFor(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
