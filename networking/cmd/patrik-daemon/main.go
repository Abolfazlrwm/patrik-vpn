// Command patrik-daemon is the privileged PATRIK VPN service used by the
// desktop app. Usage:
//
//	patrik-daemon run [-platform native|netstack] [-dir DIR] [-listen 127.0.0.1:47823]
//	patrik-daemon install      register as a system service (admin/root)
//	patrik-daemon uninstall
//	patrik-daemon version
//
// The netstack platform keeps the tunnel inside the daemon process (nothing
// system-wide); it exists for development and automated tests only.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/daemon"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
)

const defaultListen = "127.0.0.1:47823"

func main() {
	if len(os.Args) < 2 {
		if runAsService() { // started by the Windows service manager
			return
		}
		usage()
	}
	switch os.Args[1] {
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		plat := fs.String("platform", "native", "native | netstack (development only)")
		dir := fs.String("dir", defaultDir(), "state directory")
		listen := fs.String("listen", defaultListen, "loopback listen address")
		xrayBin := fs.String("xray", "", "path to xray binary (optional)")
		_ = fs.Parse(os.Args[2:])
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := serve(ctx, *plat, *dir, *listen, *xrayBin); err != nil {
			fmt.Fprintln(os.Stderr, "patrik-daemon:", err)
			os.Exit(1)
		}
	case "install":
		if err := install(); err != nil {
			fmt.Fprintln(os.Stderr, "install failed:", err)
			os.Exit(1)
		}
		fmt.Println("PATRIK VPN service installed and started")
	case "uninstall":
		if err := uninstall(); err != nil {
			fmt.Fprintln(os.Stderr, "uninstall failed:", err)
			os.Exit(1)
		}
		fmt.Println("PATRIK VPN service removed")
	case "version":
		fmt.Println("patrik-daemon", daemon.Version)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: patrik-daemon run|install|uninstall|version")
	os.Exit(2)
}

// serve runs the daemon until ctx ends.
func serve(ctx context.Context, plat, dir, listen, xrayBin string) error {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	host, _, err := net.SplitHostPort(listen)
	if err != nil || (host != "127.0.0.1" && host != "::1") {
		return errors.New("the daemon API may only listen on a loopback address")
	}
	var p platform.Platform
	switch plat {
	case "native":
		p = platform.Native()
	case "netstack":
		log.Warn("DEVELOPMENT MODE: netstack platform, the tunnel is NOT system-wide")
		p = platform.Netstack{}
	default:
		return fmt.Errorf("unknown platform %q", plat)
	}
	d, err := daemon.New(dir, p, log, xrayBin)
	if err != nil {
		return err
	}
	tokenPath, err := d.WriteToken()
	if err != nil {
		return err
	}
	d.Recover(ctx)
	srv := &http.Server{Addr: listen, Handler: d.Handler(listen), ReadHeaderTimeout: 5 * time.Second}
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	log.Info("daemon listening", "addr", listen, "token_file", tokenPath, "platform", p.Name(), "version", daemon.Version)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	err = srv.Serve(l)
	// Orderly stop: close the tunnel; keep "always require VPN" blocks in place.
	_ = d.Engine.Disconnect(context.Background())
	if d.SettingsSnapshot().AlwaysRequireVPN {
		log.Info("leaving always-require-VPN block in place")
	} else {
		_ = d.Platform.Firewall().Clear()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
