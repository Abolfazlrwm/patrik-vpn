package daemon

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/engine"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
	"github.com/patrikvpn/patrik-vpn/networking/probe"
)

// Handler returns the localhost API. Every request must carry the IPC token
// and target the loopback host (prevents DNS-rebinding from web pages).
func (d *Daemon) Handler(listenAddr string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", d.status)
	mux.HandleFunc("POST /v1/connect", d.connectHTTP)
	mux.HandleFunc("POST /v1/disconnect", d.disconnect)
	mux.HandleFunc("POST /v1/reconnect", d.reconnect)
	mux.HandleFunc("GET /v1/diagnostics", d.diagnostics)
	mux.HandleFunc("GET /v1/capabilities", d.capabilities)
	mux.HandleFunc("GET /v1/key", d.key)
	mux.HandleFunc("POST /v1/key/rotate", d.rotate)
	mux.HandleFunc("POST /v1/key/commit", d.commit)
	mux.HandleFunc("POST /v1/key/discard", d.discard)
	mux.HandleFunc("POST /v1/latency", d.latency)
	mux.HandleFunc("GET /v1/settings", d.getSettings)
	mux.HandleFunc("PUT /v1/settings", d.putSettings)
	mux.HandleFunc("GET /v1/profiles", d.listProfiles)
	mux.HandleFunc("POST /v1/profiles", d.importProfile)
	mux.HandleFunc("DELETE /v1/profiles/{id}", d.deleteProfile)
	mux.HandleFunc("POST /v1/profiles/{id}/connect", d.connectProfile)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		if host != "127.0.0.1" && host != "localhost" && r.Host != listenAddr {
			writeErr(w, http.StatusForbidden, "bad_host", "requests must target the loopback address")
			return
		}
		if r.Header.Get("Origin") != "" && !trustedOrigin(r.Header.Get("Origin")) {
			writeErr(w, http.StatusForbidden, "bad_origin", "browser origins are not allowed")
			return
		}
		tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if d.Token == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(d.Token)) != 1 {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "missing or invalid IPC token")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

// trustedOrigin admits the Tauri webview origins only.
func trustedOrigin(o string) bool {
	return o == "tauri://localhost" || o == "http://tauri.localhost" || o == "https://tauri.localhost"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json", err.Error())
		return false
	}
	return true
}

type statusResponse struct {
	engine.Status
	Stats     engine.Stats `json:"stats"`
	Recovered bool         `json:"blocked_after_unexpected_exit"`
	Settings  Settings     `json:"settings"`
}

func (d *Daemon) status(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{Status: d.Engine.Status(), Stats: d.Engine.Statistics(), Recovered: d.Recovered(), Settings: d.SettingsSnapshot()})
}

func (d *Daemon) connectHTTP(w http.ResponseWriter, r *http.Request) {
	var req engine.ConnectRequest
	if !decode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	d.connectResult(w, r, d.Connect(ctx, req))
}

func (d *Daemon) connectResult(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		var ce *engine.ConnectError
		code := "connect_failed"
		status := http.StatusBadGateway
		if errors.As(err, &ce) {
			code = ce.Code
			switch code {
			case "invalid_configuration", "unsupported_feature":
				status = http.StatusUnprocessableEntity
			case "profile_not_found":
				status = http.StatusNotFound
			}
		}
		writeErr(w, status, code, err.Error())
		return
	}
	d.status(w, r)
}

func (d *Daemon) listProfiles(w http.ResponseWriter, _ *http.Request) {
	list, err := d.Profiles.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "profiles_unavailable", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": list})
}

func (d *Daemon) importProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		Config string `json:"config"`
	}
	if !decode(w, r, &req) {
		return
	}
	p, err := d.Profiles.Import(req.Name, req.Config)
	switch {
	case errors.Is(err, ErrTooManyProfiles):
		writeErr(w, http.StatusConflict, "too_many_profiles", err.Error())
	case err != nil:
		// Parser errors never contain key material.
		writeErr(w, http.StatusUnprocessableEntity, "invalid_configuration", err.Error())
	default:
		writeJSON(w, http.StatusCreated, p)
	}
}

func (d *Daemon) deleteProfile(w http.ResponseWriter, r *http.Request) {
	err := d.DeleteProfile(r.PathValue("id"))
	switch {
	case errors.Is(err, ErrProfileNotFound):
		writeErr(w, http.StatusNotFound, "profile_not_found", err.Error())
	case errors.Is(err, errProfileInUse):
		writeErr(w, http.StatusConflict, "profile_in_use", err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "profile_error", err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (d *Daemon) connectProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Settings engine.Settings `json:"settings"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	d.connectResult(w, r, d.ConnectProfile(ctx, r.PathValue("id"), req.Settings))
}

func (d *Daemon) disconnect(w http.ResponseWriter, r *http.Request) {
	if err := d.Disconnect(r.Context()); err != nil {
		writeErr(w, http.StatusInternalServerError, "disconnect_failed", err.Error())
		return
	}
	d.status(w, r)
}

func (d *Daemon) reconnect(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := d.Engine.Reconnect(ctx); err != nil {
		writeErr(w, http.StatusBadGateway, "reconnect_failed", err.Error())
		return
	}
	d.status(w, r)
}

func (d *Daemon) diagnostics(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, d.Engine.Diagnostics(ctx))
}

func (d *Daemon) capabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version": Version, "platform": d.Platform.Name(), "capabilities": d.Platform.Capabilities(),
		"xray_available": d.XrayAvailable(), "system_wide": d.Platform.Name() != (platform.Netstack{}).Name(),
	})
}

func (d *Daemon) key(w http.ResponseWriter, _ *http.Request) {
	pub, err := d.Keys.Public()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "key_unavailable", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": pub.String()})
}

func (d *Daemon) rotate(w http.ResponseWriter, _ *http.Request) {
	pub, err := d.Keys.Rotate()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "key_rotation_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"pending_public_key": pub.String()})
}

func (d *Daemon) commit(w http.ResponseWriter, _ *http.Request) {
	pub, err := d.Keys.Commit()
	if err != nil {
		writeErr(w, http.StatusConflict, "no_pending_key", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": pub.String()})
}

func (d *Daemon) discard(w http.ResponseWriter, _ *http.Request) {
	if err := d.Keys.Discard(); err != nil {
		writeErr(w, http.StatusInternalServerError, "key_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *Daemon) latency(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Targets []probe.Target `json:"targets"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Targets) > 200 {
		writeErr(w, http.StatusBadRequest, "too_many_targets", "at most 200 targets")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{"results": probe.Measure(ctx, req.Targets, 2, 24, 2*time.Second),
		"method": "tcp-connect"})
}

func (d *Daemon) getSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, d.SettingsSnapshot())
}

func (d *Daemon) putSettings(w http.ResponseWriter, r *http.Request) {
	var s Settings
	if !decode(w, r, &s) {
		return
	}
	if err := d.UpdateSettings(s); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "unsupported_feature", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d.SettingsSnapshot())
}
