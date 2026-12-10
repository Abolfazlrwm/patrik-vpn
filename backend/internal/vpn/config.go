package vpn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/entitlements"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
)

const (
	defaultMTU       = 1380
	multihopInnerMTU = 1300
	keepalive        = 25
	healthName       = "health.patrik.internal."
)

var errSubnetFull = httpx.NewError(http.StatusServiceUnavailable, "server_full", "this server has no free tunnel addresses")

// PrincipalReloader refreshes a principal from the database.
type PrincipalReloader interface {
	ReloadPrincipal(ctx context.Context, p *authn.Principal) (*authn.Principal, error)
}

// Service issues and revokes tunnel configurations.
type Service struct {
	Pool                     *pgxpool.Pool
	Peers                    *Peers
	Catalog                  *Catalog
	Principals               PrincipalReloader
	RequireEmailVerification bool
	OfflineAfter             time.Duration
	PeerReadyTimeout         time.Duration
}

// ConfigRequest is the body of POST /v1/vpn/config.
type ConfigRequest struct {
	DeviceID      uuid.UUID  `json:"device_id"`
	ServerID      uuid.UUID  `json:"server_id"`
	Protocol      string     `json:"protocol"`
	EntryServerID *uuid.UUID `json:"entry_server_id"`
}

type nodeInfo struct {
	id                          uuid.UUID
	serverID                    uuid.UUID
	serverName, country, city   string
	serverTier                  string
	multihopEntry, multihopExit bool
	publicIPv4                  string
	wgPort, relayPort           int
	wgPublicKey                 string
	subnet4                     netip.Prefix
	subnet6                     *netip.Prefix
	protoPort                   int
	protoParams                 json.RawMessage
}

// IssueConfig issues (or re-issues) the tunnel configuration of a device for
// a server, optionally as a multi-hop pair.
func (s *Service) IssueConfig(ctx context.Context, p *authn.Principal, req ConfigRequest) (*vpnconfig.Response, error) {
	if req.Protocol == "" {
		req.Protocol = vpnconfig.ProtoWireGuard
	}
	var protoEnabled, protoObf bool
	err := s.Pool.QueryRow(ctx, `SELECT enabled, requires_obfuscation FROM vpn_protocols WHERE id = $1`, req.Protocol).Scan(&protoEnabled, &protoObf)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !protoEnabled) {
		return nil, httpx.NewError(http.StatusUnprocessableEntity, "protocol_unavailable", "this protocol is not offered by this deployment")
	}
	if err != nil {
		return nil, err
	}
	// Device ownership and session binding.
	var devUser uuid.UUID
	var devKey string
	var devRevoked *time.Time
	err = s.Pool.QueryRow(ctx, `SELECT user_id, wg_public_key, revoked_at FROM devices WHERE id = $1`, req.DeviceID).Scan(&devUser, &devKey, &devRevoked)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (devUser != p.UserID || devRevoked != nil)) {
		return nil, httpx.NewError(http.StatusNotFound, "device_not_found", "device not found or revoked")
	}
	if err != nil {
		return nil, err
	}
	if p.DeviceID == nil || *p.DeviceID != req.DeviceID {
		fresh, err := s.Principals.ReloadPrincipal(ctx, p)
		if err != nil {
			return nil, err
		}
		if fresh.DeviceID == nil || *fresh.DeviceID != req.DeviceID {
			return nil, httpx.NewError(http.StatusForbidden, "device_not_bound", "this session is not bound to the requested device; sign in on that device")
		}
	}
	if s.RequireEmailVerification {
		var verified bool
		if err := s.Pool.QueryRow(ctx, `SELECT email_verified_at IS NOT NULL FROM users WHERE id = $1`, p.UserID).Scan(&verified); err != nil {
			return nil, err
		}
		if !verified {
			return nil, httpx.NewError(http.StatusForbidden, "email_not_verified", "verify your e-mail address before connecting")
		}
	}
	ent, err := entitlements.ForUser(ctx, s.Pool, p.UserID)
	if err != nil {
		return nil, err
	}
	if ent.ActiveDevices > ent.DeviceLimit {
		return nil, httpx.NewError(http.StatusForbidden, "device_limit_exceeded",
			fmt.Sprintf("your plan allows %d devices; remove a device to continue", ent.DeviceLimit))
	}
	if ent.OverDataLimit() {
		return nil, httpx.NewError(http.StatusForbidden, "data_limit_reached", "your monthly data allowance is used up")
	}
	if protoObf && (!ent.Obfuscation || !s.flag(ctx, "obfuscation.enabled")) {
		return nil, httpx.NewError(http.StatusForbidden, "plan_required", "obfuscated transports require a premium plan")
	}
	multihop := req.EntryServerID != nil
	if multihop {
		if !ent.Multihop || !s.flag(ctx, "multihop.enabled") {
			return nil, httpx.NewError(http.StatusForbidden, "plan_required", "multi-hop requires a premium plan")
		}
		if *req.EntryServerID == req.ServerID {
			return nil, httpx.BadRequest("invalid_multihop", "entry and exit servers must differ")
		}
	}

	exitProto := req.Protocol
	if multihop {
		exitProto = vpnconfig.ProtoWireGuard // inner tunnel always plain WireGuard via the relay
	}
	exit, err := s.pickNode(ctx, req.ServerID, exitProto, ent)
	if err != nil {
		return nil, err
	}
	var entry *nodeInfo
	if multihop {
		if !exit.multihopExit {
			return nil, httpx.BadRequest("invalid_multihop", "the selected exit server does not accept multi-hop")
		}
		entry, err = s.pickNode(ctx, *req.EntryServerID, req.Protocol, ent)
		if err != nil {
			return nil, err
		}
		if !entry.multihopEntry {
			return nil, httpx.BadRequest("invalid_multihop", "the selected entry server is not a multi-hop entry")
		}
	}

	exitCfgID, exitAddr4, exitAddr6, exitVersion, err := s.ensureConfig(ctx, req.DeviceID, devKey, exit, exitProto)
	if err != nil {
		return nil, err
	}
	resp := &vpnconfig.Response{}
	waits := map[uuid.UUID]int64{exit.id: exitVersion}
	resp.Config = s.buildConfig(exitCfgID, exit, exitProto, exitAddr4, exitAddr6, false)
	if multihop {
		entryCfgID, a4, a6, v, err := s.ensureConfig(ctx, req.DeviceID, devKey, entry, req.Protocol)
		if err != nil {
			return nil, err
		}
		waits[entry.id] = v
		ec := s.buildConfig(entryCfgID, entry, req.Protocol, a4, a6, true)
		resp.Entry = &ec
		// Inner tunnel reaches the exit through the entry's relay on its gateway.
		resp.Config.Peer.Endpoint = netip.AddrPortFrom(Gateway(entry.subnet4), uint16(exit.relayPort)).String()
		resp.Config.Interface.MTU = multihopInnerMTU
	}
	resp.PeerReady = s.waitApplied(ctx, waits)
	return resp, nil
}

func (s *Service) flag(ctx context.Context, key string) bool {
	var on bool
	if err := s.Pool.QueryRow(ctx, `SELECT coalesce((SELECT enabled FROM feature_flags WHERE key = $1), false)`, key).Scan(&on); err != nil {
		return false
	}
	return on
}

// pickNode selects the least-utilised healthy node of a server that offers proto.
func (s *Service) pickNode(ctx context.Context, serverID uuid.UUID, proto string, ent *entitlements.Entitlements) (*nodeInfo, error) {
	var srvStatus, tier string
	err := s.Pool.QueryRow(ctx, `SELECT status, tier FROM vpn_servers WHERE id = $1`, serverID).Scan(&srvStatus, &tier)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && srvStatus == "disabled") {
		return nil, httpx.NewError(http.StatusNotFound, "server_not_found", "server not found")
	}
	if err != nil {
		return nil, err
	}
	if tier == "premium" && ent.Tier != "premium" {
		return nil, httpx.NewError(http.StatusForbidden, "plan_required", "this server requires a premium plan")
	}
	if srvStatus == "maintenance" {
		return nil, httpx.NewError(http.StatusServiceUnavailable, "server_maintenance", "this server is under maintenance")
	}
	var n nodeInfo
	var subnet4 string
	var subnet6 *string
	err = s.Pool.QueryRow(ctx, `
		SELECT n.id, s.id, s.name, s.country_code, s.city, s.tier, s.multihop_entry, s.multihop_exit,
		       host(n.public_ipv4), n.wg_port, n.relay_port, n.wg_public_key, n.tunnel_ipv4_cidr::text, n.tunnel_ipv6_cidr::text,
		       np.port, np.params
		FROM vpn_nodes n
		JOIN vpn_servers s ON s.id = n.server_id
		JOIN vpn_node_protocols np ON np.node_id = n.id AND np.protocol_id = $2 AND np.enabled
		WHERE s.id = $1 AND n.status = 'active' AND n.wg_public_key IS NOT NULL AND n.public_ipv4 IS NOT NULL
		  AND n.last_heartbeat_at > now() - make_interval(secs => $3) AND n.active_peers < n.capacity
		ORDER BY (n.active_peers::float8 / n.capacity) + n.load_percent / 100.0 ASC
		LIMIT 1`, serverID, proto, s.OfflineAfter.Seconds()).
		Scan(&n.id, &n.serverID, &n.serverName, &n.country, &n.city, &n.serverTier, &n.multihopEntry, &n.multihopExit,
			&n.publicIPv4, &n.wgPort, &n.relayPort, &n.wgPublicKey, &subnet4, &subnet6, &n.protoPort, &n.protoParams)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NewError(http.StatusServiceUnavailable, "server_unavailable", "no healthy node of this server offers the requested protocol right now")
	}
	if err != nil {
		return nil, err
	}
	if n.subnet4, err = netip.ParsePrefix(subnet4); err != nil {
		return nil, err
	}
	if subnet6 != nil {
		p6, err := netip.ParsePrefix(*subnet6)
		if err != nil {
			return nil, err
		}
		n.subnet6 = &p6
	}
	return &n, nil
}

// ensureConfig reuses the device's active configuration on the node or
// allocates a new one. It returns the node's new peer version.
func (s *Service) ensureConfig(ctx context.Context, deviceID uuid.UUID, devKey string, n *nodeInfo, proto string) (uuid.UUID, netip.Addr, *netip.Addr, int64, error) {
	var (
		cfgID     uuid.UUID
		addr4     netip.Addr
		addr6     *netip.Addr
		version   int64
		unchanged bool
	)
	err := store.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		unchanged = false // WithTx may retry the closure
		// Serialize allocations per node.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM vpn_nodes WHERE id = $1 FOR UPDATE`, n.id); err != nil {
			return err
		}
		var existingKey, a4 string
		var a6 *string
		err := tx.QueryRow(ctx, `SELECT id, wg_public_key, host(tunnel_ipv4), host(tunnel_ipv6) FROM vpn_configurations
			WHERE device_id = $1 AND node_id = $2 AND revoked_at IS NULL`, deviceID, n.id).Scan(&cfgID, &existingKey, &a4, &a6)
		switch {
		case err == nil && existingKey == devKey:
			addr4 = netip.MustParseAddr(a4)
			if a6 != nil {
				v6 := netip.MustParseAddr(*a6)
				addr6 = &v6
			}
			tag, err := tx.Exec(ctx, `UPDATE vpn_configurations SET protocol_id = $2 WHERE id = $1 AND protocol_id IS DISTINCT FROM $2`, cfgID, proto)
			if err != nil {
				return err
			}
			// Re-requesting an unchanged configuration (every connect) must
			// not force the node to reload its peer set; the client only
			// waits until the node has applied the current version.
			if tag.RowsAffected() == 0 {
				unchanged = true
				return tx.QueryRow(ctx, `SELECT peer_version FROM vpn_nodes WHERE id = $1`, n.id).Scan(&version)
			}
		case err == nil || errors.Is(err, pgx.ErrNoRows):
			if err == nil { // key rotated since: retire the stale configuration
				if _, err := tx.Exec(ctx, `UPDATE vpn_configurations SET revoked_at = now(), revoke_reason = 'key_rotated' WHERE id = $1`, cfgID); err != nil {
					return err
				}
			}
			rows, err := tx.Query(ctx, `SELECT host(tunnel_ipv4) FROM vpn_configurations WHERE node_id = $1 AND revoked_at IS NULL`, n.id)
			if err != nil {
				return err
			}
			used, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			usedSet := make(map[netip.Addr]bool, len(used))
			for _, u := range used {
				usedSet[netip.MustParseAddr(u)] = true
			}
			var off int
			addr4, off, err = allocateAddress(n.subnet4, usedSet)
			if err != nil {
				return err
			}
			var a6str *string
			if n.subnet6 != nil {
				v6 := offsetAddress(*n.subnet6, off)
				addr6 = &v6
				s6 := v6.String()
				a6str = &s6
			}
			cfgID, _ = uuid.NewV7()
			if _, err := tx.Exec(ctx, `INSERT INTO vpn_configurations (id, device_id, node_id, protocol_id, wg_public_key, tunnel_ipv4, tunnel_ipv6)
				VALUES ($1, $2, $3, $4, $5, $6::inet, $7::inet)`, cfgID, deviceID, n.id, proto, devKey, addr4.String(), a6str); err != nil {
				return err
			}
		default:
			return err
		}
		versions, err := s.Peers.BumpNodes(ctx, tx, []uuid.UUID{n.id})
		version = versions[n.id]
		return err
	})
	if err != nil {
		return uuid.Nil, netip.Addr{}, nil, 0, err
	}
	if !unchanged {
		s.Peers.Notify(ctx, []uuid.UUID{n.id})
	}
	return cfgID, addr4, addr6, version, nil
}

// waitApplied waits until every node reports applied_version >= target.
func (s *Service) waitApplied(ctx context.Context, targets map[uuid.UUID]int64) bool {
	deadline := time.Now().Add(s.PeerReadyTimeout)
	for {
		ready := true
		for id, v := range targets {
			var applied int64
			if err := s.Pool.QueryRow(ctx, `SELECT applied_version FROM vpn_nodes WHERE id = $1`, id).Scan(&applied); err != nil || applied < v {
				ready = false
				break
			}
		}
		if ready {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// vlessParams is the public JSON stored in vpn_node_protocols.params.
type vlessParams struct {
	UUID             string   `json:"uuid"`
	ServerName       string   `json:"server_name"`
	Fingerprint      string   `json:"fingerprint"`
	RealityPublicKey string   `json:"reality_public_key"`
	RealityShortID   string   `json:"reality_short_id"`
	WSPath           string   `json:"ws_path"`
	WSHost           string   `json:"ws_host"`
	GRPCServiceName  string   `json:"grpc_service_name"`
	Flow             string   `json:"flow"`
	ALPN             []string `json:"alpn"`
	CACertificatePEM string   `json:"ca_certificate_pem"`
}

func (s *Service) buildConfig(cfgID uuid.UUID, n *nodeInfo, proto string, a4 netip.Addr, a6 *netip.Addr, outerOfMultihop bool) vpnconfig.TunnelConfig {
	gw4 := Gateway(n.subnet4)
	c := vpnconfig.TunnelConfig{
		ConfigID: cfgID.String(), ServerID: n.serverID.String(), ServerName: n.serverName,
		CountryCode: n.country, City: n.city, NodeID: n.id.String(), Protocol: proto,
		Interface: vpnconfig.Interface{Addresses: []string{netip.PrefixFrom(a4, 32).String()}, DNS: []string{gw4.String()}, MTU: defaultMTU},
		Peer: vpnconfig.Peer{PublicKey: n.wgPublicKey, Endpoint: net4(n.publicIPv4, n.wgPort),
			AllowedIPs: []string{"0.0.0.0/0", "::/0"}, PersistentKeepalive: keepalive},
		Transport: vpnconfig.Transport{Type: vpnconfig.TransportUDP},
		Health:    vpnconfig.Health{ProbeIP: gw4.String(), DNSProbeName: healthName},
		IssuedAt:  time.Now().UTC(),
	}
	if a6 != nil && n.subnet6 != nil {
		c.Interface.Addresses = append(c.Interface.Addresses, netip.PrefixFrom(*a6, 128).String())
		c.Interface.DNS = append(c.Interface.DNS, Gateway(*n.subnet6).String())
	}
	if outerOfMultihop {
		// The outer tunnel only carries the inner tunnel to the relay on the gateway.
		c.Peer.AllowedIPs = []string{netip.PrefixFrom(gw4, 32).String()}
		c.Interface.DNS = []string{}
	}
	if proto != vpnconfig.ProtoWireGuard {
		var p vlessParams
		_ = json.Unmarshal(n.protoParams, &p)
		v := &vpnconfig.VLESS{Address: n.publicIPv4, Port: n.protoPort, UUID: p.UUID, Flow: p.Flow, ServerName: p.ServerName,
			Fingerprint: p.Fingerprint, ALPN: p.ALPN, CACertificatePEM: p.CACertificatePEM}
		switch proto {
		case vpnconfig.ProtoWGVLESSReality:
			v.Security, v.Network = "reality", "tcp"
			v.RealityPublicKey, v.RealityShortID = p.RealityPublicKey, p.RealityShortID
		case vpnconfig.ProtoWGVLESSTLS:
			v.Security, v.Network = "tls", "tcp"
		case vpnconfig.ProtoWGVLESSWebSocket:
			v.Security, v.Network = "tls", "ws"
			v.WSPath, v.WSHost = p.WSPath, p.WSHost
		}
		if v.Fingerprint == "" {
			v.Fingerprint = "chrome"
		}
		c.Transport = vpnconfig.Transport{Type: vpnconfig.TransportVLESS, VLESS: v}
	}
	return c
}

func net4(ip string, port int) string { return ip + ":" + strconv.Itoa(port) }

// RevokeConfig revokes one configuration owned by the principal.
func (s *Service) RevokeConfig(ctx context.Context, p *authn.Principal, cfgID uuid.UUID) error {
	var owner uuid.UUID
	err := s.Pool.QueryRow(ctx, `SELECT d.user_id FROM vpn_configurations c JOIN devices d ON d.id = c.device_id
		WHERE c.id = $1 AND c.revoked_at IS NULL`, cfgID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != p.UserID) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	var nodes []uuid.UUID
	err = store.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		nodes, err = s.Peers.RevokeConfig(ctx, tx, cfgID, "user_revoked")
		return err
	})
	if err == nil {
		s.Peers.Notify(ctx, nodes)
	}
	return err
}
