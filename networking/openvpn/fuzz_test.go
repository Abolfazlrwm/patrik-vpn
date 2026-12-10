package openvpn

import (
	"regexp"
	"strings"
	"testing"
)

// openvpnToken mimics how OpenVPN's config parser reads the option name:
// quotes are removed and backslash escapes resolved (options.c parse_line).
func openvpnToken(line string) string {
	var b strings.Builder
	inQuote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && inQuote != '\'' && i+1 < len(line):
			i++
			b.WriteByte(line[i])
		case (c == '"' || c == '\'') && inQuote == 0:
			inQuote = c
		case c == inQuote:
			inQuote = 0
		case (c == ' ' || c == '\t') && inQuote == 0:
			if b.Len() > 0 {
				return b.String()
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Quoting or escaping the option name must not smuggle a forbidden directive
// past the sanitizer (OpenVPN would execute it with the service's rights).
func TestSanitizeProfileRejectsObfuscatedDirectives(t *testing.T) {
	base := "client\nremote vpn.example.com 1194\n"
	for _, line := range []string{
		`"up" /bin/sh`,
		`'plugin' /tmp/evil.so`,
		`u\p /bin/sh`,
		`"iproute" /tmp/evil`,
		"\ufeffup /bin/sh",
		`<ca> up /bin/sh`,
		`--"log" /etc/passwd`,
		"UP /bin/sh",
		"Client",
	} {
		if _, err := SanitizeProfile(base + line + "\n"); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
}

var directiveName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// FuzzSanitizeProfile: whatever the input, an accepted profile contains only
// plain directive names that OpenVPN reads exactly as the sanitizer did, none
// of them forbidden, and sanitizing is idempotent.
func FuzzSanitizeProfile(f *testing.F) {
	f.Add("client\nremote vpn.example.com 1194\n<ca>\nPEM\n</ca>\n")
	f.Add("client\nremote a 1\nup /bin/sh\n")
	f.Add("client\nremote a 1\n\"up\" /bin/sh\n")
	f.Add("client\r\nremote a 1\r\n<tls-crypt>\r\nx\r\n</tls-crypt>\r\n")
	f.Fuzz(func(t *testing.T, profile string) {
		out, err := SanitizeProfile(profile)
		if err != nil {
			return
		}
		inBlock := ""
		for _, line := range strings.Split(out, "\n") {
			if line == "" {
				continue
			}
			if inBlock != "" {
				if line == "</"+inBlock+">" {
					inBlock = ""
				}
				continue
			}
			if strings.HasPrefix(line, "<") {
				inBlock = strings.Trim(line, "<>")
				continue
			}
			name := strings.TrimPrefix(strings.Fields(line)[0], "--")
			if !directiveName.MatchString(name) {
				t.Fatalf("accepted a directive name OpenVPN may read differently: %q", line)
			}
			if tok := strings.TrimPrefix(openvpnToken(line), "--"); forbidden[strings.ToLower(tok)] {
				t.Fatalf("forbidden directive accepted: %q", line)
			}
		}
		again, err := SanitizeProfile(out)
		if err != nil || again != out {
			t.Fatalf("sanitizing is not idempotent: %v", err)
		}
	})
}

// FuzzManagementLines: management and log lines from the OpenVPN process are
// parsed without panics.
func FuzzManagementLines(f *testing.F) {
	f.Add(">STATE:1700000001,CONNECTED,SUCCESS,10.8.0.6,198.51.100.9,1194,,")
	f.Add(">BYTECOUNT:100,200")
	f.Add(">LOG:1702190000,N,VERIFY ERROR: depth=0")
	f.Add(">FATAL:boom")
	f.Fuzz(func(t *testing.T, line string) {
		_, _, _, _ = ParseLine(line)
		_, _, _ = ParseLog(line)
		_ = isCertificateFailure(line)
	})
}
