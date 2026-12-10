import { countryName, flag, formatBytes, formatDuration, formatRate, messages } from "@patrik/i18n";
import { Alert, Badge, Button, Card, Stat } from "@patrik/ui";
import type { Vpn } from "../lib/useVpn";
import type { UiSettings } from "../lib/settings";

const tone = { connected: "ok", connecting: "info", reconnecting: "warn", disconnecting: "info", disconnected: "neutral", error: "danger" } as const;

export function HomePage({ vpn, settings, onPickServer }: { vpn: Vpn; settings: UiSettings; onPickServer: () => void }) {
  const l = settings.locale;
  const m = messages(l);
  const st = vpn.status;
  const state = st?.state ?? "disconnected";
  const connected = state === "connected";
  const transitional = state === "connecting" || state === "reconnecting" || state === "disconnecting" || vpn.busy;
  const selected = vpn.local ? undefined : vpn.servers.find((s) => s.id === settings.selectedServer);
  const profile = vpn.local
    ? vpn.profiles.find((p) => p.id === settings.selectedProfile) ?? (vpn.profiles.length === 1 ? vpn.profiles[0] : undefined)
    : undefined;
  const exitHop = st?.hops?.[st.hops.length - 1];

  return (
    <div className="mx-auto flex max-w-lg flex-col gap-5">
      {vpn.serviceError && <Alert tone="danger">{vpn.serviceError}</Alert>}
      {vpn.caps && !vpn.caps.system_wide && <Alert tone="warn">{m.vpn.devMode}</Alert>}
      {st?.blocked_after_unexpected_exit && <Alert tone="warn">{m.state.blockedAfterCrash}</Alert>}

      <div className="flex flex-col items-center gap-4 py-4">
        <Badge tone={tone[state]}>{m.state[state]}</Badge>
        <button
          type="button"
          disabled={transitional || !!vpn.serviceError}
          onClick={() => (connected || state === "reconnecting" || state === "error" ? vpn.disconnect() : vpn.connect())}
          aria-pressed={connected}
          className={`grid h-40 w-40 place-items-center rounded-full border-4 text-lg font-semibold transition-colors disabled:opacity-60 ${
            connected ? "border-ok bg-ok/10 text-ok" : state === "error" ? "border-danger bg-danger/10 text-danger" : "border-brand bg-brand/10 text-brand-strong"
          }`}
          style={connected ? { animation: "pv-pulse 2.5s ease-in-out infinite" } : undefined}
        >
          {transitional ? "…" : connected || state === "error" ? m.common.disconnect : m.common.connect}
        </button>
        <p className="text-sm text-muted">{connected ? m.state.protected : m.state.unprotected}</p>
      </div>

      {(vpn.error || st?.error) && <Alert tone={state === "reconnecting" ? "warn" : "danger"}>{vpn.error ?? st?.error?.message}</Alert>}

      <Card>
        <button type="button" onClick={onPickServer} className="flex w-full items-center justify-between text-start" disabled={connected}>
          <span>
            <span className="block text-xs text-muted">{m.vpn.servers}</span>
            <span className="font-medium">
              {exitHop
                ? `${flag(exitHop.country_code)} ${exitHop.server_name}`
                : vpn.local
                  ? profile?.name ?? m.profiles.pickFirst
                  : selected
                    ? `${flag(selected.country_code)} ${selected.name} · ${countryName(selected.country_code, l)}`
                    : m.vpn.auto}
            </span>
          </span>
          <span className="text-xs text-muted">{vpn.local ? "WireGuard" : settings.protocol === "auto" ? m.vpn.autoProtocol : settings.protocol}</span>
        </button>
        {st?.multihop && st.hops && (
          <p className="mt-2 text-xs text-muted">
            {m.vpn.multihop}: {st.hops.map((h) => `${flag(h.country_code)} ${h.server_name}`).join(" → ")}
          </p>
        )}
      </Card>

      {connected && st && (
        <>
          <div className="grid grid-cols-2 gap-3">
            <Stat label={m.vpn.download} value={formatRate(st.stats.rx_bytes_per_sec, l)} hint={formatBytes(st.stats.rx_bytes, l)} />
            <Stat label={m.vpn.upload} value={formatRate(st.stats.tx_bytes_per_sec, l)} hint={formatBytes(st.stats.tx_bytes, l)} />
            <Stat label={m.vpn.duration} value={formatDuration(st.stats.session_seconds, l)} />
            <Stat label={m.vpn.handshake} value={st.stats.handshake_age_seconds !== undefined ? `${Math.round(st.stats.handshake_age_seconds)} s` : "—"}
              hint={st.kill_switch_active ? `${m.vpn.killSwitch}: ✓` : undefined} />
          </div>
          <p className="text-center text-xs text-muted">
            {m.vpn.localCounters}
            {st.addresses?.length ? ` · ${st.addresses.join(", ")}` : ""}
          </p>
        </>
      )}
      {!connected && !vpn.serviceError && (
        <Button variant="ghost" onClick={onPickServer}>
          {vpn.local ? m.profiles.title : m.vpn.allServers}
        </Button>
      )}
    </div>
  );
}
