package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/patrikvpn/patrik-vpn/backend/internal/app"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/testutil"
)

// newReplicas builds two API instances on one database (and, with redisURL,
// one Redis) — like two replicas behind a load balancer.
func newReplicas(t *testing.T, redisURL string) (*env, *env) {
	t.Helper()
	dbURL := testutil.NewDatabase(t)
	overrides := map[string]string{"PATRIK_TRUSTED_PROXIES": "127.0.0.1/32"}
	if redisURL != "" {
		overrides["PATRIK_REDIS_URL"] = redisURL
	}
	cfg := testutil.Config(t, dbURL, overrides)
	build := func() *env {
		mailer := &notify.CaptureMailer{}
		noMFA := false
		a, err := app.Build(context.Background(), cfg, app.Options{Mailer: mailer, AllowPrivateNodeIPs: true,
			PeerReadyTimeout: time.Second, LongPollMaxWait: 30 * time.Second, AdminRequireMFA: &noMFA})
		if err != nil {
			t.Fatalf("build app: %v", err)
		}
		srv := httptest.NewServer(a.Handler)
		t.Cleanup(func() {
			srv.Close()
			a.Close()
		})
		// Rate-limit state in a shared Redis outlives test runs: start from
		// random client addresses.
		return &env{t: t, app: a, srv: srv, mailer: mailer, nextIP: rand.IntN(60000)}
	}
	return build(), build()
}

// longPoll waits on replica e for a peer-set version newer than since.
func longPoll(e *env, credential string, since int64, wait int) (status int, version int64, took time.Duration) {
	start := time.Now()
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s/v1/node/peers?since=%d&wait=%d", e.srv.URL, since, wait), nil)
	req.Header.Set("Authorization", "Node "+credential)
	res, err := (&http.Client{Timeout: time.Duration(wait+10) * time.Second}).Do(req)
	if err != nil {
		return 0, 0, time.Since(start)
	}
	defer res.Body.Close()
	var body struct {
		Version int64 `json:"version"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body.Version, time.Since(start)
}

// fanOut issues a configuration on replica a while the node long-polls
// replica b, and reports how b's long-poll ended.
func fanOut(t *testing.T, a, b *env, wait int) (status int, version, before int64, took, polled time.Duration) {
	op := a.makeStaff("fanout-ops@example.com", "infra_operator")
	n := a.provisionNode(op, "Oslo", "NO", "free", false, "10.72.0.0/24", "fd72::/64")
	st, v0, _ := longPoll(b, n.credential, 0, 1)
	if st != http.StatusOK {
		t.Fatalf("initial peer set: status %d", st)
	}
	type result struct {
		status  int
		version int64
		ended   time.Time
	}
	done := make(chan result, 1)
	pollStart := time.Now()
	go func() {
		s, v, _ := longPoll(b, n.credential, v0, wait)
		done <- result{s, v, time.Now()}
	}()
	time.Sleep(500 * time.Millisecond) // b is now blocked in the long-poll
	u := a.register("fanout-user@example.com", "desktop")
	a.verifyEmail(u)
	_, pub := wgKeypair(t)
	dev := a.expect(a.do("POST", "/v1/devices", u.access, map[string]any{"name": "laptop", "platform": "linux", "wg_public_key": pub}), 201, "device")
	issued := time.Now()
	a.expect(a.do("POST", "/v1/vpn/config", u.access, map[string]any{"device_id": dev.str("id"), "server_id": n.serverID, "protocol": "wireguard"}), 200, "config on replica a")
	r := <-done
	// Time from the issuance on replica a to replica b answering the node.
	return r.status, r.version, v0, r.ended.Sub(issued), r.ended.Sub(pollStart)
}

// TestPeerNotificationsFanOutAcrossReplicas: with Redis, a change made on one
// API replica wakes a node agent long-polling another replica at once; the
// in-memory broker (control) only reaches it after the long-poll times out.
func TestPeerNotificationsFanOutAcrossReplicas(t *testing.T) {
	redisURL := os.Getenv("PATRIK_TEST_REDIS_URL")
	if redisURL == "" {
		if os.Getenv("PATRIK_REQUIRE_INTEGRATION") == "1" {
			t.Fatal("PATRIK_TEST_REDIS_URL is required")
		}
		t.Skip("PATRIK_TEST_REDIS_URL not set")
	}
	t.Run("redis", func(t *testing.T) {
		a, b := newReplicas(t, redisURL)
		status, version, before, took, _ := fanOut(t, a, b, 20)
		if status != http.StatusOK || version <= before {
			t.Fatalf("replica b did not deliver the new peer set: status %d version %d (before %d)", status, version, before)
		}
		if took > 5*time.Second {
			t.Fatalf("replica b answered after %s; the Redis fan-out should wake it immediately", took)
		}
		t.Logf("replica b woke after %s with peer-set version %d (was %d)", took.Round(time.Millisecond), version, before)
	})
	t.Run("memory_broker_control", func(t *testing.T) {
		a, b := newReplicas(t, "")
		status, _, _, took, polled := fanOut(t, a, b, 8)
		if took <= 0 {
			t.Fatalf("control invalid: the long-poll ended before the configuration was issued")
		}
		if status != http.StatusNoContent || polled < 7*time.Second {
			t.Fatalf("without Redis the other replica cannot be woken (status %d after %s); the test would not detect a broken fan-out", status, polled)
		}
		t.Logf("control: without Redis replica b only returned at its long-poll timeout (%s, status %d)", polled.Round(time.Millisecond), status)
	})
}
