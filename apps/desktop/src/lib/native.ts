import { invoke, isTauri } from "@tauri-apps/api/core";
import { DEMO, DemoError, demoDaemon } from "./demo";
import type { Capabilities, DaemonSettings, DaemonStatus, Diagnostics, LatencyResult, Candidate, ConnectSettings, ProfileInfo } from "@patrik/api-client";

/** Error returned by the local daemon. */
export class DaemonError extends Error {
  constructor(readonly code: string, message: string, readonly status: number) {
    super(message);
  }
}

interface RawResponse {
  status: number;
  body: string;
}

/** Calls the privileged daemon through the Rust side (which holds the IPC token). */
async function daemon<T>(method: "GET" | "POST" | "PUT" | "DELETE", path: string, body?: unknown): Promise<T> {
  if (DEMO) {
    try {
      return (await demoDaemon(method, path, body)) as T;
    } catch (e) {
      if (e instanceof DemoError) throw new DaemonError(e.code, e.message, e.status);
      throw e;
    }
  }
  if (!isTauri()) throw new DaemonError("not_desktop", "The VPN service is only reachable from the desktop app.", 0);
  let res: RawResponse;
  try {
    res = await invoke<RawResponse>("daemon_request", { method, path, body: body === undefined ? null : JSON.stringify(body) });
  } catch (e) {
    throw new DaemonError("service_unavailable", String(e), 0);
  }
  const parsed = res.body ? (JSON.parse(res.body) as unknown) : undefined;
  if (res.status >= 400) {
    const err = (parsed as { error?: { code: string; message: string } } | undefined)?.error;
    throw new DaemonError(err?.code ?? "daemon_error", err?.message ?? `daemon returned ${res.status}`, res.status);
  }
  return parsed as T;
}

export const daemonApi = {
  status: () => daemon<DaemonStatus>("GET", "/v1/status"),
  capabilities: () => daemon<Capabilities>("GET", "/v1/capabilities"),
  connect: (candidates: Candidate[], settings: ConnectSettings) => daemon<DaemonStatus>("POST", "/v1/connect", { candidates, settings }),
  disconnect: () => daemon<DaemonStatus>("POST", "/v1/disconnect"),
  diagnostics: () => daemon<Diagnostics>("GET", "/v1/diagnostics"),
  publicKey: () => daemon<{ public_key: string }>("GET", "/v1/key"),
  rotateKey: () => daemon<{ pending_public_key: string }>("POST", "/v1/key/rotate"),
  commitKey: () => daemon<{ public_key: string }>("POST", "/v1/key/commit"),
  discardKey: () => daemon<void>("POST", "/v1/key/discard"),
  latency: (targets: { id: string; host: string; port: number }[]) => daemon<{ results: LatencyResult[]; method: string }>("POST", "/v1/latency", { targets }),
  settings: () => daemon<DaemonSettings>("GET", "/v1/settings"),
  saveSettings: (s: DaemonSettings) => daemon<DaemonSettings>("PUT", "/v1/settings", s),
  // Imported WireGuard profiles: the file goes to the daemon once; keys never come back.
  profiles: () => daemon<{ profiles: ProfileInfo[] }>("GET", "/v1/profiles"),
  importProfile: (config: string, name?: string) => daemon<ProfileInfo>("POST", "/v1/profiles", { config, name: name ?? "" }),
  deleteProfile: (id: string) => daemon<void>("DELETE", `/v1/profiles/${encodeURIComponent(id)}`),
  connectProfile: (id: string, settings: ConnectSettings) =>
    daemon<DaemonStatus>("POST", `/v1/profiles/${encodeURIComponent(id)}/connect`, { settings }),
};

/** Refresh token storage in the OS keychain (Windows Credential Manager, macOS Keychain, Secret Service). */
export const secrets = {
  get: async (key: string): Promise<string | null> => (isTauri() ? invoke<string | null>("secret_get", { key }) : null),
  set: async (key: string, value: string): Promise<void> => {
    if (isTauri()) await invoke("secret_set", { key, value });
  },
  remove: async (key: string): Promise<void> => {
    if (isTauri()) await invoke("secret_delete", { key });
  },
};

export interface UpdateStatus {
  enabled: boolean;
  current_version: string;
  available: { version: string; notes: string | null; date: string | null } | null;
}

/** Signed in-app updates (verified by the Rust side before installing). */
export const updates = {
  check: async (): Promise<UpdateStatus> => {
    if (!isTauri()) return { enabled: false, current_version: "", available: null };
    return invoke<UpdateStatus>("update_check");
  },
  /** Resolves false when there is nothing to install; on success the app restarts. */
  install: async (): Promise<boolean> => invoke<boolean>("update_install"),
};

/** Updates the tray icon tooltip/menu with the connection state. */
export async function setTrayState(state: string, server?: string): Promise<void> {
  if (isTauri()) await invoke("set_tray_state", { state, server: server ?? null }).catch(() => undefined);
}

export { isTauri };
