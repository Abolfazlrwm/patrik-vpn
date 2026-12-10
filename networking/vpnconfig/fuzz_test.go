package vpnconfig

import (
	"encoding/json"
	"testing"
)

// FuzzTunnelConfig: configurations arrive from the API (and, for imports,
// from users). Decoding and validation never panic, and a configuration that
// validates is usable by the engine (endpoint, addresses and DNS parse).
func FuzzTunnelConfig(f *testing.F) {
	f.Add([]byte(`{"interface":{"addresses":["10.64.0.2/32","fd64::2/128"],"dns":["10.64.0.1"],"mtu":1420},` +
		`"peer":{"public_key":"xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=","endpoint":"203.0.113.7:51820","allowed_ips":["0.0.0.0/0","::/0"]}}`))
	f.Add([]byte(`{"transport":{"type":"vless","vless":{"address":"a","port":443,"uuid":"123e4567-e89b-12d3-a456-426614174000","security":"reality","network":"tcp"}}}`))
	f.Add([]byte(`{"interface":{"addresses":["::/0"]},"peer":{"endpoint":"[::1]:0"}}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		var c TunnelConfig
		if json.Unmarshal(raw, &c) != nil {
			return
		}
		if c.Validate() != nil {
			return
		}
		if _, err := c.EndpointAddrPort(); err != nil {
			t.Fatalf("validated config has an unusable endpoint %q: %v", c.Peer.Endpoint, err)
		}
		if _, err := Prefixes(c.Interface.Addresses); err != nil {
			t.Fatalf("validated config has bad addresses: %v", err)
		}
		if _, err := Prefixes(c.Peer.AllowedIPs); err != nil {
			t.Fatalf("validated config has bad allowed IPs: %v", err)
		}
		if _, err := Addrs(c.Interface.DNS); err != nil {
			t.Fatalf("validated config has bad DNS servers: %v", err)
		}
	})
}
