package api

import (
	"context"
	_ "embed"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/patrikvpn/patrik-vpn/backend/internal/account"
	"github.com/patrikvpn/patrik-vpn/backend/internal/admin"
	"github.com/patrikvpn/patrik-vpn/backend/internal/auth"
	"github.com/patrikvpn/patrik-vpn/backend/internal/billing"
	"github.com/patrikvpn/patrik-vpn/backend/internal/devices"
	"github.com/patrikvpn/patrik-vpn/backend/internal/nodes"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/netutil"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/support"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
)

//go:embed openapi.yaml
var openAPISpec []byte

// OpenAPISpec returns the embedded OpenAPI document.
func OpenAPISpec() []byte { return openAPISpec }

// Deps are the assembled services.
type Deps struct {
	Pool           *pgxpool.Pool
	Redis          redis.UniversalClient
	Auth           *auth.Service
	Cookie         auth.CookieConfig
	Limiter        ratelimit.Limiter
	VPN            *vpn.Service
	Billing        *billing.Service
	Nodes          *nodes.Handler
	Devices        *devices.Handler
	Admin          *admin.Handler
	Account        *account.Handler
	Metrics        *Metrics
	IPResolver     netutil.ClientIPResolver
	CORSOrigins    []string
	HSTS           bool
}

// NewHandler builds the complete HTTP handler.
func NewHandler(d Deps) (http.Handler, *http.ServeMux) {
	mux := http.NewServeMux()
	g := guard(d.Auth, d.Limiter)

	(&auth.Handler{Svc: d.Auth, Cookie: d.Cookie}).Register(mux, g)
	d.Account.Register(mux, g)
	d.Devices.Register(mux, g)
	(&vpn.Handler{Svc: d.VPN}).Register(mux, g)
	(&billing.Handler{Svc: d.Billing}).Register(mux, g)
	(&support.Handler{Pool: d.Pool}).Register(mux, g)
	(&notify.Handler{Pool: d.Pool}).Register(mux, g)
	d.Admin.Register(mux, g)
	d.Nodes.Register(mux)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		checks := map[string]string{"database": "ok"}
		status := http.StatusOK
		if err := d.Pool.Ping(ctx); err != nil {
			checks["database"], status = "unavailable", http.StatusServiceUnavailable
		}
		if d.Redis != nil {
			checks["redis"] = "ok"
			if err := d.Redis.Ping(ctx).Err(); err != nil {
				checks["redis"], status = "unavailable", http.StatusServiceUnavailable
			}
		}
		httpx.WriteJSON(w, status, checks)
	})
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(openAPISpec)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, httpx.ErrNotFound)
	})

	var h http.Handler = mux
	h = cors(h, d.CORSOrigins)
	h = securityHeaders(h, d.HSTS)
	h = observe(h, d.IPResolver, d.Metrics, mux)
	return h, mux
}
