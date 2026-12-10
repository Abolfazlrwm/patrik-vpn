# Linux platform verification (privileged containers)

**Where:** Linux containers on Docker Desktop 29.6.2 (WSL2 VM kernel `6.18.33.2-microsoft-standard-WSL2`),
Alpine 3.21.7 userland, nftables 1.1.1, iproute2 6.11. This is a real Linux kernel with real
netfilter, policy routing and kernel WireGuard — but it is **not** an Ubuntu/Fedora desktop host
(no systemd-resolved, no NetworkManager).

**How:** `scripts/linuxlab.ps1` (Windows) or `tests/linuxlab/run.sh` (Linux/CI) runs
`go test -tags linuxlab ./tests/linuxlab`. The test cross-compiles the production binaries,
starts PostgreSQL/Redis (tmpfs), the real API, two node containers (kernel WireGuard `wg0` created
the same way as the Ansible role, NAT + forwarding restricted to the tunnel) and a client container
running `patrik-daemon run` with the native Linux platform, driven through its localhost API.
Evidence of every run is written to `.cache/linuxlab/<UTC timestamp>/`.

## Result (run 2026-12-10T03:13Z, 127 s): PASS, 8/8 steps

| Step | What was checked | Evidence |
| --- | --- | --- |
| Linux unit tests | `platform.test` (resolv.conf backup/restore, leftover cleanup) inside the container | `platform-unit-tests-linux.txt` |
| connected_requires_handshake | Candidate with an unreachable peer → `handshake_timeout`, never `connected`; kill-switch table kept (fail closed) | `gate-connect-response.json` |
| connect | Connected via node 1; node's kernel `wg` handshake (03:09:12Z) precedes the client's `connected` time (03:09:12.885Z) | `handshake-vs-connected.txt` |
| kill_switch_rules | nftables `inet patrikvpn`: output policy drop, tunnel + marked WireGuard socket + endpoint only, no LAN with Allow-LAN off | `client-nft.connected.txt` |
| dns_only_through_tunnel | resolv.conf points at the tunnel resolver; health name resolves through it; queries to 8.8.8.8 and the LAN resolver time out; **0 packets** on port 53/853 captured on eth0 | `dns-results.txt`, `capture-dns-eth0.txt` |
| ipv6_does_not_leak | ULA and internet IPv6 destinations route via `PatrikVPN` table 51820; **0 IPv6 packets** (excluding ND) on eth0 | `ipv6-results.txt`, `capture-ipv6-eth0.txt` |
| kill_switch_holds_during_outage_then_failover | Node 1 stopped: **0 packets** left eth0 outside WireGuard; fail-over to node 2 in ~25 s; API reachable through node 2 | `outage-timeline.txt`, `capture-outage-eth0.txt` |
| crash_recovery | `kill -9` of the daemon: interface gone, nftables block kept, **0 leaked packets**; restart → stale rules removed, reconnected (node 1 down → node 2) in 16 s; exactly one tunnel rule per family | `crash-recovery-trace.txt`, `client-rules.after-*.txt` |
| disconnect_cleans_up | No `patrikvpn` table, only default policy rules, empty table 51820, no tunnel interface, original resolv.conf restored, no backup file | `client-state.after-disconnect.txt` |

Packet captures run on the client's outer interface (`eth0`). Packets dropped by the nftables
output hook never reach the interface, so an empty capture means nothing left outside the tunnel.

## Defects found by this lab and fixed
1. **DNS required systemd-resolved** — connecting failed on Linux systems without `resolvectl`.
   Now falls back to rewriting `/etc/resolv.conf` in place (bind-mount/symlink safe) with a backup
   that is restored on disconnect, crash recovery and the next connect.
2. **Stale policy rules after a crash** accumulated on every reconnect. Leftover rules, table 51820
   and the resolv.conf backup are now removed at daemon start, before every tunnel and on disconnect.
3. **LAN traffic bypassed the tunnel with "Allow LAN" off** (wg-quick's `suppress_prefixlength 0`
   rule let every specific main-table route win). The rule was removed; the computed routes are now
   the single source of truth.
4. **Admin API returned UUIDs as byte arrays** (`"id":[1,162,…]`) on map-shaped responses
   (servers, audit, traffic, account export, billing), breaking server management in the admin
   console. Fixed with `store.RowToJSONMap`; regression test `TestMapResponsesUseStringIDs`.
5. Dead-server detection took ~40 s (health check every 30 s, 2 failures). A traffic-stall trigger
   and immediate re-probe cut outage→failover to ~25 s in the same scenario.

## Known lab caveats
- Docker's embedded DNS (127.0.0.11) forwards from the Docker engine outside the container's
  network namespace; it is a container artefact (applications use the tunnel resolver once
  resolv.conf is rewritten) and is not tested.
- For plain UDP transport the endpoint bypass rule (`to <server> lookup main`) also lets
  non-WireGuard traffic to the server address use the physical route; with the kill switch on it
  is dropped by nftables (only UDP to the endpoint port is allowed).

## Local staging journey (`TestLocalStagingJourney`)

Same lab plus Mailpit v1.27 (SMTP with `--smtp-require-starttls`, certificate from a throwaway
CA generated at runtime; the API trusts it via `SSL_CERT_FILE` and verifies the host name) and
the API started with `PATRIK_REQUIRE_EMAIL_VERIFICATION=true`. Called "local staging"; it is not
a deployment. Web and admin front ends are not part of it (API-driven journey).

```powershell
go test -tags linuxlab -count=1 -timeout 30m -run TestLocalStagingJourney -v ./tests/linuxlab
```

Run 2026-12-10T03:58Z: **PASS, 7/7 steps** (418 s, most of it image/binary setup on a loaded
machine; log `.cache/logs/s2-journey-run1.txt`, evidence `.cache/linuxlab/20261210T035759Z/`):

| Step | Result |
| --- | --- |
| register_and_verify_email_via_mailpit | verification mail delivered over STARTTLS, link token accepted (token redacted in evidence) |
| enable_mfa_and_login_with_totp | 10 recovery codes; password-only login → 401; RFC 6238 code from the next time step → 200 (the enabling code cannot be replayed) |
| add_device_list_servers_get_config | device registered with the daemon's public key; lab server listed `online`; configuration issued and acknowledged by the node |
| real_tunnel_state_and_dns | `connected` (node shows the handshake), lab DNS name answered by the in-tunnel resolver, API reached through the tunnel |
| disconnect | `disconnected` |
| revoke_device_and_confirm_no_handshake | `DELETE /v1/devices/{id}` → node removed the peer; reconnecting with the old configuration → `handshake_timeout` |
| backup_and_restore_drill | `pg_dump -Fc` → stop API → `dropdb --force`/`createdb` → `pg_restore` → start API: identical row counts, MFA still enforced; 33 s (see DEPLOYMENT.md §6) |
