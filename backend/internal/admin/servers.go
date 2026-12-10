package admin

import (
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/tokens"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

var (
	countryRe  = regexp.MustCompile(`^[A-Z]{2}$`)
	hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	tunnel4OK  = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("172.16.0.0/12")}
)

const enrollmentTTL = 24 * time.Hour

type serverInput struct {
	Name          *string  `json:"name"`
	CountryCode   *string  `json:"country_code"`
	City          *string  `json:"city"`
	Region        *string  `json:"region"`
	Tier          *string  `json:"tier"`
	Status        *string  `json:"status"`
	Latitude      *float64 `json:"latitude"`
	Longitude     *float64 `json:"longitude"`
	MultihopEntry *bool    `json:"multihop_entry"`
	MultihopExit  *bool    `json:"multihop_exit"`
}

func (in *serverInput) validate(create bool) error {
	var v httpx.Validator
	strField := func(p *string, field string, maxLen int) {
		if p == nil {
			v.Check(!create, field, "required")
			return
		}
		*p = strings.TrimSpace(*p)
		v.Check(len(*p) >= 1 && len(*p) <= maxLen, field, "invalid length")
	}
	strField(in.Name, "name", 64)
	strField(in.City, "city", 64)
	if in.CountryCode != nil {
		*in.CountryCode = strings.ToUpper(strings.TrimSpace(*in.CountryCode))
		v.Check(countryRe.MatchString(*in.CountryCode), "country_code", "must be an ISO 3166-1 alpha-2 code")
	} else {
		v.Check(!create, "country_code", "required")
	}
	if in.Region != nil {
		v.Check(len(*in.Region) <= 32, "region", "too long")
	}
	if in.Tier != nil {
		v.Check(*in.Tier == "free" || *in.Tier == "premium", "tier", "must be free or premium")
	}
	if in.Status != nil {
		v.Check(*in.Status == "active" || *in.Status == "maintenance" || *in.Status == "disabled", "status", "invalid status")
	}
	if in.Latitude != nil {
		v.Check(*in.Latitude >= -90 && *in.Latitude <= 90, "latitude", "out of range")
	}
	if in.Longitude != nil {
		v.Check(*in.Longitude >= -180 && *in.Longitude <= 180, "longitude", "out of range")
	}
	return v.Err()
}

func (h *Handler) listServers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := h.Pool.Query(ctx, `SELECT s.id, s.name, s.country_code, s.city, s.region, s.tier, s.status, s.multihop_entry, s.multihop_exit,
		s.latitude, s.longitude, s.created_at,
		coalesce((SELECT json_agg(json_build_object(
			'id', n.id, 'hostname', n.hostname, 'public_ipv4', host(n.public_ipv4), 'public_ipv6', host(n.public_ipv6),
			'wg_port', n.wg_port, 'relay_port', n.relay_port, 'status', n.status, 'enrolled', n.credential_hash IS NOT NULL,
			'last_heartbeat_at', n.last_heartbeat_at, 'agent_version', n.agent_version, 'load_percent', n.load_percent,
			'cpu_percent', n.cpu_percent, 'mem_percent', n.mem_percent, 'active_peers', n.active_peers, 'capacity', n.capacity,
			'configured_peers', (SELECT count(*) FROM vpn_configurations c WHERE c.node_id = n.id AND c.revoked_at IS NULL),
			'peer_version', n.peer_version, 'applied_version', n.applied_version,
			'tunnel_ipv4_cidr', n.tunnel_ipv4_cidr::text, 'tunnel_ipv6_cidr', n.tunnel_ipv6_cidr::text,
			'protocols', coalesce((SELECT json_agg(json_build_object('id', np.protocol_id, 'port', np.port, 'enabled', np.enabled))
				FROM vpn_node_protocols np WHERE np.node_id = n.id), '[]'::json)
		) ORDER BY n.hostname) FROM vpn_nodes n WHERE n.server_id = s.id), '[]'::json) AS nodes
		FROM vpn_servers s ORDER BY s.country_code, s.city, s.name`)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"servers": nonNil(list)})
}

func (h *Handler) createServer(w http.ResponseWriter, r *http.Request) {
	var in serverInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := in.validate(true); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	id, _ := uuid.NewV7()
	err := store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO vpn_servers (id, name, country_code, city, region, tier, status, latitude, longitude, multihop_entry, multihop_exit)
			VALUES ($1,$2,$3,$4,coalesce($5,''),coalesce($6,'premium'),coalesce($7,'active'),$8,$9,coalesce($10,false),coalesce($11,true))`,
			id, in.Name, in.CountryCode, in.City, in.Region, in.Tier, in.Status, in.Latitude, in.Longitude, in.MultihopEntry, in.MultihopExit)
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, "server.create", "server", id.String(), map[string]any{"name": in.Name, "country": in.CountryCode})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Catalog.Invalidate()
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (h *Handler) updateServer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var in serverInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := in.validate(false); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	var nodes []uuid.UUID
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE vpn_servers SET name = coalesce($2,name), country_code = coalesce($3,country_code), city = coalesce($4,city),
			region = coalesce($5,region), tier = coalesce($6,tier), status = coalesce($7,status), latitude = coalesce($8,latitude),
			longitude = coalesce($9,longitude), multihop_entry = coalesce($10,multihop_entry), multihop_exit = coalesce($11,multihop_exit), updated_at = now()
			WHERE id = $1`, id, in.Name, in.CountryCode, in.City, in.Region, in.Tier, in.Status, in.Latitude, in.Longitude, in.MultihopEntry, in.MultihopExit)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		// Tier and multi-hop changes alter peer sets and relays of this server's nodes.
		rows, err := tx.Query(ctx, `SELECT id FROM vpn_nodes WHERE server_id = $1 OR $2`, id, in.MultihopExit != nil || in.MultihopEntry != nil)
		if err != nil {
			return err
		}
		if nodes, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return err
		}
		if _, err := h.Peers.BumpNodes(ctx, tx, nodes); err != nil {
			return err
		}
		return audit.Log(ctx, tx, "server.update", "server", id.String(), map[string]any{"changes": in})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Peers.Notify(ctx, nodes)
	h.Catalog.Invalidate()
	httpx.NoContent(w)
}

func (h *Handler) deleteServer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM vpn_servers WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		return audit.Log(ctx, tx, "server.delete", "server", id.String(), nil)
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Catalog.Invalidate()
	httpx.NoContent(w)
}

type nodeInput struct {
	Hostname       string  `json:"hostname"`
	PublicIPv4     string  `json:"public_ipv4"`
	PublicIPv6     *string `json:"public_ipv6"`
	WGPort         int     `json:"wg_port"`
	TunnelIPv4CIDR string  `json:"tunnel_ipv4_cidr"`
	TunnelIPv6CIDR *string `json:"tunnel_ipv6_cidr"`
	Capacity       int     `json:"capacity"`
}

func validateTunnelCIDRs(v *httpx.Validator, in *nodeInput) {
	p4, err := netip.ParsePrefix(in.TunnelIPv4CIDR)
	ok := err == nil && p4.Addr().Is4() && p4.Bits() >= 16 && p4.Bits() <= 24 && p4 == p4.Masked()
	if ok {
		inRange := false
		for _, allowed := range tunnel4OK {
			if allowed.Contains(p4.Addr()) {
				inRange = true
			}
		}
		ok = inRange
	}
	v.Check(ok, "tunnel_ipv4_cidr", "must be a private (RFC 1918 / CGNAT) IPv4 network between /16 and /24")
	if in.TunnelIPv6CIDR != nil {
		p6, err := netip.ParsePrefix(*in.TunnelIPv6CIDR)
		ok6 := err == nil && p6.Addr().Is6() && p6 == p6.Masked() && p6.Bits() >= 64 && p6.Bits() <= 112 &&
			netip.MustParsePrefix("fc00::/7").Contains(p6.Addr())
		v.Check(ok6, "tunnel_ipv6_cidr", "must be a unique-local (fc00::/7) IPv6 network between /64 and /112")
	}
}

func (h *Handler) createNode(w http.ResponseWriter, r *http.Request) {
	serverID, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var in nodeInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	in.Hostname = strings.ToLower(strings.TrimSpace(in.Hostname))
	if in.WGPort == 0 {
		in.WGPort = 51820
	}
	if in.Capacity == 0 {
		in.Capacity = 1000
	}
	var v httpx.Validator
	v.Check(hostnameRe.MatchString(in.Hostname) && len(in.Hostname) <= 253, "hostname", "invalid hostname")
	ip4, err := netip.ParseAddr(in.PublicIPv4)
	v.Check(err == nil && ip4.Is4() && (h.AllowPrivateNodeIPs || (!ip4.IsPrivate() && !ip4.IsLoopback())), "public_ipv4", "must be a public IPv4 address")
	if in.PublicIPv6 != nil {
		ip6, err := netip.ParseAddr(*in.PublicIPv6)
		v.Check(err == nil && ip6.Is6(), "public_ipv6", "must be an IPv6 address")
	}
	v.Check(in.WGPort > 0 && in.WGPort < 65536, "wg_port", "invalid port")
	v.Check(in.Capacity > 0 && in.Capacity <= 100_000, "capacity", "must be 1..100000")
	validateTunnelCIDRs(&v, &in)
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	enrollment := tokens.New(tokens.PrefixEnrollment)
	id, _ := uuid.NewV7()
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vpn_servers WHERE id = $1)`, serverID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return httpx.ErrNotFound
		}
		// Serialize relay-port assignment.
		if _, err := tx.Exec(ctx, `LOCK TABLE vpn_nodes IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO vpn_nodes (id, server_id, hostname, public_ipv4, public_ipv6, wg_port, tunnel_ipv4_cidr, tunnel_ipv6_cidr,
			capacity, relay_port, enrollment_token_hash, enrollment_expires_at)
			VALUES ($1,$2,$3,$4::inet,$5::inet,$6,$7::cidr,$8::cidr,$9,(SELECT coalesce(max(relay_port), 40000) + 1 FROM vpn_nodes),$10,$11)`,
			id, serverID, in.Hostname, in.PublicIPv4, in.PublicIPv6, in.WGPort, in.TunnelIPv4CIDR, in.TunnelIPv6CIDR, in.Capacity,
			tokens.Hash(enrollment), time.Now().Add(enrollmentTTL))
		if store.IsUniqueViolation(err, "") {
			return httpx.Conflict("hostname_taken", "a node with this hostname already exists")
		}
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, "node.create", "node", id.String(), map[string]any{"server_id": serverID, "hostname": in.Hostname})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Catalog.Invalidate()
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": id, "enrollment_token": enrollment,
		"enrollment_expires_at": time.Now().Add(enrollmentTTL).UTC(),
		"note":                  "The enrollment token is shown once. Provide it to the node agent (PATRIK_NODE_ENROLLMENT_TOKEN)."})
}

func (h *Handler) updateNode(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req struct {
		Status   *string `json:"status"`
		Capacity *int    `json:"capacity"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	if req.Status != nil {
		v.Check(*req.Status == "active" || *req.Status == "maintenance" || *req.Status == "disabled", "status", "invalid status")
	}
	if req.Capacity != nil {
		v.Check(*req.Capacity > 0 && *req.Capacity <= 100_000, "capacity", "must be 1..100000")
	}
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	var entry []uuid.UUID
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		// Explicit casts: PostgreSQL analyses the WHERE clause before SET, so an
		// untyped "$2 IS NULL" failed to prepare (every PATCH returned 500).
		tag, err := tx.Exec(ctx, `UPDATE vpn_nodes SET status = coalesce($2::text, status), capacity = coalesce($3::integer, capacity), updated_at = now()
			WHERE id = $1 AND (status <> 'pending' OR $2::text IS NULL)`, id, req.Status, req.Capacity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.Conflict("invalid_state", "node not found or not yet enrolled")
		}
		if entry, err = h.Peers.BumpEntryNodes(ctx, tx); err != nil {
			return err
		}
		return audit.Log(ctx, tx, "node.update", "node", id.String(), map[string]any{"status": req.Status, "capacity": req.Capacity})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Peers.Notify(ctx, entry)
	h.Catalog.Invalidate()
	httpx.NoContent(w)
}

func (h *Handler) reenroll(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	enrollment := tokens.New(tokens.PrefixEnrollment)
	var entry []uuid.UUID
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		// Re-enrollment invalidates the old credential immediately.
		tag, err := tx.Exec(ctx, `UPDATE vpn_nodes SET enrollment_token_hash = $2, enrollment_expires_at = $3, credential_hash = NULL,
			status = 'pending', updated_at = now() WHERE id = $1`, id, tokens.Hash(enrollment), time.Now().Add(enrollmentTTL))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		if entry, err = h.Peers.BumpEntryNodes(ctx, tx); err != nil {
			return err
		}
		return audit.Log(ctx, tx, "node.reenroll", "node", id.String(), nil)
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Peers.Notify(ctx, entry)
	h.Catalog.Invalidate()
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"enrollment_token": enrollment, "enrollment_expires_at": time.Now().Add(enrollmentTTL).UTC()})
}

func (h *Handler) deleteNode(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	var entry []uuid.UUID
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM vpn_nodes WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		if entry, err = h.Peers.BumpEntryNodes(ctx, tx); err != nil {
			return err
		}
		return audit.Log(ctx, tx, "node.delete", "node", id.String(), nil)
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Peers.Notify(ctx, entry)
	h.Catalog.Invalidate()
	httpx.NoContent(w)
}
