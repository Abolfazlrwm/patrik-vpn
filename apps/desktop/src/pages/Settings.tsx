import { useEffect, useState } from "react";
import { describeError, type PrivacyMode, type Protocol } from "@patrik/api-client";
import { disable, enable, isEnabled } from "@tauri-apps/plugin-autostart";
import { countryName, flag, messages } from "@patrik/i18n";
import { Alert, Button, Card, Field, Select, Switch, TextArea, useToast } from "@patrik/ui";
import { daemonApi, isTauri, updates, type UpdateStatus } from "../lib/native";
import { useSession } from "../lib/session";
import { applyMode, parseCidrs, type UiSettings } from "../lib/settings";
import type { Vpn } from "../lib/useVpn";

export function SettingsPage({ settings, update, vpn }: { settings: UiSettings; update: (p: Partial<UiSettings>) => void; vpn: Vpn }) {
  const m = messages(settings.locale);
  const { client } = useSession();
  const toast = useToast();
  const [modes, setModes] = useState<PrivacyMode[]>([]);
  const [protocols, setProtocols] = useState<Protocol[]>([]);
  const [autostart, setAutostart] = useState(false);
  const [autoConnect, setAutoConnect] = useState(false);
  const [alwaysRequire, setAlwaysRequire] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<UpdateStatus | null>(null);
  const [updateBusy, setUpdateBusy] = useState<"check" | "install" | null>(null);
  const caps = vpn.caps?.capabilities;
  const connected = vpn.status?.state === "connected";

  useEffect(() => {
    if (!vpn.local) {
      client.vpn.routingPolicy().then((p) => setModes(p.privacy_modes)).catch(() => undefined);
      client.vpn.protocols().then((p) => setProtocols(p.protocols.filter((x) => x.enabled))).catch(() => undefined);
    }
    if (isTauri()) isEnabled().then(setAutostart).catch(() => undefined);
    daemonApi.settings().then((s) => {
      setAutoConnect(s.auto_connect);
      setAlwaysRequire(s.always_require_vpn);
    }).catch(() => undefined);
  }, [client, vpn.local]);

  const checkUpdates = async () => {
    setUpdateBusy("check");
    try {
      setUpdateInfo(await updates.check());
    } catch (e) {
      toast("danger", describeError(e));
    } finally {
      setUpdateBusy(null);
    }
  };

  const installUpdate = async () => {
    setUpdateBusy("install");
    try {
      // On success the app restarts into the new version.
      if (!(await updates.install())) setUpdateInfo((u) => (u ? { ...u, available: null } : u));
    } catch (e) {
      toast("danger", describeError(e));
    } finally {
      setUpdateBusy(null);
    }
  };

  const saveDaemon = async (s: { auto_connect: boolean; always_require_vpn: boolean }) => {
    try {
      const r = await daemonApi.saveSettings(s);
      setAutoConnect(r.auto_connect);
      setAlwaysRequire(r.always_require_vpn);
    } catch (e) {
      toast("danger", describeError(e));
    }
  };

  const split = parseCidrs(settings.splitCidrs);
  const mod = (p: Partial<UiSettings>) => update({ ...p, privacyMode: "custom" });

  return (
    <div className="mx-auto flex max-w-2xl flex-col gap-5">
      {connected && <Alert tone="info">{m.vpn.appliesNextConnection}</Alert>}
      {!vpn.local && modes.length > 0 && <Card title={m.vpn.privacyMode}>
        <div className="grid gap-2 sm:grid-cols-3">
          {modes.map((mode) => (
            <button key={mode.id} type="button" onClick={() => update(applyMode(mode))}
              className={`rounded-xl border p-3 text-start text-sm ${settings.privacyMode === mode.id ? "border-brand bg-brand/10" : "border-border"}`}>
              <span className="font-medium">{mode.name}</span>
              <span className="mt-1 block text-xs text-muted">{mode.description}</span>
            </button>
          ))}
        </div>
      </Card>}

      {!vpn.local && <Card title={m.vpn.protocol}>
        <Select aria-label={m.vpn.protocol} value={settings.protocol} onChange={(e) => mod({ protocol: e.target.value })}>
          <option value="auto">{m.vpn.autoProtocol}</option>
          {protocols.filter((p) => p.id.startsWith("wireguard")).map((p) => (
            <option key={p.id} value={p.id} disabled={p.id !== "wireguard" && !vpn.caps?.xray_available}>
              {p.name}{p.requires_obfuscation_plan ? ` (${m.common.premium})` : ""}
            </option>
          ))}
        </Select>
        <div className="mt-3">
          <Switch label={m.vpn.multihop} checked={settings.multihop} onChange={(v) => mod({ multihop: v })} />
          {settings.multihop && (
            <Field label={m.vpn.entry} htmlFor="entry">
              <Select id="entry" value={settings.multihopEntry ?? ""} onChange={(e) => mod({ multihopEntry: e.target.value || null })}>
                <option value="">—</option>
                {vpn.servers.filter((s) => s.multihop_entry && s.status === "online").map((s) => (
                  <option key={s.id} value={s.id}>{flag(s.country_code)} {s.name} · {countryName(s.country_code, settings.locale)}</option>
                ))}
              </Select>
            </Field>
          )}
        </div>
      </Card>}

      <Card title={m.vpn.killSwitch}>
        <Switch label={m.vpn.killSwitch} description={caps?.kill_switch ? m.vpn.killSwitchHint : m.vpn.notSupported}
          checked={settings.killSwitch} disabled={!caps?.kill_switch} onChange={(v) => mod({ killSwitch: v })} />
        <Switch label={m.vpn.dnsProtection} description={caps?.strict_dns ? m.vpn.dnsHint : m.vpn.notSupported}
          checked={settings.strictDns} disabled={!caps?.strict_dns} onChange={(v) => mod({ strictDns: v })} />
        <Switch label={m.vpn.ipv6} checked={settings.blockIpv6} onChange={(v) => mod({ blockIpv6: v })} />
        <Switch label={m.vpn.allowLan} checked={settings.allowLan} onChange={(v) => mod({ allowLan: v })} />
        <Switch label={m.vpn.alwaysRequire} description={caps?.kill_switch ? undefined : m.vpn.notSupported}
          checked={alwaysRequire} disabled={!caps?.kill_switch} onChange={(v) => saveDaemon({ auto_connect: autoConnect, always_require_vpn: v })} />
      </Card>

      <Card title={m.vpn.splitTunnel}>
        <Select aria-label={m.vpn.splitTunnel} value={settings.splitMode} onChange={(e) => mod({ splitMode: e.target.value as UiSettings["splitMode"] })}>
          <option value="off">{m.vpn.splitOff}</option>
          <option value="exclude">{m.vpn.splitExclude}</option>
          <option value="include">{m.vpn.splitInclude}</option>
        </Select>
        {settings.splitMode !== "off" && (
          <div className="mt-3">
            <Field label="CIDR" htmlFor="cidrs" hint={m.vpn.splitHint} error={split.invalid.length ? split.invalid.join(", ") : undefined}>
              <TextArea id="cidrs" dir="ltr" placeholder={"192.168.0.0/16\n10.20.0.0/16"} value={settings.splitCidrs} onChange={(e) => mod({ splitCidrs: e.target.value })} />
            </Field>
          </div>
        )}
        {caps && !caps.app_split_tunnel && <p className="mt-2 text-xs text-muted">{m.vpn.notSupported}: per-app</p>}
      </Card>

      <Card title={m.common.settings}>
        <Switch label={m.vpn.autoConnect} checked={autoConnect} onChange={(v) => saveDaemon({ auto_connect: v, always_require_vpn: alwaysRequire })} />
        <Switch label={m.vpn.launchAtStartup} checked={autostart} disabled={!isTauri()} onChange={async (v) => {
          try {
            if (v) await enable();
            else await disable();
            setAutostart(await isEnabled());
          } catch (e) {
            toast("danger", describeError(e));
          }
        }} />
        <Switch label={m.vpn.notificationsSetting} checked={settings.notifications} onChange={(v) => update({ notifications: v })} />
        <Switch label={m.vpn.autoReconnect} checked={settings.autoReconnect} onChange={(v) => mod({ autoReconnect: v })} />
        <div className="mt-3 grid gap-3 sm:grid-cols-2">
          <Field label={m.common.language} htmlFor="lang">
            <Select id="lang" value={settings.locale} onChange={(e) => update({ locale: e.target.value as "en" | "fa" })}>
              <option value="en">English</option>
              <option value="fa">فارسی</option>
            </Select>
          </Field>
          <Field label={m.common.theme} htmlFor="theme">
            <Select id="theme" value={settings.theme} onChange={(e) => update({ theme: e.target.value as "dark" | "light" })}>
              <option value="dark">{m.common.dark}</option>
              <option value="light">{m.common.light}</option>
            </Select>
          </Field>
        </div>
      </Card>

      <Card title={m.vpn.updates}>
        {updateInfo && !updateInfo.enabled ? (
          <p className="text-sm text-muted">{m.vpn.updatesDisabled}</p>
        ) : (
          <div className="flex flex-col gap-3">
            <p className="text-xs text-muted">{m.vpn.updateVerified}</p>
            {updateInfo?.enabled && (
              <p className="text-sm" aria-live="polite">
                {m.vpn.currentVersion}: <span dir="ltr">{updateInfo.current_version}</span> ·{" "}
                {updateInfo.available ? m.vpn.updateAvailable.replace("{version}", updateInfo.available.version) : m.vpn.upToDate}
              </p>
            )}
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" loading={updateBusy === "check"} disabled={updateBusy !== null || !isTauri()} onClick={checkUpdates}>
                {m.vpn.checkUpdates}
              </Button>
              {updateInfo?.available && (
                <Button loading={updateBusy === "install"} disabled={updateBusy !== null} onClick={installUpdate}>
                  {m.vpn.installUpdate}
                </Button>
              )}
            </div>
          </div>
        )}
      </Card>
    </div>
  );
}
