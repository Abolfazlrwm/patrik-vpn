import { useCallback, useEffect, useRef, useState } from "react";
import { describeError, type Capabilities, type DaemonStatus, type Server } from "@patrik/api-client";
import { listen } from "@tauri-apps/api/event";
import { isPermissionGranted, requestPermission, sendNotification } from "@tauri-apps/plugin-notification";
import { messages } from "@patrik/i18n";
import { connect as connectFlow } from "./connect";
import { DaemonError, daemonApi, isTauri, setTrayState } from "./native";
import { useSession } from "./session";
import type { UiSettings } from "./settings";

export interface Vpn {
  status: DaemonStatus | null;
  caps: Capabilities | null;
  servers: Server[];
  serviceError: string | null;
  busy: boolean;
  error: string | null;
  connect: () => Promise<void>;
  disconnect: () => Promise<void>;
  reloadServers: () => Promise<void>;
}

/** Polls the daemon, keeps the server list and drives connect/disconnect. */
export function useVpn(settings: UiSettings): Vpn {
  const { client, ensureDevice, deviceId } = useSession();
  const [status, setStatus] = useState<DaemonStatus | null>(null);
  const [caps, setCaps] = useState<Capabilities | null>(null);
  const [servers, setServers] = useState<Server[]>([]);
  const [serviceError, setServiceError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const lastState = useRef<string | null>(null);
  const m = messages(settings.locale);

  const notify = useCallback(
    async (title: string) => {
      if (!settings.notifications || !isTauri()) return;
      let ok = await isPermissionGranted();
      if (!ok) ok = (await requestPermission()) === "granted";
      if (ok) sendNotification({ title: m.common.appName, body: title });
    },
    [settings.notifications, m.common.appName],
  );

  const poll = useCallback(async () => {
    try {
      const s = await daemonApi.status();
      setStatus(s);
      setServiceError(null);
      if (lastState.current && lastState.current !== s.state) {
        if (s.state === "connected") void notify(m.state.connected);
        if (s.state === "reconnecting") void notify(m.state.reconnecting);
        if (s.state === "error" && s.error) void notify(s.error.message);
      }
      lastState.current = s.state;
      const hop = s.hops?.[s.hops.length - 1];
      void setTrayState(s.state, hop?.server_name);
    } catch (e) {
      setServiceError(e instanceof DaemonError && e.code !== "service_unavailable" ? e.message : m.vpn.serviceMissing);
    }
  }, [notify, m]);

  useEffect(() => {
    daemonApi.capabilities().then(setCaps).catch(() => setCaps(null));
    void poll();
    const t = setInterval(poll, 1000);
    return () => clearInterval(t);
  }, [poll]);

  const reloadServers = useCallback(async () => {
    try {
      setServers((await client.vpn.servers()).servers);
    } catch (e) {
      setError(describeError(e));
    }
  }, [client]);

  useEffect(() => {
    void reloadServers();
    const t = setInterval(reloadServers, 60_000);
    return () => clearInterval(t);
  }, [reloadServers]);

  const connect = useCallback(async () => {
    setBusy(true);
    setError(null);
    try {
      const id = deviceId ?? (await ensureDevice());
      setStatus(await connectFlow(client, id, servers, settings));
    } catch (e) {
      // A stale device registration (revoked elsewhere) is repaired once.
      if (e instanceof Error && /device_not_found|device_not_bound/.test(String((e as { code?: string }).code ?? e.message))) {
        try {
          const id = await ensureDevice();
          setStatus(await connectFlow(client, id, servers, settings));
          return;
        } catch (e2) {
          setError(describeError(e2));
          return;
        }
      }
      setError(describeError(e));
    } finally {
      setBusy(false);
    }
  }, [client, deviceId, ensureDevice, servers, settings]);

  const disconnect = useCallback(async () => {
    setBusy(true);
    try {
      const s = await daemonApi.disconnect();
      setStatus(s);
      if (deviceId) void client.devices.reportStatus(deviceId, { event: "disconnected", rx_bytes: status?.stats.rx_bytes, tx_bytes: status?.stats.tx_bytes }).catch(() => undefined);
    } catch (e) {
      setError(describeError(e));
    } finally {
      setBusy(false);
    }
  }, [client, deviceId, status]);

  // Tray menu actions are forwarded from Rust as events.
  useEffect(() => {
    if (!isTauri()) return;
    const un = Promise.all([listen("tray-connect", () => void connect()), listen("tray-disconnect", () => void disconnect())]);
    return () => {
      void un.then((fns) => fns.forEach((f) => f()));
    };
  }, [connect, disconnect]);

  return { status, caps, servers, serviceError, busy, error, connect, disconnect, reloadServers };
}
