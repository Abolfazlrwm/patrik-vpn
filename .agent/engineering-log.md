# Engineering Log

## 2026-12-09/10 — Session 1
- 21:26Z Inspected working folder: empty (fresh project, nothing to preserve).
- Toolchain inventory (see mission-state.md). Docker daemon was stopped → started Docker Desktop.
- Probe: wireguard-go `tun/netstack` builds and runs under Go 1.26.1 → in-process real WireGuard tunnel tests feasible.
- Backend control plane written (auth/MFA/devices/VPN/nodes/billing/support/admin/workers). `go build`, `go vet` clean.
- Integration tests against real PostgreSQL 17 + Redis 7 containers (`patrik-test-pg` :55432, `patrik-test-redis` :56379).
  - Bug found by tests: registration rate limiter shared one bucket per /24 → changed limiter identity to full IPv4 / IPv6 /64;
    tests now simulate distinct clients through a trusted proxy and a dedicated test proves throttling.
- Bug found in review: refresh-token reuse detection rolled back its own revocation (sentinel error inside the tx) → revocation now
  committed in a separate statement. Covered by TestAuthLifecycle.
- Networking: engine, WireGuard wrapper, DNS (UDP/TCP/DoT/DoH + resolver), transports, Xray config builders, multi-hop bind, node agent.
- E2E (real WireGuard through API + node agent + engine, netstack):
  - TestRealTunnelLifecycle, TestFailoverToSecondServer, TestMultihopDoubleTunnel, TestVLESSObfuscatedTransport — all PASS.
  - Bug: exit-node additions did not re-sync multi-hop entry nodes' relay lists → BumpEntryNodes on enroll/update/delete/re-enroll.
  - Bug: Xray >= 26.10.21 `freedom` blocks loopback targets by default ("blocked by a finalrule") → added a narrowly scoped
    `finalRules` allow for UDP 127.0.0.1:<wg port>. Root cause found with a new TestVLESSUDPRoundTrip (real xray, debug logs).
- Incident: C: drive filled (0.01 GB free) by Go build cache growth. Removed only cache files created this session (1.82 GB),
  added scripts/devenv.ps1 to keep GOCACHE/TEMP/pnpm/cargo/gradle caches under .cache on D:. Windows Firewall prompt appeared
  for the e2e test binary; tests now bind loopback only (wireguard.AddrBind).
