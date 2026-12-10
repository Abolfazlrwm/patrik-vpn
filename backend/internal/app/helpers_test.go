package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/patrikvpn/patrik-vpn/backend/internal/app"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/testutil"
)

type env struct {
	t      *testing.T
	app    *app.App
	srv    *httptest.Server
	mailer *notify.CaptureMailer
	nextIP int
}

// clientIP returns a distinct documentation-range address per call so that
// per-IP rate limits apply per simulated client (the test server trusts
// 127.0.0.1 as a reverse proxy).
func (e *env) clientIP() string {
	e.nextIP++
	return fmt.Sprintf("198.51.%d.%d", 100+e.nextIP/250, 1+e.nextIP%250)
}

func newEnv(t *testing.T, overrides map[string]string) *env {
	t.Helper()
	dbURL := testutil.NewDatabase(t)
	if overrides == nil {
		overrides = map[string]string{}
	}
	if _, ok := overrides["PATRIK_TRUSTED_PROXIES"]; !ok {
		overrides["PATRIK_TRUSTED_PROXIES"] = "127.0.0.1/32"
	}
	cfg := testutil.Config(t, dbURL, overrides)
	mailer := &notify.CaptureMailer{}
	noMFA := false
	a, err := app.Build(context.Background(), cfg, app.Options{Mailer: mailer, AllowPrivateNodeIPs: true,
		PeerReadyTimeout: 2 * time.Second, LongPollMaxWait: 3 * time.Second, AdminRequireMFA: &noMFA})
	if err != nil {
		t.Fatalf("build app: %v", err)
	}
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(func() {
		srv.Close()
		a.Close()
	})
	return &env{t: t, app: a, srv: srv, mailer: mailer}
}

type resp struct {
	status int
	body   map[string]any
	raw    []byte
	header http.Header
}

func (r resp) str(path ...string) string {
	v := r.get(path...)
	s, _ := v.(string)
	return s
}

func (r resp) get(path ...string) any {
	var cur any = r.body
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

func (r resp) errCode() string { return r.str("error", "code") }

func (e *env) do(method, path, token string, body any, headers ...string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		if strings.HasPrefix(token, "pvn_") {
			req.Header.Set("Authorization", "Node "+token)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	req.Header.Set("X-Forwarded-For", e.clientIP())
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, raw: raw, header: res.Header}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

// doNoFatal is do() for goroutines: transport errors become status 0.
func (e *env) doNoFatal(method, path, token string, body any) resp {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return resp{raw: []byte(err.Error())}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, raw: raw, header: res.Header}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (e *env) expect(r resp, status int, ctx string) resp {
	e.t.Helper()
	if r.status != status {
		e.t.Fatalf("%s: status %d (want %d): %s", ctx, r.status, status, string(r.raw))
	}
	return r
}

// tokenFromMail extracts the ?token= value from the last e-mail to addr.
func (e *env) tokenFromMail(addr string) string {
	e.t.Helper()
	m, ok := e.mailer.Last(addr)
	if !ok {
		e.t.Fatalf("no e-mail to %s", addr)
	}
	i := strings.Index(m.Text, "?token=")
	if i < 0 {
		e.t.Fatalf("no token in mail: %s", m.Text)
	}
	raw := m.Text[i+1:]
	if j := strings.IndexAny(raw, " \n"); j >= 0 {
		raw = raw[:j]
	}
	q, _ := url.ParseQuery(raw)
	return q.Get("token")
}

type user struct {
	email, password, access, refresh string
}

func (e *env) register(email, client string) user {
	e.t.Helper()
	u := user{email: email, password: "a sufficiently long passphrase 42"}
	r := e.expect(e.do("POST", "/v1/auth/register", "", map[string]any{"email": email, "password": u.password, "client": client},
		"X-Forwarded-For", e.clientIP()), 201, "register")
	u.access, u.refresh = r.str("access_token"), r.str("refresh_token")
	return u
}

func (e *env) verifyEmail(u user) {
	e.t.Helper()
	e.expect(e.do("POST", "/v1/auth/verify-email", "", map[string]any{"token": e.tokenFromMail(u.email)}), 204, "verify email")
}

func (e *env) login(u user, client string, extra map[string]any) resp {
	body := map[string]any{"email": u.email, "password": u.password, "client": client}
	for k, v := range extra {
		body[k] = v
	}
	return e.do("POST", "/v1/auth/login", "", body, "X-Forwarded-For", e.clientIP())
}

// makeStaff grants a role directly in the database and returns a fresh admin session.
func (e *env) makeStaff(email, role string) user {
	e.t.Helper()
	u := e.register(email, "web")
	if _, err := e.app.Pool.Exec(context.Background(), `INSERT INTO user_roles (user_id, role_id) SELECT id, $2 FROM users WHERE email = $1`, email, role); err != nil {
		e.t.Fatal(err)
	}
	r := e.expect(e.login(u, "admin", nil), 200, "staff login")
	u.access = r.str("access_token")
	return u
}

// wgKeypair returns a WireGuard key pair (base64).
func wgKeypair(t *testing.T) (priv, pub string) {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	p, err := curve25519.X25519(k, curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k), base64.StdEncoding.EncodeToString(p)
}
