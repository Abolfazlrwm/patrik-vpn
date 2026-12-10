//go:build linux

package platform

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withTempResolvConf(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	oldConf, oldBackup := resolvConfPath, resolvBackupPath
	resolvConfPath = filepath.Join(dir, "resolv.conf")
	resolvBackupPath = filepath.Join(dir, "resolv.conf.patrikvpn")
	t.Cleanup(func() { resolvConfPath, resolvBackupPath = oldConf, oldBackup })
	if err := os.WriteFile(resolvConfPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResolvConfSetAndRestore(t *testing.T) {
	const orig = "nameserver 192.168.1.1\nsearch lan\n"
	withTempResolvConf(t, orig)
	if err := setResolvConf([]netip.Addr{netip.MustParseAddr("10.64.0.1"), netip.MustParseAddr("fd64::1")}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(resolvConfPath)
	if !strings.Contains(string(b), "nameserver 10.64.0.1\nnameserver fd64::1\n") || strings.Contains(string(b), "192.168.1.1") {
		t.Fatalf("tunnel resolv.conf wrong:\n%s", b)
	}
	// A crashed session leaves the backup; the next session must keep the
	// real original, not the tunnel resolvers.
	if err := setResolvConf([]netip.Addr{netip.MustParseAddr("10.65.0.1")}); err != nil {
		t.Fatal(err)
	}
	if err := restoreResolvConf(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(resolvConfPath)
	if string(b) != orig {
		t.Fatalf("original not restored: %q", b)
	}
	if _, err := os.Stat(resolvBackupPath); !os.IsNotExist(err) {
		t.Fatal("backup must be removed after restore")
	}
	if err := restoreResolvConf(); err != nil {
		t.Fatal("restore without backup must be a no-op")
	}
}

func TestCleanupLeftoversDeletesUntilGone(t *testing.T) {
	withTempResolvConf(t, "nameserver 1.1.1.1\n")
	remaining := map[string]int{"-4 rule del not fwmark 0xca6c table 51820 priority 32760": 3}
	var calls []string
	l := &Linux{run: func(_ string, name string, args ...string) error {
		c := strings.Join(args, " ")
		calls = append(calls, name+" "+c)
		if remaining[c] > 0 {
			remaining[c]--
			return nil
		}
		if strings.Contains(c, "rule del") {
			return os.ErrNotExist
		}
		return nil
	}}
	if err := l.CleanupLeftovers(); err != nil {
		t.Fatal(err)
	}
	if remaining["-4 rule del not fwmark 0xca6c table 51820 priority 32760"] != 0 {
		t.Fatal("duplicate stale rules were not all removed")
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"ip -4 route flush table 51820", "ip -6 route flush table 51820", "ip -6 rule del table main suppress_prefixlength 0 priority 32759"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in:\n%s", want, joined)
		}
	}
}
