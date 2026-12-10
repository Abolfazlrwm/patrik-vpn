// Package dns provides DNS clients for plain DNS, DNS-over-TLS (RFC 7858) and
// DNS-over-HTTPS (RFC 8484), and a small forwarding resolver used as the
// in-tunnel resolver on VPN nodes.
package dns

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	mdns "github.com/miekg/dns"
)

// DialFunc dials a network connection (lets callers route queries through a
// tunnel's userspace stack).
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Upstream is a DNS server.
type Upstream struct {
	Kind       string // udp | tcp | dot | doh
	Address    string // host:port for udp/tcp/dot
	URL        string // https URL for doh
	ServerName string // TLS server name for dot (defaults to host of Address)
	TLSConfig  *tls.Config
	Dial       DialFunc
	HTTPClient *http.Client
}

// ParseUpstream accepts "udp://ip:53", "tcp://ip:53", "tls://ip:853#name",
// "https://host/dns-query" or a bare "ip:port"/"ip" (UDP).
func ParseUpstream(s string) (Upstream, error) {
	var u Upstream
	switch {
	case strings.HasPrefix(s, "https://"):
		parsed, err := url.Parse(s)
		if err != nil {
			return Upstream{}, err
		}
		if parsed.Host == "" {
			return Upstream{}, fmt.Errorf("dns: upstream %q has no host", s)
		}
		return Upstream{Kind: "doh", URL: s}, nil
	case strings.HasPrefix(s, "tls://"):
		rest := strings.TrimPrefix(s, "tls://")
		addr, name, _ := strings.Cut(rest, "#")
		u = Upstream{Kind: "dot", Address: withPort(addr, "853"), ServerName: name}
	case strings.HasPrefix(s, "tcp://"):
		u = Upstream{Kind: "tcp", Address: withPort(strings.TrimPrefix(s, "tcp://"), "53")}
	default:
		u = Upstream{Kind: "udp", Address: withPort(strings.TrimPrefix(s, "udp://"), "53")}
	}
	// Reject malformed addresses now rather than at the first query.
	host, port, err := net.SplitHostPort(u.Address)
	if err != nil || host == "" {
		return Upstream{}, fmt.Errorf("dns: invalid upstream %q", s)
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return Upstream{}, fmt.Errorf("dns: invalid upstream port in %q", s)
	}
	return u, nil
}

func withPort(hostport, def string) string {
	if _, _, err := net.SplitHostPort(hostport); err == nil {
		return hostport
	}
	return net.JoinHostPort(strings.Trim(hostport, "[]"), def)
}

func (u Upstream) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if u.Dial != nil {
		return u.Dial(ctx, network, addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

// Exchange sends q and returns the response.
func Exchange(ctx context.Context, u Upstream, q *mdns.Msg) (*mdns.Msg, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	switch u.Kind {
	case "doh":
		return exchangeDoH(ctx, u, q)
	case "dot":
		return exchangeStream(ctx, u, q, true)
	case "tcp":
		return exchangeStream(ctx, u, q, false)
	case "udp", "":
		return exchangeUDP(ctx, u, q)
	default:
		return nil, fmt.Errorf("dns: unknown upstream kind %q", u.Kind)
	}
}

func exchangeUDP(ctx context.Context, u Upstream, q *mdns.Msg) (*mdns.Msg, error) {
	c, err := u.dial(ctx, "udp", u.Address)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	co := &mdns.Conn{Conn: c, UDPSize: 1232}
	if err := co.WriteMsg(q); err != nil {
		return nil, err
	}
	for {
		r, err := co.ReadMsg()
		if err != nil {
			return nil, err
		}
		if r.Id == q.Id { // ignore stray/spoofed responses with another id
			if r.Truncated {
				return exchangeStream(ctx, u, q, false)
			}
			return r, nil
		}
	}
}

func exchangeStream(ctx context.Context, u Upstream, q *mdns.Msg, useTLS bool) (*mdns.Msg, error) {
	c, err := u.dial(ctx, "tcp", u.Address)
	if err != nil {
		return nil, err
	}
	if useTLS {
		cfg := u.TLSConfig
		if cfg == nil {
			cfg = &tls.Config{}
		}
		cfg = cfg.Clone()
		cfg.MinVersion = max(cfg.MinVersion, tls.VersionTLS12)
		if cfg.ServerName == "" {
			cfg.ServerName = u.ServerName
			if cfg.ServerName == "" {
				cfg.ServerName, _, _ = net.SplitHostPort(u.Address)
			}
		}
		tc := tls.Client(c, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			c.Close()
			return nil, fmt.Errorf("dns: dot handshake: %w", err)
		}
		c = tc
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	co := &mdns.Conn{Conn: c}
	if err := co.WriteMsg(q); err != nil {
		return nil, err
	}
	r, err := co.ReadMsg()
	if err != nil {
		return nil, err
	}
	if r.Id != q.Id {
		return nil, errors.New("dns: response id mismatch")
	}
	return r, nil
}

func exchangeDoH(ctx context.Context, u Upstream, q *mdns.Msg) (*mdns.Msg, error) {
	// RFC 8484 recommends id 0 for cache friendliness.
	qq := q.Copy()
	qq.Id = 0
	wire, err := qq.Pack()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.URL, bytes.NewReader(wire))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	client := u.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
			DialContext:     func(ctx context.Context, network, addr string) (net.Conn, error) { return u.dial(ctx, network, addr) },
			TLSClientConfig: u.TLSConfig, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second,
		}}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dns: doh status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/dns-message") {
		return nil, fmt.Errorf("dns: unexpected doh content type %q", ct)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65535))
	if err != nil {
		return nil, err
	}
	r := new(mdns.Msg)
	if err := r.Unpack(body); err != nil {
		return nil, err
	}
	r.Id = q.Id
	return r, nil
}

// LookupA resolves name to IPv4 addresses via u.
func LookupA(ctx context.Context, u Upstream, name string) ([]net.IP, error) {
	q := new(mdns.Msg)
	q.SetQuestion(mdns.Fqdn(name), mdns.TypeA)
	q.RecursionDesired = true
	r, err := Exchange(ctx, u, q)
	if err != nil {
		return nil, err
	}
	if r.Rcode != mdns.RcodeSuccess {
		return nil, fmt.Errorf("dns: %s for %s", mdns.RcodeToString[r.Rcode], name)
	}
	var ips []net.IP
	for _, rr := range r.Answer {
		if a, ok := rr.(*mdns.A); ok {
			ips = append(ips, a.A)
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("dns: no A records for %s", name)
	}
	return ips, nil
}
