//go:build openvpnlab

// Package openvpnlab verifies the OpenVPN integration (networking/openvpn)
// against a real OpenVPN 2.6 server in a container. The test PKI (ECDSA
// P-256) is generated at runtime into the gitignored .cache folder; nothing is
// committed. The client side runs tests/openvpnlab/probe inside a second
// container (it needs /dev/net/tun and the openvpn binary).
//
//	go test -tags openvpnlab -timeout 20m -v ./tests/openvpnlab
package openvpnlab

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	netName  = "patrik-ovpn"
	image    = "patrik-lab-tools:2"
	server   = "patrik-ovpn-server"
	client   = "patrik-ovpn-client"
	serverIP = "172.31.0.10"
)

type event struct {
	Event     string `json:"event"`
	State     string `json:"state"`
	LocalIP   string `json:"local_ip"`
	In        uint64 `json:"in"`
	Out       uint64 `json:"out"`
	Error     string `json:"error"`
	LastError string `json:"last_error"`
	Time      string `json:"time"`
	// Reconnects counts RECONNECTING transitions seen by the session.
	Reconnects      int    `json:"reconnects"`
	ReconnectReason string `json:"reconnect_reason"`
}

type lab struct {
	t        *testing.T
	root     string
	out, pki string
	bin      string
}

func TestOpenVPNIntegration(t *testing.T) {
	l := newLab(t)
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			t.FailNow()
		}
	}

	step("sanitizer_rejects_unsafe_profile", func(t *testing.T) {
		evs, _ := l.runProbeToExit("unsafe.ovpn", 30*time.Second)
		last := evs[len(evs)-1]
		if last.Event != "error" || !strings.Contains(last.Error, "not allowed") {
			t.Fatalf("unsafe profile must be rejected before launch: %+v", last)
		}
		if out, _ := l.sh(client, "pgrep -x openvpn"); strings.TrimSpace(out) != "" {
			t.Fatal("openvpn must not have been started")
		}
	})

	step("connect_status_counters", func(t *testing.T) {
		l.startProbe("client.ovpn")
		ev := l.waitEvent("connected", 60*time.Second)
		if ev.State != "CONNECTED" || !strings.HasPrefix(ev.LocalIP, "10.88.0.") {
			t.Fatalf("unexpected connected event: %+v", ev)
		}
		ping := l.mustSh(client, "ping -c 3 -W 2 10.88.0.1")
		l.evidence("ping-through-tunnel.txt", ping)
		time.Sleep(3 * time.Second)
		st := l.lastStatus()
		if st.State != "CONNECTED" || st.In == 0 || st.Out == 0 {
			t.Fatalf("expected CONNECTED with byte counters, got %+v", st)
		}
	})

	step("reconnects_after_server_restart", func(t *testing.T) {
		before := l.lastStatus()
		// SIGKILL: the server forgets the session without notifying the
		// client, which must detect it (ping-restart) and reconnect. The
		// restart itself can take < 1 s, so the session's reconnect counter
		// is the evidence, not a sampled RECONNECTING state.
		l.mustDocker("restart", "-t", "0", server)
		deadline := time.Now().Add(90 * time.Second)
		var st event
		for time.Now().Before(deadline) {
			st = l.lastStatus()
			if st.Reconnects > before.Reconnects && st.State == "CONNECTED" {
				break
			}
			time.Sleep(2 * time.Second)
		}
		l.evidence("reconnect-events.jsonl", l.rawEvents())
		if st.Reconnects <= before.Reconnects {
			t.Fatalf("no reconnection was reported after the server restart: %+v", st)
		}
		if st.State != "CONNECTED" {
			t.Fatalf("not CONNECTED again after the restart: %+v", st)
		}
		t.Logf("reconnected (%d restart(s), reason %q)", st.Reconnects, st.ReconnectReason)
		l.evidence("ping-after-reconnect.txt", l.mustSh(client, "ping -c 2 -W 2 10.88.0.1"))
	})

	step("server_outage_reports_reconnecting", func(t *testing.T) {
		// While the server is down the client must leave CONNECTED.
		l.mustDocker("stop", "-t", "0", server)
		deadline := time.Now().Add(60 * time.Second)
		var st event
		for time.Now().Before(deadline) {
			st = l.lastStatus()
			if st.State != "CONNECTED" && st.State != "" {
				break
			}
			time.Sleep(time.Second)
		}
		if st.State == "CONNECTED" {
			t.Fatalf("still CONNECTED with the server down: %+v", st)
		}
		t.Logf("server down -> state %s (reason %q)", st.State, st.ReconnectReason)
		l.mustDocker("start", server)
		deadline = time.Now().Add(90 * time.Second)
		for time.Now().Before(deadline) {
			if st = l.lastStatus(); st.State == "CONNECTED" {
				break
			}
			time.Sleep(2 * time.Second)
		}
		l.evidence("outage-events.jsonl", l.rawEvents())
		if st.State != "CONNECTED" {
			t.Fatalf("not CONNECTED after the server came back: %+v", st)
		}
		l.mustSh(client, "ping -c 2 -W 2 10.88.0.1")
	})

	step("stop_cleans_up", func(t *testing.T) {
		l.mustSh(client, "pkill -TERM -f '/opt/ovpn/probe'")
		l.waitEvent("stopped", 20*time.Second)
		time.Sleep(time.Second)
		if out, _ := l.sh(client, "pgrep -x openvpn"); strings.TrimSpace(out) != "" {
			t.Fatalf("openvpn still running: %s", out)
		}
		if _, err := l.sh(client, "ip link show tun0"); err == nil {
			t.Fatal("tun0 left behind")
		}
	})

	step("reports_certificate_errors", func(t *testing.T) {
		started := time.Now()
		evs, _ := l.runProbeToExit("rogue.ovpn", 90*time.Second)
		if took := time.Since(started); took > 30*time.Second {
			t.Errorf("a certificate failure should fail the connection promptly, took %s", took)
		}
		last := evs[len(evs)-1]
		l.evidence("rogue-ca-result.json", fmt.Sprintf("%+v", last))
		if last.Event != "error" {
			t.Fatalf("a TLS verification failure must fail the connection: %+v", last)
		}
		if !strings.Contains(last.Error, "VERIFY ERROR") && !strings.Contains(last.Error, "certificate verify failed") {
			t.Fatalf("the cause must be the certificate verification failure: %s", last.Error)
		}
		t.Logf("reported cause: %s", last.Error)
		if out, _ := l.sh(client, "pgrep -x openvpn"); strings.TrimSpace(out) != "" {
			t.Fatalf("openvpn left running after a failed start: %s", out)
		}
	})
}

// ---- plumbing --------------------------------------------------------------

func newLab(t *testing.T) *lab {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not available")
	}
	wd, _ := os.Getwd()
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	run := time.Now().UTC().Format("20060102T150405Z")
	l := &lab{t: t, root: root, out: filepath.Join(root, ".cache", "openvpnlab", run), bin: filepath.Join(root, ".cache", "openvpnlab", "bin")}
	l.pki = filepath.Join(l.out, "pki")
	for _, d := range []string{l.out, l.pki, l.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("evidence directory: %s", l.out)
	l.removeAll()
	t.Cleanup(func() {
		if out, err := l.docker("logs", "--timestamps", server); err == nil {
			l.evidence("logs-server.txt", out)
		}
		l.removeAll()
		_ = os.RemoveAll(l.pki) // test keys are not kept
	})
	cmd := exec.Command("go", "build", "-tags", "openvpnlab", "-trimpath", "-o", filepath.Join(l.bin, "probe"), "./tests/openvpnlab/probe")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build probe: %v\n%s", err, out)
	}
	if _, err := l.docker("image", "inspect", image); err != nil {
		l.mustDocker("build", "-t", image, "--label", "patrik=lab", filepath.Join(root, "tests", "linuxlab"))
	}
	l.writePKI()
	l.mustDocker("network", "create", "--label", "patrik=lab", "--subnet", "172.31.0.0/24", netName)
	l.mustDocker("run", "-d", "--name", server, "--network", netName, "--ip", serverIP, "--label", "patrik=lab",
		"--cap-add", "NET_ADMIN", "--device", "/dev/net/tun", "-v", l.pki+":/pki:ro", image, "openvpn", "--config", "/pki/server.conf")
	l.mustDocker("run", "-d", "--name", client, "--network", netName, "--label", "patrik=lab",
		"--cap-add", "NET_ADMIN", "--device", "/dev/net/tun", "-v", l.pki+":/pki:ro", "-v", l.bin+":/opt/ovpn:ro", image, "tail", "-f", "/dev/null")
	time.Sleep(2 * time.Second)
	return l
}

func (l *lab) removeAll() {
	_, _ = l.docker("rm", "-f", server, client)
	_, _ = l.docker("network", "rm", netName)
}

// writePKI creates a CA, server and client certificates (and a rogue CA for
// the negative test), the server config and three client profiles.
func (l *lab) writePKI() {
	ca, caKey := newCA("PATRIK lab CA")
	rogue, _ := newCA("Rogue CA")
	srvCert, srvKey := leaf("server", ca, caKey, x509.ExtKeyUsageServerAuth)
	cliCert, cliKey := leaf("client", ca, caKey, x509.ExtKeyUsageClientAuth)
	files := map[string][]byte{
		"ca.crt": pemCert(ca), "server.crt": pemCert(srvCert), "server.key": pemKey(srvKey),
		"server.conf": []byte(`port 1194
proto udp
dev tun
topology subnet
server 10.88.0.0 255.255.255.0
ca /pki/ca.crt
cert /pki/server.crt
key /pki/server.key
dh none
tls-version-min 1.2
keepalive 2 10
verb 3
`),
	}
	profile := func(caPEM []byte, extra string) []byte {
		return []byte(fmt.Sprintf("client\ndev tun\nproto udp\nremote %s 1194\nnobind\nremote-cert-tls server\nverify-x509-name server name\n%s<ca>\n%s</ca>\n<cert>\n%s</cert>\n<key>\n%s</key>\n",
			serverIP, extra, caPEM, pemCert(cliCert), pemKey(cliKey)))
	}
	files["client.ovpn"] = profile(pemCert(ca), "")
	files["rogue.ovpn"] = profile(pemCert(rogue), "")
	files["unsafe.ovpn"] = profile(pemCert(ca), "up /bin/sh\n")
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(l.pki, name), b, 0o644); err != nil {
			l.t.Fatal(err)
		}
	}
}

func newCA(cn string) (*x509.Certificate, *ecdsa.PrivateKey) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	c, _ := x509.ParseCertificate(der)
	return c, key
}

func leaf(cn string, ca *x509.Certificate, caKey *ecdsa.PrivateKey, eku x509.ExtKeyUsage) (*x509.Certificate, *ecdsa.PrivateKey) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{eku}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, ca, &key.PublicKey, caKey)
	c, _ := x509.ParseCertificate(der)
	return c, key
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	return n
}

func pemCert(c *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
}

func pemKey(k *ecdsa.PrivateKey) []byte {
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func (l *lab) startProbe(profile string) {
	_, _ = l.sh(client, "rm -f /tmp/probe.log")
	l.mustDocker("exec", "-d", client, "sh", "-c", "/opt/ovpn/probe /pki/"+profile+" >/tmp/probe.log 2>&1")
}

// runProbeToExit runs the probe in the foreground and returns its events.
func (l *lab) runProbeToExit(profile string, timeout time.Duration) ([]event, error) {
	out, err := l.docker("exec", client, "timeout", fmt.Sprint(int(timeout.Seconds())), "/opt/ovpn/probe", "/pki/"+profile)
	l.evidence("probe-"+profile+".jsonl", out)
	evs := parseEvents(out)
	if len(evs) == 0 {
		l.t.Fatalf("probe produced no events: %v\n%s", err, out)
	}
	return evs, err
}

func (l *lab) rawEvents() string {
	out, _ := l.sh(client, "cat /tmp/probe.log")
	return out
}

func (l *lab) events() []event { return parseEvents(l.rawEvents()) }

func parseEvents(s string) []event {
	var evs []event
	for _, line := range strings.Split(s, "\n") {
		var ev event
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &ev) == nil && ev.Event != "" {
			evs = append(evs, ev)
		}
	}
	return evs
}

func (l *lab) lastStatus() event {
	var last event
	for _, ev := range l.events() {
		if ev.Event == "status" || ev.Event == "connected" {
			last = ev
		}
	}
	return last
}

func (l *lab) waitEvent(name string, d time.Duration) event {
	l.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		for _, ev := range l.events() {
			if ev.Event == name {
				return ev
			}
			if ev.Event == "error" {
				l.t.Fatalf("probe failed: %s", ev.Error)
			}
		}
		time.Sleep(time.Second)
	}
	l.evidence("probe-timeout.jsonl", l.rawEvents())
	l.t.Fatalf("timed out waiting for %q", name)
	return event{}
}

func (l *lab) docker(args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func (l *lab) mustDocker(args ...string) string {
	l.t.Helper()
	out, err := l.docker(args...)
	if err != nil {
		l.t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (l *lab) sh(container, script string) (string, error) {
	return l.docker("exec", container, "sh", "-c", script)
}

func (l *lab) mustSh(container, script string) string {
	l.t.Helper()
	out, err := l.sh(container, script)
	if err != nil {
		l.t.Fatalf("%s: %s: %v\n%s", container, script, err, out)
	}
	return out
}

func (l *lab) evidence(name, content string) {
	_ = os.WriteFile(filepath.Join(l.out, name), []byte(content), 0o644)
}
