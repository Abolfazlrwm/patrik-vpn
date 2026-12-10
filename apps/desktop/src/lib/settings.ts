import { useCallback, useEffect, useState } from "react";
import type { ConnectSettings, PrivacyMode } from "@patrik/api-client";
import type { Locale } from "@patrik/i18n";
import { DEMO } from "./demo";

export interface UiSettings {
  /** "local" = own WireGuard servers (imported .conf, no account); null = not chosen yet. */
  mode: "account" | "local" | null;
  selectedProfile: string | null;
  locale: Locale;
  theme: "dark" | "light";
  privacyMode: "standard" | "enhanced" | "maximum" | "custom";
  protocol: string; // "auto" | protocol id
  killSwitch: boolean;
  strictDns: boolean;
  blockIpv6: boolean;
  allowLan: boolean;
  autoReconnect: boolean;
  splitMode: "off" | "exclude" | "include";
  splitCidrs: string;
  multihop: boolean;
  multihopEntry: string | null;
  notifications: boolean;
  favorites: string[];
  recent: string[];
  selectedServer: string | null; // null = automatic
}

export const defaults: UiSettings = {
  // The browser demo starts in own-server mode with sample profiles.
  mode: DEMO ? "local" : null,
  selectedProfile: DEMO ? "a41c9e07d2b35f18" : null,
  locale: "en",
  theme: "dark",
  privacyMode: "standard",
  protocol: "auto",
  killSwitch: false,
  strictDns: false,
  blockIpv6: true,
  allowLan: true,
  autoReconnect: true,
  splitMode: "off",
  splitCidrs: "",
  multihop: false,
  multihopEntry: null,
  notifications: true,
  favorites: [],
  recent: [],
  selectedServer: null,
};

const KEY = DEMO ? "pv_demo_settings" : "pv_desktop_settings";

export function loadSettings(): UiSettings {
  try {
    return { ...defaults, ...(JSON.parse(localStorage.getItem(KEY) ?? "{}") as Partial<UiSettings>) };
  } catch {
    return defaults;
  }
}

/** Settings hook persisted to localStorage (no secrets are stored here). */
export function useSettings() {
  const [s, setS] = useState<UiSettings>(loadSettings);
  useEffect(() => {
    localStorage.setItem(KEY, JSON.stringify(s));
    document.documentElement.dataset.theme = s.theme;
    document.documentElement.lang = s.locale;
    document.documentElement.dir = s.locale === "fa" ? "rtl" : "ltr";
  }, [s]);
  const update = useCallback((patch: Partial<UiSettings>) => setS((cur) => ({ ...cur, ...patch })), []);
  return [s, update] as const;
}

/** Applies a server-defined privacy mode preset (single source of truth: GET /v1/vpn/routing-policy). */
export function applyMode(mode: PrivacyMode): Partial<UiSettings> {
  const p = mode.settings;
  return {
    privacyMode: mode.id,
    killSwitch: p.kill_switch,
    allowLan: p.allow_lan,
    strictDns: p.dns_mode === "tunnel_strict",
    blockIpv6: p.block_ipv6_leaks,
    autoReconnect: p.auto_reconnect,
    multihop: p.multihop,
    protocol: p.prefer_obfuscation ? "wireguard-vless-reality" : "auto",
  };
}

function isCidr(line: string): boolean {
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/.exec(line);
  if (v4) return v4.slice(1, 5).every((o) => Number(o) <= 255) && Number(v4[5]) <= 32;
  const v6 = /^([0-9a-fA-F:]+)\/(\d{1,3})$/.exec(line);
  return !!v6 && v6[1]!.includes(":") && Number(v6[2]) <= 128;
}

/** Parses the split-tunnel textarea into CIDRs, returning invalid lines. */
export function parseCidrs(text: string): { cidrs: string[]; invalid: string[] } {
  const cidrs: string[] = [];
  const invalid: string[] = [];
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    (isCidr(line) ? cidrs : invalid).push(line);
  }
  return { cidrs, invalid };
}

export function connectSettings(s: UiSettings): ConnectSettings {
  const { cidrs } = parseCidrs(s.splitCidrs);
  return {
    kill_switch: s.killSwitch,
    allow_lan: s.allowLan,
    dns_mode: s.strictDns ? "tunnel_strict" : "tunnel",
    block_ipv6_leaks: s.blockIpv6,
    auto_reconnect: s.autoReconnect,
    split_tunnel: { mode: s.splitMode === "off" || cidrs.length === 0 ? "off" : s.splitMode, cidrs },
    mtu: 0,
  };
}
