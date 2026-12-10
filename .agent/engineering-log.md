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
- Platforms: Windows (Wintun + winipcfg + WFP firewall via wireguard-windows, service SID required), Linux (iproute2 policy
  routing fwmark 0xca6c/table 51820, resolvectl, nftables), macOS (utun, route, networksetup, pf anchor). Pure rule renderers
  (NftRuleset, PfRules) unit-tested; OS-level application not executed here (non-elevated shell, Windows host only).
- Desktop daemon (localhost API 127.0.0.1:47823 with token + Host/Origin checks, DPAPI keystore, fail-closed crash recovery),
  OpenVPN profile sanitizer + management protocol. Daemon API test passes.
- Web (Next.js 16) public site + customer dashboard; admin console; shared api-client/i18n/ui packages. Built and verified live:
  per-request nonce CSP on every script, fa RTL, cookie refresh + CSRF header, SSR pricing/status.
- Desktop (Tauri 2): NSIS + MSI bundles built (unsigned). NSIS hook installs the daemon service; MSI does not.
- Infra: Dockerfiles, compose (admin bound to 127.0.0.1), Prometheus/Grafana, Ansible roles, Terraform module, CI workflow.

## 2026-12-10 — Session 2 (after context compaction; repository re-inspected first)
- 23:50Z Android toolchain (MS OpenJDK 21, cmdline-tools, Gradle 9.9.3) under .toolchains; SDK platforms 36/37.0/37.1.
  Android SDK licences accepted via sdkmanager (standard click-through) — noted for the user.
- Inspected the WireGuard tunnel AAR (javap) before coding: GoBackend now exposes isAlwaysOn()/isLockdownEnabled(),
  Statistics.PeerStats is a record, library manifest declares GoBackend$VpnService. Used these exact APIs.
- BUG (desktop engine, found while porting routing to Android): with "Allow LAN", networking/engine.Routes excluded
  10.0.0.0/8, which contains the tunnel resolver 10.64.0.1 → DNS to the physical network (leak / failed probe).
  Fix: always add host routes for tunnel DNS + health-probe IP after subtraction (all split modes); regression test added.
- Android client written (Kotlin, Compose M3, GoBackend): Keystore AES-GCM secret store, single-flight token refresh,
  device binding/repair, key rotation with crash-safe pending key, 3-candidate plan cached for lockdown failover,
  CONNECTED only after handshake + in-tunnel DNS answer, supervision (handshake age, idle DNS probes, network hand-over),
  bounded backoff, revocation detection, FGS (specialUse) + notification, QS tile, boot/always-on restore, per-app split,
  en/fa strings (RTL), diagnostics without secrets.
- BUG caught before shipping: kotlinx.serialization does not encode default values by default → `"client":"android"`
  would not have been sent (server would treat sessions as web, no device binding). Fixed with encodeDefaults=true in a
  shared ApiClient.defaultJson(); unit test asserts the field is sent.
- Build issues: AndroidX/Compose 2026.12 require compileSdk 37.1 (checkAarMetadata) → AGP 9 `compileSdk { release(37) {
  minorApiLevel = 1 } }`. Deprecated PasswordVisualTransformation → OutlinedSecureTextField.
- Results: 19/19 Android JVM unit tests pass; debug APK, release APK (unsigned, R8) and AAB built.
- OpenAPI 3.1 written for all 88 operations; validated with openapi-spec-validator 0.7.2; new Go tests enforce that every
  registered mux route is documented (AST scan) and every $ref resolves.
- Security tooling: staticcheck (2 findings fixed/justified: unused test field; ST1018 disabled for Persian ZWNJ), go vet
  clean. govulncheck blocked (vuln.go.dev 403 from this network) → osv-scanner v2.7.1 (SHA-256 verified):
  Go 0, pnpm 0, Cargo 7 informational "unmaintained" (chrono, zbus_names, zvariant[_derive]; transitive via Tauri),
  Android: Gradle dependency locking added; runtime/compile classpaths 0 findings; 6 advisories only in AGP's
  androidLintTool classpath (build machine only).
- Docker verification (01:05–01:45Z): API image FROM gcr.io/distroless failed (gcr.io 403 from this network) → switched
  runtime images to FROM scratch (+CA bundle, -tags timetzdata, UID 65532). Compose up: migrations, health, registration,
  device, strict JSON, RBAC, metrics OK. Web image: found 2 real Dockerfile bugs (missing tsconfig.base.json; filtered pnpm
  install skipped packages' devDependencies → React types missing). Reproduced natively in an isolated copy, fixed with
  `--filter "./packages/*"`, rebuilt: locale redirect, nonce CSP on all scripts, RTL OK.
- INCIDENT: C: (system drive) hit 0 bytes during the first web image build: Docker's docker_data.vhdx lives on C: and grew
  (+0.46 GB) while other processes and the system-managed pagefile (24 GB allocated) consumed the rest. Docker's VM FS went
  read-only. Actions: removed only my artefacts (Go modules downloaded this mission 0.12 GB, smoke containers/volumes/images,
  WSL crash dump 440 MB created by my Docker restart), stopped my Gradle/Kotlin daemons, restarted Docker Desktop
  (CLI restart hung; `docker desktop stop --force` + `start` worked). GOMODCACHE/PIP cache now redirected to D: by devenv.ps1.
  No further Docker builds this session. User must be told: move Docker's disk image to D: and/or free C:.
