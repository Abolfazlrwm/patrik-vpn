package app_test

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatalf("bad uuid %q", s)
	}
	return id
}

func decodeB32(s string) ([]byte, error) {
	return base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
}

type labNode struct {
	id, credential, serverID string
}

// provisionNode creates a server + node as an infra operator and enrolls it.
func (e *env) provisionNode(op user, name, country, tier string, entry bool, subnet, subnet6 string) labNode {
	e.t.Helper()
	srv := e.expect(e.do("POST", "/v1/admin/servers", op.access, map[string]any{
		"name": name, "country_code": country, "city": name, "region": "europe", "tier": tier,
		"multihop_entry": entry, "multihop_exit": true,
	}), 201, "create server")
	serverID := srv.str("id")
	node := e.expect(e.do("POST", "/v1/admin/servers/"+serverID+"/nodes", op.access, map[string]any{
		"hostname": strings.ToLower(name) + ".nodes.test", "public_ipv4": "127.0.0.1", "wg_port": 51820,
		"tunnel_ipv4_cidr": subnet, "tunnel_ipv6_cidr": subnet6, "capacity": 100,
	}), 201, "create node")
	_, pub := wgKeypair(e.t)
	enr := e.expect(e.do("POST", "/v1/node/enroll", "", map[string]any{
		"enrollment_token": node.str("enrollment_token"), "wg_public_key": pub, "agent_version": "test", "ping_port": 51821,
	}), 200, "enroll")
	e.expect(e.do("POST", "/v1/node/enroll", "", map[string]any{"enrollment_token": node.str("enrollment_token"), "wg_public_key": pub}), 401, "enrollment token single use")
	n := labNode{id: enr.str("node_id"), credential: enr.str("credential"), serverID: serverID}
	e.expect(e.do("POST", "/v1/node/heartbeat", n.credential, map[string]any{"agent_version": "test", "load_percent": 10, "peers": []any{}}), 200, "heartbeat")
	return n
}

// ackLoop emulates a node agent applying peer sets so config requests see
// peer_ready. It runs in a goroutine and therefore never calls t.Fatal.
func (e *env) ackLoop(ctx context.Context, n labNode, wg *sync.WaitGroup) {
	defer wg.Done()
	var since int64
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/v1/node/peers?since=%d&wait=2", e.srv.URL, since), nil)
		req.Header.Set("Authorization", "Node "+n.credential)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return
		}
		var body struct {
			Version int64 `json:"version"`
		}
		if res.StatusCode == 200 {
			_ = json.NewDecoder(res.Body).Decode(&body)
			since = body.Version
		}
		res.Body.Close()
	}
}

func TestDevicesConfigsAndNodes(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	op := e.makeStaff("ops@example.com", "infra_operator")
	free := e.provisionNode(op, "Amsterdam", "NL", "free", true, "10.64.0.0/24", "fd64:0:1::/64")
	premium := e.provisionNode(op, "Frankfurt", "DE", "premium", false, "10.65.0.0/24", "fd64:0:2::/64")

	ackCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(2)
	go e.ackLoop(ackCtx, free, &wg)
	go e.ackLoop(ackCtx, premium, &wg)
	defer func() { cancel(); wg.Wait() }()

	u := e.register("carol@example.com", "desktop")
	_, pub := wgKeypair(t)
	dev := e.expect(e.do("POST", "/v1/devices", u.access, map[string]any{"name": "Carol's laptop", "platform": "windows", "wg_public_key": pub}), 201, "device")
	deviceID := dev.str("id")
	if dev.get("current") != true {
		t.Fatal("desktop session should be bound to its device")
	}
	_, pub2 := wgKeypair(t)
	lim := e.expect(e.do("POST", "/v1/devices", u.access, map[string]any{"name": "Phone", "platform": "android", "wg_public_key": pub2}), 403, "free device limit")
	if lim.errCode() != "device_limit_reached" {
		t.Fatalf("got %s", lim.raw)
	}
	e.expect(e.do("POST", "/v1/devices", u.access, map[string]any{"name": "x", "platform": "toaster", "wg_public_key": "nope"}), 422, "validation")

	servers := e.expect(e.do("GET", "/v1/vpn/servers", u.access, nil), 200, "servers")
	list, _ := servers.get("servers").([]any)
	if len(list) != 2 {
		t.Fatalf("expected 2 servers, got %s", servers.raw)
	}
	for _, s := range list {
		m := s.(map[string]any)
		if m["status"] != "online" {
			t.Fatalf("server not online: %v", m)
		}
	}

	cfgReq := map[string]any{"device_id": deviceID, "server_id": free.serverID, "protocol": "wireguard"}
	r := e.expect(e.do("POST", "/v1/vpn/config", u.access, cfgReq), 403, "unverified")
	if r.errCode() != "email_not_verified" {
		t.Fatalf("got %s", r.raw)
	}
	e.verifyEmail(u)
	cfg := e.expect(e.do("POST", "/v1/vpn/config", u.access, cfgReq), 200, "config")
	if cfg.get("peer_ready") != true {
		t.Fatalf("peer not acknowledged by node: %s", cfg.raw)
	}
	addrs, _ := cfg.get("config", "interface", "addresses").([]any)
	if len(addrs) != 2 || addrs[0] != "10.64.0.2/32" || !strings.HasPrefix(addrs[1].(string), "fd64:") {
		t.Fatalf("unexpected addresses %v", addrs)
	}
	if strings.Contains(string(cfg.raw), "private") {
		t.Fatal("config response must not contain private key material")
	}
	if dns, _ := cfg.get("config", "interface", "dns").([]any); len(dns) != 2 || dns[0] != "10.64.0.1" {
		t.Fatalf("tunnel DNS missing: %v", cfg.get("config", "interface", "dns"))
	}
	// Re-requesting reuses the same address.
	again := e.expect(e.do("POST", "/v1/vpn/config", u.access, cfgReq), 200, "config again")
	if again.str("config", "config_id") != cfg.str("config", "config_id") {
		t.Fatal("config should be reused for the same device/node/key")
	}
	// Premium server and obfuscation are refused on the free plan.
	e.expect(e.do("POST", "/v1/vpn/config", u.access, map[string]any{"device_id": deviceID, "server_id": premium.serverID}), 403, "premium server")

	peers := e.expect(e.do("GET", "/v1/node/peers?since=0", free.credential, nil), 200, "peers")
	if !strings.Contains(string(peers.raw), pub) || !strings.Contains(string(peers.raw), "10.64.0.2/32") {
		t.Fatalf("node peer set missing device: %s", peers.raw)
	}
	// Multi-hop relays are announced to the entry node.
	if !strings.Contains(string(peers.raw), `"listen_port"`) {
		t.Fatalf("entry node should receive relay definitions: %s", peers.raw)
	}

	// Heartbeat with traffic accounts usage.
	e.expect(e.do("POST", "/v1/node/heartbeat", free.credential, map[string]any{"agent_version": "test", "load_percent": 20,
		"peers": []any{map[string]any{"public_key": pub, "rx_bytes": 4096, "tx_bytes": 1024, "last_handshake": time.Now().UTC().Format(time.RFC3339)}}}), 200, "heartbeat")
	limits := e.expect(e.do("GET", "/v1/vpn/limits", u.access, nil), 200, "limits")
	if limits.get("used_bytes") != float64(5120) {
		t.Fatalf("usage not accounted: %s", limits.raw)
	}
	// Counter reset (node restart) does not double count or go negative.
	e.expect(e.do("POST", "/v1/node/heartbeat", free.credential, map[string]any{"agent_version": "test", "load_percent": 20,
		"peers": []any{map[string]any{"public_key": pub, "rx_bytes": 100, "tx_bytes": 0}}}), 200, "heartbeat after reset")
	limits = e.do("GET", "/v1/vpn/limits", u.access, nil)
	if limits.get("used_bytes") != float64(5220) {
		t.Fatalf("counter reset handling: %s", limits.raw)
	}

	// Recommendation honours plan and load.
	rec := e.expect(e.do("POST", "/v1/vpn/recommend", u.access, map[string]any{"latencies": []any{
		map[string]any{"server_id": free.serverID, "rtt_ms": 30}, map[string]any{"server_id": premium.serverID, "rtt_ms": 5}}}), 200, "recommend")
	ranking, _ := rec.get("ranking").([]any)
	if len(ranking) != 2 || ranking[0].(map[string]any)["server_id"] != free.serverID || ranking[1].(map[string]any)["excluded"] != "plan" {
		t.Fatalf("ranking: %s", rec.raw)
	}

	// Key rotation revokes configs; the old key disappears from the node.
	_, newPub := wgKeypair(t)
	e.expect(e.do("POST", "/v1/devices/"+deviceID+"/rotate-key", u.access, map[string]any{"wg_public_key": newPub}), 204, "rotate")
	peers = e.expect(e.do("GET", "/v1/node/peers?since=0", free.credential, nil), 200, "peers after rotation")
	if strings.Contains(string(peers.raw), pub) {
		t.Fatal("rotated key still present on node")
	}

	// A second session (web) is not bound to the device and cannot request configs.
	web := e.expect(e.login(u, "web", nil), 200, "web login")
	r = e.expect(e.do("POST", "/v1/vpn/config", web.str("access_token"), cfgReq), 403, "unbound session")
	if r.errCode() != "device_not_bound" {
		t.Fatalf("got %s", r.raw)
	}

	// Status reports are accepted; history is opt-in.
	e.expect(e.do("POST", "/v1/devices/"+deviceID+"/status", u.access, map[string]any{"event": "connected", "server_id": free.serverID, "protocol": "wireguard"}), 204, "status")
	h := e.expect(e.do("GET", "/v1/me/connections", u.access, nil), 200, "history")
	if conns, _ := h.get("connections").([]any); len(conns) != 0 {
		t.Fatal("connection history must be off by default")
	}
	e.expect(e.do("PATCH", "/v1/me/privacy", u.access, map[string]any{"connection_history_enabled": true}), 200, "opt in")
	e.expect(e.do("POST", "/v1/devices/"+deviceID+"/status", u.access, map[string]any{"event": "connected", "server_id": free.serverID, "protocol": "wireguard"}), 204, "status")
	e.expect(e.do("POST", "/v1/devices/"+deviceID+"/status", u.access, map[string]any{"event": "disconnected", "rx_bytes": 10, "tx_bytes": 20}), 204, "status")
	h = e.expect(e.do("GET", "/v1/me/connections", u.access, nil), 200, "history")
	if conns, _ := h.get("connections").([]any); len(conns) != 1 {
		t.Fatalf("expected one recorded connection: %s", h.raw)
	}

	// Revoking the device revokes its bound session.
	e.expect(e.do("DELETE", "/v1/devices/"+deviceID, web.str("access_token"), nil), 204, "revoke device")
	e.expect(e.do("GET", "/v1/me", u.access, nil), 401, "device session revoked")
	e.expect(e.do("GET", "/v1/me", web.str("access_token"), nil), 200, "web session unaffected")
}

func TestBillingSandboxLifecycle(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("dave@example.com", "web")
	plans := e.expect(e.do("GET", "/v1/plans", "", nil), 200, "plans")
	if p, _ := plans.get("plans").([]any); len(p) != 3 {
		t.Fatalf("plans: %s", plans.raw)
	}
	e.expect(e.do("POST", "/v1/subscription/checkout", u.access, map[string]any{"plan_id": "free"}), 400, "free checkout")
	co := e.expect(e.do("POST", "/v1/subscription/checkout", u.access, map[string]any{"plan_id": "premium_monthly"}), 200, "checkout")
	if co.str("status") != "active" {
		t.Fatalf("sandbox checkout: %s", co.raw)
	}
	e.expect(e.do("POST", "/v1/subscription/checkout", u.access, map[string]any{"plan_id": "premium_annual"}), 409, "double checkout")
	sub := e.expect(e.do("GET", "/v1/subscription", u.access, nil), 200, "subscription")
	if sub.str("entitlements", "tier") != "premium" || sub.get("entitlements", "device_limit") != float64(10) {
		t.Fatalf("entitlements: %s", sub.raw)
	}
	e.expect(e.do("POST", "/v1/subscription/change", u.access, map[string]any{"plan_id": "premium_annual"}), 200, "change")
	c := e.expect(e.do("POST", "/v1/subscription/cancel", u.access, nil), 200, "cancel")
	if c.get("subscription", "cancel_at_period_end") != true {
		t.Fatalf("cancel: %s", c.raw)
	}
	e.expect(e.do("POST", "/v1/subscription/resume", u.access, nil), 200, "resume")
	inv := e.expect(e.do("GET", "/v1/billing/invoices", u.access, nil), 200, "invoices")
	if l, _ := inv.get("invoices").([]any); len(l) != 1 {
		t.Fatalf("invoices: %s", inv.raw)
	}
	// Expiry moves the user back to free.
	if _, err := e.app.Pool.Exec(context.Background(), `UPDATE subscriptions SET cancel_at_period_end = true, current_period_end = now() - interval '1 minute'
		WHERE status = 'active' AND provider = 'sandbox'`); err != nil {
		t.Fatal(err)
	}
	var subID string
	_ = e.app.Pool.QueryRow(context.Background(), `SELECT id FROM subscriptions WHERE provider = 'sandbox' AND status = 'active'`).Scan(&subID)
	if err := e.app.Billing.ExpireToFree(context.Background(), mustUUID(t, subID), "expired"); err != nil {
		t.Fatal(err)
	}
	sub = e.do("GET", "/v1/subscription", u.access, nil)
	if sub.str("entitlements", "plan_id") != "free" {
		t.Fatalf("expected free after expiry: %s", sub.raw)
	}
	// Webhooks for the sandbox provider name only; unknown provider paths 404.
	e.expect(e.do("POST", "/v1/webhooks/stripe", "", map[string]any{"id": "x"}), 404, "unknown provider")
}

func TestAdminRBACAndAudit(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("eve@example.com", "web")
	e.expect(e.do("GET", "/v1/admin/overview", u.access, nil), 403, "customer")
	e.expect(e.login(u, "admin", nil), 403, "customer admin login")
	analyst := e.makeStaff("analyst@example.com", "analyst")
	e.expect(e.do("GET", "/v1/admin/overview", analyst.access, nil), 200, "analyst overview")
	e.expect(e.do("GET", "/v1/admin/users", analyst.access, nil), 403, "analyst users")
	e.expect(e.do("POST", "/v1/admin/servers", analyst.access, map[string]any{"name": "x", "country_code": "DE", "city": "x"}), 403, "analyst write")

	adm := e.makeStaff("admin@example.com", "admin")
	users := e.expect(e.do("GET", "/v1/admin/users?query=eve", adm.access, nil), 200, "search")
	list, _ := users.get("users").([]any)
	if len(list) != 1 {
		t.Fatalf("search: %s", users.raw)
	}
	eveID := list[0].(map[string]any)["id"].(string)
	e.expect(e.do("GET", "/v1/admin/users?query=%25", adm.access, nil), 200, "like wildcard escaped")
	e.expect(e.do("POST", "/v1/admin/users/"+eveID+"/suspend", adm.access, map[string]any{"reason": "abuse report"}), 204, "suspend")
	e.expect(e.do("GET", "/v1/me", u.access, nil), 401, "suspended user's session revoked")
	sus := e.expect(e.login(u, "web", nil), 403, "suspended login")
	if sus.errCode() != "account_suspended" {
		t.Fatalf("got %s", sus.raw)
	}
	e.expect(e.do("POST", "/v1/admin/users/"+eveID+"/unsuspend", adm.access, nil), 204, "unsuspend")
	e.expect(e.login(u, "web", nil), 200, "login after unsuspend")
	e.expect(e.do("PUT", "/v1/admin/users/"+eveID+"/roles", adm.access, map[string]any{"roles": []string{"admin"}}), 403, "only super admin manages roles")
	e.expect(e.do("PUT", "/v1/admin/users/"+eveID+"/subscription", adm.access, map[string]any{"plan_id": "premium_monthly", "period_days": 30, "reason": "goodwill"}), 200, "grant")

	audit := e.expect(e.do("GET", "/v1/admin/audit-logs", adm.access, nil), 200, "audit")
	text := string(audit.raw)
	for _, action := range []string{"user.suspend", "user.unsuspend", "user.subscription.set"} {
		if !strings.Contains(text, action) {
			t.Errorf("audit log missing %s", action)
		}
	}
	if _, err := e.app.Pool.Exec(context.Background(), `DELETE FROM audit_logs`); err == nil {
		t.Fatal("audit log must be append-only")
	}
	if _, err := e.app.Pool.Exec(context.Background(), `UPDATE audit_logs SET action = 'x'`); err == nil {
		t.Fatal("audit log must be immutable")
	}
	e.expect(e.do("GET", "/v1/admin/security/failed-logins", adm.access, nil), 200, "failed logins")
	e.expect(e.do("GET", "/v1/admin/traffic?bucket=day", adm.access, nil), 200, "traffic")
	e.expect(e.do("PUT", "/v1/admin/feature-flags/signup.enabled", adm.access, map[string]any{"enabled": false}), 204, "flag")
	e.expect(e.do("POST", "/v1/auth/register", "", map[string]any{"email": "late@example.com", "password": "a sufficiently long passphrase"},
		"X-Forwarded-For", e.clientIP()), 403, "signup disabled")
}

func TestRegistrationIsRateLimitedPerClient(t *testing.T) {
	e := newEnv(t, nil)
	ip := "203.0.113.50"
	statuses := []int{}
	for i := 0; i < 5; i++ {
		r := e.do("POST", "/v1/auth/register", "", map[string]any{"email": fmt.Sprintf("bulk%d@example.com", i),
			"password": "a sufficiently long passphrase"}, "X-Forwarded-For", ip)
		statuses = append(statuses, r.status)
		if r.status == 429 && r.header.Get("Retry-After") == "" {
			t.Fatal("429 without Retry-After")
		}
	}
	if fmt.Sprint(statuses) != "[201 201 201 429 429]" {
		t.Fatalf("burst of 3 then throttle expected, got %v", statuses)
	}
	// Another client is unaffected.
	e.expect(e.do("POST", "/v1/auth/register", "", map[string]any{"email": "other@example.com",
		"password": "a sufficiently long passphrase"}, "X-Forwarded-For", "203.0.113.51"), 201, "other client")
}

func TestSupportTickets(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("frank@example.com", "web")
	other := e.register("grace@example.com", "web")
	tk := e.expect(e.do("POST", "/v1/support/tickets", u.access, map[string]any{"subject": "Cannot connect", "body": "Handshake fails on hotel Wi-Fi"}), 201, "create")
	id := tk.str("id")
	e.expect(e.do("GET", "/v1/support/tickets/"+id, other.access, nil), 404, "other user")
	agent := e.makeStaff("agent@example.com", "support_agent")
	e.expect(e.do("POST", "/v1/admin/tickets/"+id+"/messages", agent.access, map[string]any{"body": "internal: check node logs", "internal": true}), 200, "internal note")
	e.expect(e.do("POST", "/v1/admin/tickets/"+id+"/messages", agent.access, map[string]any{"body": "Please try the REALITY transport."}), 200, "reply")
	mine := e.expect(e.do("GET", "/v1/support/tickets/"+id, u.access, nil), 200, "customer view")
	if strings.Contains(string(mine.raw), "internal: check node logs") {
		t.Fatal("internal note leaked to customer")
	}
	if !strings.Contains(string(mine.raw), "REALITY") || mine.str("status") != "pending" {
		t.Fatalf("customer view: %s", mine.raw)
	}
	n := e.expect(e.do("GET", "/v1/me/notifications", u.access, nil), 200, "notifications")
	if n.get("unread") != float64(1) {
		t.Fatalf("notification: %s", n.raw)
	}
	e.expect(e.do("PATCH", "/v1/admin/tickets/"+id, agent.access, map[string]any{"status": "resolved", "priority": "high"}), 200, "update")
	e.expect(e.do("POST", "/v1/support/tickets/"+id+"/close", u.access, nil), 204, "close")
	e.expect(e.do("POST", "/v1/support/tickets/"+id+"/messages", u.access, map[string]any{"body": "again"}), 409, "closed")
}

func TestAccountDeletionAndExport(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("heidi@example.com", "web")
	exp := e.expect(e.do("GET", "/v1/me/export", u.access, nil), 200, "export")
	if exp.get("profile", "email") != "heidi@example.com" || exp.get("subscriptions") == nil {
		t.Fatalf("export: %s", exp.raw)
	}
	e.expect(e.do("DELETE", "/v1/me", u.access, map[string]any{"password": "wrong password!", "confirm": "DELETE"}), 401, "wrong password")
	e.expect(e.do("DELETE", "/v1/me", u.access, map[string]any{"password": u.password}), 400, "missing confirm")
	e.expect(e.do("DELETE", "/v1/me", u.access, map[string]any{"password": u.password, "confirm": "DELETE"}), 204, "delete")
	e.expect(e.do("GET", "/v1/me", u.access, nil), 401, "after delete")
	e.expect(e.login(u, "web", nil), 401, "login after delete")
	var email string
	_ = e.app.Pool.QueryRow(context.Background(), `SELECT email FROM users WHERE status = 'deleted'`).Scan(&email)
	if !strings.HasSuffix(email, "@deleted.invalid") {
		t.Fatalf("email not anonymized: %s", email)
	}
	// The address can be registered again.
	e.register("heidi@example.com", "web")
}

// pgx decodes uuid columns into [16]byte when scanning into maps; every
// map-shaped admin/account response must still expose canonical string IDs
// (regression: GET /v1/admin/servers returned arrays of numbers).
func TestMapResponsesUseStringIDs(t *testing.T) {
	e := newEnv(t, nil)
	ops := e.makeStaff("ops-ids@example.com", "infra_operator")
	created := e.expect(e.do("POST", "/v1/admin/servers", ops.access, map[string]any{"name": "IDs", "country_code": "DE", "city": "Berlin", "tier": "free"}), 201, "create server")
	wantID, _ := created.get("id").(string)
	servers := e.expect(e.do("GET", "/v1/admin/servers", ops.access, nil), 200, "list servers")
	list, _ := servers.get("servers").([]any)
	found := false
	for _, s := range list {
		id, ok := s.(map[string]any)["id"].(string)
		if !ok {
			t.Fatalf("server id is not a string: %s", servers.raw)
		}
		found = found || id == wantID
	}
	if !found {
		t.Fatalf("created server %s missing from %s", wantID, servers.raw)
	}
	adm := e.makeStaff("audit-ids@example.com", "admin")
	audit := e.expect(e.do("GET", "/v1/admin/audit-logs", adm.access, nil), 200, "audit")
	entries, _ := audit.get("entries").([]any)
	if len(entries) == 0 {
		t.Fatalf("no audit entries: %s", audit.raw)
	}
	for _, en := range entries {
		if id, ok := en.(map[string]any)["actor_id"]; ok && id != nil {
			if _, isString := id.(string); !isString {
				t.Fatalf("actor_id is not a string: %s", audit.raw)
			}
		}
	}
}
