package xray

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Process supervises an xray-core child process.
type Process struct {
	Binary string
	dir    string
	cmd    *exec.Cmd
	mu     sync.Mutex
	out    *bytes.Buffer
	done   chan struct{}
	err    error
}

// FindBinary locates xray: explicit path, PATRIK_XRAY_BIN, next to the
// executable, or PATH.
func FindBinary(explicit string) (string, error) {
	name := "xray"
	if runtime.GOOS == "windows" {
		name = "xray.exe"
	}
	candidates := []string{explicit, os.Getenv("PATRIK_XRAY_BIN")}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), name))
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", errors.New("xray: binary not found (install Xray-core or set PATRIK_XRAY_BIN)")
}

// Start writes config to a private temp directory and starts xray.
func Start(binary string, config []byte) (*Process, error) {
	dir, err := os.MkdirTemp("", "patrik-xray-")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	p := &Process{Binary: binary, dir: dir, out: &bytes.Buffer{}, done: make(chan struct{})}
	p.cmd = exec.Command(binary, "run", "-c", path)
	p.cmd.Stdout = &lockedWriter{mu: &p.mu, w: p.out}
	p.cmd.Stderr = p.cmd.Stdout
	p.cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+dir)
	if err := p.cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("xray: start: %w", err)
	}
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.w.Len() > 64<<10 { // bound memory
		l.w.Reset()
	}
	return l.w.Write(b)
}

// Output returns recent process output (for diagnostics; contains no keys
// because access logging is disabled).
func (p *Process) Output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.String()
}

// Exited reports whether the process ended.
func (p *Process) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// WaitListening waits until a TCP or UDP port on 127.0.0.1 is taken by xray.
func (p *Process) WaitListening(ctx context.Context, network string, port int) error {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for {
		if p.Exited() {
			return fmt.Errorf("xray exited: %v: %s", p.err, strings.TrimSpace(p.Output()))
		}
		if portTaken(network, addr) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("xray: not listening on %s/%s: %w", addr, network, ctx.Err())
		case <-t.C:
		}
	}
}

func portTaken(network, addr string) bool {
	switch network {
	case "udp":
		c, err := net.ListenPacket("udp", addr)
		if err != nil {
			return true
		}
		c.Close()
		return false
	default:
		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return false
		}
		c.Close()
		return true
	}
}

// Stop terminates xray and removes its configuration.
func (p *Process) Stop() error {
	if p.cmd.Process != nil && !p.Exited() {
		_ = p.cmd.Process.Kill()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
		}
	}
	return os.RemoveAll(p.dir)
}

// FreePort returns a currently unused local port for the given network.
func FreePort(network string) (int, error) {
	if network == "udp" {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).Port, nil
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// StartOnFreePort picks a free local port, renders the configuration for it
// and starts xray, retrying when the port was taken in the meantime (the
// selection is inherently racy). It returns once xray listens on the port.
func StartOnFreePort(ctx context.Context, binary, network string, build func(port int) ([]byte, error)) (*Process, int, error) {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		port, err := FreePort(network)
		if err != nil {
			return nil, 0, err
		}
		cfg, err := build(port)
		if err != nil {
			return nil, 0, err
		}
		p, err := Start(binary, cfg)
		if err != nil {
			return nil, 0, err
		}
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = p.WaitListening(wctx, network, port)
		cancel()
		if err == nil {
			return p, port, nil
		}
		_ = p.Stop()
		lastErr = err
		if !strings.Contains(err.Error(), "bind") && !strings.Contains(err.Error(), "address already in use") {
			return nil, 0, err
		}
	}
	return nil, 0, fmt.Errorf("xray: no usable local port: %w", lastErr)
}
