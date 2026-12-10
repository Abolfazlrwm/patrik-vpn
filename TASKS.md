# Tasks and verification status

_Last updated: 2026-12-10 (0.1.0 pre-release). Statuses follow the project's Definition of Done:
**Verified** = implemented, integrated, tested here with the results below. Nothing is marked
verified on the basis of code review alone._

## Status by feature

### Complete and verified
| Feature | Evidence |
| --- | --- |
| Accounts: registration, login, logout, refresh rotation + reuse detection, lockout, sessions | `TestAuthLifecycle`, `TestPasswordResetRevokesSessions` (real PostgreSQL/Redis) |
| MFA (TOTP + recovery codes) | `TestMFAEnrollmentAndLogin`, RFC 6238 vectors, replay window tests |
| Browser cookie refresh requires CSRF header | `TestWebCookieRefreshRequiresCSRFHeader`, web build checked live |
| Rate limiting per client (IPv4 / IPv6 /64), 429 + Retry-After | `TestRegistrationIsRateLimitedPerClient`, limiter unit tests (memory + Redis) |
| Devices, plan limits, configuration issuance, node enrollment/peers/heartbeat | `TestDevicesConfigsAndNodes` |
| Admin RBAC and append-only audit log | `TestAdminRBACAndAudit` |
| Subscriptions (sandbox provider), upgrades/downgrades/cancel/resume | `TestBillingSandboxLifecycle`; Stripe signature verification unit tests |
| Support tickets (customer + staff, internal notes) | `TestSupportTickets` |
| Account export and deletion | `TestAccountDeletionAndExport` |
| Real WireGuard tunnel through API + node agent, DNS through the tunnel resolver | `TestRealTunnelLifecycle` (backend/e2e) |
| Automatic failover to a second server | `TestFailoverToSecondServer` |
| Multi-hop (two nested WireGuard tunnels) | `TestMultihopDoubleTunnel` |
| WireGuard over VLESS (Xray) | `TestVLESSObfuscatedTransport`, `TestVLESSUDPRoundTrip`, configs validated by the real Xray binary |
| Route computation: IPv6 leak routes, LAN exclusion, resolver kept in tunnel, split include/exclude | `TestRoutesIPv6LeakProtectionAndLAN` (Go), `TunnelPlannerTest` (Android) |
| DNS clients (DoT, DoH) | `TestDNSOverTLSAndHTTPS` |
| OpenVPN profile sanitising and management protocol | `networking/openvpn` tests |
| Desktop daemon local API (token, Host/Origin checks) | `TestDaemonAPI` |
| OpenAPI document covers every route | `TestOpenAPICoversEveryRoute`, openapi-spec-validator 0.7.2 |
| Website + customer dashboard, admin console builds; nonce CSP; fa RTL | `next build` (native and Docker image), live checks of redirects, CSP nonces, RTL |
| Shared TS packages (API client refresh logic, i18n) | vitest: api-client 6, i18n 4, web 3, admin 1, desktop 3 |
| API container image + Compose stack | `docker compose build/up`: migrations, health, registration, device, RBAC, metrics |
| Android build artefacts | debug APK, release APK (unsigned, R8), AAB; 19 JVM unit tests; Lint clean except target-API notice |
| Desktop installers (Windows) | NSIS and MSI bundles built (unsigned); Rust unit test passes |

### Implemented but not fully verified
| Feature | What is missing |
| --- | --- |
| Windows tunnel (Wintun), WFP kill switch, DNS | Needs an elevated Windows session; rule rendering is unit-tested only |
| Linux policy routing, nftables kill switch, resolvectl | Needs root on Linux; rules unit-tested (`TestFirewallRuleRendering`) |
| macOS utun, pf kill switch, networksetup | Needs macOS host; pf rules unit-tested |
| Android VPN runtime (consent, connect, failover, lockdown, reboot, hand-over) | No device/emulator in this environment; logic unit-tested |
| Desktop app end-to-end with the daemon installed as a service | Installer built; service install not run (requires admin) |
| Stripe live mode, SMTP delivery | No credentials; adapters and signature checks unit-tested |
| OpenVPN connection via the external client | Profile/management code tested; no OpenVPN server available |
| Kernel-mode node agent (wgctrl) | Userspace node backend verified in E2E; kernel mode needs a Linux host |
| Ansible roles, Terraform module | Not applied (no servers/cloud credentials) |
| Admin console Docker image | Same Dockerfile as the verified website image (`APP=admin`); not built separately |
| Prometheus/Grafana provisioning | Config files written; monitoring profile not started |

### Partially implemented
| Feature | State |
| --- | --- |
| Split tunnelling | Address-based on desktop, per-app on Android; desktop per-app not implemented |
| Android protocol support | WireGuard/UDP only; VLESS and multi-hop are desktop-only |
| Windows kill switch | Cannot be combined with Allow-LAN or VLESS (refused explicitly) |
| Desktop packaging | NSIS registers the daemon service; MSI does not; DMG/AppImage/DEB require their CI runners |

### Blocked by external dependency
| Item | Needs |
| --- | --- |
| Code signing / notarisation | Authenticode certificate, Apple Developer ID, Android upload key |
| Signed update verification (Tauri updater) | Release signing key and update host |
| Production deployment | Domains, TLS, servers, SMTP, Stripe account |
| govulncheck locally | vuln.go.dev returns 403 from this network (runs in CI instead) |
| Independent security audit / pen test | Third party |

### Not implemented
- iOS client.
- Desktop per-app split tunnelling (Windows needs a WFP callout driver).
- In-app purchases (subscriptions are managed on the website).

## Test results (2026-12-10, this machine: Windows 11, Go 1.26.1, Node 24, JDK 21)

| Suite | Command | Result |
| --- | --- | --- |
| Go (unit + integration + E2E) | `go test ./... -count=1` with `PATRIK_REQUIRE_INTEGRATION=1` | **53 tests, 12 packages, 0 failed, 0 skipped** (E2E 37 s) |
| Go static analysis | `go vet ./...`, `staticcheck ./...` | clean |
| TypeScript | `pnpm -r typecheck`, `pnpm -r test` | 6 packages type-check; 17 tests pass |
| Android | `gradlew testDebugUnitTest lintDebug assembleDebug assembleRelease bundleRelease` | 19 tests pass; Lint 0 errors, 1 warning (OldTargetApi); APK/AAB built |
| Rust (desktop shell) | `cargo test` | 1 test passes (daemon path allow-list) |
| OpenAPI | openapi-spec-validator 0.7.2 | valid, 88 operations, unique operationIds |
| Dependency scan | osv-scanner 2.7.1 | Go 0 · npm 0 · Android runtime 0 · Cargo 7 informational (unmaintained) · AGP lint tool 6 (build-time only) |
| Secret scan | regex scan of all tracked files | no credentials; only test fixtures (public WireGuard key, zero test key, CI-only DB password) |
| Docker | `docker compose build api web`, smoke tests | API and website images run and answer correctly (details in DEPLOYMENT.md) |

Performance: no load or throughput benchmarks were run; no performance numbers are claimed.

## Known issues
- Android `targetSdk` is 36 (latest is 37); raise after testing on Android 17.
- Next.js standalone output depends on the monorepo root being the build context (Dockerfile does this).
- Several node long-poll replicas: a change made on another API replica can take up to the poll
  timeout (≤ 25 s) to reach a node (in-process broker).
- `chrono`, `zbus_names`, `zvariant*` crates (via Tauri) are flagged unmaintained upstream.

## Next steps
1. Run the desktop app with the daemon service on Windows (admin) and perform leak/kill-switch tests;
   repeat on Linux and macOS CI runners with privileges.
2. Run the Android app on an emulator/device against a staging API and node (checklist in ROADMAP.md).
3. Obtain signing credentials; add the Tauri updater with signature verification.
4. Stand up staging (Terraform + Ansible), configure SMTP and Stripe test mode, run a restore drill.
5. Commission an independent security review.
