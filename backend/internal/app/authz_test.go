package app_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/patrikvpn/patrik-vpn/backend/internal/api"
)

// operation is one OpenAPI operation with its declared access control.
type operation struct {
	method, path string
	security     string // "none", "bearerAuth" or "nodeAuth"
	permission   string // x-required-permission (staff routes)
}

var (
	opPath   = regexp.MustCompile(`^  (/\S*):$`)
	opMethod = regexp.MustCompile(`^    (get|put|post|patch|delete):$`)
	opNoAuth = regexp.MustCompile(`^      security: \[\]$`)
	opScheme = regexp.MustCompile(`^        - (\w+): \[\]$`)
	opPerm   = regexp.MustCompile(`^      x-required-permission: (\S+)$`)
)

// specOperations reads every operation of the served OpenAPI document.
func specOperations(t *testing.T) []operation {
	t.Helper()
	var ops []operation
	var cur *operation
	path := ""
	inPaths := false
	sc := bufio.NewScanner(bytes.NewReader(api.OpenAPISpec()))
	for sc.Scan() {
		line := sc.Text()
		if line == "paths:" {
			inPaths = true
			continue
		}
		if inPaths && line != "" && !strings.HasPrefix(line, " ") {
			break
		}
		if !inPaths {
			continue
		}
		if m := opPath.FindStringSubmatch(line); m != nil {
			path = m[1]
			continue
		}
		if m := opMethod.FindStringSubmatch(line); m != nil {
			ops = append(ops, operation{method: strings.ToUpper(m[1]), path: path})
			cur = &ops[len(ops)-1]
			continue
		}
		if cur == nil {
			continue
		}
		if opNoAuth.MatchString(line) {
			cur.security = "none"
		} else if m := opScheme.FindStringSubmatch(line); m != nil && cur.security == "" {
			cur.security = m[1]
		} else if m := opPerm.FindStringSubmatch(line); m != nil {
			cur.permission = m[1]
		}
	}
	if len(ops) < 80 {
		t.Fatalf("parsed only %d operations from openapi.yaml", len(ops))
	}
	for _, op := range ops {
		if op.security == "" {
			t.Fatalf("%s %s declares no security requirement", op.method, op.path)
		}
	}
	return ops
}

// rolePermissions reads the seeded RBAC matrix from the database.
func (e *env) rolePermissions() map[string]map[string]bool {
	e.t.Helper()
	rows, err := e.app.Pool.Query(context.Background(), `SELECT role_id, permission_id FROM role_permissions`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var role, perm string
		if err := rows.Scan(&role, &perm); err != nil {
			e.t.Fatal(err)
		}
		if out[role] == nil {
			out[role] = map[string]bool{}
		}
		out[role][perm] = true
	}
	return out
}

// sessionEnding operations would end the caller's own session; they run last.
var sessionEnding = map[string]bool{"POST /v1/auth/logout": true, "DELETE /v1/me": true}

// TestAuthorizationMatrix calls every documented operation as anonymous, a
// customer and each staff role, with random path IDs and an empty body, and
// checks the outcome against the declared security scheme and RBAC
// permission: no route may be reachable by a principal that lacks access, and
// none may fail with a server error on such input.
func TestAuthorizationMatrix(t *testing.T) {
	e := newEnv(t, nil)
	ops := specOperations(t)
	perms := e.rolePermissions()

	type principal struct {
		name, role, token string
	}
	customer := e.register("matrix-customer@example.com", "web")
	e.verifyEmail(customer)
	principals := []principal{{name: "anonymous"}, {name: "customer", token: customer.access}}
	roles := make([]string, 0, len(perms))
	for role := range perms {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	if len(roles) != 5 {
		t.Fatalf("expected 5 staff roles, found %v", roles)
	}
	for _, role := range roles {
		staff := e.makeStaff("matrix-"+role+"@example.com", role)
		principals = append(principals, principal{name: role, role: role, token: staff.access})
	}

	call := func(p principal, op operation) (int, string) {
		path := op.path
		for _, param := range []string{"{id}", "{key}", "{provider}"} {
			path = strings.ReplaceAll(path, param, map[string]string{"{id}": uuid.NewString(), "{key}": "matrix.flag", "{provider}": "sandbox"}[param])
		}
		var body io.Reader
		if op.method == "POST" || op.method == "PUT" || op.method == "PATCH" {
			body = strings.NewReader("{}")
		}
		req, _ := http.NewRequest(op.method, e.srv.URL+path, body)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if p.token != "" {
			req.Header.Set("Authorization", "Bearer "+p.token)
		}
		req.Header.Set("X-Forwarded-For", e.clientIP())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s as %s: %v", op.method, path, p.name, err)
		}
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res.StatusCode, string(raw)
	}

	var mu sync.Mutex
	matrix := map[string][]string{}
	// refused: the auth middleware rejected the caller (as opposed to a
	// handler-level credential check such as a wrong current password).
	refused := func(code int, raw string) bool {
		return (code == http.StatusUnauthorized && (strings.Contains(raw, `"unauthorized"`) || strings.Contains(raw, `"invalid_token"`))) ||
			(code == http.StatusForbidden && strings.Contains(raw, `"forbidden"`))
	}
	check := func(p principal, op operation) {
		code, raw := call(p, op)
		key := op.method + " " + op.path
		mu.Lock()
		matrix[key] = append(matrix[key], fmt.Sprintf("%s=%d", p.name, code))
		mu.Unlock()
		fail := func(why string) {
			t.Errorf("%s as %s: %d %s — %s", key, p.name, code, strings.TrimSpace(raw), why)
		}
		if code >= 500 {
			fail("server error")
			return
		}
		switch {
		case op.security == "nodeAuth":
			if code != http.StatusUnauthorized {
				fail("node routes must reject user bearer tokens and anonymous calls")
			}
		case op.security == "bearerAuth" && p.token == "":
			if code != http.StatusUnauthorized {
				fail("anonymous access to an authenticated route")
			}
		case op.permission != "" && (p.role == "" || !perms[p.role][op.permission]):
			if code != http.StatusForbidden || !strings.Contains(raw, `"forbidden"`) {
				fail("caller lacks " + op.permission)
			}
		case op.permission != "":
			if refused(code, raw) {
				fail("role holds " + op.permission + " but was refused")
			}
		case op.security == "bearerAuth":
			if refused(code, raw) {
				fail("authenticated caller refused on a route without a staff permission")
			}
		}
	}

	for _, p := range principals {
		for _, op := range ops {
			if !sessionEnding[op.method+" "+op.path] {
				check(p, op)
			}
		}
	}
	// Session-ending operations get a fresh principal each, so one cannot
	// invalidate the session used by the next.
	for _, op := range ops {
		if !sessionEnding[op.method+" "+op.path] {
			continue
		}
		for i, p := range principals {
			fresh := p
			slug := fmt.Sprintf("%d-%s", i, strings.NewReplacer("/", "", " ", "", "{", "", "}", "").Replace(strings.ToLower(op.method+op.path)))
			switch {
			case p.token == "":
			case p.role == "":
				c := e.register("matrix-end-"+slug+"@example.com", "web")
				e.verifyEmail(c)
				fresh.token = c.access
			default:
				fresh.token = e.makeStaff("matrix-end-"+slug+"@example.com", p.role).access
			}
			check(fresh, op)
		}
	}

	keys := make([]string, 0, len(matrix))
	for k := range matrix {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%-52s %s\n", k, strings.Join(matrix[k], " "))
	}
	t.Logf("authorization matrix (%d operations x %d principals):\n%s", len(ops), len(principals), b.String())
}

// TestCrossUserAccessIsRefused (IDOR): user B must not read or change user
// A's devices, configurations, sessions, notifications or tickets by ID, and
// A's resources must be unchanged afterwards.
func TestCrossUserAccessIsRefused(t *testing.T) {
	e := newEnv(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	op := e.makeStaff("idor-ops@example.com", "infra_operator")
	n := e.provisionNode(op, "Vienna", "AT", "free", false, "10.70.0.0/24", "fd70::/64")
	var wg sync.WaitGroup
	wg.Add(1)
	go e.ackLoop(ctx, n, &wg)
	defer func() { cancel(); wg.Wait() }()

	alice := e.register("idor-alice@example.com", "desktop")
	e.verifyEmail(alice)
	bob := e.register("idor-bob@example.com", "desktop")
	e.verifyEmail(bob)

	_, pub := wgKeypair(t)
	dev := e.expect(e.do("POST", "/v1/devices", alice.access, map[string]any{"name": "Alice laptop", "platform": "linux", "wg_public_key": pub}), 201, "alice device")
	deviceID := dev.str("id")
	cfg := e.expect(e.do("POST", "/v1/vpn/config", alice.access, map[string]any{"device_id": deviceID, "server_id": n.serverID, "protocol": "wireguard"}), 200, "alice config")
	configID := cfg.str("config", "config_id")
	if configID == "" {
		t.Fatalf("no config_id in %s", cfg.raw)
	}
	ticket := e.expect(e.do("POST", "/v1/support/tickets", alice.access, map[string]any{"subject": "Private question", "body": "Only for support.", "priority": "normal"}), 201, "alice ticket")
	ticketID := ticket.str("id")
	sessions := e.expect(e.do("GET", "/v1/me/sessions", alice.access, nil), 200, "alice sessions")
	var aliceSession string
	if list, _ := sessions.get("sessions").([]any); len(list) > 0 {
		aliceSession, _ = list[0].(map[string]any)["id"].(string)
	}
	if aliceSession == "" {
		t.Fatalf("no session id for alice: %s", sessions.raw)
	}

	attempts := []struct {
		method, path string
		body         any
	}{
		{"PATCH", "/v1/devices/" + deviceID, map[string]any{"name": "pwned"}},
		{"POST", "/v1/devices/" + deviceID + "/rotate-key", map[string]any{"wg_public_key": pub}},
		{"POST", "/v1/devices/" + deviceID + "/status", map[string]any{"state": "connected"}},
		{"DELETE", "/v1/devices/" + deviceID, nil},
		{"POST", "/v1/vpn/config", map[string]any{"device_id": deviceID, "server_id": n.serverID, "protocol": "wireguard"}},
		{"DELETE", "/v1/vpn/config/" + configID, nil},
		{"GET", "/v1/support/tickets/" + ticketID, nil},
		{"POST", "/v1/support/tickets/" + ticketID + "/messages", map[string]any{"body": "injected"}},
		{"POST", "/v1/support/tickets/" + ticketID + "/close", nil},
		{"DELETE", "/v1/me/sessions/" + aliceSession, nil},
	}
	for _, a := range attempts {
		r := e.do(a.method, a.path, bob.access, a.body)
		if r.status != http.StatusNotFound && r.status != http.StatusForbidden && r.status != http.StatusUnprocessableEntity {
			t.Errorf("bob %s %s: %d %s (want 404/403)", a.method, a.path, r.status, r.raw)
		}
		if strings.Contains(string(r.raw), "Alice") || strings.Contains(string(r.raw), "Private question") {
			t.Errorf("bob %s %s leaked alice's data: %s", a.method, a.path, r.raw)
		}
	}

	// Alice's resources are untouched and her session still works.
	devices := e.expect(e.do("GET", "/v1/devices", alice.access, nil), 200, "alice devices")
	if !strings.Contains(string(devices.raw), deviceID) || strings.Contains(string(devices.raw), "pwned") {
		t.Fatalf("alice's device was changed by bob: %s", devices.raw)
	}
	tk := e.expect(e.do("GET", "/v1/support/tickets/"+ticketID, alice.access, nil), 200, "alice ticket")
	if strings.Contains(string(tk.raw), "injected") || tk.str("status") == "closed" {
		t.Fatalf("alice's ticket was changed by bob: %s", tk.raw)
	}
	again := e.expect(e.do("POST", "/v1/vpn/config", alice.access, map[string]any{"device_id": deviceID, "server_id": n.serverID, "protocol": "wireguard"}), 200, "alice config after")
	if again.get("peer_ready") != true {
		t.Fatalf("alice's configuration no longer works: %s", again.raw)
	}
	// Bob's own listings never include Alice's objects.
	for _, path := range []string{"/v1/devices", "/v1/support/tickets", "/v1/me/sessions", "/v1/me/notifications", "/v1/me/connections"} {
		r := e.expect(e.do("GET", path, bob.access, nil), 200, "bob "+path)
		for _, id := range []string{deviceID, ticketID, aliceSession} {
			if strings.Contains(string(r.raw), id) {
				t.Errorf("bob's %s lists alice's object %s", path, id)
			}
		}
	}
}

// TestHostileRequestBodies covers request decoding abuse on public and
// authenticated routes: oversized, malformed, wrongly typed and unknown-field
// bodies are refused with the documented codes, never with a server error.
func TestHostileRequestBodies(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("hostile@example.com", "web")
	big := `{"email":"x@example.com","password":"` + strings.Repeat("A", 2<<20) + `"}`
	nested := strings.Repeat(`{"a":`, 10000) + "1" + strings.Repeat("}", 10000)
	cases := []struct {
		name, method, path, token, contentType, body string
		want                                         int
		code                                         string
	}{
		{"oversized login", "POST", "/v1/auth/login", "", "application/json", big, 413, "body_too_large"},
		{"oversized profile", "PATCH", "/v1/me/profile", u.access, "application/json", `{"display_name":"` + strings.Repeat("B", 2<<20) + `"}`, 413, "body_too_large"},
		{"malformed json", "POST", "/v1/auth/login", "", "application/json", `{"email":`, 400, "invalid_json"},
		{"trailing garbage", "POST", "/v1/auth/login", "", "application/json", `{"email":"a@b.c","password":"x"} {}`, 400, "invalid_json"},
		{"unknown field", "POST", "/v1/auth/register", "", "application/json", `{"email":"n@example.com","password":"long enough passphrase 1","is_admin":true}`, 400, "invalid_json"},
		{"wrong type", "POST", "/v1/auth/login", "", "application/json", `{"email":42,"password":["x"]}`, 400, "invalid_json"},
		{"deep nesting", "POST", "/v1/auth/login", "", "application/json", nested, 400, ""},
		{"form content type", "POST", "/v1/auth/login", "", "application/x-www-form-urlencoded", "email=a&password=b", 415, "unsupported_media_type"},
		{"no content type", "POST", "/v1/auth/login", "", "", `{"email":"a@b.c","password":"x"}`, 415, "unsupported_media_type"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, _ := http.NewRequest(c.method, e.srv.URL+c.path, strings.NewReader(c.body))
			if c.contentType != "" {
				req.Header.Set("Content-Type", c.contentType)
			}
			if c.token != "" {
				req.Header.Set("Authorization", "Bearer "+c.token)
			}
			req.Header.Set("X-Forwarded-For", e.clientIP())
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode >= 500 {
				t.Fatalf("server error %d: %s", res.StatusCode, raw)
			}
			if c.want != 0 && res.StatusCode != c.want {
				t.Fatalf("status %d (want %d): %.200s", res.StatusCode, c.want, raw)
			}
			if c.code != "" && !strings.Contains(string(raw), `"`+c.code+`"`) {
				t.Fatalf("error code %q missing: %.200s", c.code, raw)
			}
		})
	}
	// The account still works after the abuse.
	e.expect(e.do("GET", "/v1/me", u.access, nil), 200, "me after hostile bodies")
}

// TestAdminNodeUpdate: changing a node's status or capacity used to fail with
// a 500 on every call (untyped "$2 IS NULL" in the UPDATE); found by the
// authorization matrix.
func TestAdminNodeUpdate(t *testing.T) {
	e := newEnv(t, nil)
	op := e.makeStaff("node-update-ops@example.com", "infra_operator")
	n := e.provisionNode(op, "Zurich", "CH", "free", false, "10.71.0.0/24", "fd71::/64")
	e.expect(e.do("PATCH", "/v1/admin/nodes/"+n.id, op.access, map[string]any{"status": "maintenance"}), 204, "status only")
	e.expect(e.do("PATCH", "/v1/admin/nodes/"+n.id, op.access, map[string]any{"capacity": 250}), 204, "capacity only")
	e.expect(e.do("PATCH", "/v1/admin/nodes/"+n.id, op.access, map[string]any{"status": "bogus"}), 422, "invalid status")
	servers := e.expect(e.do("GET", "/v1/admin/servers", op.access, nil), 200, "servers")
	if !strings.Contains(string(servers.raw), `"maintenance"`) || !strings.Contains(string(servers.raw), `"capacity":250`) {
		t.Fatalf("node update not visible: %s", servers.raw)
	}
	e.expect(e.do("PATCH", "/v1/admin/nodes/"+n.id, op.access, map[string]any{"status": "active", "capacity": 100}), 204, "both")
}

// TestConcurrentConfigIssuance: many devices asking for their first
// configuration on the same node at once must all get distinct addresses
// (found by the k6 load test: concurrent first issuance failed with 503).
func TestConcurrentConfigIssuance(t *testing.T) {
	e := newEnv(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	op := e.makeStaff("concurrency-ops@example.com", "infra_operator")
	n := e.provisionNode(op, "Prague", "CZ", "free", false, "10.73.0.0/24", "fd73::/64")
	var wg sync.WaitGroup
	wg.Add(1)
	go e.ackLoop(ctx, n, &wg)
	defer func() { cancel(); wg.Wait() }()

	const clients = 12
	type issued struct {
		status int
		addr   string
		raw    string
	}
	results := make(chan issued, clients)
	var reqs []map[string]any
	var tokens []string
	for i := 0; i < clients; i++ {
		u := e.register(fmt.Sprintf("concurrent-%d@example.com", i), "desktop")
		e.verifyEmail(u)
		_, pub := wgKeypair(t)
		dev := e.expect(e.do("POST", "/v1/devices", u.access, map[string]any{"name": "laptop", "platform": "linux", "wg_public_key": pub}), 201, "device")
		reqs = append(reqs, map[string]any{"device_id": dev.str("id"), "server_id": n.serverID, "protocol": "wireguard"})
		tokens = append(tokens, u.access)
	}
	start := make(chan struct{})
	var issue sync.WaitGroup
	for i := 0; i < clients; i++ {
		issue.Add(1)
		go func(i int) {
			defer issue.Done()
			<-start
			r := e.doNoFatal("POST", "/v1/vpn/config", tokens[i], reqs[i])
			addrs, _ := r.get("config", "interface", "addresses").([]any)
			a := ""
			if len(addrs) > 0 {
				a, _ = addrs[0].(string)
			}
			results <- issued{r.status, a, string(r.raw)}
		}(i)
	}
	close(start)
	issue.Wait()
	close(results)
	seen := map[string]bool{}
	for r := range results {
		if r.status != 200 {
			t.Errorf("concurrent issuance failed: %d %s", r.status, r.raw)
			continue
		}
		if seen[r.addr] {
			t.Errorf("address %s issued twice", r.addr)
		}
		seen[r.addr] = true
	}
}
