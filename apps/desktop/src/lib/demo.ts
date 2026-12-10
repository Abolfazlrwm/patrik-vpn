/**
 * Browser demo of the desktop app (GitHub Pages build, VITE_DEMO=1).
 *
 * Answers the same loopback API as networking/daemon with simulated data so the
 * real UI can be explored without installing the privileged service. Nothing
 * leaves the browser: imported files are parsed locally for display and never
 * stored or sent, and no tunnel is created. The UI marks the build as a demo.
 */
import type { Capabilities, DaemonSettings, DaemonStatus, Diagnostics, ProfileInfo } from "@patrik/api-client";

export const DEMO = import.meta.env.VITE_DEMO === "1";

type State = DaemonStatus["state"];

const sample: ProfileInfo[] = [
  {
    id: "a41c9e07d2b35f18",
    name: "Frankfurt · Hetzner",
    endpoint: "fra.vpn.example.net:51820",
    addresses: ["10.66.66.2/32"],
    dns: ["1.1.1.1", "1.0.0.1"],
    allowed_ips: ["0.0.0.0/0", "::/0"],
    full_tunnel: true,
    public_key: "demo",
    has_preshared_key: true,
    ignored: [],
    imported_at: "2026-11-28T18:04:00Z",
  },
  {
    id: "7be0d55c19a4e263",
    name: "Amsterdam · wg-easy",
    endpoint: "203.0.113.24:51820",
    addresses: ["10.8.0.7/24"],
    dns: ["9.9.9.9"],
    allowed_ips: ["0.0.0.0/0", "::/0"],
    full_tunnel: true,
    public_key: "demo",
    has_preshared_key: true,
    ignored: ["PostUp"],
    imported_at: "2026-12-02T09:41:00Z",
  },
  {
    id: "c3f8a2916e07bd45",
    name: "Home router",
    endpoint: "home.example.org:51820",
    addresses: ["192.168.27.4/32"],
    dns: [],
    allowed_ips: ["192.168.27.0/24"],
    full_tunnel: false,
    public_key: "demo",
    has_preshared_key: false,
    ignored: [],
    imported_at: "2026-12-06T21:15:00Z",
  },
];

const sim = {
  profiles: [...sample],
  state: "disconnected" as State,
  since: new Date().toISOString(),
  profileId: null as string | null,
  connectedAt: 0,
  rx: 0,
  tx: 0,
  rxRate: 0,
  txRate: 0,
  lastTick: 0,
  handshakeAt: 0,
  killSwitch: false,
  settings: { auto_connect: false, always_require_vpn: false } as DaemonSettings,
};

// "?connected" opens the demo in the connected state (used for README screenshots).
if (DEMO && typeof location !== "undefined" && new URLSearchParams(location.search).has("connected")) {
  sim.profileId = sample[0]!.id;
  sim.state = "connected";
  sim.connectedAt = Date.now() - 754_000;
  sim.handshakeAt = Date.now() - 41_000;
  sim.lastTick = Date.now();
  sim.rx = 182_400_000;
  sim.tx = 9_870_000;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

function setState(s: State) {
  if (sim.state !== s) sim.since = new Date().toISOString();
  sim.state = s;
}

/** Throughput that wanders like a real browsing session (bursty downloads, small uploads). */
function tick() {
  const now = Date.now();
  if (sim.state !== "connected") {
    sim.lastTick = now;
    return;
  }
  const dt = Math.max(0, (now - sim.lastTick) / 1000);
  sim.lastTick = now;
  const t = now / 1000;
  const burst = Math.max(0, Math.sin(t / 3.1) + Math.sin(t / 7.3) * 0.6);
  sim.rxRate = 18_000 + burst * 420_000 + Math.random() * 60_000;
  sim.txRate = 4_000 + burst * 38_000 + Math.random() * 9_000;
  sim.rx += sim.rxRate * dt;
  sim.tx += sim.txRate * dt;
  if (now - sim.handshakeAt > 120_000) sim.handshakeAt = now; // WireGuard re-keys every 2 minutes
}

function status(): DaemonStatus {
  tick();
  const p = sim.profiles.find((x) => x.id === sim.profileId);
  const connected = sim.state === "connected";
  const now = Date.now();
  return {
    state: sim.state,
    since: sim.since,
    hops: p && sim.state !== "disconnected"
      ? [{ role: "single", server_id: `profile-${p.id}`, server_name: p.name, country_code: "", protocol: "wireguard", transport: "udp" }]
      : null,
    multihop: false,
    addresses: connected && p ? p.addresses : null,
    dns: connected && p ? p.dns : null,
    kill_switch_active: sim.killSwitch && sim.state !== "disconnected",
    last_handshake: connected ? new Date(sim.handshakeAt).toISOString() : undefined,
    reconnect_attempt: 0,
    config_id: p ? `profile-${p.id}` : undefined,
    stats: {
      rx_bytes: Math.round(sim.rx),
      tx_bytes: Math.round(sim.tx),
      rx_bytes_per_sec: connected ? sim.rxRate : 0,
      tx_bytes_per_sec: connected ? sim.txRate : 0,
      session_seconds: connected ? (now - sim.connectedAt) / 1000 : 0,
      handshake_age_seconds: connected ? (now - sim.handshakeAt) / 1000 : undefined,
      source: "demo",
    },
    blocked_after_unexpected_exit: false,
    settings: sim.settings,
  };
}

const capabilities: Capabilities = {
  version: "0.1.0-demo",
  platform: "windows",
  capabilities: { kill_switch: true, strict_dns: true, dns_control: true, ipv6: true, app_split_tunnel: false, cidr_split_tunnel: true, requires_admin: true },
  xray_available: false,
  system_wide: true,
};

function diagnostics(): Diagnostics {
  const connected = sim.state === "connected";
  const age = Math.round((Date.now() - sim.handshakeAt) / 1000);
  return {
    generated_at: new Date().toISOString(),
    platform: "windows",
    state: sim.state,
    checks: connected
      ? [
          { id: "handshake", status: "pass", detail: `last handshake ${age}s ago` },
          { id: "transport", status: "pass", detail: "transport udp healthy" },
          { id: "dns_tunnel", status: "pass", detail: "tunnel resolver answered in 23ms" },
          { id: "dns_leak", status: "pass", detail: "system resolvers point into the tunnel" },
          { id: "ipv6", status: "pass", detail: "IPv6 is routed into the tunnel" },
          { id: "kill_switch", status: sim.killSwitch ? "pass" : "warn", detail: sim.killSwitch ? "WFP filters active" : "disabled" },
        ]
      : [
          { id: "service", status: "pass", detail: "PatrikVPN service running" },
          { id: "tunnel", status: "skip", detail: "not connected" },
        ],
  };
}

function demoImport(config: string, name: string): ProfileInfo {
  if (!/\[Interface\]/i.test(config) || !/\[Peer\]/i.test(config)) throw new DemoError(422, "invalid_configuration", "missing [Interface] or [Peer] section");
  const get = (key: string) => new RegExp(`^\\s*${key}\\s*=\\s*(.+)$`, "im").exec(config)?.[1]?.trim();
  const endpoint = get("Endpoint");
  if (!endpoint) throw new DemoError(422, "invalid_configuration", "missing [Peer] Endpoint");
  const list = (v?: string) => (v ? v.split(",").map((s) => s.trim()).filter(Boolean) : []);
  const allowed = list(get("AllowedIPs"));
  const p: ProfileInfo = {
    id: Math.random().toString(16).slice(2, 18).padEnd(16, "0"),
    name: name || endpoint.replace(/:\d+$/, ""),
    endpoint,
    addresses: list(get("Address")),
    dns: list(get("DNS")).filter((d) => /^[\d.:a-f]+$/i.test(d)),
    allowed_ips: allowed,
    full_tunnel: allowed.includes("0.0.0.0/0"),
    public_key: "demo",
    has_preshared_key: !!get("PresharedKey"),
    ignored: ["PreUp", "PostUp", "PreDown", "PostDown"].filter((k) => get(k)),
    imported_at: new Date().toISOString(),
  };
  sim.profiles.push(p);
  return p;
}

export class DemoError extends Error {
  constructor(readonly status: number, readonly code: string, message: string) {
    super(message);
  }
}

/** Simulated daemon endpoint: same paths and payloads as networking/daemon/api.go. */
export async function demoDaemon(method: string, path: string, body?: unknown): Promise<unknown> {
  await sleep(120 + Math.random() * 160);
  const b = (body ?? {}) as Record<string, unknown>;
  const profileMatch = /^\/v1\/profiles\/([0-9a-f]+)(\/connect)?$/.exec(path);
  if (method === "GET" && path === "/v1/status") return status();
  if (method === "GET" && path === "/v1/capabilities") return capabilities;
  if (method === "GET" && path === "/v1/diagnostics") return diagnostics();
  if (method === "GET" && path === "/v1/settings") return sim.settings;
  if (method === "PUT" && path === "/v1/settings") return (sim.settings = b as unknown as DaemonSettings);
  if (method === "GET" && path === "/v1/profiles") return { profiles: sim.profiles };
  if (method === "POST" && path === "/v1/profiles") return demoImport(String(b.config ?? ""), String(b.name ?? "").trim());
  if (method === "DELETE" && profileMatch && !profileMatch[2]) {
    sim.profiles = sim.profiles.filter((p) => p.id !== profileMatch[1]);
    return undefined;
  }
  if (method === "POST" && profileMatch?.[2]) {
    const p = sim.profiles.find((x) => x.id === profileMatch[1]);
    if (!p) throw new DemoError(404, "profile_not_found", "profile not found");
    sim.profileId = p.id;
    sim.killSwitch = !!(b.settings as { kill_switch?: boolean } | undefined)?.kill_switch;
    setState("connecting");
    await sleep(1300 + Math.random() * 700);
    sim.rx = 0;
    sim.tx = 0;
    sim.connectedAt = sim.handshakeAt = sim.lastTick = Date.now();
    setState("connected");
    return status();
  }
  if (method === "POST" && path === "/v1/disconnect") {
    setState("disconnecting");
    await sleep(450);
    setState("disconnected");
    sim.killSwitch = false;
    return status();
  }
  if (method === "POST" && path === "/v1/latency") {
    const targets = (b.targets as { id: string }[]) ?? [];
    return { results: targets.map((t) => ({ server_id: t.id, rtt_ms: 18 + Math.round(Math.random() * 70), failed: false })), method: "tcp-connect" };
  }
  if (method === "GET" && path === "/v1/key") return { public_key: "demo" };
  throw new DemoError(404, "not_found", `${method} ${path} is not available in the demo`);
}
