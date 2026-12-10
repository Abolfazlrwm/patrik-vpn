# Deployment

This guide covers a production-style deployment of the control plane (API, workers, website, admin
console, PostgreSQL, Redis, monitoring) and of VPN nodes. Nothing in this repository has been
deployed to real infrastructure yet; the steps below were exercised locally with Docker Compose
(see "What was verified") and the node tooling is provided as reviewed templates.

## 1. What you need

| Item | Requirement |
| --- | --- |
| Control-plane host | Linux VM, 2 vCPU / 4 GB RAM minimum (API + PostgreSQL + Redis on one host for small deployments), Docker Engine 24+ with Compose v2 |
| VPN nodes | Debian 12 or Ubuntu 24.04, 1 vCPU / 1 GB RAM per ~200 peers (benchmark before committing), public IPv4 (IPv6 recommended), UDP 51820 open, TCP 443 if VLESS is enabled |
| Domains | `example.com` (website), `api.example.com` (API), optionally `admin.example.com` (admin console, behind VPN/IP allow-list) |
| DNS | A/AAAA records for the above; nodes are addressed by IP in configs (hostnames also work) |
| TLS | Certificates for every public hostname (e.g. Let's Encrypt via Caddy/Traefik/nginx) |
| E-mail | SMTP relay with STARTTLS (587) or implicit TLS (465) — required in production for verification and password reset |
| Payments | Stripe account (secret key, webhook signing secret, price IDs) — or keep paid plans disabled |
| Signing | Windows code-signing certificate, Apple Developer ID + notarisation credentials, Android upload keystore |

## 2. Configuration

Copy `.env.example` to `.env` on the control-plane host (never commit it) and set at least:

| Variable | Notes |
| --- | --- |
| `PATRIK_ENV=production` | Enables production defaults: secure cookies, mandatory e-mail verification, auto-migrate off, sandbox payments refused |
| `POSTGRES_PASSWORD`, `REDIS_PASSWORD` | Long random values |
| `PATRIK_JWT_KEYS`, `PATRIK_DATA_KEYS` | From `patrikctl gen-keys`; keep a secure offline copy of the data keys (needed to decrypt MFA secrets) |
| `PATRIK_PUBLIC_BASE_URL`, `PATRIK_WEB_BASE_URL` | Public HTTPS origins (used in e-mails and redirects) |
| `PATRIK_CORS_ORIGINS` | Website and desktop origins (`tauri://localhost`, `http://tauri.localhost`) |
| `PATRIK_TRUSTED_PROXIES` | CIDR of your reverse proxy; without it client IPs (rate limits, lockouts) are the proxy's |
| `PATRIK_SMTP_*` | SMTP relay |
| `PATRIK_PAYMENT_PROVIDER=stripe`, `PATRIK_STRIPE_*` | Stripe keys and `plan_id=price_id` pairs |
| `PATRIK_COOKIE_DOMAIN` | Leave empty unless the website and API share a parent domain and you need it |
| Retention (`PATRIK_*_RETENTION`) | Defaults: connection history 30 days, security events 90 days, audit log 1 year |

Build-time values: `API_ORIGIN` for the Next.js apps (internal URL of the API), `VITE_API_BASE_URL`
for the desktop app, `-Ppatrik.apiBaseUrl` / `-Ppatrik.webBaseUrl` for Android.

## 3. Control plane with Docker Compose

```bash
git clone <repo> patrik-vpn && cd patrik-vpn
cp .env.example .env && $EDITOR .env
docker compose build
docker compose run --rm api patrikctl migrate          # explicit migrations (auto-migrate is off in production)
docker compose up -d
echo -n 'a long passphrase' | docker compose run --rm -T api patrikctl create-admin --email ops@example.com
docker compose --profile monitoring up -d              # optional Prometheus + Grafana (127.0.0.1 only)
```

Published ports: website `:3000` (all interfaces); API `127.0.0.1:8080`, metrics `127.0.0.1:9091`,
admin `127.0.0.1:3001`, Prometheus `127.0.0.1:9090`, Grafana `127.0.0.1:3002`. Containers run with a
read-only root filesystem (API), all capabilities dropped and `no-new-privileges`. The API image is
built `FROM scratch` (static binary, CA bundle, non-root UID 65532).

### Reverse proxy and TLS

Terminate TLS in front of the website and API, forward `X-Forwarded-For`, and add the proxy's
address to `PATRIK_TRUSTED_PROXIES`. Example (Caddy):

```
example.com {
    reverse_proxy 127.0.0.1:3000
}
api.example.com {
    reverse_proxy 127.0.0.1:8080
}
# Admin console: restrict to staff networks (or expose only over the VPN / an SSH tunnel).
admin.example.com {
    @staff remote_ip 198.51.100.0/24
    handle @staff {
        reverse_proxy 127.0.0.1:3001
    }
    respond 403
}
```

Stripe webhooks: point the endpoint to `https://api.example.com/v1/webhooks/stripe` and set
`PATRIK_STRIPE_WEBHOOK_SECRET`.

### Scaling

The API is stateless; run several replicas behind the proxy once Redis is configured (shared rate
limits). Background jobs take PostgreSQL advisory locks, so every replica can run workers
(`PATRIK_RUN_WORKERS=true`). Node long-polls are woken in-process; with several replicas a node may
wait up to its poll timeout (≤ 25 s) for a change made on another replica.

## 4. VPN nodes

1. **Create infrastructure** (optional Terraform module for Hetzner Cloud):
   ```bash
   cd infrastructure/terraform/environments/example
   cp terraform.tfvars.example terraform.tfvars   # SSH key ids, admin CIDRs, node map
   export HCLOUD_TOKEN=...                          # never commit
   terraform init && terraform plan && terraform apply
   ```
2. **Register the node** in the admin console (Servers → add server → add node). Note the node's
   tunnel CIDRs (e.g. `10.64.0.0/16`, `fd64:0:1::/64`) and copy the one-time enrollment token.
3. **Provision with Ansible** (Debian 12 / Ubuntu 24.04):
   ```bash
   cd infrastructure/ansible
   cp inventory.example.ini inventory.ini            # hosts + tunnel CIDRs matching step 2
   cp group_vars/vpn_nodes.example.yml group_vars/vpn_nodes.yml
   ansible-vault encrypt_string '<enrollment token>' --name patrik_enrollment_token   # per host
   ansible-playbook -i inventory.ini vpn-node.yml -e @group_vars/vpn_nodes.yml --ask-vault-pass
   ```
   Roles: `base` (updates, SSH hardening, sysctl forwarding), `wireguard` (interface unit, nftables
   with NAT and forward restrictions, SSH only from admin CIDRs), `xray` (optional VLESS/REALITY,
   pinned version with SHA-256 check, systemd `DynamicUser` + `LoadCredential`), `node_agent`
   (binary, environment file, systemd service).
4. The agent enrolls, receives its credential and starts applying peers. The node turns **online** in
   the admin console after its first heartbeat; clients can then be issued configurations for it.

Firewall summary per node: UDP `51820` (WireGuard), TCP `51821` (latency probe target), TCP `443`
(only with VLESS), SSH from admin CIDRs only; forwarding allowed only from the tunnel subnets to the
WAN interface; no forwarding between peers.

## 5. Monitoring and alerting

Prometheus scrapes the API metrics endpoint (`infrastructure/monitoring/prometheus.yml`); alert
rules (`alerts.yml`) cover API availability, error rate, latency, node offline, fleet capacity and
low online node count. The Grafana dashboard `patrik-overview.json` is provisioned automatically.
Useful metrics: `patrik_http_requests_total`, `patrik_http_request_duration_seconds`,
`patrik_vpn_nodes{status}`, `patrik_vpn_connected_peers`. Structured JSON logs go to stdout; ship
them with your log agent. Logs never contain passwords, tokens or keys.

## 6. Backups and recovery

| What | How |
| --- | --- |
| PostgreSQL | Nightly `pg_dump -Fc` (or continuous WAL archiving / managed PITR) to encrypted off-site storage; keep 30 daily + 12 monthly |
| Secrets | `PATRIK_DATA_KEYS` and `PATRIK_JWT_KEYS` in a secrets manager; without the data keys, MFA secrets in backups cannot be decrypted (by design) |
| Redis | Not required for recovery (rate-limit state only) |
| Nodes | Stateless; re-provision with Ansible and re-enroll |

Restore drill (run quarterly):

```bash
docker compose stop api web admin
docker compose exec -T postgres pg_restore -U patrik -d patrik --clean --if-exists < backup.dump
docker compose run --rm api patrikctl migrate      # applies any newer migrations
docker compose up -d
curl -fsS https://api.example.com/readyz
```

Verify a restore by signing in with a test account, listing servers and issuing a configuration.
If the data keys were rotated after the backup was taken, keep the old key in `PATRIK_DATA_KEYS`
(non-active) so older ciphertexts still decrypt.

### Drill performed in local staging (2026-12-10)

The automated journey (`go test -tags linuxlab -run TestLocalStagingJourney ./tests/linuxlab`)
ends with a full drill against the lab's PostgreSQL 17 container, after a real customer journey
(registration, e-mail verification, MFA, device, tunnel, revocation) has written data:

```bash
pg_dump -U patrik -d patrik -Fc -f /tmp/patrik.dump      # custom format, compressed
docker stop patrik-lab-api                                 # no writers during the restore
dropdb -U patrik --force patrik && createdb -U patrik patrik
pg_restore -U patrik -d patrik --exit-on-error /tmp/patrik.dump
docker start patrik-lab-api                                # waits for /readyz
```

Result (local staging, tiny data set — not a production timing): dump 84.7 kB; row counts of
`users`, `devices`, `audit_logs` and `security_events` identical before and after; the whole
sequence including API stop/start took 33 s; after the restore the account still required its
TOTP code (encrypted MFA secret decrypted with the same `PATRIK_DATA_KEYS`). Evidence:
`.cache/linuxlab/<run>/backup-restore-drill.txt`.

## 7. Client releases

| Platform | Build | Signing |
| --- | --- | --- |
| Windows | `scripts/build-desktop.ps1` (NSIS registers the service from its hooks; the MSI installs it natively via `windows/service.wxs` — see docs/RELEASING.md) | Authenticode certificate (signtool) in CI — not available here |
| macOS | `pnpm tauri build` on macOS (DMG) | Developer ID + notarisation (`APPLE_*` secrets) |
| Linux | `pnpm tauri build` (AppImage, DEB) | Optional GPG signature of the artefacts |
| Android | `./gradlew bundleRelease assembleRelease` | `apps/android/keystore.properties` (not committed) with the upload key; Play App Signing |

Publish SHA-256 checksums with every release (CI job `checksums` produces `SHA256SUMS.txt` on tags).
Signed in-app updates (tauri-plugin-updater, minisign) are compiled in when `PATRIK_UPDATER_PUBKEY` and
`PATRIK_UPDATER_ENDPOINT` are set at build time; key creation and the update manifest are described in
docs/RELEASING.md. No production key or update host exists yet.

## 8. What was verified

- `docker compose build api` and `up` with PostgreSQL 17 and Redis 7: migrations applied, `/healthz`,
  `/readyz`, `/v1/status`, `/openapi.yaml`, registration (Android client), profile, device
  registration, strict JSON rejection, RBAC denial and the metrics endpoint answered as expected.
- `docker compose build web`, then the image run read-only with all capabilities dropped: `/`
  redirects by `Accept-Language` (`fa` → `/fa`), `/en`, `/fa` (RTL), pricing, download and security
  pages render with a per-request CSP nonce on every script.
- Two Dockerfile defects were found and fixed by these builds: the API image depended on
  `gcr.io/distroless` (unreachable from some networks → now `FROM scratch`), and the website image
  skipped the shared packages' devDependencies (React types) and the root `tsconfig.base.json`.
- The admin image uses the same Dockerfile (`APP=admin`) and was not built separately. Terraform,
  Ansible, Stripe, SMTP and real VPN nodes have not been exercised (no credentials or servers).
- **Local staging journey (session 2, Linux containers on Docker Desktop's WSL2 kernel):** API +
  PostgreSQL + Redis + Mailpit (SMTP with STARTTLS and a runtime test CA, verified by the API) +
  a kernel-WireGuard node running the real node agent + a Linux client running `patrik-daemon`.
  Register → verification e-mail delivered and link used → MFA enabled, password-only login
  refused, TOTP login accepted → device added → server listed online → configuration issued →
  real tunnel (handshake seen on the node) with DNS answered by the in-tunnel resolver →
  disconnect → device revoked → node removed the peer within seconds, old configuration fails
  with `handshake_timeout` → backup/restore drill. 7/7 steps passed
  (`docs/verification/linux-platform-lab.md`). Web and admin were not part of this journey;
  real SMTP providers, Stripe, Terraform and public VPS nodes remain unexercised.
