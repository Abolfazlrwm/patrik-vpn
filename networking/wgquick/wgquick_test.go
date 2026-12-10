package wgquick

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
)

func keys(t *testing.T) (client, server, psk wgkeys.Key) {
	t.Helper()
	var err error
	if client, err = wgkeys.GeneratePrivate(); err != nil {
		t.Fatal(err)
	}
	if server, err = wgkeys.GeneratePrivate(); err != nil {
		t.Fatal(err)
	}
	if psk, err = wgkeys.GeneratePrivate(); err != nil {
		t.Fatal(err)
	}
	return
}

func TestParseTypicalServerExport(t *testing.T) {
	client, server, psk := keys(t)
	// Shape produced by wg-easy / PiVPN / the official apps.
	conf := "\ufeff[Interface]\r\n" +
		"PrivateKey = " + client.String() + "\r\n" +
		"Address = 10.8.0.2/24, fd42:42:42::2/64\r\n" +
		"DNS = 1.1.1.1, 2606:4700:4700::1111, corp.example\r\n" +
		"MTU = 1420\r\n" +
		"PostUp = iptables -A FORWARD -j ACCEPT # never executed\r\n" +
		"\r\n# the server\r\n[Peer]\r\n" +
		"PublicKey = " + server.Public().String() + "\r\n" +
		"PresharedKey = " + psk.String() + "\r\n" +
		"AllowedIPs = 0.0.0.0/0, ::/0\r\n" +
		"PersistentKeepalive = 25\r\n" +
		"Endpoint = VPN.Example.com:51820\r\n"
	p, err := Parse(conf)
	if err != nil {
		t.Fatal(err)
	}
	if p.PrivateKey != client || p.PresharedKey == nil || *p.PresharedKey != psk {
		t.Fatal("keys not parsed")
	}
	if got := strings.Join(p.Config.Interface.Addresses, ","); got != "10.8.0.2/24,fd42:42:42::2/64" {
		t.Fatalf("addresses %s", got)
	}
	if got := strings.Join(p.Config.Interface.DNS, ","); got != "1.1.1.1,2606:4700:4700::1111" {
		t.Fatalf("dns %s", got)
	}
	if p.EndpointHost != "vpn.example.com" || p.EndpointPort != 51820 || p.Config.Peer.Endpoint != "" {
		t.Fatalf("endpoint %q %d %q", p.EndpointHost, p.EndpointPort, p.Config.Peer.Endpoint)
	}
	if p.Config.Interface.MTU != 1420 || p.Config.Peer.PersistentKeepalive != 25 {
		t.Fatal("mtu/keepalive")
	}
	if got := strings.Join(p.Ignored, "|"); got != "DNS search domain corp.example|PostUp" {
		t.Fatalf("ignored %s", got)
	}
	cfg := p.Resolved(netip.MustParseAddr("203.0.113.7"))
	if cfg.Peer.Endpoint != "203.0.113.7:51820" {
		t.Fatal(cfg.Peer.Endpoint)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("resolved config must validate: %v", err)
	}
	if p.Config.Peer.Endpoint != "" {
		t.Fatal("Resolved must not mutate the profile")
	}
}

func TestParseLiteralEndpointAndBareAddress(t *testing.T) {
	client, server, _ := keys(t)
	p, err := Parse("[Interface]\nPrivateKey=" + client.String() + "\nAddress=10.0.0.2\n[Peer]\nPublicKey=" +
		server.Public().String() + "\nEndpoint=[2001:db8::1]:443\nAllowedIPs=10.0.0.0/24\nPersistentKeepalive=off\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.Config.Interface.Addresses[0] != "10.0.0.2/32" || p.Config.Peer.Endpoint != "[2001:db8::1]:443" {
		t.Fatalf("%v %s", p.Config.Interface.Addresses, p.Config.Peer.Endpoint)
	}
	if err := p.Config.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseRejectsInvalidFilesWithoutLeakingKeys(t *testing.T) {
	client, server, _ := keys(t)
	priv := client.String()
	pub := server.Public().String()
	base := func(iface, peer string) string {
		return "[Interface]\nPrivateKey = " + priv + "\nAddress = 10.0.0.2/32\n" + iface +
			"[Peer]\nPublicKey = " + pub + "\nEndpoint = 198.51.100.1:51820\nAllowedIPs = 0.0.0.0/0\n" + peer
	}
	cases := map[string]string{
		"empty":            "",
		"no peer":          "[Interface]\nPrivateKey = " + priv + "\nAddress = 10.0.0.2/32\n",
		"two peers":        base("", "[Peer]\nPublicKey = "+pub+"\n"),
		"bad private key":  strings.Replace(base("", ""), priv, priv[:40]+"!!!=", 1),
		"own key as peer":  strings.Replace(base("", ""), pub, client.Public().String(), 1),
		"bad endpoint":     strings.Replace(base("", ""), "198.51.100.1:51820", "bad host:51820", 1),
		"endpoint no port": strings.Replace(base("", ""), "198.51.100.1:51820", "198.51.100.1", 1),
		"unknown section":  base("", "[Extra]\nFoo = bar\n"),
		"unknown setting":  base("Jc = 4\n", ""),
		"bad mtu":          base("MTU = 9000\n", ""),
		"duplicate key":    base("PrivateKey = "+priv+"\n", ""),
		"no section":       "PrivateKey = " + priv + "\n",
		"too large":        strings.Repeat("#", MaxSize+1),
	}
	for name, conf := range cases {
		_, err := Parse(conf)
		if err == nil {
			t.Errorf("%s: expected an error", name)
			continue
		}
		if strings.Contains(err.Error(), priv) || strings.Contains(err.Error(), priv[:20]) {
			t.Errorf("%s: error leaks the private key", name)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.0.0.2/32\nDNS = 1.1.1.1\n[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = vpn.example.com:51820\nAllowedIPs = 0.0.0.0/0\n")
	f.Add("[Peer]\nEndpoint=[::1]:1\n")
	f.Fuzz(func(t *testing.T, s string) {
		p, err := Parse(s)
		if err != nil {
			return
		}
		cfg := p.Resolved(netip.MustParseAddr("192.0.2.1"))
		if err := cfg.Validate(); err != nil {
			t.Fatalf("accepted profile does not validate: %v", err)
		}
	})
}
