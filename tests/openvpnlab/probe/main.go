//go:build openvpnlab

// Command probe runs inside the OpenVPN lab client container and drives the
// networking/openvpn integration exactly as a caller would: start a session
// from a profile, report status as JSON lines, stop cleanly on SIGTERM.
package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/openvpn"
)

func main() {
	enc := json.NewEncoder(os.Stdout)
	emit := func(m map[string]any) {
		m["time"] = time.Now().UTC().Format(time.RFC3339Nano)
		_ = enc.Encode(m)
	}
	profile, err := os.ReadFile(os.Args[1])
	if err != nil {
		emit(map[string]any{"event": "error", "error": err.Error()})
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	s, err := openvpn.Start(ctx, "", string(profile))
	cancel()
	if err != nil {
		emit(map[string]any{"event": "error", "error": err.Error()})
		os.Exit(1)
	}
	st, _, _ := s.Status()
	emit(map[string]any{"event": "connected", "state": st.Name, "local_ip": st.LocalIP})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-sig:
			err := s.Stop()
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			emit(map[string]any{"event": "stopped", "error": msg})
			return
		case <-s.Done():
			st, _, fatal := s.Status()
			emit(map[string]any{"event": "exited", "state": st.Name, "fatal": fatal, "last_error": s.LastError()})
			os.Exit(1)
		case <-tick.C:
			st, c, fatal := s.Status()
			reconnects, reason := s.Reconnects()
			emit(map[string]any{"event": "status", "state": st.Name, "local_ip": st.LocalIP, "in": c.In, "out": c.Out,
				"fatal": fatal, "last_error": s.LastError(), "reconnects": reconnects, "reconnect_reason": reason})
		}
	}
}
