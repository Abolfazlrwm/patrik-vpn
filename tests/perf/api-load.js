// k6 load test for the PATRIK VPN control-plane API (local measurements only).
// Driven by scripts/perf-api.ps1, which starts the API and grants the
// operator role. Scenarios run one after another so each endpoint is measured
// in isolation:
//   login      POST /v1/auth/login        (Argon2id password hashing, by design CPU bound)
//   servers    GET  /v1/vpn/servers       (authenticated catalogue read)
//   config     POST /v1/vpn/config        (first issuance incl. node acknowledgement, then reuse)
//   heartbeat  POST /v1/node/heartbeat    (node agents)
// Node agents are simulated by a background scenario that long-polls
// /v1/node/peers (acknowledging peer sets) so configuration issuance sees
// peer_ready like in production.
import http from "k6/http";
import { check, sleep } from "k6";
import crypto from "k6/crypto";
import encoding from "k6/encoding";
import exec from "k6/execution";

const BASE = __ENV.API || "http://127.0.0.1:18580";
const OPS_EMAIL = __ENV.OPS_EMAIL;
const PASSWORD = __ENV.PASSWORD;
const USERS = Number(__ENV.USERS || 40);
const NODES = Number(__ENV.NODES || 8);

export const options = {
  setupTimeout: "5m",
  summaryTrendStats: ["avg", "min", "med", "p(90)", "p(95)", "p(99)", "max"],
  scenarios: {
    agents: { executor: "constant-vus", vus: 1, duration: "150s", exec: "agent", startTime: "0s" },
    login: { executor: "constant-vus", vus: 8, duration: "30s", exec: "login", startTime: "5s" },
    servers: { executor: "constant-vus", vus: 50, duration: "30s", exec: "servers", startTime: "40s" },
    config: { executor: "constant-vus", vus: USERS, duration: "30s", exec: "config", startTime: "75s" },
    heartbeat: { executor: "constant-vus", vus: 20, duration: "30s", exec: "heartbeat", startTime: "110s" },
  },
  thresholds: {
    "http_req_failed{scenario:servers}": ["rate<0.01"],
    "http_req_failed{scenario:heartbeat}": ["rate<0.01"],
    // Lenient bounds; they exist so the summary reports each endpoint separately.
    "http_req_duration{name:login}": ["p(99)<60000"],
    "http_req_duration{name:servers}": ["p(99)<60000"],
    "http_req_duration{name:config_first}": ["p(99)<60000"],
    "http_req_duration{name:config_reuse}": ["p(99)<60000"],
    "http_req_duration{name:heartbeat}": ["p(99)<60000"],
    "http_reqs{name:login}": ["count>0"],
    "http_reqs{name:servers}": ["count>0"],
    "http_reqs{name:config_first}": ["count>0"],
    "http_reqs{name:config_reuse}": ["count>0"],
    "http_reqs{name:heartbeat}": ["count>0"],
    "http_req_failed{name:login}": ["rate<1"],
    "http_req_failed{name:config_reuse}": ["rate<1"],
  },
};

// A fresh documentation-range client address per request: the API trusts
// 127.0.0.1 as a proxy in this setup, so per-IP rate limits apply per
// simulated client instead of to the whole test.
function ip() {
  const r = crypto.randomBytes(3);
  const b = new Uint8Array(r);
  return `100.${64 + (b[0] % 64)}.${b[1]}.${1 + (b[2] % 254)}`;
}

function headers(token, extra) {
  const h = { "Content-Type": "application/json", "X-Forwarded-For": ip() };
  if (token) h.Authorization = token.startsWith("pvn_") ? `Node ${token}` : `Bearer ${token}`;
  return Object.assign(h, extra || {});
}

function post(path, body, token, tags) {
  return http.post(`${BASE}${path}`, JSON.stringify(body), { headers: headers(token), tags });
}

function wgKey() {
  return encoding.b64encode(crypto.randomBytes(32), "std");
}

export function setup() {
  const login = post("/v1/auth/login", { email: OPS_EMAIL, password: PASSWORD, client: "admin" }, null, { name: "setup" });
  if (login.status !== 200) throw new Error(`operator login failed: ${login.status} ${login.body}`);
  const ops = login.json("access_token");
  const nodes = [];
  const servers = [];
  for (let i = 0; i < NODES; i++) {
    const srv = post("/v1/admin/servers", { name: `Perf ${i}`, country_code: "DE", city: `Perf${i}`, tier: "free" }, ops, { name: "setup" });
    if (srv.status !== 201) throw new Error(`create server: ${srv.status} ${srv.body}`);
    const node = post(`/v1/admin/servers/${srv.json("id")}/nodes`, {
      hostname: `perf${i}.nodes.test`, public_ipv4: `10.250.${i}.1`, wg_port: 51820,
      tunnel_ipv4_cidr: `10.${100 + i}.0.0/16`, tunnel_ipv6_cidr: `fd99:${i}::/64`, capacity: 100000,
    }, ops, { name: "setup" });
    if (node.status !== 201) throw new Error(`create node: ${node.status} ${node.body}`);
    const enr = post("/v1/node/enroll", { enrollment_token: node.json("enrollment_token"), wg_public_key: wgKey(), agent_version: "perf", ping_port: 51821 }, null, { name: "setup" });
    if (enr.status !== 200) throw new Error(`enroll: ${enr.status} ${enr.body}`);
    nodes.push(enr.json("credential"));
    servers.push(srv.json("id"));
  }
  const users = [];
  for (let i = 0; i < USERS; i++) {
    const email = `perf-${Date.now()}-${i}@example.com`;
    const reg = post("/v1/auth/register", { email, password: PASSWORD, client: "desktop" }, null, { name: "setup" });
    if (reg.status !== 201) throw new Error(`register: ${reg.status} ${reg.body}`);
    const token = reg.json("access_token");
    const dev = post("/v1/devices", { name: `perf ${i}`, platform: "linux", wg_public_key: wgKey() }, token, { name: "setup" });
    if (dev.status !== 201) throw new Error(`device: ${dev.status} ${dev.body}`);
    users.push({ email, token, device: dev.json("id") });
  }
  return { nodes, servers, users };
}

// Simulated node agents (one VU serves every node so none is left without
// heartbeats): poll for peer-set changes, acknowledging the applied version,
// and send a heartbeat, about twice per second per node.
export function agent(data) {
  const since = data.nodes.map(() => 0);
  const end = Date.now() + 145000;
  while (Date.now() < end) {
    data.nodes.forEach((cred, i) => {
      const res = http.get(`${BASE}/v1/node/peers?since=${since[i]}&wait=0`, { headers: headers(cred), tags: { name: "agent_peers" } });
      if (res.status === 200) since[i] = res.json("version");
      post("/v1/node/heartbeat", { agent_version: "perf", load_percent: 5, peers: [] }, cred, { name: "agent_heartbeat" });
    });
    sleep(0.5);
  }
}

export function login(data) {
  const u = data.users[exec.vu.idInTest % data.users.length];
  const res = post("/v1/auth/login", { email: u.email, password: PASSWORD, client: "web" }, null, { name: "login" });
  check(res, { "login 200": (r) => r.status === 200 });
}

export function servers(data) {
  const u = data.users[exec.vu.idInTest % data.users.length];
  const res = http.get(`${BASE}/v1/vpn/servers`, { headers: headers(u.token), tags: { name: "servers" } });
  check(res, { "servers 200": (r) => r.status === 200 });
}

// Each VU owns one user; the first request issues a new configuration (the
// node must acknowledge the peer), later ones reuse it. The per-user limit
// (30/min, burst 10) bounds throughput by design, so requests are paced.
export function config(data) {
  const u = data.users[(exec.vu.idInTest - 1) % data.users.length];
  const server = data.servers[(exec.vu.idInTest - 1) % data.servers.length];
  const first = exec.vu.iterationInScenario === 0;
  const res = post("/v1/vpn/config", { device_id: u.device, server_id: server, protocol: "wireguard" }, u.token, { name: first ? "config_first" : "config_reuse" });
  check(res, { "config 200": (r) => r.status === 200, "peer ready": (r) => r.status === 200 && r.json("peer_ready") === true });
  sleep(2.2);
}

export function heartbeat(data) {
  const cred = data.nodes[exec.vu.idInTest % data.nodes.length];
  const res = post("/v1/node/heartbeat", { agent_version: "perf", load_percent: 10, peers: [] }, cred, { name: "heartbeat" });
  check(res, { "heartbeat 200": (r) => r.status === 200 });
}
