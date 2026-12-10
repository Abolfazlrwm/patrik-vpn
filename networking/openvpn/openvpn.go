// Package openvpn integrates the external OpenVPN client for imported
// profiles: profile sanitizing, process lifecycle and the management
// interface (state and byte counters). It is used for configuration import;
// PATRIK nodes themselves serve WireGuard.
package openvpn

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// forbidden directives would let an imported profile execute programs or
// load code with the privileges of the VPN service.
var forbidden = map[string]bool{
	"up": true, "down": true, "route-up": true, "route-pre-down": true, "ipchange": true, "tls-verify": true,
	"auth-user-pass-verify": true, "client-connect": true, "client-disconnect": true, "learn-address": true,
	"plugin": true, "script-security": true, "management": true, "management-hold": true, "log": true,
	"log-append": true, "status": true, "writepid": true, "daemon": true, "chroot": true, "cd": true, "config": true,
	"auth-user-pass": true, "askpass": true, "tmp-dir": true, "iproute": true, "dev-node": true,
}

// allowedBlock lists the inline blocks (<tag>…</tag>) an imported profile may contain.
var allowedBlock = map[string]bool{
	"ca": true, "cert": true, "key": true, "tls-auth": true, "tls-crypt": true, "tls-crypt-v2": true, "extra-certs": true,
}

// plainDirective reports whether name is a bare option name: lower-case
// letters, digits and dashes, not starting with a dash.
func plainDirective(name string) bool {
	if name == "" || name[0] == '-' {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// SanitizeProfile validates an imported .ovpn profile and returns it with a
// normalized trailing newline. Inline certificates (<ca>…</ca>) are allowed;
// file references outside inline blocks are rejected.
func SanitizeProfile(profile string) (string, error) {
	if len(profile) > 256<<10 {
		return "", errors.New("openvpn: profile too large")
	}
	var out strings.Builder
	inBlock := ""
	hasRemote, hasClient := false, false
	profile = strings.TrimPrefix(profile, "\ufeff") // UTF-8 BOM written by some editors
	for i, raw := range strings.Split(strings.ReplaceAll(profile, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if inBlock != "" {
			out.WriteString(line + "\n")
			if line == "</"+inBlock+">" {
				inBlock = ""
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "<") {
			// Inline tags must stand alone on their line ("<ca> up x" would
			// otherwise reach OpenVPN unchecked).
			tag, ok := strings.CutPrefix(line, "<")
			tag, ok2 := strings.CutSuffix(tag, ">")
			if !ok || !ok2 || !allowedBlock[tag] {
				return "", fmt.Errorf("openvpn: line %d: inline block %q not allowed", i+1, line)
			}
			inBlock = tag
			out.WriteString(line + "\n")
			continue
		}
		fields := strings.Fields(line)
		directive := strings.TrimPrefix(fields[0], "--")
		// OpenVPN removes quotes and backslash escapes from the option name
		// ("up" or u\p both mean up) and matches names case-sensitively:
		// only plain lower-case names can be checked reliably against the
		// deny list, so nothing else is accepted.
		if !plainDirective(directive) {
			return "", fmt.Errorf("openvpn: line %d: malformed directive name %q", i+1, fields[0])
		}
		if forbidden[directive] {
			return "", fmt.Errorf("openvpn: line %d: directive %q is not allowed in imported profiles", i+1, directive)
		}
		switch directive {
		case "ca", "cert", "key", "tls-auth", "tls-crypt", "pkcs12", "crl-verify", "secret":
			if len(fields) > 1 && fields[1] != "[inline]" {
				return "", fmt.Errorf("openvpn: line %d: %s must be inline (file references are not allowed)", i+1, directive)
			}
		case "remote":
			hasRemote = true
		case "client":
			hasClient = true
		}
		out.WriteString(line + "\n")
	}
	if inBlock != "" {
		return "", fmt.Errorf("openvpn: unterminated <%s> block", inBlock)
	}
	if !hasRemote || !hasClient {
		return "", errors.New("openvpn: profile must be a client profile with at least one remote")
	}
	return out.String(), nil
}

// State is a parsed >STATE notification.
type State struct {
	Name      string // CONNECTING, WAIT, AUTH, GET_CONFIG, ASSIGN_IP, ADD_ROUTES, CONNECTED, RECONNECTING, EXITING
	Detail    string
	LocalIP   string
	RemoteIP  string
	Timestamp time.Time
}

// Counters are byte counters from >BYTECOUNT.
type Counters struct {
	In, Out uint64
}

// ParseLine interprets one management line; ok is false for unrelated lines.
func ParseLine(line string) (st *State, c *Counters, fatal string, ok bool) {
	switch {
	case strings.HasPrefix(line, ">STATE:"):
		f := strings.Split(strings.TrimPrefix(line, ">STATE:"), ",")
		if len(f) < 2 {
			return nil, nil, "", false
		}
		s := &State{Name: f[1]}
		if ts, err := strconv.ParseInt(f[0], 10, 64); err == nil {
			s.Timestamp = time.Unix(ts, 0)
		}
		if len(f) > 2 {
			s.Detail = f[2]
		}
		if len(f) > 3 {
			s.LocalIP = f[3]
		}
		if len(f) > 4 {
			s.RemoteIP = f[4]
		}
		return s, nil, "", true
	case strings.HasPrefix(line, ">BYTECOUNT:"):
		f := strings.Split(strings.TrimPrefix(line, ">BYTECOUNT:"), ",")
		if len(f) != 2 {
			return nil, nil, "", false
		}
		in, err1 := strconv.ParseUint(f[0], 10, 64)
		out, err2 := strconv.ParseUint(f[1], 10, 64)
		if err1 != nil || err2 != nil {
			return nil, nil, "", false
		}
		return nil, &Counters{In: in, Out: out}, "", true
	case strings.HasPrefix(line, ">FATAL:"):
		return nil, nil, strings.TrimPrefix(line, ">FATAL:"), true
	}
	return nil, nil, "", false
}

// Session is a running OpenVPN client controlled through its management socket.
type Session struct {
	cmd  *exec.Cmd
	dir  string
	conn net.Conn

	writeMu  sync.Mutex // serializes management commands
	mu       sync.Mutex
	state    State
	counters Counters
	fatal    string
	lastErr  string // most recent error/warning from the OpenVPN log
	// certErr is the first certificate verification failure since the last
	// successful connection; it is the root cause that later TLS noise
	// ("Unroutable control packet", "TLS handshake failed") would hide.
	certErr string
	// reconnects counts RECONNECTING transitions (ping-restart, server
	// outage, network change); a restart can complete in well under a
	// second, so callers must not rely on sampling Status to notice one.
	reconnects    int
	lastReconnect string // detail of the latest RECONNECTING state, e.g. "ping-restart"
	connected     bool   // CONNECTED was reached at least once
	ready         chan struct{}
	once          sync.Once
	done          chan struct{}
}

// Start launches openvpn with a sanitized profile and waits for CONNECTED.
func Start(ctx context.Context, binary, profile string) (*Session, error) {
	clean, err := SanitizeProfile(profile)
	if err != nil {
		return nil, err
	}
	if binary == "" {
		if binary, err = exec.LookPath("openvpn"); err != nil {
			return nil, errors.New("openvpn: client not installed")
		}
	}
	dir, err := os.MkdirTemp("", "patrik-ovpn-")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "profile.ovpn")
	if err := os.WriteFile(path, []byte(clean), 0o600); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	// OpenVPN connects back to us (--management-client) so no other local
	// process can grab the management port first.
	s := &Session{dir: dir, ready: make(chan struct{}), done: make(chan struct{})}
	s.cmd = exec.Command(binary, "--config", path, "--management", "127.0.0.1", strconv.Itoa(port), "--management-client",
		"--management-hold", "--script-security", "1", "--verb", "3")
	if err := s.cmd.Start(); err != nil {
		l.Close()
		os.RemoveAll(dir)
		return nil, fmt.Errorf("openvpn: start: %w", err)
	}
	go func() { _ = s.cmd.Wait(); close(s.done) }()
	if tl, ok := l.(*net.TCPListener); ok {
		_ = tl.SetDeadline(time.Now().Add(15 * time.Second))
	}
	c, err := l.Accept()
	l.Close()
	if err != nil {
		_ = s.Stop()
		return nil, fmt.Errorf("openvpn: management connection: %w", err)
	}
	if err := s.attach(ctx, c); err != nil {
		_ = s.Stop()
		return nil, err
	}
	return s, nil
}

// attach drives the management protocol on c (also used by tests).
func (s *Session) attach(ctx context.Context, c net.Conn) error {
	s.conn = c
	// Commands must not block forever if the peer stops reading.
	deadline := time.Now().Add(5 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	s.writeMu.Lock()
	_ = c.SetWriteDeadline(deadline)
	for _, cmd := range []string{"state on", "bytecount 2", "log on", "hold release"} {
		if _, err := fmt.Fprintf(c, "%s\n", cmd); err != nil {
			s.writeMu.Unlock()
			return fmt.Errorf("openvpn: management command %q: %w", cmd, err)
		}
	}
	_ = c.SetWriteDeadline(time.Time{})
	s.writeMu.Unlock()
	go s.read()
	select {
	case <-s.ready:
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.fatal != "" {
			return errors.New("openvpn: " + s.fatal)
		}
		return nil
	case <-ctx.Done():
		if last := s.LastError(); last != "" {
			return fmt.Errorf("openvpn: not connected: %w (last error: %s)", ctx.Err(), last)
		}
		return fmt.Errorf("openvpn: not connected: %w", ctx.Err())
	}
}

// ParseLog interprets a >LOG notification ("timestamp,flags,message"); flags
// contain F (fatal), N (non-fatal error), W (warning), I, D.
func ParseLog(line string) (flags, msg string, ok bool) {
	rest, found := strings.CutPrefix(line, ">LOG:")
	if !found {
		return "", "", false
	}
	f := strings.SplitN(rest, ",", 3)
	if len(f) != 3 {
		return "", "", false
	}
	return f[1], f[2], true
}

// LastError returns the most relevant error OpenVPN logged: a certificate
// verification failure since the last successful connection if there was
// one, otherwise the most recent error or warning, or "".
func (s *Session) LastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.certErr != "" {
		return s.certErr
	}
	return s.lastErr
}

// isCertificateFailure reports whether an OpenVPN log message describes a
// failed certificate or peer-name verification.
func isCertificateFailure(msg string) bool {
	for _, marker := range []string{"VERIFY ERROR", "VERIFY X509NAME ERROR", "VERIFY KU ERROR", "VERIFY EKU ERROR", "certificate verify failed"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func (s *Session) read() {
	sc := bufio.NewScanner(s.conn)
	for sc.Scan() {
		// --management-hold applies to every restart, not only the first start:
		// after a ping-restart or server outage OpenVPN waits for a new release.
		if strings.HasPrefix(sc.Text(), ">HOLD:") {
			_ = s.send("hold release")
			continue
		}
		if flags, msg, ok := ParseLog(sc.Text()); ok {
			if strings.ContainsAny(flags, "FNW") {
				s.mu.Lock()
				s.lastErr = msg
				// Keep the first failure: it carries the detail (depth,
				// reason); OpenSSL repeats it as a generic message.
				if isCertificateFailure(msg) && s.certErr == "" {
					s.certErr = msg
				}
				// Policy: a certificate failure before the first connection
				// is a configuration error that retrying cannot fix, so Start
				// fails now. After a successful connection OpenVPN keeps
				// retrying (the server may be mid-rotation) and LastError
				// reports the cause.
				if isCertificateFailure(msg) && !s.connected && s.fatal == "" {
					s.fatal = "certificate verification failed: " + s.certErr
					s.once.Do(func() { close(s.ready) })
				}
				s.mu.Unlock()
			}
			continue
		}
		st, c, fatal, ok := ParseLine(sc.Text())
		if !ok {
			continue
		}
		s.mu.Lock()
		if st != nil {
			if st.Name == "RECONNECTING" {
				s.reconnects++
				s.lastReconnect = st.Detail
			}
			s.state = *st
			if st.Name == "CONNECTED" {
				s.connected = true
				s.certErr = ""
				s.once.Do(func() { close(s.ready) })
			}
		}
		if c != nil {
			s.counters = *c
		}
		if fatal != "" {
			s.fatal = fatal
			s.once.Do(func() { close(s.ready) })
		}
		s.mu.Unlock()
	}
	// The management connection only closes when OpenVPN exits (or Stop
	// closed it): never keep reporting the last state, e.g. CONNECTED.
	s.mu.Lock()
	s.state = State{Name: StateExited, Detail: "openvpn process ended", Timestamp: time.Now()}
	if s.fatal == "" {
		s.fatal = "openvpn exited"
		if s.lastErr != "" {
			s.fatal += " (last error: " + s.lastErr + ")"
		}
	}
	s.once.Do(func() { close(s.ready) })
	s.mu.Unlock()
}

// StateExited is reported once the OpenVPN process has ended; it is not an
// OpenVPN management state.
const StateExited = "EXITED"

// Reconnects returns how many times OpenVPN restarted the connection and the
// reason given for the latest restart (for example "ping-restart").
func (s *Session) Reconnects() (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reconnects, s.lastReconnect
}

// Done is closed when the OpenVPN process has exited.
func (s *Session) Done() <-chan struct{} { return s.done }

// send writes one management command with a bounded write time.
func (s *Session) send(cmd string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer s.conn.SetWriteDeadline(time.Time{})
	_, err := fmt.Fprintf(s.conn, "%s\n", cmd)
	return err
}

// Status returns the latest state and counters.
func (s *Session) Status() (State, Counters, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.counters, s.fatal
}

// Stop terminates the session gracefully and removes the profile copy.
func (s *Session) Stop() error {
	if s.conn != nil {
		_ = s.send("signal SIGTERM")
		s.conn.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			_ = s.cmd.Process.Kill()
		}
	}
	return os.RemoveAll(s.dir)
}
