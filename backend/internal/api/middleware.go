// Package api assembles the HTTP server: middleware, guards and routing.
package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/patrikvpn/patrik-vpn/backend/internal/auth"
	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/logging"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/netutil"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
)

// Metrics are the HTTP Prometheus collectors.
type Metrics struct {
	Requests *prometheus.CounterVec
	Latency  *prometheus.HistogramVec
}

// NewMetrics registers HTTP metrics on reg.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "patrik_http_requests_total", Help: "HTTP requests by route and status class."}, []string{"route", "code"}),
		Latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "patrik_http_request_duration_seconds", Help: "HTTP request latency by route.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30}}, []string{"route"}),
	}
	reg.MustRegister(m.Requests, m.Latency)
	return m
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying writer (flush, deadlines).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func newRequestID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// observe adds request id, client metadata, structured access logs, metrics
// and panic recovery. Client IPs are never logged; only the coarse prefix is
// kept in the request context for security events.
func observe(next http.Handler, ipr netutil.ClientIPResolver, m *Metrics, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rid := r.Header.Get("X-Request-ID")
		if len(rid) == 0 || len(rid) > 64 || strings.ContainsAny(rid, "\r\n\" ") {
			rid = newRequestID()
		}
		ip := ipr.ClientIP(r)
		ctx := authn.WithMeta(r.Context(), authn.Meta{RequestID: rid, IP: ip, IPPrefix: netutil.Prefix(ip), UserAgent: r.UserAgent()})
		ctx = logging.WithAttrs(ctx, slog.String("request_id", rid))
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", rid)
		rec := &statusRecorder{ResponseWriter: w}
		_, route := mux.Handler(r)
		if route == "" {
			route = "unmatched"
		}
		defer func() {
			if rv := recover(); rv != nil {
				slog.ErrorContext(ctx, "panic", "panic", fmt.Sprint(rv), "stack", string(debug.Stack()))
				if rec.status == 0 {
					httpx.WriteError(rec, r, fmt.Errorf("panic: %v", rv))
				}
			}
			dur := time.Since(start)
			code := rec.status
			if code == 0 {
				code = http.StatusOK
			}
			m.Requests.WithLabelValues(route, strconv.Itoa(code/100)+"xx").Inc()
			m.Latency.WithLabelValues(route).Observe(dur.Seconds())
			level := slog.LevelInfo
			if code >= 500 {
				level = slog.LevelError
			}
			slog.Log(ctx, level, "http request", "method", r.Method, "route", route, "status", code,
				"duration_ms", dur.Milliseconds(), "bytes", rec.bytes)
		}()
		next.ServeHTTP(rec, r)
	})
}

// securityHeaders sets conservative headers on every API response.
func securityHeaders(next http.Handler, hsts bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cross-Origin-Resource-Policy", "same-site")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// cors allows credentialed requests only from configured origins.
func cors(next http.Handler, origins []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allowed := origin != "" && slices.Contains(origins, origin)
		if allowed {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Expose-Headers", "X-Request-ID, Retry-After")
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if !allowed {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Patrik-CSRF, X-Request-ID")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// guard builds the authn.Guard used by domain handlers.
func guard(svc *auth.Service, limiter ratelimit.Limiter) authn.Guard {
	requireUser := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || raw == "" {
				httpx.WriteError(w, r, httpx.ErrUnauthorized)
				return
			}
			p, err := svc.Authenticate(r.Context(), strings.TrimSpace(raw))
			if err != nil {
				httpx.WriteError(w, r, err)
				return
			}
			ctx := authn.WithPrincipal(r.Context(), p)
			ctx = logging.WithAttrs(ctx, slog.String("user_id", p.UserID.String()))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
	requirePerm := func(perm string) authn.Middleware {
		return func(next http.Handler) http.Handler {
			return requireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p := authn.MustPrincipal(r)
				if !p.Can(perm) {
					httpx.WriteError(w, r, httpx.ErrForbidden)
					return
				}
				if svc.AdminRequiresMFA() && !p.MFA {
					httpx.WriteError(w, r, httpx.NewError(http.StatusForbidden, "mfa_required", "administrative actions require a session signed in with two-factor authentication"))
					return
				}
				next.ServeHTTP(w, r)
			}))
		}
	}
	rateLimit := func(bucket string, l ratelimit.Limit) authn.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key := bucket + ":ip:" + limitAddr(authn.MetaFrom(r.Context()).IP)
				if p, ok := authn.FromContext(r.Context()); ok {
					key = bucket + ":user:" + p.UserID.String()
				}
				res, err := limiter.Allow(r.Context(), key, l)
				if err != nil {
					// Fail open on limiter outages but make it visible.
					slog.ErrorContext(r.Context(), "rate limiter unavailable", "err", err)
				} else if !res.Allowed {
					e := *httpx.ErrRateLimited
					e.RetryAfter = int(res.RetryAfter.Seconds()) + 1
					httpx.WriteError(w, r, &e)
					return
				}
				next.ServeHTTP(w, r)
			})
		}
	}
	return authn.Guard{RequireUser: requireUser, RequirePermission: requirePerm, RateLimit: rateLimit}
}

// limitAddr is the anonymous rate-limit identity: the full IPv4 address, or the
// /64 for IPv6 (a single subscriber usually controls a whole /64). It is only
// held transiently in limiter state and never persisted.
func limitAddr(a netip.Addr) string {
	if !a.IsValid() {
		return "unknown"
	}
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}
