<div align="center">

<img src="docs/images/logo.png" alt="PATRIK VPN" width="96" height="96">

# PATRIK VPN

**Private, fast and honest VPN — built on WireGuard, with apps for Windows, macOS, Linux and Android.**

[![CI](https://github.com/Abolfazlrwm/patrik-vpn/actions/workflows/ci.yml/badge.svg)](https://github.com/Abolfazlrwm/patrik-vpn/actions/workflows/ci.yml)
[![Demo](https://img.shields.io/badge/demo-live-d4f25a)](https://abolfazlrwm.github.io/patrik-vpn/)
![Status](https://img.shields.io/badge/status-MVP%200.1.0-blue)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Tauri](https://img.shields.io/badge/Tauri-2-24C8DB?logo=tauri&logoColor=white)
![Next.js](https://img.shields.io/badge/Next.js-16-000000?logo=nextdotjs&logoColor=white)
![Kotlin](https://img.shields.io/badge/Android-Kotlin%20%2B%20Compose-7F52FF?logo=kotlin&logoColor=white)
![WireGuard](https://img.shields.io/badge/WireGuard-88171A?logo=wireguard&logoColor=white)

### [▶ Try the live demo](https://abolfazlrwm.github.io/patrik-vpn/)

[Quick start](#quick-start-free-own-server) · [Features](#features) · [Architecture](#architecture) · [Status](#project-status) · [فارسی](README.fa.md)

<a href="https://abolfazlrwm.github.io/patrik-vpn/"><img src="docs/images/demo-connected.png" alt="PATRIK VPN desktop app — interactive demo" width="860"></a>

<sub>The demo runs the real desktop UI in your browser against a simulated service — no install, nothing leaves the page.</sub>

</div>

## What is PATRIK VPN?

PATRIK VPN is a complete VPN product in one repository: a Go control plane and node agent, a unified
connection engine with real **WireGuard**, **Xray (VLESS / REALITY)** and **OpenVPN** integrations, a
Tauri desktop app with a privileged background service, a Kotlin/Compose Android app, a bilingual
(English / فارسی, RTL) website with customer dashboard, and an admin console.

The **MVP** you can use today: install the desktop app and connect to **your own WireGuard server** —
no account, no PATRIK backend, no cost beyond the server. A one-command script sets that server up.

<table>
<tr>
<td width="42%" valign="top"><img src="docs/images/website-home-en.png" alt="PATRIK VPN website"><br><sub>Website (English / فارسی, RTL)</sub></td>
<td valign="top">

### Why it is different

- **Connected means connected.** The app only shows *Connected* after a real WireGuard handshake —
  never a simulated state.
- **Keys stay on your device.** Imported keys are held by the background service, encrypted with
  Windows DPAPI, and never sent back to the UI or to any server.
- **Leak protection by design.** DNS through the tunnel, IPv6 leak blocking, kill switch (WFP /
  nftables / pf), split tunnelling.
- **Honest product claims.** Every feature has a verification status in [TASKS.md](TASKS.md); no
  invented servers, audits or benchmarks.
- **فارسی و انگلیسی** with full RTL support across website and apps.

</td>
</tr>
</table>

## Quick start (free, own server)

1. **Server** — on any Ubuntu 22.04/24.04 or Debian 12 machine with a public IP
   ([why not Vercel?](docs/SERVER-SETUP.md#why-not-vercel-or-netlify-cloudflare-pages-)):
   ```bash
   sudo bash infrastructure/vpn-nodes/patrik-wg.sh install
   sudo bash infrastructure/vpn-nodes/patrik-wg.sh add laptop   # QR code + laptop.conf
   ```
2. **App** — build or install the Windows app (`PATRIK VPN_0.1.0_x64-setup.exe`, see
   [building](#build-the-windows-installer)), choose **Use my own WireGuard server**, drop in
   `laptop.conf`.
3. **Connect.** Details and troubleshooting: [docs/QUICKSTART-WINDOWS.md](docs/QUICKSTART-WINDOWS.md),
   [docs/SERVER-SETUP.md](docs/SERVER-SETUP.md).

## Features

| Area | What exists |
| --- | --- |
| Accounts | Registration, e-mail verification, Argon2id passwords, TOTP MFA + recovery codes, rotating refresh tokens with reuse detection, session management, lockout and rate limiting, data export and deletion |
| Devices | Device registration by WireGuard public key (private keys never leave the device), per-plan device limits, revocation, key rotation, session-to-device binding |
| VPN | Server catalogue, configuration issuance with tunnel IP allocation, client latency + server load/stability scoring, automatic failover across pre-issued candidates, multi-hop (two nested WireGuard tunnels, desktop), WireGuard over VLESS (REALITY / TLS / WebSocket) via Xray (desktop), OpenVPN profile import (desktop, external OpenVPN client) |
| Privacy | DNS through the in-tunnel resolver, IPv6 leak blocking, kill switch (Windows WFP, Linux nftables, macOS pf; Android uses the system Always-on lockdown), split tunnelling (address-based on desktop, per-app on Android), three documented privacy modes |
| Clients | Tauri desktop app (tray, notifications, autostart, privileged daemon), Android app (Compose, VpnService via the official WireGuard library, Quick Settings tile), Next.js website + customer dashboard (English/Persian, RTL), admin console |
| Business | Free and premium plans (monthly/annual), sandbox and Stripe payment providers, subscription lifecycle, invoices, support tickets, notifications |
| Operations | Admin RBAC (5 roles), append-only audit log, node enrollment and long-poll peer distribution, usage accounting and data-limit enforcement, Prometheus metrics, Grafana dashboard, Docker Compose, Ansible, Terraform, GitHub Actions |
| Own-server mode (MVP) | Import any standard WireGuard `.conf` (wg-easy, PiVPN, routers, `patrik-wg.sh`), PresharedKey support, drag & drop, keys sealed in the service, script hooks never executed |

## Architecture

```mermaid
flowchart LR
  subgraph Clients
    D[Desktop app<br/>Tauri + React] -->|loopback API + token| S[patrik-daemon<br/>privileged service]
    A[Android app<br/>Compose + VpnService]
    W[Website & dashboard<br/>Next.js]
    AD[Admin console]
  end
  S -->|WireGuard / VLESS / OpenVPN| N[VPN nodes<br/>node agent + WireGuard]
  A -->|WireGuard| N
  D -->|HTTPS| API[Control plane API<br/>Go]
  A -->|HTTPS| API
  W -->|HTTPS| API
  AD -->|HTTPS| API
  API --- PG[(PostgreSQL)]
  API --- R[(Redis)]
  N -->|long-poll peers, heartbeat| API
  S -.->|own-server mode| OWN[Your WireGuard server<br/>patrik-wg.sh]
```

Data flow, trust boundaries and technology decisions: [ARCHITECTURE.md](ARCHITECTURE.md).

## Project status

PATRIK VPN is an **MVP (0.1.0, pre-release)**. Highlights of what is verified, and where:

| Area | Status |
| --- | --- |
| Real WireGuard tunnels through API + node agent, DNS, failover, multi-hop, VLESS | Verified in automated E2E tests (userspace network stack) |
| Linux platform layer (kill switch, DNS/IPv6 leak captures, crash recovery) | Verified in privileged Linux containers (WSL2 kernel), not on a Linux desktop |
| Own-server mode: import → real handshake incl. PresharedKey | Verified in daemon tests; installed Windows service path not yet run elevated |
| One-command server script | Verified 15/15 in Ubuntu 24.04 containers, not yet on a real VPS |
| Android app | Basic WireGuard path verified on an Android 15 emulator |
| Windows / macOS system-wide tunnel with administrator rights | Not yet verified (`scripts/verify-windows-elevated.ps1`) |
| Installers | Built, **unsigned**; no independent security audit |

Full matrix: [TASKS.md](TASKS.md) · security model and known limitations: [SECURITY.md](SECURITY.md) ·
lab reports: [docs/verification/](docs/verification/) · plans: [ROADMAP.md](ROADMAP.md).

## Build the Windows installer

```powershell
. .\scripts\devenv.ps1
.\scripts\build-desktop.ps1 -WintunDll <path to the official signed wintun.dll>
# -> apps/desktop/src-tauri/target/release/bundle/{nsis,msi}/
```

## Repository layout

```
backend/          Go control plane: cmd/api, cmd/node-agent, cmd/patrikctl, internal/*, e2e/
networking/       Connection engine, WireGuard/DNS/Xray/OpenVPN, platform firewalls, desktop daemon
apps/web          Public website + customer dashboard (Next.js 16)
apps/admin        Admin console (Next.js 16, not indexed, localhost-only by default)
apps/desktop      Tauri 2 desktop app (React + Rust) that drives the privileged daemon
apps/android      Android app (Kotlin, Jetpack Compose, WireGuard GoBackend)
packages/         api-client, i18n (en/fa), ui (shared design system)
infrastructure/   monitoring (Prometheus/Grafana), ansible (VPN nodes), terraform (Hetzner module)
scripts/          Developer helpers (devenv.ps1, android-env.ps1, toolchain fetchers)
```

Architecture, data flow and trust boundaries: [ARCHITECTURE.md](ARCHITECTURE.md).

## Requirements

| Component | Toolchain |
| --- | --- |
| Backend, networking, daemon | Go 1.26+, Docker (PostgreSQL 17, Redis 7 for tests) |
| Website, admin | Node.js 24+, pnpm 11+ |
| Desktop | Rust (stable, MSVC on Windows), Tauri 2 prerequisites |
| Android | JDK 21, Android SDK platform 37.1 (Gradle wrapper included) |
| VPN transports in tests | Xray-core (downloaded with checksum verification) |

## Quick start (development)

```powershell
# 1. Control plane
cp .env.example .env              # then generate keys:
go run ./backend/cmd/patrikctl gen-keys   # paste PATRIK_JWT_KEYS / PATRIK_DATA_KEYS into .env
docker compose up -d --build      # postgres, redis, api (127.0.0.1:8080), web (:3000), admin (127.0.0.1:3001)
docker compose run --rm api patrikctl create-admin --email ops@example.com   # password read from stdin

# 2. Website and admin console against a local API
pnpm install
pnpm --filter @patrik/web dev     # http://localhost:3000
pnpm --filter @patrik/admin dev   # http://localhost:3001

# 3. Desktop app (requires the daemon; see apps/desktop/README.md)
pnpm --filter @patrik/desktop tauri dev

# 4. Android (debug build talks to http://10.0.2.2:8080 when built with -Ppatrik.apiBaseUrl)
cd apps/android
./gradlew assembleDebug -Ppatrik.apiBaseUrl=http://10.0.2.2:8080
```

On Windows machines with a small system drive, dot-source `scripts/devenv.ps1` first: it moves Go,
npm, Cargo and Gradle caches into the repository's `.cache/` directory. `scripts/android-env.ps1`
selects the repository-local JDK/SDK fetched by `scripts/fetch-android-toolchain.py`.

## Testing

```powershell
. .\scripts\devenv.ps1            # loads .env.test (test database/redis URLs, xray path)
go test ./...                     # backend unit + integration, networking, real-tunnel E2E (backend/e2e)
pnpm -r test && pnpm -r build     # TypeScript packages, website, admin
cargo test --manifest-path apps/desktop/src-tauri/Cargo.toml
cd apps/android; ./gradlew testDebugUnitTest lintDebug assembleRelease bundleRelease
```

Integration and E2E tests need PostgreSQL and Redis (see `.env.example` / `.env.test`); the VLESS
tests additionally need `PATRIK_XRAY_BIN`. The E2E suite brings up real WireGuard tunnels
(wireguard-go over a userspace network stack) through the real API and node agent, verifies DNS
through the in-tunnel resolver, failover, multi-hop and the VLESS transport.

## Deployment

See [DEPLOYMENT.md](DEPLOYMENT.md): server requirements, environment variables, TLS reverse proxy,
database migrations and backups, VPN node provisioning (Terraform + Ansible), monitoring and
recovery. The REST API is documented in [API.md](API.md) and the OpenAPI 3.1 document at
`backend/internal/api/openapi.yaml` (served at `/openapi.yaml`).

## Troubleshooting

| Symptom | Check |
| --- | --- |
| `readyz` fails | Database/Redis URLs and passwords; `docker compose logs api` |
| Clients get `email_not_verified` | Configure SMTP or set `PATRIK_REQUIRE_EMAIL_VERIFICATION=false` outside production |
| Desktop app says the service is missing | The daemon is not installed/running (`patrik-daemon install` as administrator/root) |
| Connected but no internet | Node agent logs, `patrik_vpn_nodes` metric, node firewall (UDP port), MTU (try 1280) |
| Android cannot reach a local API | Build with `-Ppatrik.apiBaseUrl=http://10.0.2.2:8080`; cleartext is allowed only in debug builds |
| Windows kill switch refused | Windows kill switch cannot be combined with "Allow LAN" or the VLESS transport (see SECURITY.md) |

## Contributing and security

Contribution workflow: [CONTRIBUTING.md](CONTRIBUTING.md). Report vulnerabilities privately as
described in [SECURITY.md](SECURITY.md). Release history: [CHANGELOG.md](CHANGELOG.md); plans:
[ROADMAP.md](ROADMAP.md).

## License

[MIT](LICENSE).
