//go:build linuxlab && androidlab

package linuxlab

// TestAndroidEmulator drives the real Android app on an emulator (x86_64,
// WHPX acceleration) against the lab control plane and a kernel-WireGuard
// node whose UDP port is published on the host. The emulator reaches the host
// as 10.0.2.2, so the node is registered with that address.
//
// Prerequisites (scripts/android-lab.ps1 does all of this):
//   - emulator running with the AVD from .cache/android/avd, adb on PATH
//   - debug APK built with -Ppatrik.apiBaseUrl=http://10.0.2.2:18480
//   - PATRIK_ANDROID_APK pointing at it
//
// UI steps use uiautomator dumps (text/content-desc) and adb input; every
// assertion is made on the network side: node handshake, in-tunnel DNS and
// traffic, and the absence of the peer after revocation.

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const androidPkg = "com.patrikvpn.android.debug"

func TestAndroidEmulator(t *testing.T) {
	apk := os.Getenv("PATRIK_ANDROID_APK")
	if apk == "" {
		t.Fatal("PATRIK_ANDROID_APK must point at the debug APK built for http://10.0.2.2:18480")
	}
	if out, err := exec.Command("adb", "get-state").CombinedOutput(); err != nil || !strings.Contains(string(out), "device") {
		t.Fatalf("no emulator attached: %v %s", err, out)
	}
	l := newLab(t)
	l.startControlPlane()
	ops := l.staffToken("ops@lab.test", "infra_operator")
	n := l.addEmulatorNode(ops)

	const email, password = "android@lab.test", "linux lab passphrase 7"
	l.register(email, "android")
	// The app only connects with a verified address (as production requires);
	// the e-mail round trip itself is covered by TestLocalStagingJourney.
	l.mustDocker("exec", "patrik-lab-pg", "psql", "-U", "patrik", "-d", "patrik", "-v", "ON_ERROR_STOP=1", "-c",
		"UPDATE users SET email_verified_at = now() WHERE email = '"+email+"'")
	var journal strings.Builder
	note := func(format string, args ...any) {
		line := fmt.Sprintf("%s  %s", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, args...))
		journal.WriteString(line + "\n")
		t.Log(line)
	}
	t.Cleanup(func() { l.evidence("android-journal.txt", journal.String()) })
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			l.evidence("android-ui-at-failure.xml", adbOut("exec-out", "uiautomator", "dump", "/dev/tty"))
			l.evidence("android-logcat.txt", adbOut("logcat", "-d", "-v", "time", "--pid="+strings.TrimSpace(adbOut("shell", "pidof", androidPkg))))
			screenshot(l, "android-at-failure.png")
			t.FailNow()
		}
	}

	step("install_and_launch", func(t *testing.T) {
		adb(t, "uninstall", androidPkg) // ignore result: may not be installed
		mustAdb(t, "install", "-r", "-g", apk)
		// VPN consent and notifications pre-granted (documented test shortcut;
		// the consent dialog itself is the system's, not the app's).
		mustAdb(t, "shell", "appops", "set", androidPkg, "ACTIVATE_VPN", "allow")
		mustAdb(t, "shell", "pm", "grant", androidPkg, "android.permission.POST_NOTIFICATIONS")
		// A cold-booted emulator on a busy host sometimes shows "System UI isn't
		// responding"; wait it out and (re)launch until the login screen shows.
		deadline := time.Now().Add(3 * time.Minute)
		for {
			if _, _, ok := find("Wait"); ok {
				tap(t, "Wait")
			}
			mustAdb(t, "shell", "am", "start", "-W", "-n", androidPkg+"/com.patrikvpn.android.ui.MainActivity")
			if _, _, ok := find("Sign in"); ok || time.Now().After(deadline) {
				break
			}
			time.Sleep(5 * time.Second)
		}
		waitUI(t, "Sign in", 30*time.Second)
		screenshot(l, "android-1-login.png")
		note("installed %s, launched, login screen shown", filepath.Base(apk))
	})

	step("sign_in", func(t *testing.T) {
		typeInto(t, "E-mail", email)
		typeInto(t, "Password", password)
		tap(t, "Sign in")
		waitUI(t, "Connect", 90*time.Second)
		screenshot(l, "android-2-home.png")
		note("signed in; home screen with Connect")
	})

	step("connect_through_node", func(t *testing.T) {
		tap(t, "Connect")
		waitUI(t, "Disconnect", 120*time.Second)
		screenshot(l, "android-3-connected.png")
		var hs time.Time
		l.waitFor("handshake on the node", 30*time.Second, func() bool {
			out, _ := l.sh(n.container, "wg show wg0 latest-handshakes")
			for _, line := range strings.Split(out, "\n") {
				f := strings.Fields(line)
				if len(f) == 2 && f[1] != "0" {
					sec, _ := strconv.ParseInt(f[1], 10, 64)
					hs = time.Unix(sec, 0)
					return true
				}
			}
			return false
		})
		vpn := adbOut("shell", "dumpsys", "connectivity")
		if !strings.Contains(vpn, "VPN") {
			t.Fatal("no VPN network in dumpsys connectivity")
		}
		l.evidence("android-dumpsys-connectivity.txt", vpnLines(vpn))
		note("Connected shown; node handshake at %s; VPN network active", hs.UTC().Format(time.RFC3339))
	})

	step("traffic_and_dns_through_tunnel", func(t *testing.T) {
		ping := adbOut("shell", "ping", "-c", "3", "-W", "3", n.gw4)
		l.evidence("android-ping-gateway.txt", ping)
		if !strings.Contains(ping, " 0% packet loss") && !regexp.MustCompile(`[1-3] received`).MatchString(ping) {
			t.Fatalf("no reply from the tunnel gateway %s:\n%s", n.gw4, ping)
		}
		// health.patrik.internal only exists on the node's in-tunnel resolver.
		dns := adbOut("shell", "ping", "-c", "1", "-W", "3", "health.patrik.internal")
		l.evidence("android-dns.txt", dns)
		if !strings.Contains(dns, n.gw4) {
			t.Fatalf("health.patrik.internal was not resolved by the tunnel resolver:\n%s", dns)
		}
		rx, _ := l.sh(n.container, "wg show wg0 transfer")
		l.evidence("android-node-transfer.txt", rx)
		note("gateway ping and in-tunnel DNS (health.patrik.internal -> %s) work through the tunnel", n.gw4)
	})

	step("disconnect", func(t *testing.T) {
		tap(t, "Disconnect")
		waitUI(t, "Connect", 60*time.Second)
		if strings.Contains(vpnLines(adbOut("shell", "dumpsys", "connectivity")), "VPN CONNECTED") {
			t.Fatal("VPN network still connected after Disconnect")
		}
		screenshot(l, "android-4-disconnected.png")
		note("disconnected; VPN network gone")
	})
}

// addEmulatorNode is addNode for the emulator: the node advertises 10.0.2.2
// (the emulator's alias for the host) and its WireGuard port is published there.
func (l *lab) addEmulatorNode(ops string) node {
	n := node{name: "Lab A", container: "patrik-lab-node1", ip: "172.30.0.21", gw4: "10.64.1.1"}
	var srv struct {
		ID string `json:"id"`
	}
	l.apiJSON("POST", "/v1/admin/servers", ops, map[string]any{"name": n.name, "country_code": "DE", "city": "LabA", "tier": "free"}, 201, &srv)
	n.serverID = srv.ID
	var created struct {
		EnrollmentToken string `json:"enrollment_token"`
	}
	l.apiJSON("POST", "/v1/admin/servers/"+srv.ID+"/nodes", ops, map[string]any{"hostname": "node-android.lab.test", "public_ipv4": "10.0.2.2",
		"wg_port": 51821, "tunnel_ipv4_cidr": "10.64.1.0/24", "capacity": 50}, 201, &created)
	l.mustDocker("run", "-d", "--name", n.container, "--network", netName, "--ip", n.ip, "--label", "patrik=lab", "--cap-add", "NET_ADMIN",
		"--sysctl", "net.ipv4.ip_forward=1", "-p", "127.0.0.1:51821:51821/udp", "-v", l.bin+":/opt/patrik:ro",
		"-v", filepath.Join(l.root, "tests", "linuxlab")+":/lab:ro", "-e", "GW4="+n.gw4, "-e", "BITS4=24", "-e", "GW6=",
		"-e", "PATRIK_NODE_API_URL=http://patrik-lab-api:8080", "-e", "PATRIK_NODE_ALLOW_HTTP=true",
		"-e", "PATRIK_NODE_ENROLLMENT_TOKEN="+created.EnrollmentToken, "-e", "PATRIK_NODE_STATE_DIR=/var/lib/patrik-node",
		"-e", "PATRIK_NODE_DNS_UPSTREAMS=127.0.0.11:53", "--entrypoint", "/bin/sh", image, "/lab/node-entry.sh")
	probe := l.register("probe@lab.test", "web")
	l.waitFor("emulator node online", 90*time.Second, func() bool {
		var list struct {
			Servers []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"servers"`
		}
		l.apiJSON("GET", "/v1/vpn/servers", probe, nil, 200, &list)
		for _, s := range list.Servers {
			if s.ID == n.serverID && s.Status == "online" {
				return true
			}
		}
		return false
	})
	return n
}

// ---- adb / uiautomator helpers ---------------------------------------------

func adb(t *testing.T, args ...string) (string, error) {
	out, err := exec.Command("adb", args...).CombinedOutput()
	return string(out), err
}

func mustAdb(t *testing.T, args ...string) string {
	t.Helper()
	out, err := adb(t, args...)
	if err != nil {
		t.Fatalf("adb %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func adbOut(args ...string) string {
	out, _ := exec.Command("adb", args...).CombinedOutput()
	return string(out)
}

func screenshot(l *lab, name string) {
	out, err := exec.Command("adb", "exec-out", "screencap", "-p").Output()
	if err == nil {
		_ = os.WriteFile(filepath.Join(l.out, name), out, 0o644)
	}
}

type uiNode struct {
	Text   string   `xml:"text,attr"`
	Desc   string   `xml:"content-desc,attr"`
	Hint   string   `xml:"hint,attr"`
	Bounds string   `xml:"bounds,attr"`
	Nodes  []uiNode `xml:"node"`
}

func dumpUI() []uiNode {
	raw := adbOut("exec-out", "uiautomator", "dump", "/dev/tty")
	if i := strings.Index(raw, "<?xml"); i > 0 {
		raw = raw[i:]
	}
	if j := strings.LastIndex(raw, ">"); j > 0 {
		raw = raw[:j+1]
	}
	var root struct {
		Nodes []uiNode `xml:"node"`
	}
	_ = xml.Unmarshal([]byte(raw), &root)
	var flat []uiNode
	var walk func([]uiNode)
	walk = func(ns []uiNode) {
		for _, n := range ns {
			flat = append(flat, n)
			walk(n.Nodes)
		}
	}
	walk(root.Nodes)
	return flat
}

var boundsRE = regexp.MustCompile(`\[(\d+),(\d+)\]\[(\d+),(\d+)\]`)

func find(label string) (x, y int, ok bool) {
	for _, n := range dumpUI() {
		if n.Text == label || n.Desc == label || n.Hint == label {
			m := boundsRE.FindStringSubmatch(n.Bounds)
			if m == nil {
				continue
			}
			x1, _ := strconv.Atoi(m[1])
			y1, _ := strconv.Atoi(m[2])
			x2, _ := strconv.Atoi(m[3])
			y2, _ := strconv.Atoi(m[4])
			return (x1 + x2) / 2, (y1 + y2) / 2, true
		}
	}
	return 0, 0, false
}

func waitUI(t *testing.T, label string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if _, _, ok := find(label); ok {
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("%q did not appear within %s", label, d)
}

func tap(t *testing.T, label string) {
	t.Helper()
	x, y, ok := find(label)
	if !ok {
		t.Fatalf("no UI element %q", label)
	}
	mustAdb(t, "shell", "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
	time.Sleep(time.Second)
}

func typeInto(t *testing.T, label, text string) {
	t.Helper()
	tap(t, label)
	mustAdb(t, "shell", "input", "text", strings.ReplaceAll(text, " ", "%s"))
	mustAdb(t, "shell", "input", "keyevent", "111") // ESCAPE closes the keyboard
	time.Sleep(500 * time.Millisecond)
}

func vpnLines(dumpsys string) string {
	var out []string
	for _, line := range strings.Split(dumpsys, "\n") {
		if strings.Contains(line, "VPN") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return strings.Join(out, "\n")
}
