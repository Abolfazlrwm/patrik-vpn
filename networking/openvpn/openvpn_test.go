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
		for len(got) < 3 {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			got = append(got, strings.TrimSpace(line))
		}
		if strings.Join(got, "|") != "state on|bytecount 2|hold release" {
			b.Write([]byte(">FATAL:unexpected commands " + strings.Join(got, "|") + "\n"))
			return
		}
		b.Write([]byte(">STATE:1700000000,CONNECTING,,,,,,\n>STATE:1700000001,CONNECTED,SUCCESS,10.8.0.6,198.51.100.9,1194,,\n>BYTECOUNT:100,200\n"))
	}()
	s := &Session{ready: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.attach(ctx, a); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	st, c, fatal := s.Status()
	if st.Name != "CONNECTED" || st.LocalIP != "10.8.0.6" || c.Out != 200 || fatal != "" {
		t.Fatalf("status: %+v %+v %q", st, c, fatal)
	}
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
