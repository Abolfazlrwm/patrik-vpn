package daemon

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/platform"
)

// TestImportedProfileLiveEndpoint connects to a real WireGuard server from an
// imported .conf, in userspace (netstack) mode: no administrator rights, no
// system routes/DNS changes. Opt-in, because it needs the network and a real
// profile: PATRIK_LIVE_PROFILE=<path to .conf>.
func TestImportedProfileLiveEndpoint(t *testing.T) {
	path := os.Getenv("PATRIK_LIVE_PROFILE")
	if path == "" {
		t.Skip("PATRIK_LIVE_PROFILE not set")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(t.TempDir(), platform.Netstack{}, slog.New(slog.NewTextHandler(io.Discard, nil)), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteToken(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(d.Handler("127.0.0.1:0"))
	defer srv.Close()
	code, out := call(t, srv, d.Token, "POST", "/v1/profiles", map[string]string{"name": "live", "config": string(raw)})
	if code != 201 {
		t.Fatalf("import: %d %v", code, out)
	}
	start := time.Now()
	code, out = call(t, srv, d.Token, "POST", "/v1/profiles/"+out["id"].(string)+"/connect", map[string]any{"settings": map[string]any{}})
	if code != 200 || out["state"] != "connected" {
		t.Fatalf("connect: %d %v", code, out)
	}
	t.Logf("handshake confirmed after %s", time.Since(start).Round(time.Millisecond))
	time.Sleep(3 * time.Second)
	st := d.Engine.Statistics()
	t.Logf("counters: rx=%d tx=%d bytes, handshake age %v s", st.RxBytes, st.TxBytes, deref(st.HandshakeAgeSec))
	if st.RxBytes == 0 {
		t.Fatal("no bytes received from the server")
	}
	diag := d.Engine.Diagnostics(context.Background())
	for _, c := range diag.Checks {
		t.Logf("diagnostic %s: %s %s", c.ID, c.Status, c.Detail)
	}
	call(t, srv, d.Token, "POST", "/v1/disconnect", nil)
}

func deref(f *float64) float64 {
	if f == nil {
		return -1
	}
	return *f
}
