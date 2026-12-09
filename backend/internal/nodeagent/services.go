package nodeagent

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	pdns "github.com/patrikvpn/patrik-vpn/networking/dns"
)

// HealthName is answered by every node resolver with the gateway address.
const HealthName = "health.patrik.internal."

type dnsService struct {
	resolver *pdns.Resolver
}

// startDNS serves the in-tunnel resolver on every gateway address (UDP+TCP).
// Queries are forwarded to encrypted upstreams (DoH/DoT) and never logged.
func startDNS(b Backend, gateways []netip.Addr, upstreams []string) (*dnsService, error) {
	r := &pdns.Resolver{Local: map[string][]net.IP{}}
	for _, u := range upstreams {
		up, err := pdns.ParseUpstream(u)
		if err != nil {
			return nil, err
		}
		r.Upstreams = append(r.Upstreams, up)
	}
	var health []net.IP
	for _, g := range gateways {
		health = append(health, g.AsSlice())
	}
	r.Local[HealthName] = health
	for _, g := range gateways {
		pc, err := b.ListenUDP(netip.AddrPortFrom(g, 53))
		if err != nil {
			r.Close()
			return nil, err
		}
		l, err := b.ListenTCP(netip.AddrPortFrom(g, 53))
		if err != nil {
			pc.Close()
			r.Close()
			return nil, err
		}
		r.Serve(pc, l)
	}
	return &dnsService{resolver: r}, nil
}

func (d *dnsService) close() { d.resolver.Close() }

// startPing accepts and immediately closes TCP connections so clients can
// measure connect latency without privileges.
func startPing(ctx context.Context, listen string, port int, log *slog.Logger) error {
	if listen == "" {
		listen = "0.0.0.0"
	}
	l, err := net.Listen("tcp", net.JoinHostPort(listen, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		l.Close()
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("ping listener stopped", "err", err)
				}
				return
			}
			c.Close()
		}
	}()
	return nil
}

// Relay forwards UDP from a port on the entry gateway to an exit node.
type Relay struct {
	ListenPort int    `json:"listen_port"`
	Target     string `json:"target"`
}

type relayManager struct {
	backend Backend
	gateway netip.Addr
	log     *slog.Logger
	mu      sync.Mutex
	active  map[Relay]*udpRelay
}

func newRelayManager(b Backend, gw netip.Addr, log *slog.Logger) *relayManager {
	return &relayManager{backend: b, gateway: gw, log: log, active: map[Relay]*udpRelay{}}
}

func (m *relayManager) apply(want []Relay) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := map[Relay]bool{}
	for _, r := range want {
		keep[r] = true
		if _, ok := m.active[r]; ok {
			continue
		}
		target, err := netip.ParseAddrPort(r.Target)
		if err != nil {
			m.log.Warn("invalid relay target", "target", r.Target)
			continue
		}
		pc, err := m.backend.ListenUDP(netip.AddrPortFrom(m.gateway, uint16(r.ListenPort)))
		if err != nil {
			m.log.Warn("relay listen failed", "port", r.ListenPort, "err", err)
			continue
		}
		ur := &udpRelay{in: pc, target: net.UDPAddrFromAddrPort(target), sessions: map[string]*relaySession{}, log: m.log}
		m.active[r] = ur
		go ur.run()
	}
	for r, ur := range m.active {
		if !keep[r] {
			ur.close()
			delete(m.active, r)
		}
	}
}

func (m *relayManager) closeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for r, ur := range m.active {
		ur.close()
		delete(m.active, r)
	}
}

type relaySession struct {
	out  *net.UDPConn
	last time.Time
}

// udpRelay maps each client (inside the entry tunnel) to its own outbound
// socket towards the exit node, so replies can be routed back. Sessions idle
// for 3 minutes are closed. Only packet sizes pass through; nothing is logged.
type udpRelay struct {
	in       net.PacketConn
	target   *net.UDPAddr
	mu       sync.Mutex
	sessions map[string]*relaySession
	log      *slog.Logger
	closed   bool
}

func (r *udpRelay) run() {
	buf := make([]byte, 65535)
	go r.reaper()
	for {
		n, from, err := r.in.ReadFrom(buf)
		if err != nil {
			return
		}
		s, err := r.session(from)
		if err != nil {
			continue
		}
		_, _ = s.out.Write(buf[:n])
	}
}

func (r *udpRelay) session(from net.Addr) (*relaySession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := from.String()
	if s, ok := r.sessions[key]; ok {
		s.last = time.Now()
		return s, nil
	}
	out, err := net.DialUDP("udp", nil, r.target)
	if err != nil {
		return nil, err
	}
	s := &relaySession{out: out, last: time.Now()}
	r.sessions[key] = s
	go func() {
		buf := make([]byte, 65535)
		for {
			n, err := out.Read(buf)
			if err != nil {
				return
			}
			_, _ = r.in.WriteTo(buf[:n], from)
		}
	}()
	return s, nil
}

func (r *udpRelay) reaper() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return
		}
		for k, s := range r.sessions {
			if time.Since(s.last) > 3*time.Minute {
				s.out.Close()
				delete(r.sessions, k)
			}
		}
		r.mu.Unlock()
	}
}

func (r *udpRelay) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.in.Close()
	for k, s := range r.sessions {
		s.out.Close()
		delete(r.sessions, k)
	}
}

// cpuSampler computes CPU utilization from /proc/stat deltas (Linux only).
type cpuSampler struct {
	idle, total uint64
}

func newCPUSampler() *cpuSampler {
	s := &cpuSampler{}
	s.sample()
	return s
}

func (s *cpuSampler) sample() float64 {
	if runtime.GOOS != "linux" {
		return 0
	}
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(b), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0
	}
	var total, idle uint64
	for i, f := range fields[1:] {
		v, _ := strconv.ParseUint(f, 10, 64)
		total += v
		if i == 3 || i == 4 { // idle + iowait
			idle += v
		}
	}
	prevTotal, prevIdle := s.total, s.idle
	s.total, s.idle = total, idle
	if prevTotal == 0 || total <= prevTotal {
		return 0 // first sample or counter wrap
	}
	dt, di := total-prevTotal, idle-prevIdle
	return 100 * float64(dt-di) / float64(dt)
}

func memoryPercent() float64 {
	if runtime.GOOS != "linux" {
		return 0
	}
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	var total, avail float64
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseFloat(f[1], 64)
		switch f[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	if total == 0 {
		return 0
	}
	return 100 * (total - avail) / total
}
