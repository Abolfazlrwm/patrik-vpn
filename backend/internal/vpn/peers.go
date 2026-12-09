// Package vpn implements the VPN control plane: server catalogue, tunnel
// configuration issuance, tunnel address allocation, peer revocation,
// server recommendation and routing/privacy policy.
package vpn

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/broker"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// Peers manages the lifecycle of WireGuard peers on nodes. Every change bumps
// the affected nodes' peer_version inside the caller's transaction; after
// commit, Notify wakes the node agents.
type Peers struct {
	Broker broker.Broker
}

// BumpNodes increments peer_version of nodes and returns the new versions.
func (p *Peers) BumpNodes(ctx context.Context, tx store.DBTX, nodeIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	out := map[uuid.UUID]int64{}
	if len(nodeIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `UPDATE vpn_nodes SET peer_version = peer_version + 1, updated_at = now()
		WHERE id = ANY($1) RETURNING id, peer_version`, nodeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var v int64
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// Notify wakes node agents after the transaction committed.
func (p *Peers) Notify(ctx context.Context, nodeIDs []uuid.UUID) {
	if p.Broker != nil && len(nodeIDs) > 0 {
		p.Broker.Publish(ctx, nodeIDs...)
	}
}

// revoke marks matching active configurations revoked and bumps their nodes.
func (p *Peers) revoke(ctx context.Context, tx store.DBTX, where string, arg any, reason string) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `UPDATE vpn_configurations SET revoked_at = now(), revoke_reason = $2
		WHERE revoked_at IS NULL AND `+where+` RETURNING node_id`, arg, reason)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	ids = uniq(ids)
	_, err = p.BumpNodes(ctx, tx, ids)
	return ids, err
}

// RevokeDevice revokes every configuration of a device.
func (p *Peers) RevokeDevice(ctx context.Context, tx store.DBTX, deviceID uuid.UUID, reason string) ([]uuid.UUID, error) {
	return p.revoke(ctx, tx, "device_id = $1", deviceID, reason)
}

// RevokeUser revokes every configuration of every device of a user.
func (p *Peers) RevokeUser(ctx context.Context, tx store.DBTX, userID uuid.UUID, reason string) ([]uuid.UUID, error) {
	return p.revoke(ctx, tx, "device_id IN (SELECT id FROM devices WHERE user_id = $1)", userID, reason)
}

// RevokeConfig revokes a single configuration.
func (p *Peers) RevokeConfig(ctx context.Context, tx store.DBTX, configID uuid.UUID, reason string) ([]uuid.UUID, error) {
	return p.revoke(ctx, tx, "id = $1", configID, reason)
}

// RevokeNode revokes all configurations on a node (node removal).
func (p *Peers) RevokeNode(ctx context.Context, tx store.DBTX, nodeID uuid.UUID, reason string) ([]uuid.UUID, error) {
	return p.revoke(ctx, tx, "node_id = $1", nodeID, reason)
}

// BumpUserNodes re-syncs every node where the user has active configurations
// (used after plan changes, suspension or data-limit transitions, which
// change the node-side peer filter without revoking configurations).
func (p *Peers) BumpUserNodes(ctx context.Context, tx store.DBTX, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT c.node_id FROM vpn_configurations c JOIN devices d ON d.id = c.device_id
		WHERE d.user_id = $1 AND c.revoked_at IS NULL`, userID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	_, err = p.BumpNodes(ctx, tx, ids)
	return ids, err
}

// BumpEntryNodes re-syncs every multi-hop entry node; their relay lists are
// derived from the set of active exit nodes, which just changed.
func (p *Peers) BumpEntryNodes(ctx context.Context, tx store.DBTX) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `UPDATE vpn_nodes SET peer_version = peer_version + 1, updated_at = now()
		WHERE server_id IN (SELECT id FROM vpn_servers WHERE multihop_entry) RETURNING id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func uniq(ids []uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	out := ids[:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// allocateAddress returns the lowest free host offset (>= 2; .1 is the
// gateway) within the node's IPv4 subnet, given the addresses in use.
func allocateAddress(subnet netip.Prefix, used map[netip.Addr]bool) (netip.Addr, int, error) {
	subnet = subnet.Masked()
	if !subnet.Addr().Is4() || subnet.Bits() > 30 {
		return netip.Addr{}, 0, fmt.Errorf("vpn: unsupported tunnel subnet %s", subnet)
	}
	size := 1 << (32 - subnet.Bits())
	base := subnet.Addr().As4()
	baseInt := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	for off := 2; off < size-1; off++ { // skip network, gateway (.1) and broadcast
		v := baseInt + uint32(off)
		a := netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
		if !used[a] {
			return a, off, nil
		}
	}
	return netip.Addr{}, 0, errSubnetFull
}

// offsetAddress returns prefix base + offset (works for IPv4 and IPv6).
func offsetAddress(p netip.Prefix, off int) netip.Addr {
	b := p.Masked().Addr().AsSlice()
	carry := uint64(off)
	for i := len(b) - 1; i >= 0 && carry > 0; i-- {
		sum := uint64(b[i]) + (carry & 0xff)
		b[i] = byte(sum)
		carry = (carry >> 8) + (sum >> 8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

// Gateway returns the tunnel gateway (first host) of a subnet.
func Gateway(p netip.Prefix) netip.Addr { return offsetAddress(p, 1) }
