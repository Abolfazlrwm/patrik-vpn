# Performance (local measurements)

These are **local measurements on a developer laptop**, not a capacity statement for production.
Nothing here is extrapolated.

## Setup

| | |
| --- | --- |
| Machine | 12th Gen Intel Core i5-1235U (10 cores / 12 threads), 15.7 GB RAM, Windows 11 Pro 10.0.26300; the machine was also in interactive use during the runs |
| API | native Windows build of `backend/cmd/api` (current `main`), JSON request logging on |
| Data stores | PostgreSQL 17 and Redis 7 in Docker Desktop (WSL2) on the same machine, fresh database `patrik_perf` |
| Load generator | k6 v2.4.0 on the same machine (`tests/perf/api-load.js`, driver `scripts/perf-api.ps1`) |
| Data | 40 users with one device each, 8 servers with one node each; a k6 VU simulates the 8 node agents (peer polling with acknowledgement + heartbeats, ~2/s per node) |

Each scenario runs alone for 30 s after the previous one ends (the agent simulation runs throughout).
Client addresses are randomised per request through a trusted-proxy header so that per-IP rate
limits apply per simulated client, as in production behind the reverse proxy.

## Results — run 2026-12-10T07:58Z (`.cache/perf/20261210T075825Z/`)

| Endpoint | Concurrency | Requests | Throughput | p50 | p95 | p99 | max | Errors |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `POST /v1/auth/login` (Argon2id) | 8 VUs, no think time | 1,242 | 6.6 req/s* | 167 ms | 362 ms | 540 ms | 939 ms | 0 |
| `GET /v1/vpn/servers` | 50 VUs, no think time | 43,741 | 233.6 req/s* | 26.8 ms | 74.5 ms | 135 ms | 269 ms | 0 |
| `POST /v1/vpn/config` — first issuance (incl. node acknowledgement) | 40 VUs | 40 | — | 2.53 s | 2.71 s | 2.72 s | 2.72 s | 0 |
| `POST /v1/vpn/config` — repeat request (before the fix below) | 40 VUs, 2.2 s pacing | 280 | — | 1.45 s | 2.08 s | 2.13 s | 2.14 s | 0 |
| `POST /v1/node/heartbeat` | 20 VUs, no think time | 5,871 | 31.4 req/s* | 88.5 ms | 207 ms | 290 ms | 446 ms | 0 |

\* Throughput is averaged over the whole 187 s test (k6 reports rates per test, not per scenario);
divide by the 30 s scenario window for the rate during the scenario (login ≈ 41 req/s,
server list ≈ 1,458 req/s, heartbeats ≈ 196 req/s).

Configuration issuance is bounded by design: the per-user limit (30/min, burst 10) and the wait
for the node to acknowledge the peer (`peer_ready`). Its latency in this harness is dominated by
the simulated agents' polling cycle (~1.3 s for 8 nodes), not by API processing; a real node agent
long-polls and is woken immediately (see the Redis fan-out test: 0.6 s between replicas).

## Finding fixed after the measurement

Repeat configuration requests (every client connect re-requests its configuration) bumped the
node's peer-set version even when nothing had changed, forcing the node to reload its peer set and
making the client wait for a fresh acknowledgement — visible above as a 1.45 s median for an
unchanged configuration. `ensureConfig` now leaves the version alone when the configuration is
unchanged and only waits until the node has applied the current version. Covered by
`TestDevicesConfigsAndNodes`, `TestConcurrentConfigIssuance` and the real-tunnel E2E tests.

## Earlier runs

- Run 1 (07:44Z) had 90 × 503 `server_unavailable` on configuration issuance: a bug in the load
  script (agent VUs were mapped by global VU id, leaving two nodes without heartbeats, so their
  servers were correctly reported offline). Fixed in the script; not an API defect.
- Run 2 (07:54Z) without per-endpoint statistics; 357/360 configuration requests succeeded, 3
  were rate limited (429) as designed.

## Not measured

Tunnel throughput (iperf3 between containers), memory profiles of the daemon and node agent,
behaviour with more than one API replica under load, and anything on server-grade hardware.
