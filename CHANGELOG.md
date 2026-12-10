# Changelog

All notable changes are documented here. The project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] — 2026-12-10 (pre-release, not published)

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
