//go:build linuxlab

// Package linuxlab verifies the Linux platform layer with real root inside
// privileged containers on a dedicated Docker network:
//
//   - patrik-lab-client runs the production patrik-daemon with the native
//     Linux platform (TUN, iproute2 policy routing, nftables kill switch,
//     resolv.conf DNS), driven over its localhost API exactly like the
//     desktop app drives it;
//   - patrik-lab-node1/2 run the node agent with kernel WireGuard (wg0 created
//     like the Ansible role does), NAT and forwarding restricted to the tunnel;
//   - patrik-lab-api is the real control-plane API (PostgreSQL + Redis in
//     containers with tmpfs storage).
//
// All changes happen inside container network namespaces (no host network,
// no module loading, no VM-wide sysctls). Evidence (rulesets, packet captures,
// status snapshots, logs) is written to .cache/linuxlab/<run>/.
//
// Run with scripts/linuxlab.ps1 (Windows) or tests/linuxlab/run.sh (Linux/CI):
//
//	go test -tags linuxlab -timeout 30m -v ./tests/linuxlab
package linuxlab

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	netName  = "patrik-lab"
	subnet4  = "172.30.0.0/24"
	subnet6  = "fd00:7a:7a::/64"
	image    = "patrik-lab-tools:2"
	apiIP    = "172.30.0.10"
	apiIP6   = "fd00:7a:7a::10"
	clientIP = "172.30.0.30"
	client   = "patrik-lab-client"
	apiPort  = "18480"
	daemonOK = "127.0.0.1:47823"
)

type lab struct {
	t       *testing.T
	root    string
	out     string
	bin     string
	apiURL  string
	ipv6    bool
	started time.Time
	// publishWG publishes node i's WireGuard port on 127.0.0.1:51820+i/udp
	// (used by the Windows host verification).
	publishWG bool
}

type node struct {
	name, container, ip, serverID, gw4 string
}

type status struct {
	State string `json:"state"`
	Since string `json:"since"`
	Hops  []struct {
		ServerID string `json:"server_id"`
	} `json:"hops"`
	KillSwitchActive bool `json:"kill_switch_active"`
	Recovered        bool `json:"blocked_after_unexpected_exit"`
	Error            *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func TestLinuxPlatformLab(t *testing.T) {
	l := newLab(t)
	l.unitTestsInContainer()
	l.startControlPlane()
	ops := l.staffToken("ops@lab.test", "infra_operator")
	n1 := l.addNode(ops, 1)
	n2 := l.addNode(ops, 2)
	l.startClient()
	origResolv := l.mustSh(client, "cat /etc/resolv.conf")
	l.evidence("client-resolv.conf.before.txt", origResolv)
	l.evidence("client-ip-rules.before.txt", l.mustSh(client, "ip -4 rule show; echo; ip -6 rule show 2>&1"))

	user := l.register("user@lab.test", "desktop")
	var key struct {
		PublicKey string `json:"public_key"`
	}
	l.daemonJSON("GET", "/v1/key", nil, 200, &key)
	var dev struct {
		ID string `json:"id"`
	}
	l.apiJSON("POST", "/v1/devices", user, map[string]any{"name": "Linux lab client", "platform": "linux", "wg_public_key": key.PublicKey}, 201, &dev)
	cfg1 := l.config(user, dev.ID, n1.serverID)
	cfg2 := l.config(user, dev.ID, n2.serverID)
	settings := map[string]any{"kill_switch": true, "allow_lan": false, "dns_mode": "tunnel_strict", "block_ipv6_leaks": true,
		"auto_reconnect": true, "split_tunnel": map[string]any{"mode": "off", "cidrs": []string{}}}

	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			t.FailNow()
		}
	}

	step("connected_requires_handshake", func(t *testing.T) {
		bad := cloneConfig(cfg1)
		bad["peer"].(map[string]any)["endpoint"] = n1.ip + ":51999" // nothing listens: no handshake possible
		code, body := l.daemon("POST", "/v1/connect", map[string]any{"candidates": []any{map[string]any{"config": bad}}, "settings": settings})
		l.evidence("gate-connect-response.json", string(body))
		if code == 200 || !strings.Contains(string(body), "handshake_timeout") {
			t.Fatalf("connect without a reachable peer must fail with handshake_timeout, got %d %s", code, body)
		}
		st := l.status()
		if st.State == "connected" {
			t.Fatalf("state must not be connected: %+v", st)
		}
		// Fail closed: with the kill switch on, a failed connect keeps blocking.
		if _, err := l.sh(client, "nft list table inet patrikvpn"); err != nil {
			t.Fatal("kill switch table must remain after a failed connect with the kill switch on")
		}
	})

	step("connect", func(t *testing.T) {
		code, body := l.daemon("POST", "/v1/connect", map[string]any{"candidates": []any{map[string]any{"config": cfg1}, map[string]any{"config": cfg2}}, "settings": settings})
		l.evidence("connect-response.json", string(body))
		if code != 200 {
			t.Fatalf("connect: %d %s", code, body)
		}
		st := l.status()
		if st.State != "connected" || len(st.Hops) != 1 || st.Hops[0].ServerID != n1.serverID {
			t.Fatalf("expected connected via node1: %+v", st)
		}
		since, err := time.Parse(time.RFC3339Nano, st.Since)
		if err != nil {
			t.Fatal(err)
		}
		hs := l.nodeHandshake(n1, key.PublicKey)
		l.evidence("handshake-vs-connected.txt", fmt.Sprintf("node1 latest handshake (kernel wg): %s\nclient state connected since: %s\n", hs.UTC().Format(time.RFC3339), since.UTC().Format(time.RFC3339Nano)))
		if hs.IsZero() || hs.After(since.Add(time.Second)) {
			t.Fatalf("node handshake %s must precede the connected state %s", hs, since)
		}
		l.evidence("client-nft.connected.txt", l.mustSh(client, "nft list ruleset"))
		l.evidence("client-routing.connected.txt", l.mustSh(client, "ip addr; echo; ip -4 rule; echo; ip -6 rule 2>&1; echo; ip -4 route show table 51820; echo; ip -6 route show table 51820 2>&1"))
	})

	step("kill_switch_rules", func(t *testing.T) {
		rules := l.mustSh(client, "nft list table inet patrikvpn")
		for _, want := range []string{"policy drop", `oifname "PatrikVPN" accept`, "meta mark 0x0000ca6c accept", "udp dport 51820 accept"} {
			if !strings.Contains(rules, want) {
				t.Fatalf("kill switch ruleset lacks %q:\n%s", want, rules)
			}
		}
		if strings.Contains(rules, "172.16.0.0/12") {
			t.Fatal("allow_lan=false must not permit LAN ranges")
		}
	})

	step("dns_only_through_tunnel", func(t *testing.T) {
		stop := l.capture("dns-eth0", "port 53 or port 853")
		resolv := l.mustSh(client, "cat /etc/resolv.conf")
		viaTunnel, _ := l.sh(client, "dig +time=2 +tries=2 +short health.patrik.internal A")
		direct, _ := l.sh(client, "dig +time=2 +tries=2 +short @"+n1.gw4+" health.patrik.internal A")
		public, _ := l.sh(client, "dig +time=1 +tries=1 @8.8.8.8 example.com A")
		lan, _ := l.sh(client, "dig +time=1 +tries=1 @172.30.0.1 example.com A")
		lines := stop()
		l.evidence("dns-results.txt", fmt.Sprintf("resolv.conf while connected:\n%s\n\nsystem resolver -> %q\n@tunnel gateway -> %q\n@8.8.8.8 ->\n%s\n@172.30.0.1 (LAN) ->\n%s\n", resolv, viaTunnel, direct, public, lan))
		if !strings.Contains(resolv, "nameserver "+n1.gw4) {
			t.Fatalf("resolv.conf must point at the tunnel resolver:\n%s", resolv)
		}
		if strings.TrimSpace(viaTunnel) != n1.gw4 || strings.TrimSpace(direct) != n1.gw4 {
			t.Fatalf("health name must resolve through the tunnel resolver: system=%q direct=%q", viaTunnel, direct)
		}
		if !strings.Contains(public, "timed out") && !strings.Contains(public, "no servers could be reached") {
			t.Fatalf("DNS to a public resolver must be blocked:\n%s", public)
		}
		if len(lines) != 0 {
			t.Fatalf("DNS packets left on the outer interface:\n%s", strings.Join(lines, "\n"))
		}
	})

	step("ipv6_does_not_leak", func(t *testing.T) {
		if !l.ipv6 {
			t.Skip("lab network has no IPv6; leak test would be meaningless")
		}
		route := l.mustSh(client, "ip -6 route get "+apiIP6)
		internet := l.mustSh(client, "ip -6 route get 2001:4860:4860::8888")
		stop := l.capture("ipv6-eth0", "ip6 and not (icmp6 and (ip6[40] >= 133 and ip6[40] <= 136))")
		out, _ := l.sh(client, "curl -6 -s -m 3 http://["+apiIP6+"]:8080/healthz; echo exit=$?; ping -6 -c 2 -W 1 "+apiIP6+"; echo exit=$?; ping -6 -c 2 -W 1 2001:4860:4860::8888; echo exit=$?")
		lines := stop()
		l.evidence("ipv6-results.txt", "route (LAN ULA): "+route+"\nroute (internet): "+internet+"\n\n"+out)
		if !strings.Contains(route, "PatrikVPN") || !strings.Contains(internet, "PatrikVPN") {
			t.Fatalf("IPv6 must be routed into the tunnel:\n%s\n%s", route, internet)
		}
		if len(lines) != 0 {
			t.Fatalf("IPv6 packets left the outer interface:\n%s", strings.Join(lines, "\n"))
		}
	})

	step("kill_switch_holds_during_outage_then_failover", func(t *testing.T) {
		stop := l.capture("outage-eth0", "not arp and not (udp port 51820) and not (icmp6 and (ip6[40] >= 133 and ip6[40] <= 136))")
		l.mustDocker("stop", "-t", "1", n1.container)
		var timeline strings.Builder
		deadline := time.Now().Add(4 * time.Minute)
		switched := false
		for time.Now().Before(deadline) {
			code, _ := l.sh(client, "curl -s -m 2 -o /dev/null -w '%{http_code}' http://"+apiIP+":8080/healthz")
			st := l.status()
			srv := ""
			if len(st.Hops) > 0 {
				srv = st.Hops[0].ServerID
			}
			fmt.Fprintf(&timeline, "%s state=%s server=%s curl=%s\n", time.Now().UTC().Format("15:04:05"), st.State, short(srv), code)
			if st.State == "connected" && srv == n2.serverID {
				switched = true
				break
			}
			time.Sleep(2 * time.Second)
		}
		after, _ := l.sh(client, "curl -s -m 5 http://"+apiIP+":8080/healthz")
		lines := stop()
		l.evidence("outage-timeline.txt", timeline.String()+"\nafter failover: "+after+"\n")
		if !switched {
			t.Fatalf("no failover to node2:\n%s", timeline.String())
		}
		if len(lines) != 0 {
			t.Fatalf("traffic left the outer interface outside the tunnel during the outage:\n%s", strings.Join(lines, "\n"))
		}
		if !strings.Contains(after, `"ok"`) {
			t.Fatalf("API must be reachable through node2 after failover, got %q", after)
		}
	})

	step("crash_recovery", func(t *testing.T) {
		l.mustSh(client, "pkill -9 -f 'patrik-daemon run'")
		time.Sleep(2 * time.Second)
		if _, err := l.sh(client, "ip link show PatrikVPN"); err == nil {
			t.Fatal("tunnel interface must vanish with the killed process")
		}
		if _, err := l.sh(client, "nft list table inet patrikvpn"); err != nil {
			t.Fatal("kill switch must survive the daemon crash (fail closed)")
		}
		l.evidence("client-rules.after-crash.txt", l.mustSh(client, "ip -4 rule; echo; ip -6 rule 2>&1"))
		stop := l.capture("crash-eth0", "not arp and not (udp port 51820) and not (icmp6 and (ip6[40] >= 133 and ip6[40] <= 136))")
		probe, _ := l.sh(client, "curl -s -m 3 -o /dev/null -w '%{http_code}' http://"+apiIP+":8080/healthz; echo; dig +time=1 +tries=1 @8.8.8.8 example.com | tail -2")
		lines := stop()
		l.evidence("crash-probe.txt", probe)
		if len(lines) != 0 {
			t.Fatalf("traffic leaked while the daemon was dead:\n%s", strings.Join(lines, "\n"))
		}
		l.startDaemon()
		var st status
		var trace strings.Builder
		deadline := time.Now().Add(3 * time.Minute)
		for time.Now().Before(deadline) {
			st = l.status()
			fmt.Fprintf(&trace, "%s state=%s recovered=%v\n", time.Now().UTC().Format("15:04:05"), st.State, st.Recovered)
			if st.State == "connected" {
				break
			}
			time.Sleep(2 * time.Second)
		}
		l.evidence("crash-recovery-trace.txt", trace.String())
		if st.State != "connected" {
			t.Fatalf("daemon did not reconnect after restart:\n%s", trace.String())
		}
		rules := l.mustSh(client, "ip -4 rule; echo; ip -6 rule 2>&1")
		l.evidence("client-rules.after-recovery.txt", rules)
		if n := strings.Count(rules, "lookup 51820"); n != map[bool]int{true: 2, false: 1}[l.ipv6] {
			t.Fatalf("expected exactly one tunnel rule per family after recovery, found %d:\n%s", n, rules)
		}
	})

	step("disconnect_cleans_up", func(t *testing.T) {
		l.daemonJSON("POST", "/v1/disconnect", nil, 200, nil)
		state := l.mustSh(client, "nft list tables; echo ---; ip -4 rule; echo ---; ip -6 rule 2>&1; echo ---; ip -4 route show table 51820; ip -6 route show table 51820 2>&1; echo ---; ip link; echo ---; cat /etc/resolv.conf; ls /etc/resolv.conf.patrikvpn 2>&1; true")
		l.evidence("client-state.after-disconnect.txt", state)
		parts := strings.Split(state, "---")
		if strings.Contains(parts[0], "patrikvpn") {
			t.Fatal("kill switch table left behind")
		}
		for _, p := range parts[1:3] {
			for _, line := range strings.Split(strings.TrimSpace(p), "\n") {
				f := strings.Fields(line)
				if len(f) == 0 || !strings.HasSuffix(f[0], ":") {
					continue // blank line or "address family not supported" when IPv6 is off
				}
				if prio := strings.TrimSuffix(f[0], ":"); prio != "0" && prio != "32766" && prio != "32767" {
					t.Fatalf("leftover policy rule: %q", line)
				}
			}
		}
		if strings.TrimSpace(parts[3]) != "" {
			t.Fatalf("leftover routes in table 51820:\n%s", parts[3])
		}
		if strings.Contains(parts[4], "PatrikVPN") {
			t.Fatal("tunnel interface left behind")
		}
		if !strings.Contains(parts[5], strings.TrimSpace(origResolv)) || !strings.Contains(parts[5], "No such file") {
			t.Fatalf("resolv.conf not restored (or backup left):\n%s", parts[5])
		}
	})
}

// ---- lab plumbing -----------------------------------------------------------

func newLab(t *testing.T) *lab {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not available")
	}
	wd, _ := os.Getwd()
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	l := &lab{t: t, root: root, started: time.Now(), apiURL: "http://127.0.0.1:" + apiPort}
	l.out = filepath.Join(root, ".cache", "linuxlab", time.Now().UTC().Format("20060102T150405Z"))
	l.bin = filepath.Join(root, ".cache", "linuxlab", "bin")
	for _, d := range []string{l.out, l.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("evidence directory: %s", l.out)
	l.removeAll() // leftovers of an aborted run (patrik-lab-* only)
	t.Cleanup(func() {
		for _, c := range []string{client, "patrik-lab-api", "patrik-lab-node1", "patrik-lab-node2", "patrik-lab-pg"} {
			if out, err := l.docker("logs", "--timestamps", c); err == nil {
				l.evidence("logs-"+c+".txt", out)
			}
		}
		if out, err := l.docker("exec", client, "cat", "/var/log/patrik-daemon.log"); err == nil {
			l.evidence("logs-patrik-daemon.txt", out)
		}
		if os.Getenv("PATRIK_LAB_KEEP") != "1" {
			l.removeAll()
		}
	})
	l.build()
	if _, err := l.docker("image", "inspect", image); err != nil {
		l.mustDocker("build", "-t", image, "--label", "patrik=lab", filepath.Join(root, "tests", "linuxlab"))
	}
	if _, err := l.docker("network", "create", "--label", "patrik=lab", "--ipv6", "--subnet", subnet4, "--subnet", subnet6, netName); err == nil {
		l.ipv6 = true
	} else {
		l.mustDocker("network", "create", "--label", "patrik=lab", "--subnet", subnet4, netName)
	}
	t.Logf("lab network IPv6: %v", l.ipv6)
	return l
}

func (l *lab) removeAll() {
	for _, c := range []string{client, "patrik-lab-api", "patrik-lab-node1", "patrik-lab-node2", "patrik-lab-pg", "patrik-lab-redis", "patrik-lab-mailpit"} {
		_, _ = l.docker("rm", "-f", c)
	}
	_, _ = l.docker("network", "rm", netName)
}

// build cross-compiles the production binaries (and the platform unit tests)
// for linux/amd64 into .cache/linuxlab/bin.
func (l *lab) build() {
	builds := [][]string{
		{"build", "-trimpath", "-o", filepath.Join(l.bin, "patrik-api"), "./backend/cmd/api"},
		{"build", "-trimpath", "-o", filepath.Join(l.bin, "patrik-node-agent"), "./backend/cmd/node-agent"},
		{"build", "-trimpath", "-o", filepath.Join(l.bin, "patrik-daemon"), "./networking/cmd/patrik-daemon"},
		{"test", "-c", "-o", filepath.Join(l.bin, "platform.test"), "./networking/platform"},
	}
	for _, b := range builds {
		cmd := exec.Command("go", b...)
		cmd.Dir = l.root
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			l.t.Fatalf("go %s: %v\n%s", strings.Join(b, " "), err, out)
		}
	}
}

func (l *lab) unitTestsInContainer() {
	out, err := l.docker("run", "--rm", "--label", "patrik=lab", "-v", l.bin+":/opt/patrik:ro", image, "/opt/patrik/platform.test", "-test.v", "-test.count=1")
	l.evidence("platform-unit-tests-linux.txt", out)
	if err != nil {
		l.t.Fatalf("Linux platform unit tests failed:\n%s", out)
	}
}

func (l *lab) startControlPlane(extra ...string) {
	pw := randHex(18) // URL-safe: it is embedded in the database URL
	l.mustDocker("run", "-d", "--name", "patrik-lab-pg", "--network", netName, "--label", "patrik=lab", "--tmpfs", "/var/lib/postgresql/data:rw",
		"-e", "POSTGRES_USER=patrik", "-e", "POSTGRES_PASSWORD="+pw, "-e", "POSTGRES_DB=patrik", "postgres:17-alpine")
	l.mustDocker("run", "-d", "--name", "patrik-lab-redis", "--network", netName, "--label", "patrik=lab", "--tmpfs", "/data", "redis:7-alpine")
	l.waitFor("postgres", time.Minute, func() bool {
		_, err := l.docker("exec", "patrik-lab-pg", "pg_isready", "-U", "patrik", "-d", "patrik")
		return err == nil
	})
	args := []string{"run", "-d", "--name", "patrik-lab-api", "--network", netName, "--ip", apiIP, "--label", "patrik=lab",
		"-p", "127.0.0.1:" + apiPort + ":8080", "-v", l.bin + ":/opt/patrik:ro",
		"-e", "PATRIK_ENV=development", "-e", "PATRIK_HTTP_ADDR=:8080", "-e", "PATRIK_METRICS_ADDR=127.0.0.1:9091",
		"-e", "PATRIK_DATABASE_URL=postgres://patrik:" + pw + "@patrik-lab-pg:5432/patrik?sslmode=disable",
		"-e", "PATRIK_REDIS_URL=redis://patrik-lab-redis:6379/0",
		"-e", "PATRIK_JWT_KEYS=lab:" + randB64(32), "-e", "PATRIK_DATA_KEYS=lab:" + randB64(32),
		"-e", "PATRIK_AUTO_MIGRATE=true", "-e", "PATRIK_LAB_ALLOW_PRIVATE_NODE_IPS=true"}
	if l.ipv6 {
		args = append(args, "--ip6", apiIP6)
	}
	args = append(args, extra...)
	args = append(args, image, "/opt/patrik/patrik-api")
	l.mustDocker(args...)
	l.waitAPI()
}

func (l *lab) waitAPI() {
	l.waitFor("api readiness", time.Minute, func() bool {
		res, err := http.Get(l.apiURL + "/readyz")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	})
}

func (l *lab) staffToken(email, role string) string {
	l.register(email, "web")
	l.mustDocker("exec", "patrik-lab-pg", "psql", "-U", "patrik", "-d", "patrik", "-v", "ON_ERROR_STOP=1", "-c",
		fmt.Sprintf("INSERT INTO user_roles (user_id, role_id) SELECT id, '%s' FROM users WHERE email = '%s'", role, email))
	var r struct {
		AccessToken string `json:"access_token"`
	}
	l.apiJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "linux lab passphrase 7", "client": "admin"}, 200, &r)
	return r.AccessToken
}

func (l *lab) register(email, clientKind string) string {
	var r struct {
		AccessToken string `json:"access_token"`
	}
	l.apiJSON("POST", "/v1/auth/register", "", map[string]any{"email": email, "password": "linux lab passphrase 7", "client": clientKind}, 201, &r)
	return r.AccessToken
}

func (l *lab) addNode(ops string, i int) node {
	n := node{name: fmt.Sprintf("Lab %d", i), container: fmt.Sprintf("patrik-lab-node%d", i), ip: fmt.Sprintf("172.30.0.%d", 20+i),
		gw4: fmt.Sprintf("10.64.%d.1", i)}
	var srv struct {
		ID string `json:"id"`
	}
	l.apiJSON("POST", "/v1/admin/servers", ops, map[string]any{"name": n.name, "country_code": "DE", "city": fmt.Sprintf("Lab%d", i), "tier": "free"}, 201, &srv)
	n.serverID = srv.ID
	var created struct {
		EnrollmentToken string `json:"enrollment_token"`
	}
	l.apiJSON("POST", "/v1/admin/servers/"+srv.ID+"/nodes", ops, map[string]any{"hostname": fmt.Sprintf("node%d.lab.test", i), "public_ipv4": n.ip,
		"wg_port": 51820, "tunnel_ipv4_cidr": fmt.Sprintf("10.64.%d.0/24", i), "tunnel_ipv6_cidr": fmt.Sprintf("fd64:0:%d::/64", i), "capacity": 50}, 201, &created)
	args := []string{"run", "-d", "--name", n.container, "--network", netName, "--ip", n.ip, "--label", "patrik=lab", "--cap-add", "NET_ADMIN",
		"--sysctl", "net.ipv4.ip_forward=1", "-v", l.bin + ":/opt/patrik:ro", "-v", filepath.Join(l.root, "tests", "linuxlab") + ":/lab:ro",
		"-e", "GW4=" + n.gw4, "-e", "BITS4=24", "-e", fmt.Sprintf("GW6=fd64:0:%d::1", i), "-e", "BITS6=64",
		"-e", "PATRIK_NODE_API_URL=http://patrik-lab-api:8080", "-e", "PATRIK_NODE_ALLOW_HTTP=true",
		"-e", "PATRIK_NODE_ENROLLMENT_TOKEN=" + created.EnrollmentToken, "-e", "PATRIK_NODE_STATE_DIR=/var/lib/patrik-node",
		"-e", "PATRIK_NODE_DNS_UPSTREAMS=127.0.0.11:53"}
	if l.ipv6 {
		args = append(args, "--ip6", fmt.Sprintf("fd00:7a:7a::%d", 20+i), "--sysctl", "net.ipv6.conf.all.disable_ipv6=0", "--sysctl", "net.ipv6.conf.all.forwarding=1")
	} else {
		args = append(args, "-e", "GW6=")
	}
	if l.publishWG {
		args = append(args, "-p", fmt.Sprintf("127.0.0.1:%d:51820/udp", 51820+i))
	}
	args = append(args, "--entrypoint", "/bin/sh", image, "/lab/node-entry.sh")
	l.mustDocker(args...)
	l.waitFor(n.container+" online", 90*time.Second, func() bool {
		var servers struct {
			Servers []struct {
				ID    string `json:"id"`
				Nodes []struct {
					Enrolled        bool    `json:"enrolled"`
					Status          string  `json:"status"`
					LastHeartbeatAt *string `json:"last_heartbeat_at"`
				} `json:"nodes"`
			} `json:"servers"`
		}
		l.apiJSON("GET", "/v1/admin/servers", ops, nil, 200, &servers)
		for _, s := range servers.Servers {
			if s.ID == n.serverID && len(s.Nodes) == 1 && s.Nodes[0].Enrolled && s.Nodes[0].Status == "active" && s.Nodes[0].LastHeartbeatAt != nil {
				return true
			}
		}
		return false
	})
	mode, _ := l.docker("logs", n.container)
	l.t.Logf("%s: %s", n.container, firstLine(mode, "node mode:"))
	l.evidence(n.container+"-wg.txt", l.mustSh(n.container, "ip -d link show wg0; wg show wg0 | sed 's/private key: .*/private key: (redacted)/'"))
	return n
}

func (l *lab) startClient() {
	args := []string{"run", "-d", "--name", client, "--network", netName, "--ip", clientIP, "--label", "patrik=lab",
		"--cap-add", "NET_ADMIN", "--device", "/dev/net/tun", "-v", l.bin + ":/opt/patrik:ro"}
	if l.ipv6 {
		args = append(args, "--ip6", "fd00:7a:7a::30", "--sysctl", "net.ipv6.conf.all.disable_ipv6=0")
	}
	args = append(args, image, "tail", "-f", "/dev/null")
	l.mustDocker(args...)
	l.startDaemon()
}

func (l *lab) startDaemon() {
	l.mustDocker("exec", "-d", client, "sh", "-c", "/opt/patrik/patrik-daemon run -dir /var/lib/patrik -listen "+daemonOK+" >>/var/log/patrik-daemon.log 2>&1")
	l.waitFor("daemon API", 30*time.Second, func() bool {
		code, _ := l.daemon("GET", "/v1/status", nil)
		return code == 200
	})
}

func (l *lab) config(token, deviceID, serverID string) map[string]any {
	var r struct {
		Config    map[string]any `json:"config"`
		PeerReady bool           `json:"peer_ready"`
	}
	l.apiJSON("POST", "/v1/vpn/config", token, map[string]any{"device_id": deviceID, "server_id": serverID, "protocol": "wireguard"}, 200, &r)
	if !r.PeerReady {
		l.t.Fatalf("node did not acknowledge the peer for server %s", serverID)
	}
	return r.Config
}

// daemon calls the daemon's localhost API inside the client container with
// the per-boot IPC token (never copied out of the container).
func (l *lab) daemon(method, path string, body any) (int, []byte) {
	payload := []byte{}
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	script := fmt.Sprintf(`curl -s -m 100 -X %s -H "Authorization: Bearer $(cat /var/lib/patrik/ipc-token 2>/dev/null)" -H 'Content-Type: application/json' --data-binary @- -w '\n%%{http_code}' http://%s%s`, method, daemonOK, path)
	if body == nil {
		script = fmt.Sprintf(`curl -s -m 100 -X %s -H "Authorization: Bearer $(cat /var/lib/patrik/ipc-token 2>/dev/null)" -w '\n%%{http_code}' http://%s%s`, method, daemonOK, path)
	}
	cmd := exec.Command("docker", "exec", "-i", client, "sh", "-c", script)
	cmd.Stdin = bytes.NewReader(payload)
	out, _ := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	i := strings.LastIndex(s, "\n")
	if i < 0 {
		code, _ := strconv.Atoi(s)
		return code, nil
	}
	code, _ := strconv.Atoi(strings.TrimSpace(s[i+1:]))
	return code, []byte(s[:i])
}

func (l *lab) daemonJSON(method, path string, body any, want int, out any) {
	code, raw := l.daemon(method, path, body)
	if code != want {
		l.t.Fatalf("daemon %s %s: %d (want %d): %s", method, path, code, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			l.t.Fatalf("daemon %s %s: decode %q: %v", method, path, raw, err)
		}
	}
}

func (l *lab) status() status {
	var st status
	code, raw := l.daemon("GET", "/v1/status", nil)
	if code == 200 {
		_ = json.Unmarshal(raw, &st)
	}
	return st
}

func (l *lab) apiJSON(method, path, token string, body any, want int, out any) {
	l.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, l.apiURL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		l.t.Fatalf("%s %s: %d (want %d): %s", method, path, res.StatusCode, want, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			l.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
}

// nodeHandshake reads the kernel WireGuard handshake time of a peer.
func (l *lab) nodeHandshake(n node, pub string) time.Time {
	out := l.mustSh(n.container, "wg show wg0 latest-handshakes")
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == pub {
			if sec, err := strconv.ParseInt(f[1], 10, 64); err == nil && sec > 0 {
				return time.Unix(sec, 0)
			}
		}
	}
	return time.Time{}
}

// capture runs tcpdump on the client's outer interface (eth0). Packets
// dropped by the nftables output hook never reach the interface, so any line
// in the capture is traffic that really left outside the tunnel.
func (l *lab) capture(name, filter string) func() []string {
	pcap := "/tmp/" + name + ".pcap"
	_, _ = l.sh(client, "rm -f "+pcap)
	l.mustDocker("exec", "-d", client, "tcpdump", "-i", "eth0", "-n", "-U", "-w", pcap, filter)
	time.Sleep(2 * time.Second)
	return func() []string {
		time.Sleep(time.Second)
		_, _ = l.sh(client, "pkill -INT tcpdump; sleep 1")
		out, _ := l.sh(client, "tcpdump -n -r "+pcap+" 2>/dev/null")
		l.evidence("capture-"+name+".txt", fmt.Sprintf("filter: %s\n%s\n", filter, out))
		var lines []string
		for _, line := range strings.Split(out, "\n") {
			if strings.TrimSpace(line) != "" {
				lines = append(lines, line)
			}
		}
		return lines
	}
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
		l.t.Fatalf("docker %s: %v\n%s", redact(strings.Join(args, " ")), err, out)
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

func (l *lab) waitFor(what string, d time.Duration, cond func() bool) {
	l.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Second)
	}
	l.t.Fatalf("timed out waiting for %s", what)
}

func (l *lab) evidence(name, content string) {
	_ = os.WriteFile(filepath.Join(l.out, name), []byte(content), 0o644)
}

func randB64(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

var secretArg = regexp.MustCompile(`(PASSWORD|KEYS|TOKEN|DATABASE_URL)=[^ ]+`)

func redact(s string) string { return secretArg.ReplaceAllString(s, "$1=(redacted)") }

func cloneConfig(c map[string]any) map[string]any {
	b, _ := json.Marshal(c)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func firstLine(s, prefix string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, prefix) {
			return strings.TrimSpace(line)
		}
	}
	return "(no " + prefix + " line)"
}
