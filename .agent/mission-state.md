# Mission State — PATRIK VPN

_Last checkpoint: 2026-12-10 ~00:55Z (mission start 2026-12-09 21:26Z; ~3.5 h wall-clock elapsed)._

## Phase
Hour 6–9 equivalent: Android client built and unit-tested; OpenAPI completed; security scanning in progress;
documentation and Docker verification next.

## Verified so far (evidence in engineering-log.md)
- Backend: unit + integration tests (real PostgreSQL 17 / Redis 7 containers) pass; `go vet`, `staticcheck` clean.
- Networking: unit tests incl. real Xray binary; E2E real WireGuard tunnels through API + node agent:
  lifecycle, failover, multi-hop, VLESS — PASS.
- OpenAPI 3.1 spec (88 operations) validates with openapi-spec-validator; Go test enforces route coverage both ways.
- Web + admin (Next.js) built and checked live; desktop (Tauri) NSIS + MSI built (unsigned).
- Android: debug APK, release APK (unsigned, R8) and AAB built; 19 JVM unit tests pass (CIDR, routes, DNS probe, API client).
- Dependency scan (osv-scanner via api.osv.dev; vuln.go.dev is 403 from this network):
  Go 0, npm 0, Cargo 7 "unmaintained" informational (transitive via Tauri), Android runtime 0
  (6 advisories only in AGP's `androidLintTool` build-time classpath).

## Implemented, not verified on real OS/devices
Windows/Linux/macOS tunnel + kill switch platforms, Android on a device/emulator, Stripe live, OpenVPN live,
Ansible/Terraform apply.

## Known limitations
Android: WireGuard/UDP only (no VLESS/multi-hop); kill switch = Android Always-on + lockdown (status shown).
Windows: kill switch cannot combine with Allow-LAN/VLESS; desktop per-app split tunnel not implemented; MSI lacks
service registration (NSIS does it). All installers unsigned.

## Environment notes
C: nearly full — always `. .\scripts\devenv.ps1` (+ `. .\scripts\android-env.ps1` for Android).
Test containers: patrik-test-pg :55432, patrik-test-redis :56379 (.env.test). Do not touch other user containers.
