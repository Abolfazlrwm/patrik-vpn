# Architecture

PATRIK VPN separates a **control plane** (accounts, devices, configuration, billing, administration)
from a **data plane** (VPN nodes carrying encrypted traffic). Clients talk to the control plane over
HTTPS and to nodes over WireGuard (optionally wrapped in Xray VLESS). The control plane never sees
client private keys or traffic contents.

```mermaid
flowchart LR
  subgraph Clients
    W[Website + dashboard<br/>Next.js]
    A[Admin console<br/>Next.js]
    D[Desktop app<br/>Tauri UI]
    DD[patrik-daemon<br/>privileged service]
    AN[Android app<br/>Compose + GoBackend]
  end
  subgraph ControlPlane[Control plane]
    API[api<br/>Go REST]
    PG[(PostgreSQL 17)]
    RD[(Redis 7)]
    WK[workers<br/>advisory-locked jobs]
    PR[Prometheus / Grafana]
  end
  subgraph DataPlane[VPN nodes]
    NA[node-agent]
    WG[WireGuard<br/>kernel or userspace]
    XR[Xray VLESS<br/>optional]
    DNS[in-tunnel resolver<br/>DoH upstreams]
  end
  W -- HTTPS, cookie + CSRF --> API
  A -- HTTPS, MFA session --> API
  D -- localhost API + token --> DD
  D -- HTTPS bearer --> API
  AN -- HTTPS bearer --> API
  API --- PG
  API --- RD
  WK --- PG
  PR -. scrape .-> API
  NA -- long-poll peers, heartbeat --> API
  NA --> WG
  NA --> DNS
  DD == WireGuard / VLESS ==> WG
  AN == WireGuard UDP ==> WG
  XR --> WG
```

## Components

| Component | Location | Responsibility |
| --- | --- | --- |
| API | `backend/cmd/api`, `backend/internal/*` | REST API, auth, RBAC, rate limiting, configuration issuance, billing, support, admin |
| Workers | `backend/internal/workers` | Retention cleanup, node offline detection and alerts, idle-peer revocation, subscription expiry; each job holds a PostgreSQL advisory lock so replicas never run it twice |
| Node agent | `backend/cmd/node-agent`, `internal/nodeagent` | Enrolls once, long-polls the desired peer set, applies diffs to WireGuard (Linux kernel via wgctrl or userspace netstack), reports per-peer counters, serves the in-tunnel DNS resolver and health name, relays multi-hop UDP |
| patrikctl | `backend/cmd/patrikctl` | Migrations, first super-admin (password from stdin), key generation |
| Connection engine | `networking/engine` | Protocol-agnostic state machine: validate → plan → open tunnel → verify (handshake + DNS probe) → apply firewall → monitor → failover |
| Platforms | `networking/platform` | Windows (Wintun, winipcfg, WFP), Linux (iproute2 policy routing, resolvectl, nftables), macOS (utun, route, networksetup, pf), userspace netstack (tests) |
| Transports | `networking/transport`, `networking/xray` | Plain UDP, or WireGuard carried through an Xray VLESS stream (REALITY / TLS / WebSocket / gRPC) |
| Multi-hop | `networking/multihop` | Exit tunnel's packets travel inside the entry tunnel (custom `conn.Bind` over the entry netstack); the entry node relays to the exit node |
| Desktop daemon | `networking/daemon`, `networking/cmd/patrik-daemon` | Privileged service owning keys (DPAPI on Windows), tunnels and firewall; localhost API with token and Host/Origin checks; fail-closed crash recovery |
| Desktop app | `apps/desktop` | Unprivileged Tauri UI: sign-in, server list, settings, tray, notifications; refresh token in the OS keychain |
| Android app | `apps/android` | Kotlin/Compose UI, `TunnelController` engine on the official WireGuard `GoBackend`, foreground service, Keystore-sealed secrets |
| Website / dashboard / admin | `apps/web`, `apps/admin`, `packages/*` | SSR pages with per-request nonce CSP; dashboards call the API through same-origin rewrites |

## Data model (PostgreSQL)

Migrations live in `backend/internal/store/migrations` (embedded, versioned, applied by `patrikctl migrate`
or `PATRIK_AUTO_MIGRATE`). Tables: `users`, `user_profiles`, `roles`, `permissions`, `role_permissions`,
`user_roles`, `sessions` (hashed rotating refresh tokens), `email_tokens`, `mfa_recovery_codes`,
`devices`, `plans`, `subscriptions`, `subscription_events`, `payments`, `invoices`, `webhook_events`,
`vpn_protocols`, `vpn_servers`, `vpn_nodes`, `vpn_node_protocols`, `vpn_configurations`,
`peer_counters`, `device_connections`, `traffic_statistics`, `user_usage`, `support_tickets`,
`support_messages`, `notifications`, `security_events`, `audit_logs` (append-only trigger), `alerts`,
`feature_flags`.

Design rules: foreign keys everywhere, partial unique indexes for "active" rows (e.g. one active
device per WireGuard key), IP allocation under a row lock per node, secrets (TOTP secrets, node
private material) encrypted with the AES-GCM keyring (`internal/platform/secretbox`), refresh tokens
and node credentials stored as hashes only, no browsing data or destinations stored anywhere.

## Key flows

### Sign-in and session

1. `POST /v1/auth/login` (+ TOTP when enabled) → short-lived JWT access token (HS256, key id
   rotation) and a rotating refresh token. Browsers get the refresh token only as an HttpOnly,
   SameSite=Strict cookie scoped to `/v1/auth/`, and must send `X-Patrik-CSRF` when refreshing.
2. Each refresh rotates the token; presenting a rotated token revokes the session (reuse detection).
3. Native clients pass their stored `device_id` at sign-in, which binds the session to that device.

### Device registration and configuration

```mermaid
sequenceDiagram
  participant C as Client (desktop daemon / Android)
  participant API
  participant DB as PostgreSQL
  participant N as Node agent
  C->>C: generate WireGuard key pair (private key stays local)
  C->>API: POST /v1/devices {wg_public_key}
  API->>DB: insert device (plan limit checked under user row lock), bind session
  C->>API: POST /v1/vpn/recommend {client latencies}
  API-->>C: ranked servers (latency, load, stability, plan)
  C->>API: POST /v1/vpn/config {device, server} ×3 candidates
  API->>DB: reuse or allocate tunnel IP (row lock), bump node peer_version
  API-->>C: public parameters (peer key, endpoint, addresses, DNS, health probe)
  API-->>N: long-poll returns new peer set
  N->>N: apply peer diff, ack version (peer_ready)
  C->>N: WireGuard handshake
  C->>N: DNS query for health name via in-tunnel resolver
  C->>C: Connected only after handshake + DNS answer
```

### Connection engine (desktop and Android)

`Disconnected → Connecting → Connected ⇄ Reconnecting → Disconnecting → Disconnected`, with `Error`
for terminal failures. The engine:

1. validates the request against platform capabilities (kill switch, strict DNS, split modes);
2. computes routes (`networking/engine.Routes`, ported 1:1 to Android's `TunnelPlanner`): allowed
   IPs minus multicast, minus LAN ranges when LAN access is allowed, minus user exclusions; `::/0`
   added for IPv6 leak blocking; tunnel resolver and probe address always routed into the tunnel;
3. opens the tunnel, waits for a handshake, then resolves the node's health name through the tunnel;
4. applies the firewall/kill switch after the tunnel is up and keeps it during failover;
5. monitors handshake age and probes; on failure it fails over through the pre-issued candidates
   (no API call needed, so failover also works when only the tunnel is allowed).

### Node peer distribution

Nodes authenticate with a credential (`Authorization: Node …`, stored hashed). `GET /v1/node/peers`
is a long poll (≤ 25 s) woken by an in-process broker when `peer_version` changes; the agent
acknowledges applied versions with `since`. Heartbeats report per-peer byte counters which drive
usage accounting and data-limit enforcement (peers over their allowance are removed from the set).

## Networking details

| Topic | Implementation |
| --- | --- |
| WireGuard | wireguard-go (desktop daemon, node userspace mode, Android GoBackend) or the Linux kernel module (nodes, via wgctrl) |
| VLESS | Xray-core client/server configs generated per connection; the server-side `freedom` outbound may only reach UDP `127.0.0.1:<wg port>` |
| DNS | Tunnel resolver on each node (DoH upstreams); clients probe `health.patrik.internal`; desktop supports DoH/DoT clients for diagnostics |
| IPv6 | `::/0` routed into the tunnel even without tunnel IPv6 so traffic is dropped rather than leaked |
| Kill switch | Windows WFP (wireguard-windows firewall), Linux nftables, macOS pf anchor; Android delegates to the system lockdown |
| Split tunnelling | Desktop: CIDR include/exclude. Android: per-app include/exclude via VpnService |
| Multi-hop | Entry node relays exit-tunnel UDP; client shows both hops; failure of either hop fails the chain |

## Security boundaries

| Boundary | Controls |
| --- | --- |
| Internet → API | TLS at the reverse proxy, strict JSON decoding (1 MiB, unknown fields rejected), per-IP/per-account rate limits (GCRA in Redis), security headers, CORS allow-list |
| Browser → API | HttpOnly SameSite=Strict refresh cookie scoped to `/v1/auth/`, CSRF header, nonce-based CSP on all pages |
| Staff → admin API | RBAC permissions per route, MFA required for staff writes, audit log for every change |
| Node → API | One-time enrollment token → hashed node credential; disabled nodes rejected |
| Desktop UI → daemon | Loopback only, random bearer token, Host and Origin checks, path allow-list in the Tauri bridge |
| Device storage | Windows DPAPI (daemon), OS keychain (desktop refresh token), Android Keystore AES-GCM |

The full threat model is in [SECURITY.md](SECURITY.md).

## Technology decisions

- **Go for the control plane, node agent, engine and daemon** — one language for everything that
  touches WireGuard (wireguard-go, wgctrl, netstack) and a single module for shared types.
- **net/http ServeMux with method patterns** instead of a framework; pgx for PostgreSQL; slog logging.
- **Next.js 16** for SSR pages with nonce CSP; **Tauri 2** for a small desktop footprint with a Rust
  bridge; **Jetpack Compose** with the **official WireGuard Android library** rather than a custom JNI build.
- **Userspace netstack E2E tests** so real tunnels can be verified on CI runners without root.
- Not adopted: microservices (one deployable API plus workers is enough at this scale), gRPC (REST +
  OpenAPI is simpler for three client platforms).
