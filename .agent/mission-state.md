# PATRIK VPN — Mission State

Mission start (observed): 2026-12-09T21:26Z (local machine clock)
Agent session: 1

## Environment (verified 2026-12-09)
- Windows 11 Pro x64, i5-1235U, 15.7 GB RAM, ~84 GB free on D:
- Go 1.26.1, Node 24.16, npm 12.0.2, pnpm 11.24, Rust 1.100.1 (MSVC) + VS 2022, WebView2 158
- Git 2.56, Docker Desktop 29.6.2 (started by agent, running), Python 3.13
- NOT installed: JDK, Android SDK, Gradle, WireGuard tools, OpenVPN, Xray, Terraform, Ansible
- Shell is NOT elevated → OS-level TUN/routing/firewall changes are not performed on this PC.

## Current phase
Phase 1 — foundation & backend (see TASKS.md for the live task board)

## Key decisions
- Single Go module at repo root (`github.com/patrikvpn/patrik-vpn`) for backend + networking + daemon + node agent.
- Real tunnel verification uses official wireguard-go + gVisor netstack in userspace (no admin needed).
- Pull-model node agents (long-poll) — nodes expose no inbound management port.
- WireGuard private keys are generated on the client device and never leave it.
