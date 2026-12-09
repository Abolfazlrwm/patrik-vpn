package xray

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
)

func TestServerConfigOnlyForwardsToWireGuard(t *testing.T) {
	b, err := ServerConfig(ServerOptions{Port: 443, UUID: "0b1c5e1e-7c1c-4e1c-9c1c-1c1c1c1c1c1c", Security: "reality", Network: "tcp",
		WGPort: 51820, RealityPrivateKey: "x", RealityDest: "www.example.com:443", ServerNames: []string{"www.example.com"}, ShortIDs: []string{"ab"}})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Routing struct {
			Rules []map[string]any `json:"rules"`
		} `json:"routing"`
		Log       map[string]any `json:"log"`
		Outbounds []struct {
			Tag      string `json:"tag"`
			Settings struct {
				FinalRules []map[string]any `json:"finalRules"`
			} `json:"settings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	rules := cfg.Routing.Rules
	if len(rules) != 2 || rules[0]["outboundTag"] != "wireguard" || rules[0]["port"] != "51820" || rules[1]["outboundTag"] != "block" {
		t.Fatalf("server must only forward to the local WireGuard port: %v", rules)
	}
	fr := cfg.Outbounds[0].Settings.FinalRules
	if len(fr) != 1 || fr[0]["action"] != "allow" || fr[0]["port"] != "51820" || fr[0]["network"] != "udp" {
		t.Fatalf("freedom final rules must allow only the WireGuard port: %v", fr)
	}
	if cfg.Log["access"] != "none" {
		t.Fatal("access logging must be disabled on nodes")
	}
	if _, err := ServerConfig(ServerOptions{Security: "reality", Network: "tcp"}); err == nil {
		t.Fatal("reality without keys must fail")
	}
}

func TestRealityKeyPair(t *testing.T) {
	priv, pub, err := RealityKeyPair()
	if err != nil || len(priv) != 43 || len(pub) != 43 || strings.ContainsAny(priv+pub, "+/=") {
		t.Fatalf("unexpected key encoding %q %q %v", priv, pub, err)
	}
	if len(ShortID()) != 16 {
		t.Fatal("short id length")
	}
}

// TestConfigsAcceptedByXray validates generated configs with the real xray
// binary (`xray run -test`). Skipped when no binary is available.
func TestConfigsAcceptedByXray(t *testing.T) {
	bin, err := FindBinary(os.Getenv("PATRIK_XRAY_BIN"))
	if err != nil {
		if os.Getenv("PATRIK_REQUIRE_INTEGRATION") == "1" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	dir := t.TempDir()
	cert := filepath.Join(dir, "c.pem")
	key := filepath.Join(dir, "k.pem")
	writeSelfSigned(t, cert, key)
	priv, pub, _ := RealityKeyPair()
	uuid := "0b1c5e1e-7c1c-4e1c-9c1c-1c1c1c1c1c1c"
	configs := map[string][]byte{}
	for _, v := range []vpnconfig.VLESS{
		{Address: "203.0.113.5", Port: 443, UUID: uuid, Security: "reality", Network: "tcp", ServerName: "www.example.com", RealityPublicKey: pub, RealityShortID: "abcd"},
		{Address: "203.0.113.5", Port: 443, UUID: uuid, Security: "tls", Network: "tcp", ServerName: "node.test", CACertificatePEM: string(mustRead(t, cert))},
		{Address: "203.0.113.5", Port: 443, UUID: uuid, Security: "tls", Network: "ws", ServerName: "node.test", WSPath: "/pv"},
		{Address: "203.0.113.5", Port: 443, UUID: uuid, Security: "tls", Network: "grpc", ServerName: "node.test", GRPCServiceName: "pv"},
	} {
		b, err := ClientConfig(&v, 40000, "127.0.0.1:51820")
		if err != nil {
			t.Fatal(err)
		}
		configs["client-"+v.Security+"-"+v.Network] = b
	}
	for _, o := range []ServerOptions{
		{Port: 8443, UUID: uuid, Security: "reality", Network: "tcp", WGPort: 51820, RealityPrivateKey: priv, RealityDest: "www.example.com:443", ServerNames: []string{"www.example.com"}, ShortIDs: []string{"abcd"}},
		{Port: 8443, UUID: uuid, Security: "tls", Network: "tcp", WGPort: 51820, CertFile: cert, KeyFile: key},
		{Port: 8443, UUID: uuid, Security: "tls", Network: "ws", WGPort: 51820, CertFile: cert, KeyFile: key, WSPath: "/pv"},
		{Port: 8443, UUID: uuid, Security: "tls", Network: "grpc", WGPort: 51820, CertFile: cert, KeyFile: key, GRPCServiceName: "pv"},
	} {
		b, err := ServerConfig(o)
		if err != nil {
			t.Fatal(err)
		}
		configs["server-"+o.Security+"-"+o.Network] = b
	}
	for name, b := range configs {
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(bin, "run", "-test", "-c", path).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "Configuration OK") {
			t.Errorf("%s rejected by xray: %v\n%s\n%s", name, err, out, b)
		}
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
