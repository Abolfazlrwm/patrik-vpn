# PATRIK VPN

PATRIK VPN is a privacy-focused VPN ecosystem: a Go control-plane API, a node agent for WireGuard
servers, a unified connection engine with real WireGuard / Xray (VLESS) / OpenVPN integrations,
desktop clients (Windows, macOS, Linux), an Android client, a public website with customer
dashboard, and an admin console.

> **Status: pre-release (0.1.0).** Core flows are implemented and tested — real WireGuard
> tunnels through the API and node agent, the Linux platform layer with root in privileged
> containers (kill switch, DNS/IPv6 leak captures, fail-over, crash recovery), a local staging
> journey with e-mail, MFA and a backup/restore drill, the OpenVPN library against a real server,
> and the Android app on an Android 15 emulator. The product has **not** been independently
> audited, installers are **unsigned**, and the Windows and macOS platform layers have not been run
> with administrator rights yet (`scripts/verify-windows-elevated.ps1`). See [TASKS.md](TASKS.md)
> for the verification status of every feature, [docs/verification/](docs/verification/) for the
> lab reports and [SECURITY.md](SECURITY.md) for known limitations.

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

## Use it now on Windows (own WireGuard server)

The desktop app can connect to any WireGuard server you control without a PATRIK account: install,
choose **Use my own WireGuard server**, import the server's `.conf`, connect. See
[docs/QUICKSTART-WINDOWS.md](docs/QUICKSTART-WINDOWS.md).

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
