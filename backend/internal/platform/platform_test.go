package platform_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/netutil"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/secretbox"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/tokens"
	"github.com/patrikvpn/patrik-vpn/backend/internal/testutil"
)

func TestSecretbox(t *testing.T) {
	k1 := []byte(strings.Repeat("1", 32))
	k2 := []byte(strings.Repeat("2", 32))
	box1, err := secretbox.New(map[string][]byte{"v1": k1}, "v1")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box1.Seal([]byte("totp-seed"), []byte("mfa:user-a"))
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := box1.Open(sealed, []byte("mfa:user-a")); err != nil || string(pt) != "totp-seed" {
		t.Fatalf("open: %q %v", pt, err)
	}
	if _, err := box1.Open(sealed, []byte("mfa:user-b")); err == nil {
		t.Fatal("ciphertext accepted under different AAD (row swap)")
	}
	tampered := sealed[:len(sealed)-3] + "AAA"
	if _, err := box1.Open(tampered, []byte("mfa:user-a")); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	// Rotation: new active key, old values still readable and flagged.
	box2, _ := secretbox.New(map[string][]byte{"v1": k1, "v2": k2}, "v2")
	if _, err := box2.Open(sealed, []byte("mfa:user-a")); err != nil {
		t.Fatalf("rotated box cannot open old value: %v", err)
	}
	if !box2.NeedsRotation(sealed) {
		t.Fatal("old value should need rotation")
	}
	if _, err := secretbox.New(map[string][]byte{"v1": []byte("short")}, "v1"); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestTokens(t *testing.T) {
	a := tokens.New(tokens.PrefixRefresh)
	b := tokens.New(tokens.PrefixRefresh)
	if a == b || !tokens.HasPrefix(a, tokens.PrefixRefresh) || tokens.HasPrefix(a, tokens.PrefixNode) {
		t.Fatalf("bad tokens %q %q", a, b)
	}
	if !tokens.Equal(tokens.Hash(a), tokens.Hash(" "+a+" ")) {
		t.Fatal("hash should ignore surrounding whitespace")
	}
}

func TestMemoryLimiter(t *testing.T) {
	l := ratelimit.NewMemory()
	lim := ratelimit.Limit{Rate: 6, Period: time.Minute, Burst: 3}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if r, _ := l.Allow(ctx, "k", lim); !r.Allowed {
			t.Fatalf("burst request %d denied", i)
		}
	}
	r, _ := l.Allow(ctx, "k", lim)
	if r.Allowed || r.RetryAfter <= 0 || r.RetryAfter > 10*time.Second {
		t.Fatalf("expected denial with retry-after ~10s, got %+v", r)
	}
	if r, _ := l.Allow(ctx, "other", lim); !r.Allowed {
		t.Fatal("keys must be independent")
	}
}

func TestRedisLimiter(t *testing.T) {
	opts, err := redis.ParseURL(testutil.RedisURL(t))
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	defer client.Close()
	l := ratelimit.NewRedis(client)
	lim := ratelimit.Limit{Rate: 60, Period: time.Minute, Burst: 2}
	key := "test-" + time.Now().Format("150405.000000000")
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		r, err := l.Allow(ctx, key, lim)
		if err != nil || !r.Allowed {
			t.Fatalf("request %d: %+v %v", i, r, err)
		}
	}
	r, err := l.Allow(ctx, key, lim)
	if err != nil || r.Allowed || r.RetryAfter <= 0 {
		t.Fatalf("expected denial: %+v %v", r, err)
	}
}

func TestDecodeJSONStrict(t *testing.T) {
	type in struct {
		Name string `json:"name"`
	}
	cases := []struct {
		body, ct string
		status   int
	}{
		{`{"name":"a"}`, "application/json", 0},
		{`{"name":"a","admin":true}`, "application/json", 400},
		{`{"name":"a"}{"name":"b"}`, "application/json", 400},
		{`{"name":1}`, "application/json", 400},
		{``, "application/json", 400},
		{`{"name":"a"}`, "text/plain", 415},
		{`{"name":"` + strings.Repeat("x", httpx.MaxBodyBytes) + `"}`, "application/json", 413},
	}
	for i, c := range cases {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(c.body))
		r.Header.Set("Content-Type", c.ct)
		var dst in
		err := httpx.DecodeJSON(httptest.NewRecorder(), r, &dst)
		if c.status == 0 {
			if err != nil {
				t.Errorf("case %d: unexpected error %v", i, err)
			}
			continue
		}
		e, ok := err.(*httpx.Error)
		if !ok || e.Status != c.status {
			t.Errorf("case %d: got %v, want status %d", i, err, c.status)
		}
	}
}

func TestClientIPAndPrefix(t *testing.T) {
	res := netutil.ClientIPResolver{Trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "203.0.113.9:1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	if got := res.ClientIP(r); got.String() != "203.0.113.9" {
		t.Fatalf("untrusted peer must not be able to spoof XFF, got %s", got)
	}
	r.RemoteAddr = "10.1.2.3:443"
	r.Header.Set("X-Forwarded-For", "198.51.100.7, 10.9.9.9")
	if got := res.ClientIP(r); got.String() != "198.51.100.7" {
		t.Fatalf("expected first untrusted hop, got %s", got)
	}
	if p := netutil.Prefix(netip.MustParseAddr("198.51.100.77")); p != "198.51.100.0/24" {
		t.Fatalf("ipv4 prefix %s", p)
	}
	if p := netutil.Prefix(netip.MustParseAddr("2001:db8:1:2::5")); p != "2001:db8:1::/48" {
		t.Fatalf("ipv6 prefix %s", p)
	}
}
