//go:build linuxlab

package linuxlab

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const mailpitHTTP = "http://127.0.0.1:18025"

// TestLocalStagingJourney runs the customer journey end to end on a local
// staging stack (containers on one Docker network): API with SMTP over
// STARTTLS to Mailpit, PostgreSQL, Redis, a kernel-WireGuard node and a Linux
// client with the production daemon. It ends with a backup/restore drill.
// This is "local staging", not a deployment.
func TestLocalStagingJourney(t *testing.T) {
	l := newLab(t)
	tlsDir := filepath.Join(l.out, "tls")
	l.writeMailTLS(tlsDir)
	t.Cleanup(func() { _ = os.RemoveAll(tlsDir) })
	l.mustDocker("run", "-d", "--name", "patrik-lab-mailpit", "--network", netName, "--label", "patrik=lab",
		"-p", "127.0.0.1:18025:8025", "-v", tlsDir+":/tls:ro", "axllent/mailpit:v1.27",
		"--smtp-tls-cert", "/tls/mailpit.crt", "--smtp-tls-key", "/tls/mailpit.key", "--smtp-require-starttls")
	l.startControlPlane("-v", tlsDir+":/tls:ro", "-e", "SSL_CERT_FILE=/tls/ca.crt",
		"-e", "PATRIK_SMTP_HOST=patrik-lab-mailpit", "-e", "PATRIK_SMTP_PORT=1025",
		"-e", "PATRIK_SMTP_FROM=PATRIK VPN <no-reply@lab.test>", "-e", "PATRIK_REQUIRE_EMAIL_VERIFICATION=true",
		"-e", "PATRIK_WEB_BASE_URL=http://localhost:3000")
	ops := l.staffToken("ops@lab.test", "infra_operator")
	n1 := l.addNode(ops, 1)
	l.startClient()
	const email, password = "journey@lab.test", "linux lab passphrase 7"
	var journal strings.Builder
	note := func(format string, args ...any) {
		fmt.Fprintf(&journal, "%s  %s\n", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, args...))
	}
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			l.evidence("journey.txt", journal.String())
			t.FailNow()
		}
	}
	t.Cleanup(func() { l.evidence("journey.txt", journal.String()) })

	var token, deviceID, pub string
	var cfg map[string]any
	step("register_and_verify_email_via_mailpit", func(t *testing.T) {
		token = l.register(email, "desktop")
		msg := l.waitMail(email, "erif", time.Minute)
		i := strings.Index(msg, "token=")
		if i < 0 {
			t.Fatalf("no verification link in mail:\n%s", msg)
		}
		tok := strings.Fields(msg[i+6:])[0]
		l.apiJSON("POST", "/v1/auth/verify-email", "", map[string]any{"token": tok}, 204, nil)
		note("registered %s, verification mail delivered over STARTTLS to Mailpit, address verified", email)
	})
	step("enable_mfa_and_login_with_totp", func(t *testing.T) {
		var setup struct {
			Secret string `json:"secret"`
		}
		l.apiJSON("POST", "/v1/auth/mfa/setup", token, nil, 200, &setup)
		var enabled struct {
			RecoveryCodes []string `json:"recovery_codes"`
		}
		l.apiJSON("POST", "/v1/auth/mfa/enable", token, map[string]any{"code": totp(setup.Secret, time.Now())}, 200, &enabled)
		if len(enabled.RecoveryCodes) == 0 {
			t.Fatal("no recovery codes")
		}
		l.apiJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password, "client": "desktop"}, 401, nil)
		// The code used to enable MFA cannot be replayed: wait for the next step.
		time.Sleep(time.Until(time.Now().Truncate(30 * time.Second).Add(31 * time.Second)))
		var r struct {
			AccessToken string `json:"access_token"`
		}
		l.apiJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password, "client": "desktop", "totp_code": totp(setup.Secret, time.Now())}, 200, &r)
		token = r.AccessToken
		note("MFA enabled (%d recovery codes); password-only login refused; TOTP login accepted", len(enabled.RecoveryCodes))
	})
	step("add_device_list_servers_get_config", func(t *testing.T) {
		var key struct {
			PublicKey string `json:"public_key"`
		}
		l.daemonJSON("GET", "/v1/key", nil, 200, &key)
		pub = key.PublicKey
		var dev struct {
			ID string `json:"id"`
		}
		l.apiJSON("POST", "/v1/devices", token, map[string]any{"name": "Journey laptop", "platform": "linux", "wg_public_key": pub}, 201, &dev)
		deviceID = dev.ID
		var servers struct {
			Servers []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"servers"`
		}
		l.apiJSON("GET", "/v1/vpn/servers", token, nil, 200, &servers)
		online := false
		for _, s := range servers.Servers {
			online = online || (s.ID == n1.serverID && s.Status == "online")
		}
		if !online {
			t.Fatalf("lab server not listed online: %+v", servers)
		}
		cfg = l.config(token, deviceID, n1.serverID)
		note("device registered (daemon public key), server listed online, configuration issued (peer acknowledged by node)")
	})
	step("real_tunnel_state_and_dns", func(t *testing.T) {
		code, body := l.daemon("POST", "/v1/connect", map[string]any{"candidates": []any{map[string]any{"config": cfg}},
			"settings": map[string]any{"kill_switch": true, "allow_lan": false, "dns_mode": "tunnel_strict", "block_ipv6_leaks": true, "auto_reconnect": true}})
		if code != 200 {
			t.Fatalf("connect: %d %s", code, body)
		}
		st := l.status()
		if st.State != "connected" {
			t.Fatalf("not connected: %+v", st)
		}
		ans, _ := l.sh(client, "dig +time=2 +tries=2 +short health.patrik.internal A")
		if strings.TrimSpace(ans) != n1.gw4 {
			t.Fatalf("DNS through the tunnel resolver failed: %q", ans)
		}
		via, _ := l.sh(client, "curl -s -m 5 http://"+apiIP+":8080/healthz")
		if !strings.Contains(via, `"ok"`) {
			t.Fatalf("API not reachable through the tunnel: %q", via)
		}
		if l.nodeHandshake(n1, pub).IsZero() {
			t.Fatal("node shows no handshake for the device")
		}
		note("connected (handshake on node), DNS answered by the in-tunnel resolver, API reachable through the tunnel")
	})
	step("disconnect", func(t *testing.T) {
		l.daemonJSON("POST", "/v1/disconnect", nil, 200, nil)
		if st := l.status(); st.State != "disconnected" {
			t.Fatalf("state after disconnect: %+v", st)
		}
		note("disconnected")
	})
	step("revoke_device_and_confirm_no_handshake", func(t *testing.T) {
		l.apiJSON("DELETE", "/v1/devices/"+deviceID, token, nil, 204, nil)
		l.waitFor("peer removal on the node", time.Minute, func() bool {
			peers, _ := l.sh(n1.container, "wg show wg0 peers")
			return !strings.Contains(peers, pub)
		})
		code, body := l.daemon("POST", "/v1/connect", map[string]any{"candidates": []any{map[string]any{"config": cfg}},
			"settings": map[string]any{"kill_switch": false, "allow_lan": true, "dns_mode": "tunnel", "block_ipv6_leaks": true}})
		l.evidence("revoked-connect-response.json", string(body))
		if code == 200 || !strings.Contains(string(body), "handshake_timeout") {
			t.Fatalf("a revoked device must not complete a handshake: %d %s", code, body)
		}
		l.daemonJSON("POST", "/v1/disconnect", nil, 200, nil)
		note("device revoked: node removed the peer; connecting with the old configuration fails with handshake_timeout")
	})
	step("backup_and_restore_drill", func(t *testing.T) {
		counts := func() string {
			return l.mustDocker("exec", "patrik-lab-pg", "psql", "-U", "patrik", "-d", "patrik", "-At", "-c",
				"SELECT (SELECT count(*) FROM users)||' users, '||(SELECT count(*) FROM devices)||' devices, '||(SELECT count(*) FROM audit_logs)||' audit, '||(SELECT count(*) FROM security_events)||' security events'")
		}
		before := counts()
		start := time.Now()
		l.mustDocker("exec", "patrik-lab-pg", "pg_dump", "-U", "patrik", "-d", "patrik", "-Fc", "-f", "/tmp/patrik.dump")
		size := l.mustDocker("exec", "patrik-lab-pg", "sh", "-c", "wc -c < /tmp/patrik.dump")
		l.mustDocker("stop", "-t", "5", "patrik-lab-api")
		l.mustDocker("exec", "patrik-lab-pg", "dropdb", "-U", "patrik", "--force", "patrik")
		l.mustDocker("exec", "patrik-lab-pg", "createdb", "-U", "patrik", "patrik")
		l.mustDocker("exec", "patrik-lab-pg", "pg_restore", "-U", "patrik", "-d", "patrik", "--exit-on-error", "/tmp/patrik.dump")
		after := counts()
		l.mustDocker("start", "patrik-lab-api")
		l.waitAPI()
		elapsed := time.Since(start).Round(time.Second)
		res := l.apiStatus("POST", "/v1/auth/login", map[string]any{"email": email, "password": password, "client": "desktop"})
		l.evidence("backup-restore-drill.txt", fmt.Sprintf("dump size: %s bytes\nbefore: %s\nafter:  %s\ntotal drill time (dump, stop API, drop, create, restore, start API): %s\nlogin after restore without TOTP -> HTTP %d (MFA settings survived)\n", strings.TrimSpace(size), before, after, elapsed, res))
		if before != after {
			t.Fatalf("row counts differ after restore: %s vs %s", before, after)
		}
		if res != http.StatusUnauthorized {
			t.Fatalf("restored account should still require MFA, got %d", res)
		}
		note("backup/restore drill: %s restored identically in %s; MFA still enforced after restore", before, elapsed)
	})
}

func (l *lab) apiStatus(method, path string, body any) int {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, l.apiURL+path, strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// waitMail polls Mailpit for a message to addr whose subject contains subj.
func (l *lab) waitMail(addr, subj string, d time.Duration) string {
	l.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		var list struct {
			Messages []struct {
				ID      string `json:"ID"`
				Subject string `json:"Subject"`
				To      []struct {
					Address string `json:"Address"`
				} `json:"To"`
			} `json:"messages"`
		}
		if res, err := http.Get(mailpitHTTP + "/api/v1/messages"); err == nil {
			_ = json.NewDecoder(res.Body).Decode(&list)
			res.Body.Close()
		}
		for _, m := range list.Messages {
			if len(m.To) > 0 && m.To[0].Address == addr && strings.Contains(m.Subject, subj) {
				var msg struct {
					Text string `json:"Text"`
				}
				res, err := http.Get(mailpitHTTP + "/api/v1/message/" + m.ID)
				if err != nil {
					l.t.Fatal(err)
				}
				_ = json.NewDecoder(res.Body).Decode(&msg)
				res.Body.Close()
				l.evidence("mail-"+m.ID+".txt", "Subject: "+m.Subject+"\n\n"+redactToken(msg.Text))
				return msg.Text
			}
		}
		time.Sleep(time.Second)
	}
	l.t.Fatalf("no mail for %s containing %q", addr, subj)
	return ""
}

func redactToken(s string) string {
	if i := strings.Index(s, "token="); i >= 0 {
		end := i + 6 + len(strings.Fields(s[i+6:])[0])
		return s[:i+6] + "(redacted)" + s[end:]
	}
	return s
}

// writeMailTLS creates a throwaway CA and a certificate for the Mailpit host.
func (l *lab) writeMailTLS(dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		l.t.Fatal(err)
	}
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "PATRIK lab mail CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "patrik-lab-mailpit"}, DNSNames: []string{"patrik-lab-mailpit"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, ca, &key.PublicKey, caKey)
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	for name, b := range map[string][]byte{
		"ca.crt":      pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		"mailpit.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		"mailpit.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			l.t.Fatal(err)
		}
	}
}

// totp implements RFC 6238 (SHA-1, 30 s, 6 digits) for the MFA steps.
func totp(secret string, at time.Time) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimRight(secret, "=")))
	if err != nil {
		panic(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(at.Unix()/30))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", code%1_000_000)
}
