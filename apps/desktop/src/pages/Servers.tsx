import { useMemo, useState } from "react";
import type { LatencyResult } from "@patrik/api-client";
import { countryName, flag, formatNumber, messages } from "@patrik/i18n";
import { Badge, Button, Input, Tabs } from "@patrik/ui";
import { measure } from "../lib/connect";
import type { UiSettings } from "../lib/settings";
import type { Vpn } from "../lib/useVpn";

export function ServersPage({ vpn, settings, update, onChosen }: { vpn: Vpn; settings: UiSettings; update: (p: Partial<UiSettings>) => void; onChosen: () => void }) {
  const l = settings.locale;
  const m = messages(l);
  const [q, setQ] = useState("");
  const [view, setView] = useState<"all" | "favorites" | "recent">("all");
  const [lat, setLat] = useState<Record<string, LatencyResult>>({});
  const [measuring, setMeasuring] = useState(false);

  const list = useMemo(() => {
    const needle = q.trim().toLowerCase();
    let s = vpn.servers.filter((x) =>
      !needle || x.name.toLowerCase().includes(needle) || x.city.toLowerCase().includes(needle) || countryName(x.country_code, l).toLowerCase().includes(needle) || x.country_code.toLowerCase() === needle,
    );
    if (view === "favorites") s = s.filter((x) => settings.favorites.includes(x.id));
    if (view === "recent") s = settings.recent.map((id) => s.find((x) => x.id === id)).filter((x): x is NonNullable<typeof x> => !!x);
    return s;
  }, [vpn.servers, q, view, settings.favorites, settings.recent, l]);

  const choose = (id: string | null) => {
    update({ selectedServer: id, recent: id ? [id, ...settings.recent.filter((r) => r !== id)].slice(0, 8) : settings.recent });
    onChosen();
  };

  return (
    <div className="mx-auto flex max-w-2xl flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <Input aria-label={m.common.search} placeholder={m.common.search} value={q} onChange={(e) => setQ(e.target.value)} className="flex-1" />
        <Button
          variant="secondary"
          loading={measuring}
          onClick={async () => {
            setMeasuring(true);
            try {
              const r = await measure(vpn.servers);
              setLat(Object.fromEntries(r.map((x) => [x.server_id, x])));
            } finally {
              setMeasuring(false);
            }
          }}
        >
          {m.vpn.latency}
        </Button>
      </div>
      <Tabs value={view} onChange={setView} items={[{ value: "all", label: m.vpn.allServers }, { value: "favorites", label: m.vpn.favorites }, { value: "recent", label: m.vpn.recent }]} />
      <button type="button" onClick={() => choose(null)}
        className={`rounded-xl border p-4 text-start ${settings.selectedServer === null ? "border-brand" : "border-border"} bg-surface hover:border-brand`}>
        <span className="font-medium">⚡ {m.vpn.auto}</span>
        <span className="block text-xs text-muted">{m.vpn.autoHint}</span>
      </button>
      {list.length === 0 && <p className="py-8 text-center text-sm text-muted">{m.vpn.noServers}</p>}
      <ul className="flex flex-col gap-2">
        {list.map((s) => {
          const fav = settings.favorites.includes(s.id);
          const r = lat[s.id];
          return (
            <li key={s.id} className={`flex items-center gap-3 rounded-xl border p-3 ${settings.selectedServer === s.id ? "border-brand" : "border-border"} bg-surface`}>
              <button type="button" aria-label={m.vpn.favorites} aria-pressed={fav} className={fav ? "text-warn" : "text-muted"}
                onClick={() => update({ favorites: fav ? settings.favorites.filter((f) => f !== s.id) : [...settings.favorites, s.id] })}>
                ★
              </button>
              <button type="button" disabled={s.status !== "online"} onClick={() => choose(s.id)} className="flex flex-1 items-center justify-between text-start disabled:opacity-50">
                <span>
                  <span className="font-medium">{flag(s.country_code)} {s.name}</span>
                  <span className="block text-xs text-muted">{s.city}, {countryName(s.country_code, l)}</span>
                </span>
                <span className="flex items-center gap-2 text-xs">
                  {s.tier === "premium" && <Badge tone="brand">{m.common.premium}</Badge>}
                  {s.status !== "online" ? (
                    <Badge tone={s.status === "maintenance" ? "warn" : "danger"}>{m.common[s.status]}</Badge>
                  ) : (
                    <span className="text-muted">{m.vpn.load} {formatNumber(Math.round(s.load_percent), l)}%</span>
                  )}
                  {r && <span className="tabular-nums">{r.rtt_ms !== null ? `${formatNumber(Math.round(r.rtt_ms), l)} ms` : "—"}</span>}
                </span>
              </button>
            </li>
          );
        })}
      </ul>
      <p className="text-xs text-muted">{m.vpn.latency}: {m.vpn.measured}</p>
    </div>
  );
}
