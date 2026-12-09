import type { Candidate, PatrikClient, Server } from "@patrik/api-client";
import { connectSettings, type UiSettings } from "./settings";
import { daemonApi } from "./native";

export interface ConnectPlan {
  primary: Server;
  candidates: Candidate[];
}

/** Measures latency (TCP connect, via the daemon) to every online server. */
export async function measure(servers: Server[]) {
  const targets = servers.filter((s) => s.status === "online" && s.ping).map((s) => ({ id: s.id, host: s.ping!.host, port: s.ping!.port }));
  if (targets.length === 0) return [];
  const { results } = await daemonApi.latency(targets);
  return results;
}

/**
 * Builds the ordered candidate list: the chosen (or best-scored) server first,
 * followed by up to two fallbacks for automatic failover. Configurations are
 * issued by the API (public parameters only).
 */
export async function planConnection(client: PatrikClient, deviceId: string, servers: Server[], s: UiSettings): Promise<ConnectPlan> {
  const protocol = s.protocol === "auto" ? "wireguard" : s.protocol;
  const latencies = await measure(servers).catch(() => []);
  const { ranking } = await client.vpn.recommend({
    protocol,
    latencies: latencies.map((l) => ({ server_id: l.server_id, rtt_ms: l.rtt_ms, failed: l.failed })),
  });
  const eligible = ranking.filter((r) => !r.excluded).map((r) => r.server_id);
  let order = eligible;
  if (s.selectedServer) order = [s.selectedServer, ...eligible.filter((id) => id !== s.selectedServer)];
  const ids = order.slice(0, 3);
  if (ids.length === 0) throw new Error("No server is available for your plan and protocol right now.");

  const entry = s.multihop && s.multihopEntry ? s.multihopEntry : undefined;
  const results = await Promise.allSettled(
    ids.map((id) => client.vpn.config({ device_id: deviceId, server_id: id, protocol, entry_server_id: entry && entry !== id ? entry : undefined })),
  );
  const candidates: Candidate[] = [];
  let firstError: unknown = null;
  results.forEach((r) => {
    if (r.status === "fulfilled") candidates.push({ config: r.value.config, entry: r.value.entry });
    else firstError ??= r.reason;
  });
  if (candidates.length === 0) throw firstError ?? new Error("Could not obtain a configuration.");
  const primary = servers.find((x) => x.id === candidates[0]!.config.server_id) ?? servers[0]!;
  return { primary, candidates };
}

export async function connect(client: PatrikClient, deviceId: string, servers: Server[], s: UiSettings) {
  const plan = await planConnection(client, deviceId, servers, s);
  const status = await daemonApi.connect(plan.candidates, connectSettings(s));
  const hop = status.hops?.[status.hops.length - 1];
  void client.devices.reportStatus(deviceId, { event: "connected", server_id: hop?.server_id, protocol: hop?.protocol, client_version: "0.1.0" }).catch(() => undefined);
  return status;
}
