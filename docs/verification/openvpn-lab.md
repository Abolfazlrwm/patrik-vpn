# OpenVPN integration lab (real OpenVPN 2.6 server and client in containers)

**Where:** Linux containers on Docker Desktop (WSL2 VM kernel), Alpine userland with
OpenVPN 2.6.23 / OpenSSL 3.3 in the `patrik-lab-tools:2` image (`tests/linuxlab/Dockerfile`).
Server and client each run in their own network namespace with `NET_ADMIN` and `/dev/net/tun`
on the private network `patrik-ovpn` (172.31.0.0/24). Nothing touches the host network.

**What is under test:** the Go library `networking/openvpn` — profile sanitising, launching the
`openvpn` binary with `--management-client --management-hold`, the management protocol (state,
byte counters, log), reconnection handling, error reporting and shutdown. The client container
runs `tests/openvpnlab/probe`, a small program that drives the library exactly as a caller would
and prints JSON status lines.

**Scope note:** OpenVPN is a *library-level* integration. It is not wired into the daemon's
connect API or the desktop/Android UI (see TASKS.md); this lab verifies the library only.

**How:**

```powershell
. .\scripts\devenv.ps1
go test -tags openvpnlab -count=1 -timeout 20m -v ./tests/openvpnlab
```

The test PKI (ECDSA P-256 CA, server and client certificates, plus an unrelated "rogue" CA) is
generated at runtime into `.cache/openvpnlab/<run>/pki` and deleted when the test ends. Evidence
(probe event streams, pings, server log) stays in `.cache/openvpnlab/<run>/`.

## Steps

| Step | What is checked |
| --- | --- |
| sanitizer_rejects_unsafe_profile | A profile with `up /bin/sh` is rejected before OpenVPN is started; no `openvpn` process exists afterwards |
| connect_status_counters | `Start` returns only after the management interface reports `CONNECTED`; tunnel IP from the server pool; ping to the server's tunnel address works; byte counters are non-zero |
| reconnects_after_server_restart | Server container restarted with SIGKILL (no exit notification). The client detects the dead session via `ping-restart`, OpenVPN's management hold is released again automatically, the session's reconnect counter increments (reason `ping-restart`), state returns to `CONNECTED`, ping works |
| server_outage_reports_reconnecting | Server stopped: the session leaves `CONNECTED` (observed `WAIT`); server started again: back to `CONNECTED`, ping works |
| stop_cleans_up | SIGTERM to the caller → `Stop()`; no `openvpn` process and no `tun0` left |
| reports_certificate_errors | Profile trusting the rogue CA: `Start` fails and the returned error carries the certificate-verification failure as its cause; no `openvpn` process left |

## Defects found by this lab and fixed

1. **No reconnection after a server outage.** `--management-hold` applies to *every* restart, not
   only the first start; the library released the hold once, so after a ping-restart OpenVPN
   waited forever. The session now answers every `>HOLD:` with `hold release`.
2. **Status kept saying CONNECTED after OpenVPN exited.** When the management connection closes,
   the session now reports `EXITED` with the last logged error, and `Start` fails immediately
   instead of waiting for the caller's timeout.
3. **Reconnections were invisible to callers.** A restart can complete in under a second, so
   sampling `Status()` missed it. `Session.Reconnects()` now returns a counter and the reason.
4. **Error causes were lost.** The library did not subscribe to the log (`log on`), so failures
   such as certificate errors surfaced only as a timeout. The first certificate failure since the
   last successful connection is now reported as the cause, ahead of later TLS noise
   ("Unroutable control packet", "TLS handshake failed"). Policy: a certificate failure *before*
   the first connection fails `Start` immediately (retrying cannot fix a wrong CA); after a
   successful connection OpenVPN keeps retrying and `LastError()` reports the cause.
5. **Management commands could block forever** if OpenVPN stopped reading; all writes now have a
   deadline and are serialised.

Each fix has a unit test in `networking/openvpn/openvpn_test.go` that drives a scripted
management peer.

## Results

Run 2026-12-10T03:43Z: **PASS, 6/6 steps, 41.8 s** (log `.cache/logs/s2-openvpnlab-final.txt`,
evidence `.cache/openvpnlab/20261210T034322Z/`).

- reconnect after SIGKILL restart of the server: 1 restart, reason `ping-restart`, CONNECTED and
  pinging again after ~11 s (`keepalive 2 10` on the server);
- server stopped: state left CONNECTED (`WAIT`), reconnected after the server started again;
- rogue CA: `Start` failed after 0.56 s with
  `certificate verification failed: VERIFY ERROR: depth=1, error=self-signed certificate in certificate chain: CN=PATRIK lab CA, ...`.

Earlier runs of the same session found defects 1–4 above (run 1: no reconnection after the
restart; run 2: reconnection invisible to sampling; run 3: cause reported as a later TLS error).
