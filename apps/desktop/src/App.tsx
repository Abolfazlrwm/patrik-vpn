import { useEffect, useState, type FormEvent } from "react";
import { ApiError, describeError } from "@patrik/api-client";
import { messages } from "@patrik/i18n";
import { Alert, Button, Field, Input, Spinner } from "@patrik/ui";
import { useSession } from "./lib/session";
import { useSettings } from "./lib/settings";
import { HomePage } from "./pages/Home";
import { ServersPage } from "./pages/Servers";
import { SettingsPage } from "./pages/Settings";
import { AccountPage } from "./pages/Account";
import { DiagnosticsPage } from "./pages/Diagnostics";
import { ProfilesPage } from "./pages/Profiles";
import { useVpn } from "./lib/useVpn";
import { DEMO } from "./lib/demo";

type Tab = "home" | "servers" | "profiles" | "settings" | "account" | "diagnostics";

export function App() {
  const { ready, user } = useSession();
  const [settings, update] = useSettings();
  const m = messages(settings.locale);
  if (!ready) {
    return (
      <div className="grid h-full place-items-center text-muted">
        <Spinner label={m.common.loading} />
      </div>
    );
  }
  // Own-server mode works without an account (imported WireGuard profiles).
  if (settings.mode === "local") return <Main />;
  if (!user) return <SignIn locale={settings.locale} onLocale={(l) => update({ locale: l })} onLocal={() => update({ mode: "local" })} />;
  return <Main />;
}

function Main() {
  const [settings, update] = useSettings();
  const m = messages(settings.locale);
  const local = settings.mode === "local";
  const [tab, setTab] = useState<Tab>("home");
  const vpn = useVpn(settings);
  const serverTab: Tab = local ? "profiles" : "servers";
  const items: { value: Tab; label: string }[] = local
    ? [
        { value: "home", label: m.nav.home },
        { value: "profiles", label: m.profiles.title },
        { value: "settings", label: m.common.settings },
        { value: "diagnostics", label: m.vpn.diagnostics },
      ]
    : [
        { value: "home", label: m.nav.home },
        { value: "servers", label: m.vpn.servers },
        { value: "settings", label: m.common.settings },
        { value: "account", label: m.dashboard.profile },
        { value: "diagnostics", label: m.vpn.diagnostics },
      ];
  return (
    <div className="pv-grain flex h-full flex-col">
      <header className="border-b border-border px-5 pt-4">
        <div className="flex items-center justify-between">
          <Wordmark />
          <span className="pv-label">{DEMO ? "demo" : "v0.1"}</span>
        </div>
        <nav role="tablist" aria-label={m.common.appName} className="mt-3 -mb-px flex gap-5 overflow-x-auto">
          {items.map((it) => (
            <button
              key={it.value}
              role="tab"
              type="button"
              aria-selected={tab === it.value}
              onClick={() => setTab(it.value)}
              className={`whitespace-nowrap border-b-2 pb-2.5 text-sm transition-colors ${
                tab === it.value ? "border-brand text-text" : "border-transparent text-muted hover:text-text"
              }`}
            >
              {it.label}
            </button>
          ))}
        </nav>
      </header>
      <main className="min-h-0 flex-1 overflow-y-auto p-5">
        {tab === "home" && <HomePage vpn={vpn} settings={settings} onPickServer={() => setTab(serverTab)} />}
        {tab === "servers" && !local && <ServersPage vpn={vpn} settings={settings} update={update} onChosen={() => setTab("home")} />}
        {tab === "profiles" && local && <ProfilesPage vpn={vpn} settings={settings} update={update} onChosen={() => setTab("home")} />}
        {tab === "settings" && <SettingsPage settings={settings} update={update} vpn={vpn} />}
        {tab === "account" && !local && <AccountPage settings={settings} />}
        {tab === "diagnostics" && <DiagnosticsPage settings={settings} />}
        {local && tab === "settings" && !DEMO && (
          <div className="mx-auto mt-5 max-w-2xl">
            <Button variant="ghost" disabled={vpn.status?.state === "connected"} onClick={() => update({ mode: "account" })}>
              {m.profiles.useAccount}
            </Button>
          </div>
        )}
      </main>
    </div>
  );
}

export function Wordmark() {
  return (
    <span className="flex items-center gap-2" aria-label="PATRIK VPN">
      <svg viewBox="0 0 16 16" className="h-4 w-4" aria-hidden>
        <rect x="1" y="1" width="14" height="14" fill="none" stroke="var(--pv-text)" strokeWidth="1.6" />
        <rect x="5" y="5" width="6" height="6" fill="var(--pv-brand)" />
      </svg>
      <span className="text-[0.95rem] font-semibold tracking-[-0.02em]">patrik</span>
      <span className="pv-label -ms-1 mt-px">vpn</span>
    </span>
  );
}

function SignIn({ locale, onLocale, onLocal }: { locale: "en" | "fa"; onLocale: (l: "en" | "fa") => void; onLocal: () => void }) {
  const m = messages(locale);
  const { signIn, signUp } = useSession();
  const [mode, setMode] = useState<"in" | "up">("in");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needCode, setNeedCode] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => setError(null), [mode]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) || password.length < (mode === "up" ? 10 : 1)) {
      setError(mode === "up" ? m.auth.passwordHint : m.common.required);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      if (mode === "up") await signUp(email, password, locale);
      else await signIn(email, password, needCode ? (code.includes("-") ? { recovery: code } : { totp: code }) : undefined);
    } catch (err) {
      if (err instanceof ApiError && err.code === "mfa_required") setNeedCode(true);
      else setError(describeError(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto flex h-full max-w-sm flex-col justify-center px-6">
      <div className="mb-6 flex items-center justify-between">
        <h1 className="text-xl font-semibold">{mode === "in" ? m.auth.loginTitle : m.auth.registerTitle}</h1>
        <button type="button" className="text-sm text-muted hover:text-text" onClick={() => onLocale(locale === "en" ? "fa" : "en")}>
          {locale === "en" ? "فارسی" : "English"}
        </button>
      </div>
      <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
        <Field label={m.common.email} htmlFor="email">
          <Input id="email" type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" />
        </Field>
        <Field label={m.common.password} htmlFor="pw" hint={mode === "up" ? m.auth.passwordHint : undefined}>
          <Input id="pw" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete={mode === "up" ? "new-password" : "current-password"} />
        </Field>
        {needCode && (
          <Field label={`${m.auth.totpCode} / ${m.auth.recoveryCode}`} htmlFor="code">
            <Input id="code" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" autoFocus />
          </Field>
        )}
        {error && <Alert tone="danger">{error}</Alert>}
        <Button type="submit" loading={busy}>
          {mode === "in" ? m.common.signIn : m.common.signUp}
        </Button>
        <button type="button" className="text-sm text-muted hover:text-text" onClick={() => setMode(mode === "in" ? "up" : "in")}>
          {mode === "in" ? `${m.auth.noAccount} ${m.common.signUp}` : `${m.auth.haveAccount} ${m.common.signIn}`}
        </button>
      </form>
      <div className="mt-8 border-t border-border pt-6">
        <Button variant="secondary" className="w-full" onClick={onLocal}>
          {m.profiles.useOwnServer}
        </Button>
        <p className="mt-2 text-xs text-muted">{m.profiles.useOwnServerHint}</p>
      </div>
    </div>
  );
}
