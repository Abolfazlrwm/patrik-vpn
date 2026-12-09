package vpn

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/entitlements"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
)

// Handler serves /v1/vpn/* and /v1/status.
type Handler struct {
	Svc *Service
}

var limitConfig = ratelimit.Limit{Rate: 30, Period: time.Minute, Burst: 10}

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	mux.Handle("GET /v1/vpn/servers", g.RequireUser(http.HandlerFunc(h.servers)))
	mux.HandleFunc("GET /v1/vpn/protocols", h.protocols)
	mux.Handle("POST /v1/vpn/config", authn.Chain(http.HandlerFunc(h.issue), g.RequireUser, g.RateLimit("vpn-config", limitConfig)))
	mux.Handle("DELETE /v1/vpn/config/{id}", g.RequireUser(http.HandlerFunc(h.revoke)))
	mux.Handle("GET /v1/vpn/limits", g.RequireUser(http.HandlerFunc(h.limits)))
	mux.HandleFunc("GET /v1/vpn/routing-policy", h.policy)
	mux.Handle("POST /v1/vpn/recommend", g.RequireUser(http.HandlerFunc(h.recommend)))
	mux.HandleFunc("GET /v1/status", h.status)
}

func (h *Handler) servers(w http.ResponseWriter, r *http.Request) {
	servers, err := h.Svc.Catalog.List(r.Context())
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"servers": servers})
}

type protocol struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Description         string `json:"description"`
	RequiresObfuscation bool   `json:"requires_obfuscation_plan"`
	Enabled             bool   `json:"enabled"`
}

func (h *Handler) protocols(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Svc.Pool.Query(r.Context(), `SELECT id, name, description, requires_obfuscation, enabled FROM vpn_protocols ORDER BY sort_order`)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (protocol, error) {
		var p protocol
		err := row.Scan(&p.ID, &p.Name, &p.Description, &p.RequiresObfuscation, &p.Enabled)
		return p, err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"protocols": list})
}

func (h *Handler) issue(w http.ResponseWriter, r *http.Request) {
	var req ConfigRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	v.Check(req.DeviceID != uuid.Nil, "device_id", "required")
	v.Check(req.ServerID != uuid.Nil, "server_id", "required")
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	resp, err := h.Svc.IssueConfig(r.Context(), authn.MustPrincipal(r), req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	if err := h.Svc.RevokeConfig(r.Context(), authn.MustPrincipal(r), id); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) limits(w http.ResponseWriter, r *http.Request) {
	ent, err := entitlements.ForUser(r.Context(), h.Svc.Pool, authn.MustPrincipal(r).UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ent)
}

func (h *Handler) policy(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=3600")
	httpx.WriteJSON(w, http.StatusOK, Policy())
}

type recommendRequest struct {
	Protocol    string `json:"protocol"`
	CountryCode string `json:"country_code"`
	Region      string `json:"region"`
	Latencies   []struct {
		ServerID string   `json:"server_id"`
		RTTMS    *float64 `json:"rtt_ms"`
		Failed   bool     `json:"failed"`
	} `json:"latencies"`
	Limit int `json:"limit"`
}

func (h *Handler) recommend(w http.ResponseWriter, r *http.Request) {
	var req recommendRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if len(req.Latencies) > 500 {
		httpx.WriteError(w, r, httpx.BadRequest("too_many_entries", "at most 500 latency samples"))
		return
	}
	ent, err := entitlements.ForUser(r.Context(), h.Svc.Pool, authn.MustPrincipal(r).UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	servers, err := h.Svc.Catalog.List(r.Context())
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	lat := map[string]*float64{}
	failed := map[string]bool{}
	for _, l := range req.Latencies {
		if l.RTTMS != nil && (*l.RTTMS < 0 || *l.RTTMS > 60_000) {
			continue
		}
		lat[l.ServerID] = l.RTTMS
		failed[l.ServerID] = l.Failed
	}
	if req.Protocol == "" {
		req.Protocol = "wireguard"
	}
	ranked := Rank(ToCandidates(servers, lat, failed), Preference{Protocol: req.Protocol, CountryCode: req.CountryCode,
		Region: req.Region, PremiumPlan: ent.Tier == "premium"})
	if req.Limit <= 0 || req.Limit > len(ranked) {
		req.Limit = len(ranked)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ranking": ranked[:req.Limit]})
}

// status is a public, cache-friendly service status summary (no node identities).
func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	servers, err := h.Svc.Catalog.List(r.Context())
	if err != nil {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"api": "degraded"})
		return
	}
	type country struct {
		CountryCode string `json:"country_code"`
		Online      int    `json:"online"`
		Total       int    `json:"total"`
	}
	byCountry := map[string]*country{}
	var order []string
	online := 0
	for _, s := range servers {
		c, ok := byCountry[s.CountryCode]
		if !ok {
			c = &country{CountryCode: s.CountryCode}
			byCountry[s.CountryCode] = c
			order = append(order, s.CountryCode)
		}
		c.Total++
		if s.Status == "online" {
			c.Online++
			online++
		}
	}
	list := make([]country, 0, len(order))
	for _, cc := range order {
		list = append(list, *byCountry[cc])
	}
	w.Header().Set("Cache-Control", "public, max-age=30")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"api": "operational", "servers_online": online, "servers_total": len(servers), "countries": list,
		"checked_at": time.Now().UTC(),
	})
}
