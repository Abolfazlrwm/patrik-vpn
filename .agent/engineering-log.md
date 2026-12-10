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

## Session 2 (2026-12-10, 02:43Z → ~08:30Z; ~2 h idle gap 04:25–06:26Z not counted as work)
- Baseline green (Go 53 tests/12 pkgs, vet, staticcheck, TS 17 tests, Rust 1 test).
- P1 Linux lab (privileged containers, kernel WireGuard): 8/8 PASS after 5 fixes (resolv.conf DNS fallback, crash
  leftovers, wg-quick suppress_prefixlength LAN bypass, UUID byte arrays in admin map responses, faster dead-peer
  detection). Commit 3580179.
- P1b OpenVPN lab (real OpenVPN 2.6 server, runtime PKI): 6/6 PASS after 5 fixes (hold release on every restart,
  EXITED state, reconnect counter, certificate-failure cause + fail-fast, bounded writes). Commit a738dfe.
- P1c local staging journey (Mailpit STARTTLS, MFA, real tunnel, revoke → handshake_timeout, pg_dump/pg_restore drill):
  7/7 PASS first run. CI linux-lab job. Commit 6af2fd3.
- P3: MSI WiX service component (ICE102 on WiX failure actions → service sets its own recovery actions), MSI table
  inspection PASS; Tauri updater + 5 Rust tests (tamper/foreign key/replay/unversioned rejected); Tauri CLI 2.13
  `signer sign` writes no version into the trusted comment (verified with a throwaway key) → documented +
  PATRIK_UPDATER_REQUIRE_SIGNED_VERSION switch; idempotent `patrik-daemon install`, NSIS stops service first,
  0 s crash restart; TestWindowsHost + verify-windows-elevated.ps1 (not run: needs elevation).
- P4: authz matrix (88 ops × 7 principals) found PATCH /v1/admin/nodes/{id} 500 on every call (untyped $2 in
  WHERE); bodies without Content-Type accepted → 415 now; IDOR + hostile body tests pass; Redis fan-out between two
  replicas 0.6 s vs 8 s timeout without Redis. Fuzz (60 s each, 6 targets): OpenVPN sanitizer bypass via quoted/
  escaped directive names (security), ParseUpstream accepted malformed addresses — both fixed. gitleaks (history):
  no leaks. gosec: go install blocked (proxy 403 for google.golang.org/api); release binary v2.30.0 (checksum ok) ran
  > 60 min CPU-bound on this machine and was stopped; added to CI (report-only). Commit 19ffb34.
- P5: k6 2.4.0. Run 1 exposed a script bug (agents mapped by global VU id → 2 nodes offline → 503); run 3 numbers in
  docs/PERFORMANCE.md; found config re-request bumping the node peer version (1.45 s p50 for unchanged config) →
  fixed in ensureConfig.
- P2: emulator 36.x + android-35 x86_64 image on D:, WHPX usable; AVD patrik35; debug APK for 10.0.2.2:18480;
  TestAndroidEmulator (uiautomator-driven) — see TASKS.md for the result.

## Session 3 — 2026-12-10, source-only updater audit (start 10:57:21Z)
- Clean `main`/`82433b2`; `Get-PSDrive C,D`: 2.037 / 43.870 GiB free. Checked the elevated script's actual output paths; no transcript or companion Windows evidence. No claim about leak/crash, DNS restore or residual filters. Did not run the script or disturb the machine to make room.
- Traced Settings → native `update_install` → fresh plugin `check` → `download_and_install` → `download` → `verify_signature` → `install_inner` (registry source 2.14.1). The package public key verifies the bytes **and** trusted comment before semver comparison. The previous compile-time opt-out accepted missing signed versions; the plugin also accepts `name` as a `version` alias. Client source now requires an explicit version and has no signed-version opt-out. The availability check is not cryptographic verification of notes or the entire manifest.
- Local PowerShell and CI both used `tauri build` + `createUpdaterArtifacts`; the session-2 standalone `signer sign` check omitted `--app-version`. The installed CLI package changelog (2.12.0 entry in pinned 2.13.0) documents auto-versioning for bundling, explicit version for standalone signing. That is not evidence a signed bundle was generated here. CI previously retained macOS signatures but not the updater archive itself. Signed build paths now provide public config, require pinned-plugin verification of expected payload/sidecar pairs against the package version, and CI retains the corresponding archive. No product artefact changed.
- Earlier evidence read: `.cache/logs/s2-cargo-test-updater.txt`, session-2 `cargo test`, 6 passed (5 updater fixture cases), 0 failed/ignored. New cases: CLI-signed fixture, missing explicit offer version (including alias), edited trusted comment. **Written, not run.** No session-3 Cargo/CLI signer/build/test run, keys, install or release; C: remained in emergency mode. The new packaging gate and updated tests are not release evidence.
- Current edits and continuation command: see `docs/RELEASING.md`, `TASKS.md`, `.agent/mission-state.md` and `.agent/next-actions.md`. Source-only QA log: `.cache/logs/s3-updater-source-check.txt` (not a runtime test).
