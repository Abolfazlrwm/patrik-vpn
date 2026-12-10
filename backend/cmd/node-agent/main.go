// Command node-agent runs on each VPN node: it enrolls with the control plane,
// keeps WireGuard peers in sync, and serves the in-tunnel resolver, latency
// ping and multi-hop relays.
//
// Configuration (environment):
//
//	PATRIK_NODE_API_URL          control-plane base URL (https required unless PATRIK_NODE_ALLOW_HTTP=true)
//	PATRIK_NODE_STATE_DIR        state directory (default /var/lib/patrik-node), holds the WireGuard private key
//	PATRIK_NODE_ENROLLMENT_TOKEN one-time token from the admin dashboard (first start only)
//	PATRIK_NODE_MODE             kernel (default, Linux) | userspace (labs; no Internet forwarding)
//	PATRIK_NODE_WG_INTERFACE     kernel interface name (default wg0)
//	PATRIK_NODE_WG_PORT          WireGuard UDP port (default 51820)
//	PATRIK_NODE_PING_PORT        TCP latency port (default 51821, 0 disables)
//	PATRIK_NODE_DNS_UPSTREAMS    comma-separated DoH/DoT/UDP upstreams
//	PATRIK_NODE_PROTOCOLS_FILE   JSON array of VLESS offers with PUBLIC parameters
//	PATRIK_NODE_BIND_ADDR        userspace mode: listen only on this address (default: all)
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/patrikvpn/patrik-vpn/backend/internal/nodeagent"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/logging"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
	"golang.zx2c4.com/wireguard/conn"
)

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func main() {
	log := logging.New(os.Stdout, env("PATRIK_LOG_LEVEL", "info"))
	slog.SetDefault(log)
	api := env("PATRIK_NODE_API_URL", "")
	if api == "" {
		log.Error("PATRIK_NODE_API_URL is required")
		os.Exit(2)
	}
	if !strings.HasPrefix(api, "https://") && env("PATRIK_NODE_ALLOW_HTTP", "false") != "true" {
		log.Error("refusing to talk to the control plane without TLS (set PATRIK_NODE_ALLOW_HTTP=true only in labs)")
		os.Exit(2)
	}
	wgPort, _ := strconv.Atoi(env("PATRIK_NODE_WG_PORT", "51820"))
	pingPort, _ := strconv.Atoi(env("PATRIK_NODE_PING_PORT", "51821"))
	mode := env("PATRIK_NODE_MODE", "kernel")
	iface := env("PATRIK_NODE_WG_INTERFACE", "wg0")

	var offers []nodeagent.ProtocolOffer
	if f := env("PATRIK_NODE_PROTOCOLS_FILE", ""); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Error("read protocols file", "err", err)
			os.Exit(2)
		}
		if err := json.Unmarshal(b, &offers); err != nil {
			log.Error("parse protocols file", "err", err)
			os.Exit(2)
		}
	}
	var upstreams []string
	for _, u := range strings.Split(env("PATRIK_NODE_DNS_UPSTREAMS", "https://1.1.1.1/dns-query,https://9.9.9.9/dns-query"), ",") {
		if u = strings.TrimSpace(u); u != "" {
			upstreams = append(upstreams, u)
		}
	}

	agent, err := nodeagent.New(nodeagent.Config{
		APIBaseURL: api, StateDir: env("PATRIK_NODE_STATE_DIR", "/var/lib/patrik-node"),
		EnrollmentToken: env("PATRIK_NODE_ENROLLMENT_TOKEN", ""), WGPort: wgPort, PingPort: pingPort,
		DNSUpstreams: upstreams, Protocols: offers, Logger: log,
		NewBackend: func(st *nodeagent.State) (nodeagent.Backend, error) {
			key, err := wgkeys.Parse(st.PrivateKey)
			if err != nil {
				return nil, err
			}
			// Clients are told the port stored in the control plane, so listen
			// there; PATRIK_NODE_WG_PORT is only the fallback for old state.
			listenPort := wgPort
			if st.WGPort > 0 {
				if st.WGPort != wgPort {
					log.Warn("PATRIK_NODE_WG_PORT differs from the port registered in the control plane; using the registered port",
						"env_port", wgPort, "registered_port", st.WGPort)
				}
				listenPort = st.WGPort
			}
			if mode == "userspace" {
				gws, err := st.Gateways()
				if err != nil {
					return nil, err
				}
				var bind conn.Bind
				if a := env("PATRIK_NODE_BIND_ADDR", ""); a != "" {
					addr, err := netip.ParseAddr(a)
					if err != nil {
						return nil, err
					}
					bind = wireguard.NewAddrBind(addr)
				}
				return nodeagent.NewUserspace(key, listenPort, gws, bind, log)
			}
			return nodeagent.NewKernel(iface, key, listenPort)
		},
	})
	if err != nil {
		log.Error("invalid configuration", "err", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := agent.Start(ctx); err != nil {
		log.Error("agent start failed", "err", err)
		os.Exit(1)
	}
	gw, _ := agent.State().Gateways()
	log.Info("node agent running", "node_id", agent.State().NodeID, "mode", mode, "gateways", fmtAddrs(gw))
	agent.Run(ctx)
}

func fmtAddrs(a []netip.Addr) string {
	s := make([]string, len(a))
	for i, x := range a {
		s[i] = x.String()
	}
	return strings.Join(s, ",")
}
