# PATRIK VPN desktop (Windows, macOS, Linux)

Tauri 2 app (React + TypeScript UI, Rust shell) that drives the privileged **patrik-daemon**
(`networking/cmd/patrik-daemon`). The UI never handles WireGuard private keys or touches routes and
firewalls; it talks to the daemon over a loopback API protected by a random token and Host/Origin
checks, through a Rust command with a path allow-list.

## Features

Connection dashboard (state, server, protocol, throughput, session time, latency, handshake), server
list with search/favourites/recents and automatic selection, settings (privacy modes, kill switch,
DNS protection, split tunnelling by address, protocol incl. VLESS transports, multi-hop entry,
auto-connect, launch at startup, notifications, language, theme), account and diagnostics, system
tray with connect/disconnect, native notifications, refresh token in the OS keychain.

## Develop

```powershell
go build -o apps/desktop/src-tauri/binaries/patrik-daemon.exe ./networking/cmd/patrik-daemon
# Windows also needs the signed wintun.dll (see .github/workflows/ci.yml for the checksum-verified download)
patrik-daemon install          # as Administrator / root: installs and starts the service
pnpm --filter @patrik/desktop tauri dev
```

`tauri.dev.conf.json` relaxes the CSP for a local `http://` API during development only.

## Build installers

```powershell
$env:VITE_API_BASE_URL = "https://api.example.com"
pnpm --filter @patrik/desktop tauri build
```

| Platform | Output | Notes |
| --- | --- | --- |
| Windows | `src-tauri/target/release/bundle/nsis/*-setup.exe`, `bundle/msi/*.msi` | The NSIS installer registers and starts the daemon service (and removes it on uninstall); the MSI does not yet |
| macOS | `.dmg` | Build on macOS; daemon installs as a launchd service |
| Linux | `.AppImage`, `.deb` | Daemon installs as a systemd service |

Builds are **unsigned** unless signing credentials are configured (Authenticode certificate,
Apple Developer ID + notarisation). Do not distribute unsigned builds publicly.

## Platform notes

- Windows: Wintun adapter, WFP kill switch (cannot be combined with Allow-LAN or VLESS), CIDR split
  tunnelling only (per-app needs a WFP callout driver).
- Linux: policy routing (fwmark `0xca6c`, table 51820), `resolvectl` DNS, nftables kill switch.
- macOS: utun, route table, `networksetup` DNS, pf anchor `com.apple/patrikvpn`.

These OS integrations are unit-tested for rule generation but have not been exercised with
administrator/root privileges in the build environment; see `TASKS.md`.
