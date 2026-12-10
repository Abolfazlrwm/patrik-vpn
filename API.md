# PATRIK VPN API

REST/JSON API used by the website, dashboards, desktop and Android clients, the admin console and VPN node agents. The machine-readable contract is the OpenAPI 3.1 document in `backend/internal/api/openapi.yaml` (served at `GET /openapi.yaml`); a test (`backend/internal/api/openapi_test.go`) fails the build if a registered route is undocumented or a documented route does not exist. This page is a readable summary of that document.

## Conventions

- Base URL: your deployment's API origin (e.g. `https://api.example.com`); all application routes are under `/v1`.
- Requests and responses are JSON (`Content-Type: application/json`). Bodies are limited to 1 MiB and **unknown fields are rejected**.
- Timestamps are RFC 3339 (UTC). IDs are UUIDs (v7). Money is in minor units (`*_cents`) with an ISO currency code.
- Every response carries `X-Request-ID` (supply it in support requests). Lists are returned whole or with `limit`/`offset` where noted.

## Authentication

| Client | How |
| --- | --- |
| Native (desktop, Android, CLI) | `POST /v1/auth/login` with `client` set → `access_token` + `refresh_token`. Send `Authorization: Bearer <access_token>`; refresh with `POST /v1/auth/refresh {"refresh_token"}` (single use, rotated). |
| Browser (web, admin) | Same login; the refresh token is set as the HttpOnly `patrik_rt` cookie (Path `/v1/auth/`, SameSite=Strict) and omitted from the body. Refresh with the cookie plus header `X-Patrik-CSRF: 1`. |
| Staff | `client: "admin"`, roles required; write actions require a session signed in with MFA. Each staff route lists its permission below. |
| VPN node | One-time `enrollment_token` → `credential`; then `Authorization: Node <credential>`. |

Access tokens expire after `PATRIK_ACCESS_TOKEN_TTL` (default 15 min). A 401 with `invalid_token` means refresh and retry once; if refresh fails the user must sign in again. Reusing an already-rotated refresh token revokes the session.

## Errors

```json
{ "error": { "code": "validation_failed", "message": "one or more fields are invalid", "fields": { "email": "invalid address" } } }
```

| HTTP | Common codes |
| --- | --- |
| 400 | `invalid_json` (malformed body or unknown field), `invalid_client`, `invalid_token` (bad e-mail link), `invalid_webhook` |
| 401 | `unauthorized`, `invalid_token`, `invalid_credentials`, `mfa_required`, `invalid_mfa_code` |
| 403 | `forbidden`, `mfa_required` (staff write without MFA), `account_suspended`, `not_staff`, `mfa_setup_required`, `email_not_verified`, `device_not_bound`, `device_limit_reached`, `device_limit_exceeded`, `data_limit_reached`, `plan_required`, `node_disabled` |
| 404 | `not_found`, `device_not_found`, `server_not_found` |
| 409 | `email_taken`, `key_in_use`, `provider_managed` |
| 413 / 415 | `body_too_large` (over 1 MiB), `unsupported_media_type` (not JSON) |
| 422 | `validation_failed` (per-field messages in `error.fields`), `weak_password`, `protocol_unavailable` |
| 429 | `rate_limited`, `account_locked` — always with `Retry-After` (seconds) |
| 503 | `server_unavailable`, `server_maintenance`, `server_full`, dependency unavailable (`/readyz`, `/v1/status`) |

## Rate limits

Limits use a GCRA (token bucket) keyed by client address (full IPv4 or IPv6 /64, honouring `X-Forwarded-For` only from `PATRIK_TRUSTED_PROXIES`) and, where relevant, by account. They are stored in Redis when configured (required for multiple API replicas). Operations below marked with a bucket name are limited; exceeding a limit returns 429 with `Retry-After`.

## Health

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| GET | `/healthz` | Liveness probe | public | — | 200 {status} |
| GET | `/readyz` | Readiness probe (database and Redis reachable) | public | — | 200 {status} |
| GET | `/openapi.yaml` | This document | public | — | 200 — |


## Auth

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| POST | `/v1/auth/register` | Create an account and start a session (limit: `register`) | public | `email`*: string, `password`*: string, `locale`: string (en/fa), `client`: string (web/desktop/android/admin/cli) | 201 `AuthResult` |
| POST | `/v1/auth/login` | Sign in (password, then TOTP or recovery code when MFA is enabled) (limit: `login`) | public | `email`*: string, `password`*: string, `totp_code`: string, `recovery_code`: string, `client`: string (web/desktop/android/admin/cli), `device_id`: string\|null | 200 `AuthResult` |
| POST | `/v1/auth/refresh` | Rotate the refresh token and issue a new access token (limit: `refresh`) | public | `refresh_token`: string | 200 `AuthResult` |
| POST | `/v1/auth/logout` | End the current session | user | — | 204 — |
| POST | `/v1/auth/verify-email` | Confirm an e-mail address with the token from the e-mail (limit: `verify`) | public | `token`*: string | 204 — |
| POST | `/v1/auth/resend-verification` | Send a new verification e-mail (limit: `resend`) | user | — | 202 {status} |
| POST | `/v1/auth/password/forgot` | Request a password-reset e-mail (always 202; no account enumeration) (limit: `forgot`) | public | `email`*: string | 202 {status} |
| POST | `/v1/auth/password/reset` | Set a new password with a reset token (revokes all sessions) (limit: `reset`) | public | `token`*: string, `new_password`*: string | 204 — |
| POST | `/v1/auth/password/change` | Change password (revokes other sessions) (limit: `change`) | user | `current_password`*: string, `new_password`*: string | 204 — |
| POST | `/v1/auth/mfa/setup` | Generate a TOTP secret (not active until enabled) | user | — | 200 {secret, otpauth_url} |
| POST | `/v1/auth/mfa/enable` | Activate TOTP with a current code; returns one-time recovery codes (limit: `mfa`) | user | `code`*: string | 200 {recovery_codes} |
| POST | `/v1/auth/mfa/disable` | Disable TOTP (password and current code required) (limit: `mfa`) | user | `password`*: string, `code`*: string | 204 — |

- **POST `/v1/auth/register`** — Password policy: 10–128 characters, not a common password, not derived from the e-mail, at least 5 distinct characters. Sends a verification e-mail.
- **POST `/v1/auth/login`** — Errors: `invalid_credentials` (401), `mfa_required` (401, retry with a code), `invalid_mfa_code` (401), `account_locked` (429 + Retry-After), `account_suspended` (403), `not_staff`/`mfa_setup_required` (403, admin client). Native clients pass their stored `device_id` to bind the session to that device.
- **POST `/v1/auth/refresh`** — Refresh tokens are single-use. Presenting an already-rotated token revokes the whole session (reuse detection).

## Account

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| GET | `/v1/me` | Current user's profile and entitlements | user | — | 200 `Profile` |
| DELETE | `/v1/me` | Delete the account (password and confirmation required) | user | `password`*: string, `confirm`*: string (DELETE) | 204 — |
| PATCH | `/v1/me/profile` | Update display name, locale or timezone | user | `display_name`: string, `locale`: string (en/fa), `timezone`: string | 200 `Profile` |
| PATCH | `/v1/me/privacy` | Update privacy preferences | user | `analytics_opt_in`: boolean, `marketing_opt_in`: boolean, `connection_history_enabled`: boolean | 200 `Profile` |
| GET | `/v1/me/sessions` | Active sessions | user | — | 200 {sessions: Session[]} |
| DELETE | `/v1/me/sessions/{id}` | Revoke one session | user | — | 204 — |
| POST | `/v1/me/sessions/revoke-others` | Revoke every session except the current one | user | — | 204 — |
| GET | `/v1/me/security-events` | Recent security events (logins, MFA, device changes) | user | — | 200 {events: SecurityEvent[]} |
| GET | `/v1/me/connections` | Connection history (empty unless enabled by the user) | user | — | 200 {connections: Connection[]} |
| GET | `/v1/me/export` | Export all personal data held for the account (JSON) | user | — | 200 JSON |
| GET | `/v1/me/notifications` | In-app notifications | user | — | 200 {notifications: Notification[], unread} |
| POST | `/v1/me/notifications/{id}/read` | Mark a notification as read | user | — | 204 — |
| POST | `/v1/me/notifications/read-all` | Mark all notifications as read | user | — | 204 — |


## Devices

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| GET | `/v1/devices` | Registered devices | user | — | 200 {devices: Device[]} |
| POST | `/v1/devices` | Register a device by its WireGuard public key (limit: `device-write`) | user | `name`*: string, `platform`*: string (windows/macos/linux/android/ios/other), `wg_public_key`*: string, `client_version`: string | 201 `Device` |
| PATCH | `/v1/devices/{id}` | Rename a device | user | `name`*: string | 204 — |
| DELETE | `/v1/devices/{id}` | Revoke a device (its configurations and bound sessions end) | user | — | 204 — |
| POST | `/v1/devices/{id}/rotate-key` | Replace the device's WireGuard public key (limit: `device-write`) | user | `wg_public_key`*: string | 204 — |
| POST | `/v1/devices/{id}/status` | Report a connection event from the client (limit: `device-status`) | user | `event`*: string (connected/disconnected/error/heartbeat), `server_id`: string\|null, `protocol`: string, `rx_bytes`: integer, `tx_bytes`: integer, `error_code`: string, `client_version`: string | 204 — |

- **POST `/v1/devices`** — Enforces the plan's device limit (`device_limit_reached`). Native sessions (desktop/android/cli) are bound to the new device. `key_in_use` (409) if the key is already registered.
- **POST `/v1/devices/{id}/status`** — Updates last-seen; connection rows are stored only when the user enabled connection history.

## VPN

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| GET | `/v1/vpn/servers` | Server catalogue with status and load | user | — | 200 {servers: Server[]} |
| GET | `/v1/vpn/protocols` | Protocols offered by this deployment | public | — | 200 {protocols: Protocol[]} |
| POST | `/v1/vpn/config` | Issue (or reuse) the device's configuration for a server (limit: `vpn-config`) | user | `device_id`*: string, `server_id`*: string, `protocol`: string, `entry_server_id`: string\|null | 200 `ConfigResponse` |
| DELETE | `/v1/vpn/config/{id}` | Revoke a configuration (removes the peer from its node) | user | — | 204 — |
| GET | `/v1/vpn/limits` | Plan limits and usage | user | — | 200 `Entitlements` |
| GET | `/v1/vpn/routing-policy` | Routing defaults, LAN ranges and privacy-mode definitions | public | — | 200 `RoutingPolicy` |
| POST | `/v1/vpn/recommend` | Score servers from client-measured latency, load, stability and plan | user | `protocol`: string, `country_code`: string, `latencies`*: object[], `limit`: integer | 200 {ranking: ScoreBreakdown[]} |
| GET | `/v1/status` | Public service status | public | — | 200 `ServiceStatus` |

- **POST `/v1/vpn/config`** — Requires a verified e-mail and a session bound to the device. Errors: `email_not_verified`, `device_not_bound`, `device_limit_exceeded`, `data_limit_reached`, `plan_required` (premium server, obfuscation or multi-hop), `server_maintenance`, `server_unavailable`, `server_full`, `protocol_unavailable`. With `entry_server_id`, `entry` describes the outer (entry) tunnel of a multi-hop chain.

## Billing

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| GET | `/v1/plans` | Available plans and the active payment provider | public | — | 200 {plans: Plan[], provider} |
| GET | `/v1/subscription` | Current subscription, entitlements and history | user | — | 200 {subscription, entitlements: Entitlements, history: SubscriptionHistoryEntry[]} |
| POST | `/v1/subscription/checkout` | Start a subscription (hosted checkout URL for paid plans) (limit: `billing`) | user | `plan_id`*: string, `locale`: string (en/fa) | 200 {status, checkout_url, subscription: Subscription} |
| POST | `/v1/subscription/change` | Upgrade or downgrade (limit: `billing`) | user | `plan_id`*: string | 200 {subscription: Subscription} |
| POST | `/v1/subscription/cancel` | Cancel at the end of the current period (limit: `billing`) | user | — | 200 {subscription: Subscription} |
| POST | `/v1/subscription/resume` | Undo a scheduled cancellation (limit: `billing`) | user | — | 200 {subscription: Subscription} |
| GET | `/v1/billing/invoices` | Invoices | user | — | 200 {invoices: Invoice[]} |
| GET | `/v1/billing/payments` | Payments | user | — | 200 {payments: Payment[]} |
| POST | `/v1/webhooks/{provider}` | Payment-provider webhook | public |  | 200 {status} |

- **POST `/v1/webhooks/{provider}`** — Raw provider payload (max 1 MiB). Only the active provider's path is served (others answer 404). Stripe events are accepted only with a valid `Stripe-Signature` (HMAC-SHA256 with timestamp tolerance) and are processed idempotently by event id; a failed handler forgets the id so the provider can retry.

## Support

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| GET | `/v1/support/tickets` | My support tickets | user | — | 200 {tickets: Ticket[]} |
| POST | `/v1/support/tickets` | Open a ticket (limit: `tickets`) | user | `subject`*: string, `body`*: string, `priority`: string (low/normal/high) | 201 `Ticket` |
| GET | `/v1/support/tickets/{id}` | A ticket with its public messages | user | — | 200 `Ticket` |
| POST | `/v1/support/tickets/{id}/messages` | Reply to a ticket (limit: `tickets`) | user | `body`*: string | 201 `Ticket` |
| POST | `/v1/support/tickets/{id}/close` | Close a ticket | user | — | 204 — |


## Nodes

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| POST | `/v1/node/enroll` | Exchange a one-time enrollment token for a node credential | public | `enrollment_token`*: string, `wg_public_key`*: string, `agent_version`: string, `ping_port`: integer\|null, `protocols`: object[] | 200 {node_id, credential, tunnel_ipv4_cidr, tunnel_ipv6_cidr, wg_port, relay_port} |
| GET | `/v1/node/peers` | Long-poll the node's desired peer set | node credential | — | 200 `PeerSet` |
| POST | `/v1/node/heartbeat` | Report load and per-peer byte counters | node credential | `agent_version`: string, `load_percent`: number, `cpu_percent`: number, `mem_percent`: number, `peers`: object[] | 200 {next_heartbeat_seconds} |

- **POST `/v1/node/heartbeat`** — Counters feed usage accounting and data-limit enforcement. No destination or traffic content is reported.

## Admin

| Method | Path | Summary | Auth | Body | Success |
| --- | --- | --- | --- | --- | --- |
| GET | `/v1/admin/overview` | Fleet, user and security totals | staff: `overview.read` | — | 200 {overview: AdminOverview, recent_alerts: Alert[], generated_at} |
| GET | `/v1/admin/alerts` | Infrastructure alerts | staff: `overview.read` | — | 200 {alerts: Alert[]} |
| GET | `/v1/admin/users` | Search and filter users | staff: `users.read` | — | 200 {users: AdminUserRow[]} |
| GET | `/v1/admin/users/{id}` | User detail | staff: `users.read` | — | 200 {user: AdminUserRow, entitlements: Entitlements, devices, active_sessions, subscription_history} |
| POST | `/v1/admin/users/{id}/suspend` | Suspend a user (revokes sessions) | staff: `users.write` | `reason`*: string | 204 — |
| POST | `/v1/admin/users/{id}/unsuspend` | Reactivate a user | staff: `users.write` | — | 204 — |
| PUT | `/v1/admin/users/{id}/subscription` | Grant or change a manually managed subscription | staff: `users.write` | `plan_id`*: string, `period_days`: integer, `reason`*: string | 200 {user: AdminUserRow, entitlements: Entitlements, devices, active_sessions, subscription_history} |
| PUT | `/v1/admin/users/{id}/roles` | Replace a user's staff roles | staff: `users.roles` | `roles`*: string[] | 204 — |
| GET | `/v1/admin/users/{id}/security-events` | A user's security events | staff: `security.read` | — | 200 {events: SecurityEvent[]} |
| DELETE | `/v1/admin/devices/{id}` | Revoke any user's device | staff: `devices.revoke` | — | 204 — |
| GET | `/v1/admin/roles` | Roles and their permissions | staff: `users.read` | — | 200 {roles} |
| GET | `/v1/admin/servers` | Servers with their nodes and health | staff: `servers.read` | — | 200 {servers: AdminServer[]} |
| POST | `/v1/admin/servers` | Create a server (location) | staff: `servers.write` | `name`: string, `country_code`: string, `city`: string, `region`: string, `tier`: string (free/premium), `status`: string (active/maintenance/disabled), `multihop_entry`: boolean, `multihop_exit`: boolean, `latitude`: number\|null, `longitude`: number\|null | 201 {id} |
| PATCH | `/v1/admin/servers/{id}` | Edit a server, toggle maintenance or disable it | staff: `servers.write` | `name`: string, `country_code`: string, `city`: string, `region`: string, `tier`: string (free/premium), `status`: string (active/maintenance/disabled), `multihop_entry`: boolean, `multihop_exit`: boolean, `latitude`: number\|null, `longitude`: number\|null | 204 — |
| DELETE | `/v1/admin/servers/{id}` | Delete a server and its nodes | staff: `servers.write` | — | 204 — |
| POST | `/v1/admin/servers/{id}/nodes` | Add a node; returns a one-time enrollment token | staff: `servers.write` | `hostname`*: string, `public_ipv4`*: string, `public_ipv6`: string, `wg_port`: integer, `tunnel_ipv4_cidr`*: string, `tunnel_ipv6_cidr`: string, `capacity`: integer | 201 {id, enrollment_token, enrollment_expires_at} |
| PATCH | `/v1/admin/nodes/{id}` | Change node status or capacity | staff: `servers.write` | `status`: string (active/maintenance/disabled), `capacity`: integer | 204 — |
| DELETE | `/v1/admin/nodes/{id}` | Delete a node | staff: `servers.write` | — | 204 — |
| POST | `/v1/admin/nodes/{id}/enrollment` | Issue a new enrollment token (invalidates the node credential) | staff: `servers.write` | — | 200 {enrollment_token, enrollment_expires_at} |
| GET | `/v1/admin/traffic` | Aggregate traffic report | staff: `traffic.read` | — | 200 {from, to, bucket, series: TrafficPoint[], per_server} |
| GET | `/v1/admin/audit-logs` | Administrative audit log | staff: `audit.read` | — | 200 {entries: AuditEntry[]} |
| GET | `/v1/admin/security/failed-logins` | Failed sign-ins grouped by address prefix | staff: `security.read` | — | 200 {by_ip_prefix, recent} |
| GET | `/v1/admin/security/sessions` | Active staff sessions | staff: `security.read` | — | 200 {sessions} |
| GET | `/v1/admin/feature-flags` | Feature flags | staff: `flags.read` | — | 200 {flags: FeatureFlag[]} |
| PUT | `/v1/admin/feature-flags/{key}` | Enable/disable a flag or set its rollout | staff: `flags.write` | `enabled`*: boolean, `rollout_percent`: integer | 204 — |
| GET | `/v1/admin/tickets` | Support queue | staff: `tickets.read` | — | 200 {tickets: Ticket[]} |
| GET | `/v1/admin/tickets/{id}` | Ticket with all messages including internal notes | staff: `tickets.read` | — | 200 `Ticket` |
| PATCH | `/v1/admin/tickets/{id}` | Assign, prioritise or change status | staff: `tickets.write` | `status`: string (open/pending/resolved/closed), `priority`: string (low/normal/high/urgent), `assignee_id`: string, `unassign`: boolean | 200 `Ticket` |
| POST | `/v1/admin/tickets/{id}/messages` | Reply to the customer or add an internal note | staff: `tickets.write` | `body`*: string, `internal`: boolean | 200 `Ticket` |

- **PUT `/v1/admin/users/{id}/subscription`** — `provider_managed` (409) when the subscription is billed by a payment provider.

`*` marks required fields. Full schemas (response objects, enums, nullability) are in the OpenAPI document.
