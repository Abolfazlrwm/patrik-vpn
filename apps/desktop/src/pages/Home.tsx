import { useEffect, useState } from "react";
import { countryName, fill, flag, formatBytes, formatDuration, formatRate, messages } from "@patrik/i18n";
import { Alert } from "@patrik/ui";
import type { Vpn } from "../lib/useVpn";
import { DEMO } from "../lib/demo";
import type { UiSettings } from "../lib/settings";

const SPARK_POINTS = 48;

export function HomePage({ vpn, settings, onPickServer }: { vpn: Vpn; settings: UiSettings; onPickServer: () => void }) {
  const l = settings.locale;
  const m = messages(l);
  const st = vpn.status;
  const state = st?.state ?? "disconnected";
  const connected = state === "connected";
  const transitional = state === "connecting" || state === "reconnecting" || state === "disconnecting" || vpn.busy;
  const exitHop = st?.hops?.[st.hops.length - 1];
  const selected = vpn.local ? undefined : vpn.servers.find((s) => s.id === settings.selectedServer);
  const profile = vpn.local
    ? vpn.profiles.find((p) => p.id === settings.selectedProfile) ?? (vpn.profiles.length === 1 ? vpn.profiles[0] : undefined)
    : undefined;
  const exitName = exitHop?.server_name ?? profile?.name ?? (selected ? selected.name : vpn.local ? m.profiles.pickFirst : m.vpn.auto);
  const exitDetail = profile ? profile.endpoint : selected ? `${flag(selected.country_code)} ${countryName(selected.country_code, l)}` : exitHop?.protocol ?? "";

  // Rolling throughput history for the sparklines (local device counters).
  const [rx, setRx] = useState<number[]>([]);
  const [tx, setTx] = useState<number[]>([]);
  useEffect(() => {
    if (!connected || !st) {
      setRx([]);
      setTx([]);
      return;
    }
    setRx((h) => [...h, st.stats.rx_bytes_per_sec].slice(-SPARK_POINTS));
    setTx((h) => [...h, st.stats.tx_bytes_per_sec].slice(-SPARK_POINTS));
  }, [connected, st]);

  const headline = connected ? m.vpn.headlineOn : transitional ? m.state[state === "disconnected" ? "connecting" : state] : m.vpn.headlineOff;
  const toggle = () => (connected || state === "reconnecting" || state === "error" ? vpn.disconnect() : vpn.connect());

  return (
    <div className="mx-auto flex max-w-lg flex-col gap-6">
      {vpn.serviceError && <Alert tone="danger">{vpn.serviceError}</Alert>}
      {vpn.caps && !vpn.caps.system_wide && <Alert tone="warn">{m.vpn.devMode}</Alert>}
      {st?.blocked_after_unexpected_exit && <Alert tone="warn">{m.state.blockedAfterCrash}</Alert>}

      <section aria-live="polite">
        <p className="pv-label flex items-center gap-2">
          <span aria-hidden className={`inline-block h-1.5 w-1.5 ${connected ? "bg-ok" : state === "error" ? "bg-danger" : "bg-muted"} ${transitional ? "pv-breathe" : ""}`} />
          {connected ? m.vpn.statusSecure : state === "error" ? m.state.error : m.vpn.statusOpen}
        </p>
        <h1 className={`mt-2 text-[2.6rem] font-semibold leading-none tracking-[-0.035em] ${connected ? "text-text" : "text-text/90"}`}>{headline}</h1>
        <p className="mt-3 text-sm text-muted">
          {connected ? fill(m.vpn.leavingVia, { server: exitName }) : m.vpn.directTraffic}
          {connected && st?.addresses?.length ? <span className="pv-num"> · {st.addresses[0]}</span> : null}
        </p>
      </section>

      <Route connected={connected} pending={transitional} labels={[m.vpn.routeDevice, exitName, m.vpn.routeInternet]} />

      <button
        type="button"
        role="switch"
        aria-checked={connected}
        disabled={transitional || !!vpn.serviceError}
        onClick={toggle}
        className={`pv-power relative h-16 w-full overflow-hidden rounded-lg border text-sm font-medium disabled:cursor-wait ${
          connected ? "border-brand bg-brand/10 text-text" : state === "error" ? "border-danger/60 bg-danger/5" : "border-border bg-surface hover:border-muted"
        }`}
      >
        <span
          aria-hidden
          className={`pv-power-knob absolute top-1.5 bottom-1.5 w-14 rounded-md ${connected ? "bg-brand" : "bg-surface-2"} ${transitional ? "pv-breathe" : ""}`}
          style={{ insetInlineStart: connected ? "calc(100% - 3.5rem - 0.375rem)" : "0.375rem" }}
        >
          <svg viewBox="0 0 24 24" className={`m-auto mt-[0.9rem] h-5 w-5 ${connected ? "text-brand-contrast" : "text-muted"}`} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
            <path d="M12 3v8" />
            <path d="M6.3 6.8a8 8 0 1 0 11.4 0" />
          </svg>
        </span>
        <span className={connected ? "pe-16" : "ps-16"}>
          {transitional ? m.state[state === "disconnected" ? "connecting" : state] : connected || state === "error" ? m.common.disconnect : m.common.connect}
        </span>
      </button>

      {(vpn.error || st?.error) && <Alert tone={state === "reconnecting" ? "warn" : "danger"}>{vpn.error ?? st?.error?.message}</Alert>}

      <button
        type="button"
        onClick={onPickServer}
        disabled={connected}
        className="group flex items-center justify-between border-y border-border py-4 text-start disabled:cursor-default"
      >
        <span className="min-w-0">
          <span className="pv-label block">{m.vpn.exit}</span>
          <span className="mt-1 block truncate font-medium">{exitName}</span>
          {exitDetail && <span className="pv-num block truncate text-xs text-muted" dir="ltr">{exitDetail}</span>}
        </span>
        <span className="flex items-center gap-3">
          <span className="pv-label">{vpn.local ? "WireGuard" : settings.protocol === "auto" ? m.vpn.autoProtocol : settings.protocol}</span>
          {!connected && <span className="text-sm text-brand-strong group-hover:underline">{m.vpn.change} ›</span>}
        </span>
      </button>

      <section className="grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-border bg-border" aria-label={m.vpn.localCounters}>
        <Readout label={m.vpn.download} value={connected && st ? formatRate(st.stats.rx_bytes_per_sec, l) : "—"} hint={connected && st ? formatBytes(st.stats.rx_bytes, l) : undefined} spark={rx} />
        <Readout label={m.vpn.upload} value={connected && st ? formatRate(st.stats.tx_bytes_per_sec, l) : "—"} hint={connected && st ? formatBytes(st.stats.tx_bytes, l) : undefined} spark={tx} />
        <Readout label={m.vpn.duration} value={connected && st ? formatDuration(st.stats.session_seconds, l) : "—"} />
        <Readout
          label={m.vpn.handshake}
          value={connected && st?.stats.handshake_age_seconds !== undefined ? `${Math.round(st.stats.handshake_age_seconds)} s` : "—"}
          hint={st?.kill_switch_active ? `${m.vpn.killSwitch} · on` : undefined}
        />
      </section>
      <p className="pv-label -mt-3 normal-case tracking-normal">{DEMO ? "Simulated counters · demo build" : m.vpn.localCounters}</p>
    </div>
  );
}

function Readout({ label, value, hint, spark }: { label: string; value: string; hint?: string; spark?: number[] }) {
  return (
    <div className="relative bg-surface p-4">
      <p className="pv-label">{label}</p>
      <p className="pv-num mt-2 text-lg text-text">{value}</p>
      {hint && <p className="pv-num mt-0.5 text-xs text-muted">{hint}</p>}
      {spark && spark.length > 1 && <Spark values={spark} />}
    </div>
  );
}

function Spark({ values }: { values: number[] }) {
  const max = Math.max(...values, 1);
  const step = 100 / (SPARK_POINTS - 1);
  const offset = (SPARK_POINTS - values.length) * step;
  const pts = values.map((v, i) => `${(offset + i * step).toFixed(2)},${(28 - (v / max) * 24).toFixed(2)}`).join(" ");
  return (
    <svg aria-hidden viewBox="0 0 100 30" preserveAspectRatio="none" className="absolute inset-x-0 bottom-0 h-8 w-full opacity-70">
      <polyline points={pts} fill="none" stroke="var(--pv-brand)" strokeWidth="1.2" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

/** Device → exit server → internet. Disconnected traffic goes straight out. */
function Route({ connected, pending, labels }: { connected: boolean; pending: boolean; labels: [string, string, string] }) {
  const live = "var(--pv-brand)";
  const idle = "var(--pv-border)";
  return (
    <figure className="select-none" aria-hidden>
      <svg viewBox="0 0 320 54" className="w-full">
        {connected ? (
          <>
            <line x1="14" y1="18" x2="160" y2="18" stroke={live} strokeWidth="1.5" className="pv-route-live" />
            <line x1="160" y1="18" x2="306" y2="18" stroke={live} strokeWidth="1.5" className="pv-route-live" />
          </>
        ) : (
          <path d="M14 18 C 90 52, 230 52, 306 18" fill="none" stroke={pending ? live : "var(--pv-muted)"} strokeWidth="1.2" strokeDasharray="3 5" className={pending ? "pv-route-live" : ""} />
        )}
        <rect x="8" y="12" width="12" height="12" fill="var(--pv-surface)" stroke={connected ? live : "var(--pv-muted)"} strokeWidth="1.5" />
        <rect x="153" y="11" width="14" height="14" transform="rotate(45 160 18)" fill={connected ? live : "var(--pv-surface)"} stroke={connected ? live : idle} strokeWidth="1.5" />
        <circle cx="306" cy="18" r="6.5" fill="var(--pv-surface)" stroke={connected ? live : "var(--pv-muted)"} strokeWidth="1.5" />
      </svg>
      <figcaption className="pv-label -mt-3 grid grid-cols-3 normal-case tracking-normal">
        <span className="truncate">{labels[0]}</span>
        <span className={`truncate text-center ${connected ? "text-text" : ""}`}>{labels[1]}</span>
        <span className="truncate text-end">{labels[2]}</span>
      </figcaption>
    </figure>
  );
}
