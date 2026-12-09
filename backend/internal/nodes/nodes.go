// Package nodes implements the API used by VPN node agents. Agents pull their
// desired peer set (long-poll) and push heartbeats; nodes expose no inbound
// management port. Agents authenticate with a per-node credential whose hash
// is stored in vpn_nodes.credential_hash.
package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/broker"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/tokens"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
)

// Handler serves /v1/node/*.
type Handler struct {
	Pool    *pgxpool.Pool
	Broker  broker.Broker
	Peers   *vpn.Peers
	MaxWait time.Duration
}

type nodeKey struct{}

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/node/enroll", h.enroll)
	mux.Handle("GET /v1/node/peers", h.auth(http.HandlerFunc(h.peers)))
	mux.Handle("POST /v1/node/heartbeat", h.auth(http.HandlerFunc(h.heartbeat)))
}

func (h *Handler) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Node ")
		if !ok || !tokens.HasPrefix(strings.TrimSpace(cred), tokens.PrefixNode) {
			httpx.WriteError(w, r, httpx.ErrUnauthorized)
			return
		}
		var id uuid.UUID
		var status string
		err := h.Pool.QueryRow(r.Context(), `SELECT id, status FROM vpn_nodes WHERE credential_hash = $1`, tokens.Hash(cred)).Scan(&id, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, r, httpx.ErrUnauthorized)
			return
		}
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if status == "disabled" {
			httpx.WriteError(w, r, httpx.NewError(http.StatusForbidden, "node_disabled", "this node is disabled"))
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nodeKey{}, id)))
	})
}

func nodeID(r *http.Request) uuid.UUID { return r.Context().Value(nodeKey{}).(uuid.UUID) }

// EnrollRequest is sent once by a freshly provisioned agent.
type EnrollRequest struct {
	EnrollmentToken string          `json:"enrollment_token"`
	WGPublicKey     string          `json:"wg_public_key"`
	AgentVersion    string          `json:"agent_version"`
	PingPort        *int            `json:"ping_port"`
	Protocols       []ProtocolOffer `json:"protocols"`
}

// ProtocolOffer advertises an obfuscated transport and its PUBLIC parameters.
type ProtocolOffer struct {
	ID     string         `json:"id"`
	Port   int            `json:"port"`
	Params map[string]any `json:"params"`
}

// EnrollResponse returns the node identity and long-lived credential.
type EnrollResponse struct {
	NodeID         uuid.UUID `json:"node_id"`
	Credential     string    `json:"credential"`
	TunnelIPv4CIDR string    `json:"tunnel_ipv4_cidr"`
	TunnelIPv6CIDR *string   `json:"tunnel_ipv6_cidr"`
	WGPort         int       `json:"wg_port"`
	RelayPort      int       `json:"relay_port"`
}

// allowedParams are the only protocol parameters a node may publish; anything
// else (notably private keys) is rejected.
var allowedParams = map[string]bool{"uuid": true, "server_name": true, "fingerprint": true, "reality_public_key": true,
	"reality_short_id": true, "ws_path": true, "ws_host": true, "grpc_service_name": true, "flow": true, "alpn": true,
	"ca_certificate_pem": true}

func (h *Handler) enroll(w http.ResponseWriter, r *http.Request) {
	var req EnrollRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	v.Check(tokens.HasPrefix(req.EnrollmentToken, tokens.PrefixEnrollment), "enrollment_token", "invalid")
	v.Check(vpnconfig.ValidateKey(req.WGPublicKey) == nil, "wg_public_key", "invalid WireGuard public key")
	v.Check(len(req.AgentVersion) <= 32, "agent_version", "too long")
	if req.PingPort != nil {
		v.Check(*req.PingPort > 0 && *req.PingPort < 65536, "ping_port", "invalid port")
	}
	for i, p := range req.Protocols {
		field := fmt.Sprintf("protocols[%d]", i)
		v.Check(strings.HasPrefix(p.ID, "wireguard-vless-"), field, "only VLESS transports can be offered")
		v.Check(p.Port > 0 && p.Port < 65536, field, "invalid port")
		for k := range p.Params {
			v.Check(allowedParams[k], field, "parameter "+strconv.Quote(k)+" is not allowed (public parameters only)")
		}
	}
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	cred := tokens.New(tokens.PrefixNode)
	var resp EnrollResponse
	var entryNodes []uuid.UUID
	err := store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE vpn_nodes SET wg_public_key = $2, credential_hash = $3, enrollment_token_hash = NULL,
			enrollment_expires_at = NULL, agent_version = $4, ping_port = $5, status = 'active', updated_at = now()
			WHERE enrollment_token_hash = $1 AND enrollment_expires_at > now()
			RETURNING id, tunnel_ipv4_cidr::text, tunnel_ipv6_cidr::text, wg_port, relay_port`,
			tokens.Hash(req.EnrollmentToken), req.WGPublicKey, tokens.Hash(cred), req.AgentVersion, req.PingPort).
			Scan(&resp.NodeID, &resp.TunnelIPv4CIDR, &resp.TunnelIPv6CIDR, &resp.WGPort, &resp.RelayPort)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NewError(http.StatusUnauthorized, "invalid_enrollment_token", "enrollment token is invalid or expired")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO vpn_node_protocols (node_id, protocol_id, port) VALUES ($1, 'wireguard', $2)
			ON CONFLICT (node_id, protocol_id) DO UPDATE SET port = EXCLUDED.port, enabled = true`, resp.NodeID, resp.WGPort); err != nil {
			return err
		}
		for _, p := range req.Protocols {
			params, _ := json.Marshal(p.Params)
			_, err := tx.Exec(ctx, `INSERT INTO vpn_node_protocols (node_id, protocol_id, port, params)
				SELECT $1, id, $3, $4 FROM vpn_protocols WHERE id = $2
				ON CONFLICT (node_id, protocol_id) DO UPDATE SET port = EXCLUDED.port, params = EXCLUDED.params, enabled = true`,
				resp.NodeID, p.ID, p.Port, params)
			if err != nil {
				return err
			}
		}
		// A new exit node changes the relay set of every entry node.
		entryNodes, err = h.Peers.BumpEntryNodes(ctx, tx)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Peers.Notify(ctx, entryNodes)
	resp.Credential = cred
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// Peer is one WireGuard peer the node must accept.
type Peer struct {
	PublicKey  string   `json:"public_key"`
	AllowedIPs []string `json:"allowed_ips"`
}

// Relay is a multi-hop UDP relay an entry node must run on its gateway.
type Relay struct {
	ListenPort int    `json:"listen_port"`
	Target     string `json:"target"`
}

// PeerSet is the desired state of a node.
type PeerSet struct {
	Version int64   `json:"version"`
	Peers   []Peer  `json:"peers"`
	Relays  []Relay `json:"relays"`
}

func (h *Handler) peers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := nodeID(r)
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	maxWait := h.MaxWait
	if maxWait == 0 {
		maxWait = 25 * time.Second
	}
	waitDur := min(time.Duration(max(wait, 0))*time.Second, maxWait)

	// Acknowledge what the agent has applied (used for peer_ready).
	if since > 0 {
		if _, err := h.Pool.Exec(ctx, `UPDATE vpn_nodes SET applied_version = greatest(applied_version, $2) WHERE id = $1 AND $2 <= peer_version`, id, since); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	// Subscribe before checking to avoid missing a change in between.
	signal, cancel := h.Broker.Subscribe(id)
	defer cancel()
	timer := time.NewTimer(waitDur)
	defer timer.Stop()
	for {
		var version int64
		if err := h.Pool.QueryRow(ctx, `SELECT peer_version FROM vpn_nodes WHERE id = $1`, id).Scan(&version); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if version > since {
			set, err := LoadPeerSet(ctx, h.Pool, id)
			if err != nil {
				httpx.WriteError(w, r, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, set)
			return
		}
		select {
		case <-signal:
		case <-timer.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-ctx.Done():
			return
		}
	}
}

// LoadPeerSet computes the desired peers of a node: active configurations of
// active users on active devices whose plan permits the server tier and whose
// monthly data allowance is not exhausted.
func LoadPeerSet(ctx context.Context, db store.DBTX, id uuid.UUID) (*PeerSet, error) {
	set := &PeerSet{Peers: []Peer{}, Relays: []Relay{}}
	var isEntry bool
	if err := db.QueryRow(ctx, `SELECT n.peer_version, s.multihop_entry FROM vpn_nodes n JOIN vpn_servers s ON s.id = n.server_id WHERE n.id = $1`, id).
		Scan(&set.Version, &isEntry); err != nil {
		return nil, err
	}
	rows, err := db.Query(ctx, `
		SELECT c.wg_public_key, host(c.tunnel_ipv4), host(c.tunnel_ipv6)
		FROM vpn_configurations c
		JOIN devices d ON d.id = c.device_id AND d.revoked_at IS NULL AND d.wg_public_key = c.wg_public_key
		JOIN users u ON u.id = d.user_id AND u.status = 'active'
		JOIN vpn_nodes n ON n.id = c.node_id
		JOIN vpn_servers s ON s.id = n.server_id
		JOIN subscriptions sub ON sub.user_id = u.id AND sub.status IN ('active', 'trialing', 'past_due')
		JOIN plans p ON p.id = sub.plan_id
		WHERE c.node_id = $1 AND c.revoked_at IS NULL
		  AND (s.tier = 'free' OR p.tier = 'premium')
		  AND (p.monthly_data_limit_bytes IS NULL OR coalesce((SELECT uu.rx_bytes + uu.tx_bytes FROM user_usage uu
		        WHERE uu.user_id = u.id AND uu.period_start = date_trunc('month', now() AT TIME ZONE 'UTC')::date), 0) < p.monthly_data_limit_bytes)
		ORDER BY c.tunnel_ipv4`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, a4 string
		var a6 *string
		if err := rows.Scan(&key, &a4, &a6); err != nil {
			return nil, err
		}
		p := Peer{PublicKey: key, AllowedIPs: []string{a4 + "/32"}}
		if a6 != nil {
			p.AllowedIPs = append(p.AllowedIPs, *a6+"/128")
		}
		set.Peers = append(set.Peers, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if isEntry {
		rrows, err := db.Query(ctx, `SELECT n.relay_port, host(n.public_ipv4), n.wg_port FROM vpn_nodes n JOIN vpn_servers s ON s.id = n.server_id
			WHERE s.multihop_exit AND n.status = 'active' AND n.public_ipv4 IS NOT NULL AND n.id <> $1 ORDER BY n.relay_port`, id)
		if err != nil {
			return nil, err
		}
		defer rrows.Close()
		for rrows.Next() {
			var port, wgPort int
			var ip string
			if err := rrows.Scan(&port, &ip, &wgPort); err != nil {
				return nil, err
			}
			set.Relays = append(set.Relays, Relay{ListenPort: port, Target: ip + ":" + strconv.Itoa(wgPort)})
		}
		if err := rrows.Err(); err != nil {
			return nil, err
		}
	}
	return set, nil
}
