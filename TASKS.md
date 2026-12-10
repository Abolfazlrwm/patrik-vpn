# Tasks and verification status

_Last updated: 2026-12-10, session 3 (desktop update chain source audit). Statuses follow the
project's Definition of Done: **verified** = implemented, integrated and tested here with the
results below, and the place of verification is named. Nothing is marked verified on the basis of
code review alone._

## Status by feature

### Complete and verified
| Feature | Evidence (where) |
| --- | --- |
| Accounts: registration, e-mail verification, login, logout, refresh rotation + reuse detection, lockout, sessions | Go integration tests (real PostgreSQL/Redis); local staging journey with real SMTP over STARTTLS to Mailpit |
| MFA (TOTP + recovery codes) | `TestMFAEnrollmentAndLogin`; staging journey (password-only login refused, TOTP accepted, still enforced after restore) |
| Authorization: RBAC (5 roles) on every route, cross-user (IDOR) protection | `TestAuthorizationMatrix` (88 operations × 7 principals), `TestCrossUserAccessIsRefused`, `TestAdminRBACAndAudit` |
| Request hardening: body limits, strict JSON, Content-Type, rate limiting, lockout | `TestHostileRequestBodies`, `TestRegistrationIsRateLimitedPerClient`, `TestAuthLifecycle`; fuzzing of the decoder (60 s) |
| Devices, plan limits, configuration issuance (incl. concurrent issuance), node enrollment/peers/heartbeat | `TestDevicesConfigsAndNodes`, `TestConcurrentConfigIssuance`, `TestAdminNodeUpdate` |
| Node peer notifications across API replicas (Redis pub/sub) | `TestPeerNotificationsFanOutAcrossReplicas`: replica B woke 0.6 s after a change on replica A; without Redis only at the 8 s timeout |
| Subscriptions (sandbox provider), support tickets, account export/deletion | integration tests (see results) |
| Real WireGuard tunnel through API + node agent, failover, multi-hop, VLESS | backend/e2e (userspace) + Linux lab (kernel WireGuard nodes) |
| **Linux platform layer** (TUN, policy routing, nftables kill switch, resolv.conf DNS, IPv6 leak blocking, fail-over, crash recovery, cleanup) | `tests/linuxlab` 8/8 — **Linux containers on Docker Desktop's WSL2 kernel 6.18**, not an Ubuntu/Fedora desktop host (no systemd-resolved/NetworkManager) |
| Local staging journey (register → e-mail → MFA → device → config → tunnel + DNS → disconnect → revoke → node drops peer) and backup/restore drill | `TestLocalStagingJourney` 7/7 (local staging in containers, not a deployment) |
| OpenVPN library integration (sanitising, lifecycle, status, reconnection, error causes) | `tests/openvpnlab` 6/6 against a real OpenVPN 2.6.23 server in a container |
| MSI contains service installation/control rows | MSI tables read with `scripts/inspect-msi.ps1 -Require` (ServiceInstall/ServiceControl Event 163/MsiServiceConfig SID unrestricted); not installed here |
| Desktop updater verifier, session-2 client fixture only | 5 Rust tests with throwaway keys against the real tauri-plugin-updater: genuine accepted; tampered, foreign-key, replayed-older and unversioned rejected |
| Website + dashboards build, nonce CSP, fa RTL; API image + Compose | session 1 evidence (unchanged code paths) |
| OpenAPI covers every route | `TestOpenAPICoversEveryRoute` |
| Android app basic VPN journey | `TestAndroidEmulator` 5/5 — **Android 15 emulator (x86_64, WHPX)**, not a physical device |

### Implemented but not fully verified

| Own-server mode with Cloudflare WARP (session 5) | Opt-in live test `TestImportedProfileLiveEndpoint` (PATRIK_LIVE_PROFILE). **PASS on a GitHub-hosted runner** with a throwaway WARP device: handshake 495 ms, DNS through the tunnel, IPv6 carried in the tunnel (userspace netstack mode). **FAIL from the development machine in Iran:** no handshake on 8 endpoint/port combinations while generic UDP (STUN) works — WireGuard to WARP is filtered on that network. |

| GitHub Actions CI (session 5, run 48566222269 on `08f52ce`) | **Green on GitHub-hosted runners:** Go (backend + networking incl. DB integration), web/admin/packages, Android (build, unit tests, lint), Desktop Windows (Rust tests, NSIS + MSI, MSI service-table check), Desktop Linux (AppImage/DEB), Linux privileged lab, static analysis + govulncheck + gitleaks. macOS desktop: not run — hosted macOS runners never picked up the job (twice); now on tags/manual/weekly. |

| One-command WireGuard server (`patrik-wg.sh`) — session 5 | Container test 15/15 (`.logs/session5-patrik-wg-test.log`): ubuntu:24.04 apt install, handshake, in-tunnel ping, NAT egress, importer accepts file, revocation. Not run on a real VPS; systemd start path not exercised. |
| Website on Vercel — session 5 | No-API mode implemented + proxy test; **blocked**: supplied Vercel key returns 403 for project/deployment creation. |

| Desktop own-server mode (import WireGuard `.conf`, no account) — session 5 | Verified on the build machine: parser tests + 40 s fuzz (3.59 M inputs); daemon import → connect with a **real WireGuard handshake incl. PresharedKey** against a userspace server (netstack, not the system-wide Wintun path); wrong PSK never Connected; keys absent from API and DPAPI-sealed on Windows; cached endpoint fallback; installers rebuilt and the built app launches to the sign-in screen with the new option (`.logs/session5-app-launch.png`). **Not verified:** installed service + Wintun/WFP on this host (elevated script not run), real external server. |
| Feature | What is missing |
| --- | --- |
| Desktop update chain after session 3 | Strict client policy + local/CI signed-bundle gate implemented. Session 5: all 9 updater/lib Rust tests run and pass (`.logs/session5-cargo-test.log`; CLI fixture fixed: empty key password made the Tauri CLI prompt). No signed bundle or install run yet. |
| Windows tunnel (Wintun), WFP kill switch, DNS, service install | Needs an elevated session: run `scripts/verify-windows-elevated.ps1` (written and compiled, **not run**) |
| macOS utun, pf kill switch | Needs a macOS host/CI runner |
| Android VPN runtime beyond the basic journey | Verified on an Android 15 emulator: install, sign-in, connect (node handshake), in-tunnel ping + DNS, disconnect. Not yet: failover, airplane mode, process death, permission revocation, reboot restore, expired subscription |
| Desktop app UI with the real daemon service | Covered only by the elevated script (not run) |
| Stripe live mode, real SMTP provider | No credentials (STARTTLS SMTP verified against Mailpit) |
| Ansible roles, Terraform module | Not applied (no servers/cloud credentials) |
| Prometheus/Grafana provisioning, admin console image | Not started/built in CONSTRAINED Docker mode |

### Partially implemented
| Feature | State |
| --- | --- |
| OpenVPN | Library-level only: not wired into the daemon API or the desktop/Android UI (session 1 overstated this) |
| Split tunnelling | Address-based on desktop, per-app on Android; desktop per-app not implemented |
| Android protocol support | WireGuard/UDP only; VLESS and multi-hop are desktop-only |
| Windows kill switch | Cannot be combined with Allow-LAN or VLESS (refused explicitly); WFP filters live in a dynamic session, so a daemon crash opens a short window until the service restarts (restart now immediate) |
| Desktop packaging | NSIS + MSI built (unsigned); DMG/AppImage/DEB need their CI runners |

### Blocked by external dependency
| Item | Needs |
| --- | --- |
| Code signing / notarisation, production update key | Authenticode certificate, Apple Developer ID, Android upload key, updater key (docs/RELEASING.md) |
| Production deployment | Domains, TLS, servers, SMTP, Stripe account |
| govulncheck locally | vuln.go.dev returns 403 from this network (runs in CI) |
| gosec locally | `go install` blocked (proxy 403 for google.golang.org/api); the official v2.30.0 binary ran > 60 min CPU-bound on this laptop and was stopped; runs in CI (report-only) |
| Independent security audit / pen test | Third party |

### Not implemented
- iOS client; desktop per-app split tunnelling (Windows needs a WFP callout driver); in-app purchases.

## Test results (session 2, 2026-12-10, Windows 11 laptop, Go 1.26, Node 24, Rust stable, JDK 21)

| Suite | Command | Result |
| --- | --- | --- |
| Go unit + integration + E2E | `go test ./... -count=1` (`PATRIK_REQUIRE_INTEGRATION=1`) | **71 tests, 15 packages, 0 failed, 0 skipped** (log `.cache/logs/s2-go-full.json`) |
| Go static analysis | `go vet ./...`, `staticcheck ./...` | clean |
| Linux lab | `go test -tags linuxlab -run TestLinuxPlatformLab ./tests/linuxlab` | 8/8 PASS (docs/verification/linux-platform-lab.md) |
| Local staging journey | `go test -tags linuxlab -run TestLocalStagingJourney ./tests/linuxlab` | 7/7 PASS |
| OpenVPN lab | `go test -tags openvpnlab ./tests/openvpnlab` | 6/6 PASS (docs/verification/openvpn-lab.md) |
| Authorization/abuse/fan-out | `go test -run 'TestAuthorizationMatrix|TestCrossUserAccessIsRefused|TestHostileRequestBodies|TestAdminNodeUpdate|TestPeerNotificationsFanOutAcrossReplicas|TestConcurrentConfigIssuance' ./backend/internal/app` | all PASS |
| Fuzzing (60 s each) | `go test -fuzz` on FuzzSanitizeProfile, FuzzManagementLines, FuzzTunnelConfig, FuzzResolve, FuzzParseUpstream, FuzzDecodeJSON | 2 defects found and fixed, then all 6 ran 60 s clean (log `.cache/logs/s2-fuzz*.txt`) |
| Rust (desktop shell) | `cargo test` | 6 passed (5 updater tests + path allow-list) |
| Android JVM + Lint | `gradlew testDebugUnitTest lintDebug` | 19 tests pass; Lint 0 errors, 1 warning (OldTargetApi) |
| TypeScript | `pnpm -r typecheck`, `pnpm -r test` | 6 packages type-check; 17 tests pass |
| MSI inspection | `scripts/inspect-msi.ps1 -Require` | PASS |
| Secret scan | gitleaks v8.24.3, full history (12 commits) | no leaks |
| Load test | `scripts/perf-api.ps1` (k6 2.4.0) | docs/PERFORMANCE.md |
| Android emulator | `scripts/android-lab.ps1` (Android 15 x86_64, WHPX) | **5/5 PASS** after 2 fixes (docs/verification/android-emulator.md) |

## Known issues
- Windows: WFP kill-switch filters end with the daemon process (dynamic session); measured only by
  the elevated script once it is run.
- Android `targetSdk` is 36 (latest 37). Android has no app-level kill switch.
- Updater: standalone signing without `--app-version` is unsuitable. The source now refuses unversioned updates unconditionally. Verify the CLI fixture and actual bundle sidecars before distribution (docs/RELEASING.md).
- Configuration requests are serialised per node (row lock) — fine at the measured load; revisit for
  very large nodes.

## Next steps
1. Free C: first. After confirming cache/temp placement and job-specific headroom, run the focused updater regressions (docs/RELEASING.md). The Windows host lab remains a separate operator task; no elevated log found in session 3.
2. Move Docker Desktop's disk image to D: (FULL Docker mode) and rerun the labs in CI (`linux-lab` job).
3. Create the release/updater keys and signing certificates (docs/RELEASING.md), then tag a release.
4. Wire OpenVPN into the daemon API and UI if it remains a product requirement.
5. Commission an independent security review.
