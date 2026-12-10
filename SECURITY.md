# Security

PATRIK VPN treats security as a product requirement. This document describes the threat model, the
controls that exist in the code, how keys are managed, what has actually been tested, and the
limitations that remain. **The project has not been independently audited.** Nothing here should be
read as a claim of certification or audit.

## Reporting a vulnerability

Please report vulnerabilities privately to the maintainers (security contact to be published with
the first public release; until then use a private GitHub security advisory on the repository).
Include reproduction steps and affected versions. Do not test against other users' accounts or
production infrastructure. We aim to acknowledge reports within 3 business days.

## Assets

| Asset | Where it lives | Protection |
| --- | --- | --- |
| User passwords | Never stored | Argon2id hashes (memory-hard parameters, automatic rehash on parameter upgrade) |
| Access / refresh tokens | Client memory / OS keychain / Android Keystore; server stores refresh-token hashes | Short-lived JWT; single-use refresh tokens with reuse detection |
| TOTP secrets, recovery codes | PostgreSQL | Secrets AES-256-GCM encrypted (keyring); recovery codes hashed |
| WireGuard device private keys | The device only | Windows DPAPI (daemon), Android Keystore-sealed storage; only public keys reach the API |
| Node credentials | Node host; hash in PostgreSQL | One-time enrollment tokens, hashed credentials, systemd `LoadCredential` |
| Traffic contents | Encrypted in WireGuard between client and node | No inspection, no logging of destinations |
| Account metadata (e-mail, plan, devices) | PostgreSQL | Access control, audit log, export and deletion endpoints |
| Connection history | PostgreSQL, **only if the user enables it** | Retention job (default 30 days), deleted when disabled |
| Payment data | Payment provider only | No card data handled; webhooks verified (Stripe signature) |

## Trust boundaries and attack surfaces

1. **Public internet → API / website** (all unauthenticated endpoints, webhooks).
2. **Authenticated customer → API** (horizontal privilege escalation, abuse of limits).
3. **Staff → admin API** (insider risk, stolen staff session).
4. **VPN node → API** (compromised node).
5. **Client device** (desktop UI ↔ privileged daemon, local malware, other local users; Android app sandbox).
6. **Network path** (hostile Wi-Fi/ISP: interception, DNS hijacking, blocking, traffic analysis).
7. **Supply chain** (Go/npm/Cargo/Maven dependencies, Xray and Wintun binaries, CI).

## Threats and mitigations

| Threat | Mitigation in code | Residual risk |
| --- | --- | --- |
| Credential stuffing / brute force | Per-IP (IPv4, IPv6 /64) and per-route GCRA limits in Redis, account lockout with `Retry-After`, timing-equalised unknown-account login | Distributed low-rate attacks; add CAPTCHA/WAF in production |
| Account enumeration | Uniform errors for login, password reset always 202 | Registration reveals `email_taken` (standard trade-off) |
| Session theft / replay | Short access-token TTL, refresh rotation with reuse detection (revokes session), session list + revoke, password change revokes others | Stolen device with unlocked session |
| CSRF | Refresh cookie `SameSite=Strict`, `Path=/v1/auth/`, mandatory `X-Patrik-CSRF` header; other endpoints use bearer tokens | — |
| XSS | React escaping, per-request nonce CSP on every page (no `unsafe-inline` scripts), security headers | Third-party script compromise if ever added |
| SQL injection | Parameterised queries only (pgx); no string-built SQL with user input | — |
| Mass assignment / input abuse | Strict JSON decoding (unknown fields rejected, 1 MiB cap), explicit validation per field | — |
| Horizontal access (IDOR) | Ownership checks on every user-scoped resource (`devices`, `configs`, `tickets`, `sessions`); not-found for foreign IDs | — |
| Staff abuse / stolen staff session | RBAC per route (5 roles), MFA required for staff writes and admin sign-in, append-only audit log (DB trigger), admin console bound to localhost by default | Super-admin can grant roles (audited) |
| Device impersonation | Client-supplied device IDs never authenticate; sessions are bound to a device server-side; configs only for the bound device | Malware on the device itself |
| Compromised node | Node only learns peer public keys and allowed IPs; credentials per node, revocable; disabled nodes rejected; no user identities sent to nodes | A node operator can see that traffic exists and its volume (inherent to VPNs) |
| Compromised API host | Secrets via environment / credentials, encrypted TOTP secrets, no client private keys server-side | Full control-plane compromise allows issuing configs/denial of service |
| DNS leaks | DNS forced to the in-tunnel resolver; resolver host routes always kept in the tunnel (bug fixed this release, see below); strict DNS on platforms with a firewall | OS-specific DNS behaviours (Android Private DNS strict mode answers via the chosen provider, still inside the tunnel) |
| IPv6 leaks | `::/0` routed into the tunnel even when the tunnel has no IPv6 | Platforms where IPv6 routes are ignored (none known) |
| Traffic outside the tunnel on failure | Kill switch: Windows WFP, Linux nftables, macOS pf; firewall kept during failover; fail-closed crash recovery in the daemon; Android: system Always-on + "Block connections without VPN" | See limitations |
| Censorship / DPI blocking | Optional VLESS + REALITY / TLS / WebSocket transports (desktop) | Active probing and traffic analysis remain possible; not a guarantee of unblockability |
| Local privilege escalation via daemon | Loopback-only API, random bearer token, Host and Origin header checks, path allow-list in the Tauri bridge, service SID on Windows | Other processes of the same user can read the token file on some platforms |
| Supply chain | Lockfiles (go.sum, pnpm-lock.yaml, Cargo.lock, Android gradle.lockfile), checksum-verified Xray/Wintun downloads, dependency scanning (osv-scanner), minimal dependencies | Compromised upstream release before advisories exist |

## Security controls (summary)

TLS for every external endpoint (terminated at the reverse proxy; HSTS header from the API) ·
Argon2id · TOTP MFA + hashed recovery codes · JWT HS256 with key-id rotation · rotating refresh tokens ·
RBAC · CSRF header + SameSite cookies · nonce CSP · strict input validation · parameterised SQL ·
GCRA rate limiting · security headers · AES-256-GCM keyring for stored secrets · audit logging ·
retention jobs · least-privilege containers (read-only rootfs, dropped capabilities, no-new-privileges) ·
node firewall restrictions (nftables forward/NAT rules) · Xray `freedom` outbound restricted to the
local WireGuard port.

## Key management

| Key | Generation | Rotation |
| --- | --- | --- |
| JWT signing keys (`PATRIK_JWT_KEYS`) | `patrikctl gen-keys` (32+ random bytes) | Add a new `kid`, set `PATRIK_JWT_ACTIVE_KID`, keep the old key until tokens expire (≤ access TTL), then remove |
| Data keys (`PATRIK_DATA_KEYS`) | `patrikctl gen-keys` (exactly 32 bytes) | Add a new key as active; old keys keep decrypting; re-encrypt and remove |
| Device WireGuard keys | On the device (daemon / Android) | User-triggered or automatic per privacy mode (30 / 7 / 1 days); Android persists the new key as "pending" before telling the server |
| Node WireGuard keys | On the node | Re-enroll the node from the admin console |
| Node credentials | Enrollment exchange | Re-enroll (invalidates the old credential) |
| Refresh tokens | Per session | Rotated on every refresh |
| Release signing (Windows Authenticode, Apple notarisation, Android upload key) | Not available in this repository | See DEPLOYMENT.md; never commit keystores or certificates |

## Privacy

No browsing history, DNS queries or destinations are logged or stored. Client IP addresses are
truncated (/24 IPv4, /48 IPv6) in security events. Connection history is opt-in and retained for 30
days by default. Analytics and marketing are opt-in flags. Users can export or delete their data.
Clients send no device model or OS build in their User-Agent (Android sends only the app version).

## Security testing performed

| Check | Result |
| --- | --- |
| Authorization matrix | Every documented operation (88) called as anonymous, customer and each of the 5 staff roles with random IDs: no route reachable without its permission, node routes reject user tokens, no 5xx (`TestAuthorizationMatrix`) — it found `PATCH /v1/admin/nodes/{id}` failing with 500 on every call (fixed) |
| Cross-user access (IDOR) | User B cannot read or change user A's devices, configurations, tickets or sessions by ID; A's data unchanged (`TestCrossUserAccessIsRefused`) |
| Abuse | Oversized (413), malformed, trailing-garbage, unknown-field, wrong-type, deeply nested bodies and form/missing content types (415) refused without server errors; lockout, refresh-token reuse detection and rate limits covered by existing integration tests |
| Fuzzing | 6 Go fuzz targets, 60 s each, after fixes: OpenVPN profile sanitiser and management parser, tunnel configuration, DNS resolver (wire format), DNS upstream parser, JSON request decoder |
| Real-system leak tests | Linux (containers on Docker Desktop's WSL2 kernel): DNS only via the tunnel, IPv6 blocked, kill switch during node outage and after `kill -9` — 0 leaked packets captured on the outer interface. Windows: elevated script written, **not run** |
| Update integrity (session-2 client verifier only) | Signed-update tests with throwaway minisign keys: tampered artefact, foreign key, replayed older release and unversioned signature are rejected |
| Secret scan | gitleaks v8.24.3 over the full git history: no leaks |
| Static analysis | `go vet`, `staticcheck` clean; gosec: see limitations |
| Dependency scan (session 1) | osv-scanner: Go 0 · npm 0 · Android runtime 0 · Cargo 7 informational "unmaintained" advisories (via Tauri) · AGP lint tooling 6 (build machine only) |

Not performed: penetration test, macOS tests, Windows tests with elevation, Android device tests
beyond the emulator run, independent audit.

## Known limitations

- **Fixed in session 2 (security relevant):** the OpenVPN profile sanitiser could be bypassed with
  quoted or escaped option names (`"up"`, `u\p`, `'plugin'`), a leading BOM or an inline tag with
  trailing text — OpenVPN would have executed such directives with the service's privileges. The
  integration is library-only (not reachable from the product UI), so no shipped build was exposed.
  JSON bodies without a Content-Type are now refused (415).
- **Windows kill switch during a daemon crash:** the WFP filters (wireguard-windows firewall) live in
  a dynamic session owned by the daemon process; if the process dies they disappear until the
  service restarts and re-applies them. The restart is now immediate; the remaining window is
  measured by `scripts/verify-windows-elevated.ps1` (not run yet). Use Windows' "always-on"
  protections or keep the service healthy; persistent/boot-time filters are future work.
- **gosec** could not be completed locally (see TASKS.md); it runs in CI in report-only mode until the
  first full triage.

- **Unsigned builds.** Windows installers and Android release artefacts are unsigned; macOS builds
  were not produced on this machine. Session 3 removed the compile-time exception for legacy
  unversioned signatures. The explicit manifest-version check and signed-bundle gate are source
  changes, not a verified release chain. The update signature authenticates the payload and version,
  not the release notes or date. See docs/RELEASING.md for the pending checks.
- **Windows kill switch** cannot be combined with "Allow LAN" or the VLESS transport (the WFP rule
  set from wireguard-windows blocks by interface; the engine refuses the combination instead of
  silently weakening it).
- **Desktop per-app split tunnelling** is not implemented (address-based only); Windows would need a
  WFP callout driver.
- **Android** supports WireGuard over UDP only (no VLESS, no multi-hop). Android has no app-level
  kill switch: without the system "Block connections without VPN" setting, traffic can leave
  unprotected for a moment while switching servers or after a failure.
- **OS platform code:** Linux (iproute2/nftables) verified with root in privileged containers;
  Windows (Wintun/WFP) and macOS (pf/utun) not exercised with administrator/root privileges here.
- **Multi-hop** hides the exit node from the entry node's view of your traffic contents, but the entry
  node sees your IP and the exit node sees destinations — the same model as other multi-hop VPNs.
- Rate limiting and node notifications fall back to in-memory implementations when Redis is not
  configured (single replica only); with Redis both span replicas (verified with two API instances).
- Fixed in this release: the desktop engine excluded the tunnel resolver (10.64.0.1) from the tunnel
  when "Allow LAN" was enabled, sending DNS to the local network. Regression tests cover it.
