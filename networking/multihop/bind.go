// Package multihop carries an inner WireGuard tunnel through an outer
// WireGuard tunnel whose network stack lives in userspace. The inner device's
// UDP packets are sent over the outer tunnel to the entry node's relay, which
// forwards them to the exit node: two independent encryption layers.
package multihop

import (
	"errors"
	"net"
	"net/netip"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
)

// Bind implements conn.Bind over a netstack network.
type Bind struct {
	net   *netstack.Net
	local netip.Addr

	mu   sync.Mutex
	conn *gonet.UDPConn
}

// NewBind creates a bind sending from local (the outer tunnel address).
func NewBind(n *netstack.Net, local netip.Addr) *Bind {
	return &Bind{net: n, local: local}
}

type endpoint struct{ dst netip.AddrPort }

func (e *endpoint) ClearSrc()           {}
func (e *endpoint) SrcToString() string { return "" }
func (e *endpoint) DstToString() string { return e.dst.String() }
func (e *endpoint) DstToBytes() []byte  { b, _ := e.dst.MarshalBinary(); return b }
func (e *endpoint) DstIP() netip.Addr   { return e.dst.Addr() }
func (e *endpoint) SrcIP() netip.Addr   { return netip.Addr{} }

// Open implements conn.Bind.
func (b *Bind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	c, err := b.net.ListenUDPAddrPort(netip.AddrPortFrom(b.local, port))
	if err != nil {
		return nil, 0, err
	}
	b.conn = c
	actual := uint16(c.LocalAddr().(*net.UDPAddr).Port)
	recv := func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, addr, err := c.ReadFrom(packets[0])
		if err != nil {
			return 0, err
		}
		ua, ok := addr.(*net.UDPAddr)
		if !ok {
			return 0, errors.New("multihop: unexpected address type")
		}
		ap := ua.AddrPort()
		sizes[0] = n
		eps[0] = &endpoint{dst: netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())}
		return 1, nil
	}
	return []conn.ReceiveFunc{recv}, actual, nil
}

// Close implements conn.Bind.
func (b *Bind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == nil {
		return nil
	}
	err := b.conn.Close()
	b.conn = nil
	return err
}

// SetMark implements conn.Bind (not applicable in userspace).
func (b *Bind) SetMark(uint32) error { return nil }

// Send implements conn.Bind.
func (b *Bind) Send(bufs [][]byte, ep conn.Endpoint) error {
	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	if c == nil {
		return net.ErrClosed
	}
	e, ok := ep.(*endpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	ua := net.UDPAddrFromAddrPort(e.dst)
	for _, buf := range bufs {
		if _, err := c.WriteTo(buf, ua); err != nil {
			return err
		}
	}
	return nil
}

// ParseEndpoint implements conn.Bind.
func (b *Bind) ParseEndpoint(s string) (conn.Endpoint, error) {
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	return &endpoint{dst: ap}, nil
}

// BatchSize implements conn.Bind.
func (b *Bind) BatchSize() int { return 1 }
