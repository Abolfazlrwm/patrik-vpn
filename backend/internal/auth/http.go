package auth

import (
	"net/http"
	"time"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
)

// RefreshCookie is the HttpOnly cookie used by browser clients.
const RefreshCookie = "patrik_rt"

// CSRFHeader must accompany cookie-authenticated refresh/logout requests. A
// custom header cannot be sent cross-origin without a CORS preflight, which the
// API only grants to configured origins.
const CSRFHeader = "X-Patrik-CSRF"

// CookieConfig controls the refresh cookie.
type CookieConfig struct {
	Secure bool
	Domain string
}

// Handler exposes the auth endpoints.
type Handler struct {
	Svc    *Service
	Cookie CookieConfig
}

// Limits for abuse-prone endpoints.
var (
	limitLogin    = ratelimit.Limit{Rate: 10, Period: time.Minute, Burst: 5}
	limitRegister = ratelimit.Limit{Rate: 5, Period: time.Hour, Burst: 3}
	limitEmail    = ratelimit.Limit{Rate: 5, Period: time.Hour, Burst: 2}
	limitRefresh  = ratelimit.Limit{Rate: 60, Period: time.Minute, Burst: 20}
	limitMFA      = ratelimit.Limit{Rate: 10, Period: time.Minute, Burst: 5}
)

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	mux.Handle("POST /v1/auth/register", g.RateLimit("register", limitRegister)(http.HandlerFunc(h.register)))
	mux.Handle("POST /v1/auth/login", g.RateLimit("login", limitLogin)(http.HandlerFunc(h.login)))
	mux.Handle("POST /v1/auth/refresh", g.RateLimit("refresh", limitRefresh)(http.HandlerFunc(h.refresh)))
	mux.Handle("POST /v1/auth/logout", g.RequireUser(http.HandlerFunc(h.logout)))
	mux.Handle("POST /v1/auth/verify-email", g.RateLimit("verify", limitLogin)(http.HandlerFunc(h.verifyEmail)))
	mux.Handle("POST /v1/auth/resend-verification", authn.Chain(http.HandlerFunc(h.resend), g.RequireUser, g.RateLimit("resend", limitEmail)))
	mux.Handle("POST /v1/auth/password/forgot", g.RateLimit("forgot", limitEmail)(http.HandlerFunc(h.forgot)))
	mux.Handle("POST /v1/auth/password/reset", g.RateLimit("reset", limitLogin)(http.HandlerFunc(h.reset)))
	mux.Handle("POST /v1/auth/password/change", authn.Chain(http.HandlerFunc(h.change), g.RequireUser, g.RateLimit("change", limitMFA)))
	mux.Handle("POST /v1/auth/mfa/setup", g.RequireUser(http.HandlerFunc(h.mfaSetup)))
	mux.Handle("POST /v1/auth/mfa/enable", authn.Chain(http.HandlerFunc(h.mfaEnable), g.RequireUser, g.RateLimit("mfa", limitMFA)))
	mux.Handle("POST /v1/auth/mfa/disable", authn.Chain(http.HandlerFunc(h.mfaDisable), g.RequireUser, g.RateLimit("mfa", limitMFA)))
}

func (h *Handler) respond(w http.ResponseWriter, status int, res *Result, client string) {
	if client == "web" || client == "admin" {
		h.setCookie(w, res.RefreshToken, res.RefreshExpires)
		res.RefreshToken = "" // browsers never see the refresh token
	}
	httpx.WriteJSON(w, status, res)
}

// The cookie is scoped to /v1/auth/ so it is never sent to other endpoints.
func (h *Handler) setCookie(w http.ResponseWriter, value string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: RefreshCookie, Value: value, Path: "/v1/auth/", Domain: h.Cookie.Domain,
		Expires: exp, HttpOnly: true, Secure: h.Cookie.Secure, SameSite: http.SameSiteStrictMode,
	})
}

func (h *Handler) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: RefreshCookie, Value: "", Path: "/v1/auth/", Domain: h.Cookie.Domain,
		MaxAge: -1, HttpOnly: true, Secure: h.Cookie.Secure, SameSite: http.SameSiteStrictMode})
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var in RegisterInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	res, err := h.Svc.Register(r.Context(), in)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.respond(w, http.StatusCreated, res, defaultClient(in.Client))
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var in LoginInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	res, err := h.Svc.Login(r.Context(), in)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.respond(w, http.StatusOK, res, defaultClient(in.Client))
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	if r.ContentLength != 0 {
		if err := httpx.DecodeJSON(w, r, &in); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	fromCookie := false
	if in.RefreshToken == "" {
		c, err := r.Cookie(RefreshCookie)
		if err != nil || c.Value == "" {
			httpx.WriteError(w, r, httpx.NewError(http.StatusUnauthorized, "invalid_refresh_token", "no refresh token supplied"))
			return
		}
		if r.Header.Get(CSRFHeader) != "1" {
			httpx.WriteError(w, r, httpx.NewError(http.StatusForbidden, "csrf_check_failed", "missing CSRF header"))
			return
		}
		in.RefreshToken, fromCookie = c.Value, true
	}
	res, err := h.Svc.Refresh(r.Context(), in.RefreshToken)
	if err != nil {
		if fromCookie {
			h.clearCookie(w)
		}
		httpx.WriteError(w, r, err)
		return
	}
	if fromCookie {
		h.setCookie(w, res.RefreshToken, res.RefreshExpires)
		res.RefreshToken = ""
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	if err := h.Svc.Logout(r.Context(), p.UserID, p.SessionID); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.clearCookie(w)
	httpx.NoContent(w)
}

func (h *Handler) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := h.Svc.VerifyEmail(r.Context(), in.Token); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) resend(w http.ResponseWriter, r *http.Request) {
	if err := h.Svc.ResendVerification(r.Context(), authn.MustPrincipal(r).UserID); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]string{"status": "sent"})
}

func (h *Handler) forgot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := h.Svc.ForgotPassword(r.Context(), in.Email); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]string{"status": "if the account exists, an e-mail was sent"})
}

func (h *Handler) reset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := h.Svc.ResetPassword(r.Context(), in.Token, in.NewPassword); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) change(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := h.Svc.ChangePassword(r.Context(), p.UserID, p.SessionID, in.CurrentPassword, in.NewPassword); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) mfaSetup(w http.ResponseWriter, r *http.Request) {
	res, err := h.Svc.SetupMFA(r.Context(), authn.MustPrincipal(r).UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) mfaEnable(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	codes, err := h.Svc.EnableMFA(r.Context(), authn.MustPrincipal(r).UserID, in.Code)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (h *Handler) mfaDisable(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := h.Svc.DisableMFA(r.Context(), authn.MustPrincipal(r).UserID, in.Password, in.Code); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func defaultClient(c string) string {
	if c == "" {
		return "web"
	}
	return c
}
