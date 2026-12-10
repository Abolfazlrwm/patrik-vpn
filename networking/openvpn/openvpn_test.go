package openvpn

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

const goodProfile = `client
dev tun
proto udp
remote vpn.example.com 1194
<ca>
-----BEGIN CERTIFICATE-----
MIIB
-----END CERTIFICATE-----
</ca>
cipher AES-256-GCM
`

func TestSanitizeProfile(t *testing.T) {
	if _, err := SanitizeProfile(goodProfile); err != nil {
		t.Fatalf("good profile rejected: %v", err)
	}
	for name, p := range map[string]string{
		"script":    goodProfile + "up /tmp/evil.sh\n",
		"security":  goodProfile + "script-security 2\n",
		"plugin":    goodProfile + "plugin /lib/evil.so\n",
		"file ca":   strings.Replace(goodProfile, "<ca>", "ca /etc/shadow\n<ca>", 1),
		"no remote": "client\ndev tun\n",
		"bad block": goodProfile + "<connection>\nremote x 1\n</connection>\n",
		"open":      "client\nremote a 1\n<ca>\nxx\n",
	} {
		if _, err := SanitizeProfile(p); err == nil {
			t.Errorf("%s: dangerous/invalid profile accepted", name)
		}
	}
}

func TestParseLine(t *testing.T) {
	st, _, _, ok := ParseLine(">STATE:1700000000,CONNECTED,SUCCESS,10.8.0.2,203.0.113.7,1194,,")
	if !ok || st.Name != "CONNECTED" || st.LocalIP != "10.8.0.2" || st.RemoteIP != "203.0.113.7" {
		t.Fatalf("state: %+v", st)
	}
	_, c, _, ok := ParseLine(">BYTECOUNT:12345,678")
	if !ok || c.In != 12345 || c.Out != 678 {
		t.Fatalf("bytecount: %+v", c)
	}
	_, _, fatal, ok := ParseLine(">FATAL:Cannot open TUN/TAP dev")
	if !ok || fatal == "" {
		t.Fatal("fatal not parsed")
	}
	if _, _, _, ok := ParseLine("SUCCESS: real-time state notification set to ON"); ok {
		t.Fatal("ack lines must be ignored")
	}
}

// TestManagementProtocol drives Session.attach against a scripted management
// peer that behaves like OpenVPN's --management-client mode.
func TestManagementProtocol(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() {
		r := bufio.NewReader(b)
		var got []string
		for len(got) < 4 {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			got = append(got, strings.TrimSpace(line))
		}
		if strings.Join(got, "|") != "state on|bytecount 2|log on|hold release" {
			b.Write([]byte(">FATAL:unexpected commands " + strings.Join(got, "|") + "\n"))
			return
		}
		b.Write([]byte(">LOG:1700000000,W,WARNING: compression is disabled\n>STATE:1700000000,CONNECTING,,,,,,\n" +
			">STATE:1700000001,CONNECTED,SUCCESS,10.8.0.6,198.51.100.9,1194,,\n>BYTECOUNT:100,200\n"))
		// A restart (ping-restart, server outage) re-enters the management hold:
		// the session must release it or OpenVPN never reconnects.
		b.Write([]byte(">STATE:1700000002,RECONNECTING,ping-restart,,,,,\n>HOLD:Waiting for hold release:5\n"))
		if line, err := r.ReadString('\n'); err != nil || strings.TrimSpace(line) != "hold release" {
			b.Write([]byte(">FATAL:hold not released after restart\n"))
			return
		}
		b.Write([]byte(">STATE:1700000003,CONNECTED,SUCCESS,10.8.0.7,198.51.100.9,1194,,\n"))
	}()
	s := &Session{ready: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.attach(ctx, a); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	st, c, fatal := s.Status()
	if st.Name != "CONNECTED" || st.LocalIP != "10.8.0.7" || c.Out != 200 || fatal != "" {
		t.Fatalf("status after the restart: %+v %+v %q", st, c, fatal)
	}
	if !strings.Contains(s.LastError(), "compression") {
		t.Fatalf("log warnings must be kept for error reporting, got %q", s.LastError())
	}
	if n, why := s.Reconnects(); n != 1 || why != "ping-restart" {
		t.Fatalf("reconnects = %d (%q), want 1 (ping-restart)", n, why)
	}
	// OpenVPN exiting closes the management connection: the session must stop
	// reporting CONNECTED.
	b.Close()
	time.Sleep(200 * time.Millisecond)
	if st, _, fatal := s.Status(); st.Name != StateExited || fatal == "" {
		t.Fatalf("after OpenVPN exited: %+v %q", st, fatal)
	}
}

// OpenVPN exiting before it connects must fail attach immediately with the
// logged cause instead of waiting for the caller's timeout.
func TestAttachFailsFastWhenOpenVPNExits(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() {
		r := bufio.NewReader(b)
		for i := 0; i < 4; i++ {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
		}
		b.Write([]byte(">LOG:1700000000,N,Options error: --cert fails with 'client.crt'\n"))
		b.Close()
	}()
	s := &Session{ready: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	err := s.attach(ctx, a)
	if err == nil || !strings.Contains(err.Error(), "Options error") {
		t.Fatalf("want the logged cause, got %v", err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatalf("attach waited %s for an exited OpenVPN", time.Since(started))
	}
}

// A peer that never reads the management commands must not hang attach.
func TestAttachDoesNotHangOnUnresponsivePeer(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	s := &Session{ready: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.attach(ctx, a) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("attach must fail when the peer does not respond")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("attach hung on an unresponsive management peer")
	}
}

// A certificate verification failure on the first connection fails attach at
// once, and stays the reported cause even when later TLS errors are logged.
func TestLastErrorPrefersCertificateFailure(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() {
		r := bufio.NewReader(b)
		for i := 0; i < 4; i++ {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
		}
		b.Write([]byte(">LOG:1700000000,N,VERIFY ERROR: depth=1, error=self-signed certificate in certificate chain: CN=lab CA\n" +
			">LOG:1700000001,N,TLS Error: TLS handshake failed\n" +
			">LOG:1700000002,N,TLS Error: Unroutable control packet received from [AF_INET]192.0.2.1:1194 (si=3 op=P_ACK_V1)\n"))
	}()
	s := &Session{ready: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	err := s.attach(ctx, a)
	if err == nil || !strings.Contains(err.Error(), "certificate verification failed: VERIFY ERROR") {
		t.Fatalf("the certificate failure must be the reported cause, got %v", err)
	}
	// Retrying cannot fix a certificate failure on the first connection.
	if time.Since(started) > 3*time.Second {
		t.Fatalf("attach waited %s despite a certificate failure", time.Since(started))
	}
	time.Sleep(100 * time.Millisecond)
	if !strings.HasPrefix(s.LastError(), "VERIFY ERROR") {
		t.Fatalf("later TLS errors must not replace the cause: %q", s.LastError())
	}
	b.Close()
}

func TestParseLog(t *testing.T) {
	flags, msg, ok := ParseLog(">LOG:1702190000,N,VERIFY ERROR: depth=0, error=unable to get local issuer certificate")
	if !ok || flags != "N" || !strings.HasPrefix(msg, "VERIFY ERROR") {
		t.Fatalf("got %q %q %v", flags, msg, ok)
	}
	if _, _, ok := ParseLog(">STATE:1,CONNECTED,SUCCESS"); ok {
		t.Fatal("state lines are not log lines")
	}
	if _, _, ok := ParseLog(">LOG:broken"); ok {
		t.Fatal("malformed log line accepted")
	}
}
