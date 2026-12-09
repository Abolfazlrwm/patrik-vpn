//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

func runAsService() bool { return false }

func defaultDir() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/PatrikVPN"
	}
	return "/var/lib/patrik-vpn"
}

const systemdUnit = `[Unit]
Description=PATRIK VPN daemon
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=%s run
Restart=on-failure
RestartSec=2
# Needs CAP_NET_ADMIN for TUN, routes and nftables.
AmbientCapabilities=CAP_NET_ADMIN
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW
NoNewPrivileges=yes
ProtectHome=yes
ProtectSystem=strict
ReadWritePaths=/var/lib/patrik-vpn /run
StateDirectory=patrik-vpn

[Install]
WantedBy=multi-user.target
`

const launchdPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.patrikvpn.daemon</string>
  <key>ProgramArguments</key><array><string>%s</string><string>run</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
`

func install() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("must be run as root")
	}
	if runtime.GOOS == "darwin" {
		path := "/Library/LaunchDaemons/com.patrikvpn.daemon.plist"
		if err := os.WriteFile(path, []byte(fmt.Sprintf(launchdPlist, exe)), 0o644); err != nil {
			return err
		}
		return exec.Command("launchctl", "bootstrap", "system", path).Run()
	}
	path := "/etc/systemd/system/patrik-vpn.service"
	if err := os.WriteFile(path, []byte(fmt.Sprintf(systemdUnit, exe)), 0o644); err != nil {
		return err
	}
	if err := exec.Command("systemctl", "daemon-reload").Run(); err != nil {
		return err
	}
	return exec.Command("systemctl", "enable", "--now", "patrik-vpn.service").Run()
}

func uninstall() error {
	if runtime.GOOS == "darwin" {
		path := "/Library/LaunchDaemons/com.patrikvpn.daemon.plist"
		_ = exec.Command("launchctl", "bootout", "system", path).Run()
		return os.Remove(path)
	}
	_ = exec.Command("systemctl", "disable", "--now", "patrik-vpn.service").Run()
	return os.Remove("/etc/systemd/system/patrik-vpn.service")
}
