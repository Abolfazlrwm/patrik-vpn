# Changelog

All notable changes are documented here. The project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Changed
- Released under the MIT License (previously all rights reserved).

## [0.1.0] — 2026-12-18 (first published pre-release)

First public build of the own-server MVP: Windows, macOS and Android packages are built by CI from this tag and attached
to the GitHub release with `SHA256SUMS.txt`. Installers and APKs are **unsigned** and the product has **not been
independently audited** — see SECURITY.md before using it on a network you care about.

### Live demo and desktop redesign
- **Interactive browser demo** of the real desktop UI (simulated service, `VITE_DEMO=1`), deployed to
  GitHub Pages by `.github/workflows/demo.yml`: https://abolfazlrwm.github.io/patrik-vpn/
- **Desktop redesign:** graphite + signal-lime identity, status headline, device → server → internet
  route diagram, full-width power switch, monospaced readouts with live throughput sparklines,
  underline navigation and wordmark.

### Session 5 (2026-12-10) — first usable desktop product: own-server mode
- **Own WireGuard server, no account:** the desktop app imports standard WireGuard `.conf` files
  (wg-easy, PiVPN, routers, wg-quick) and connects through the privileged service. New daemon API
  `GET/POST /v1/profiles`, `DELETE /v1/profiles/{id}`, `POST /v1/profiles/{id}/connect`; keys stay
  in the service (DPAPI-sealed `profiles.json`), never returned to the UI; script hooks are ignored,
  never executed; host-name endpoints resolved at connect time with the last address as fallback.
- **PresharedKey** support in the WireGuard layer (needed by wg-easy and most server exports).
- Desktop UI: "Use my own WireGuard server" on the sign-in screen, *My servers* page (file or paste
  import, select, delete, DNS-leak warning, ignored-settings notice), English/Persian strings.
- Fixed the updater CLI acceptance test (an empty key password made the Tauri CLI prompt on stdin).
- Docs: `docs/QUICKSTART-WINDOWS.md`, next-phase prompt `docs/prompts/phase-2-professional.fa.md`.
- **One-command WireGuard server** `infrastructure/vpn-nodes/patrik-wg.sh` (install/add/remove/list/show,
  PresharedKey per client, QR codes, NAT, root-only files) with a container test
  (`test-patrik-wg.ps1`, 15/15 on ubuntu:24.04) and `docs/SERVER-SETUP.md` (why Vercel cannot host a VPN).
- **Published on GitHub** (`Abolfazlrwm/patrik-vpn`): professional README (EN/FA) with screenshots and
  architecture diagram, LICENSE (all rights reserved), code of conduct, issue/PR templates, grouped
  Dependabot. First GitHub Actions runs fixed: executable bits for shell scripts, bash 3.2-safe arrays,
  CI on the latest Go 1.26 patch (govulncheck flagged stdlib fixes after 1.26.0); macOS builds moved
  to tags/manual/weekly because hosted macOS runners were not acquired.
- Desktop: drag-and-drop `.conf` import. Website: free own-server MVP notice instead of a plans error.
- Website: builds without an API (Vercel) switch account pages off (redirect to downloads, sign-in hidden,
  no refresh call); `.vercelignore` allowlist. Not deployed: the supplied Vercel key lacks permission to
  create projects/deployments (HTTP 403).

Session 3 (source only, not yet runtime-verified): require a signed version for all desktop
updates, reject offers missing an explicit version, and verify signed bundle bytes and version
before CI upload. Existing unsigned 0.1.0 installers have not been rebuilt.

Verification and hardening session (2026-12-10, session 2). Everything below was found or verified
with the tests named in TASKS.md; nothing here has been released.

### Added
- **Linux platform lab** (`tests/linuxlab`, privileged containers, kernel WireGuard nodes, real API):
  handshake-gated connect, nftables kill switch, DNS and IPv6 leak captures, outage → fail-over,
  `kill -9` crash recovery, full cleanup; CI job `linux-lab`.
- **Local staging journey** with Mailpit (STARTTLS) e-mail verification, MFA, real tunnel, device
  revocation and a `pg_dump`/`pg_restore` drill.
- **OpenVPN lab** against a real OpenVPN 2.6 server with a runtime test PKI.
- **MSI service installation:** WiX component (`windows/service.wxs`) with ServiceInstall/
  ServiceControl/MsiServiceConfig; `scripts/inspect-msi.ps1` checks the tables without installing.
- **Signed in-app updates** (tauri-plugin-updater, minisign; enabled by build-time key and endpoint)
  with tests for genuine, tampered, foreign-key, replayed and unversioned artefacts; Settings → Updates.
- `scripts/verify-windows-elevated.ps1` + `TestWindowsHost` for an operator-run Windows check
  (service, WFP kill switch, DNS/IPv6, outage, crash window, cleanup, uninstall).
- Authorization matrix over all 88 operations × 7 principals, cross-user (IDOR) tests, hostile
  request bodies, Redis fan-out across two API replicas, six Go fuzz targets.
- k6 load test (`scripts/perf-api.ps1`) and docs/PERFORMANCE.md.
- Android emulator lab (`scripts/android-lab.ps1`, `TestAndroidEmulator`): install, sign-in, connect,
  in-tunnel ping and DNS, disconnect on Android 15 (x86_64, WHPX).

### Fixed
- Linux: DNS required systemd-resolved; stale policy rules after a crash; LAN traffic bypassed the
  tunnel with "Allow LAN" off (wg-quick `suppress_prefixlength` rule).
- API: UUIDs were serialised as byte arrays in admin map responses; `PATCH /v1/admin/nodes/{id}`
  failed with 500 on every call (untyped SQL parameter); JSON bodies without a Content-Type were
  accepted (now 415, defence in depth against cross-site simple requests).
- OpenVPN: no reconnection after a server outage (management hold not released); status kept
  reporting CONNECTED after OpenVPN exited; certificate errors hidden behind later TLS noise;
  **profile sanitiser bypass** — quoted/escaped/BOM-prefixed directive names (`"up"`, `u\p`,
  `'plugin'`) and inline tags with trailing text passed the deny list.
- DNS: malformed upstream addresses were accepted until the first query.
- Windows service: `patrik-daemon install` failed on upgrades ("already exists") and NSIS did not
  stop the running service before replacing its binary; crash restart now immediate (0 s) because
  the WFP filters of the kill switch end with the process.
- Engine: faster dead-peer detection (traffic-stall trigger) shortens outage → fail-over.
- Android: crash (`NetworkOnMainThreadException`) when an API response body had not fully arrived
  — the HTTP exchange now runs on `Dispatchers.IO` (found on the emulator).
- Node agent listened on `PATRIK_NODE_WG_PORT` instead of the port registered in the control plane,
  making nodes with a non-default port unreachable (found on the emulator).
- Repeat configuration requests bumped the node's peer-set version (node reload + ~1.5 s wait per
  connect in the load test); unchanged configurations no longer do.

### Development history — 2026-12-10 (unpublished verification builds)

First integrated version of the PATRIK VPN ecosystem.

### Added
- **Control-plane API (Go):** registration, e-mail verification, Argon2id, TOTP MFA with recovery codes,
  rotating refresh tokens with reuse detection, lockout, GCRA rate limiting (Redis), sessions,
  devices with plan limits and key rotation, server catalogue, configuration issuance with tunnel IP
  allocation, server scoring/recommendation, routing policy and privacy modes, plans/subscriptions
  (sandbox + Stripe with verified webhooks), invoices, support tickets, notifications, data export
  and deletion, admin RBAC (5 roles) with append-only audit log, background workers, Prometheus
  metrics, OpenAPI 3.1 document for all 88 operations with a route-coverage test.
- **Node agent:** enrollment, long-poll peer sync with acknowledgement, kernel (wgctrl) and userspace
  WireGuard backends, in-tunnel DNS resolver with health name, per-peer usage reporting, multi-hop relay.
- **Networking engine:** unified state machine (connect/disconnect/reconnect/status/statistics/
  diagnostics/validate), Connected only after handshake + DNS probe, failover across candidates,
  WireGuard over UDP or Xray VLESS (REALITY/TLS/WebSocket/gRPC), multi-hop, DNS clients (UDP/TCP/DoT/DoH),
  platform layers for Windows (Wintun/WFP), Linux (iproute2/nftables/resolvectl), macOS (utun/pf),
  OpenVPN profile import and management interface, privileged desktop daemon.
- **Clients:** Tauri desktop app (tray, notifications, autostart, keychain, NSIS/MSI bundles),
  Android app (Compose, WireGuard GoBackend, foreground service, Quick Settings tile, per-app split
  tunnelling, Keystore-sealed secrets, en/fa), Next.js website (13 public pages) and customer
  dashboard, admin console, shared API client / i18n (English, Persian RTL) / UI packages.
- **Infrastructure:** Dockerfiles (API image FROM scratch), Docker Compose (admin and metrics on
  localhost only), Prometheus rules and Grafana dashboard, Ansible roles for VPN nodes, Terraform
  module, GitHub Actions (Go, web, desktop matrix, Android, security scanning, release checksums).
- **Documentation:** README, ARCHITECTURE, SECURITY (threat model), API, DEPLOYMENT, CONTRIBUTING,
  ROADMAP, TASKS.

### Fixed (found by tests and reviews during development)
- Registration rate limiting shared one bucket per /24; now keyed by full IPv4 / IPv6 /64.
- Refresh-token reuse detection rolled back its own session revocation.
- Multi-hop entry nodes were not re-synced when exit nodes changed.
- Xray 26.10+ `freedom` outbound blocked the loopback WireGuard target; narrowly allowed.
- With "Allow LAN", the engine routed the tunnel resolver (10.64.0.1) outside the tunnel.
- Android client would not have sent `"client":"android"` (serializer defaults); fixed before release.
- Docker: API image no longer depends on gcr.io; website image installs shared packages' dev types
  and the root TypeScript config.

### Security
- Dependency scan: no known vulnerabilities in Go modules, npm packages or Android runtime
  dependencies; informational "unmaintained" advisories for transitive Rust crates (see SECURITY.md).
- Installers and APKs are unsigned; the product has not been independently audited.
