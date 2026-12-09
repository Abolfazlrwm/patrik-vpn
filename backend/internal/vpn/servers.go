package vpn

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PingTarget is where clients measure latency (TCP connect time).
type PingTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Server is the public catalogue view of a VPN server location.
type Server struct {
	ID            uuid.UUID   `json:"id"`
	Name          string      `json:"name"`
	CountryCode   string      `json:"country_code"`
	City          string      `json:"city"`
	Region        string      `json:"region"`
	Tier          string      `json:"tier"`
	Status        string      `json:"status"` // online | offline | maintenance
	LoadPercent   float64     `json:"load_percent"`
	Protocols     []string    `json:"protocols"`
	MultihopEntry bool        `json:"multihop_entry"`
	MultihopExit  bool        `json:"multihop_exit"`
	Latitude      *float64    `json:"latitude,omitempty"`
	Longitude     *float64    `json:"longitude,omitempty"`
	Ping          *PingTarget `json:"ping,omitempty"`

	atCapacity   bool
	heartbeatAge time.Duration
}

// Catalog reads the server list with a short cache, since every client polls it.
type Catalog struct {
	Pool         *pgxpool.Pool
	OfflineAfter time.Duration
	TTL          time.Duration

	mu      sync.Mutex
	cached  []Server
	expires time.Time
}

// Invalidate drops the cache (after admin changes).
func (c *Catalog) Invalidate() {
	c.mu.Lock()
	c.expires = time.Time{}
	c.mu.Unlock()
}

// List returns all non-disabled servers.
func (c *Catalog) List(ctx context.Context) ([]Server, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.cached, nil
	}
	servers, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	c.cached = servers
	c.expires = time.Now().Add(c.TTL)
	return servers, nil
}

func (c *Catalog) load(ctx context.Context) ([]Server, error) {
	rows, err := c.Pool.Query(ctx, `
		SELECT s.id, s.name, s.country_code, s.city, s.region, s.tier, s.status, s.multihop_entry, s.multihop_exit,
		       s.latitude, s.longitude,
		       n.id, n.status, n.last_heartbeat_at, n.load_percent, n.active_peers, n.capacity, host(n.public_ipv4), n.ping_port,
		       coalesce(array(SELECT np.protocol_id FROM vpn_node_protocols np JOIN vpn_protocols vp ON vp.id = np.protocol_id
		                      WHERE np.node_id = n.id AND np.enabled AND vp.enabled ORDER BY vp.sort_order), '{}')
		FROM vpn_servers s
		LEFT JOIN vpn_nodes n ON n.server_id = s.id AND n.status IN ('active', 'maintenance') AND n.wg_public_key IS NOT NULL
		WHERE s.status <> 'disabled'
		ORDER BY s.country_code, s.city, s.name, n.load_percent`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[uuid.UUID]*Server{}
	var order []uuid.UUID
	now := time.Now()
	for rows.Next() {
		var (
			s                      Server
			srvStatus              string
			nodeID                 *uuid.UUID
			nodeStatus             *string
			hb                     *time.Time
			load                   *float32
			peers, capacity        *int
			ip                     *string
			pingPort               *int
			protocols              []string
		)
		if err := rows.Scan(&s.ID, &s.Name, &s.CountryCode, &s.City, &s.Region, &s.Tier, &srvStatus, &s.MultihopEntry, &s.MultihopExit,
			&s.Latitude, &s.Longitude, &nodeID, &nodeStatus, &hb, &load, &peers, &capacity, &ip, &pingPort, &protocols); err != nil {
			return nil, err
		}
		cur, ok := byID[s.ID]
		if !ok {
			s.Status = "offline"
			if srvStatus == "maintenance" {
				s.Status = "maintenance"
			}
			s.Protocols = []string{}
			s.LoadPercent = 100
			s.atCapacity = true
			s.heartbeatAge = 24 * time.Hour
			cp := s
			byID[s.ID] = &cp
			cur = &cp
			order = append(order, s.ID)
		}
		if nodeID == nil || srvStatus != "active" || *nodeStatus != "active" || hb == nil || now.Sub(*hb) > c.OfflineAfter {
			continue
		}
		// Online node: the server is online; keep the least-loaded node's figures.
		if cur.Status != "online" || float64(*load) < cur.LoadPercent {
			cur.LoadPercent = float64(*load)
			if ip != nil && pingPort != nil {
				cur.Ping = &PingTarget{Host: *ip, Port: *pingPort}
			}
		}
		cur.Status = "online"
		if *peers < *capacity {
			cur.atCapacity = false
		}
		if age := now.Sub(*hb); age < cur.heartbeatAge {
			cur.heartbeatAge = age
		}
		cur.Protocols = union(cur.Protocols, protocols)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Server, 0, len(order))
	for _, id := range order {
		s := byID[id]
		if s.Status != "online" {
			s.LoadPercent = 0
		}
		out = append(out, *s)
	}
	return out, nil
}

func union(a, b []string) []string {
	seen := map[string]bool{}
	for _, v := range a {
		seen[v] = true
	}
	for _, v := range b {
		if !seen[v] {
			a = append(a, v)
			seen[v] = true
		}
	}
	sort.SliceStable(a, func(i, j int) bool { return protoOrder(a[i]) < protoOrder(a[j]) })
	return a
}

func protoOrder(p string) int {
	for i, v := range []string{"wireguard", "wireguard-vless-reality", "wireguard-vless-tls", "wireguard-vless-ws"} {
		if v == p {
			return i
		}
	}
	return 99
}

// ToCandidates converts catalogue entries for scoring.
func ToCandidates(servers []Server, latency map[string]*float64, failed map[string]bool) []Candidate {
	out := make([]Candidate, 0, len(servers))
	for _, s := range servers {
		id := s.ID.String()
		out = append(out, Candidate{
			ServerID: id, CountryCode: s.CountryCode, Region: s.Region, Tier: s.Tier,
			Online: s.Status == "online", Maintenance: s.Status == "maintenance",
			LoadPercent: s.LoadPercent, AtCapacity: s.atCapacity, Protocols: s.Protocols,
			HeartbeatAge: s.heartbeatAge, LatencyMS: latency[id], LatencyFailed: failed[id],
		})
	}
	return out
}
