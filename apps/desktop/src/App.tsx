import { useEffect, useState, type FormEvent } from "react";
import { ApiError, describeError } from "@patrik/api-client";
import { messages } from "@patrik/i18n";
import { Alert, Button, Field, Input, Spinner, Tabs } from "@patrik/ui";
import { useSession } from "./lib/session";
import { useSettings } from "./lib/settings";
import { HomePage } from "./pages/Home";
import { ServersPage } from "./pages/Servers";
import { SettingsPage } from "./pages/Settings";
import { AccountPage } from "./pages/Account";
import { DiagnosticsPage } from "./pages/Diagnostics";
import { useVpn } from "./lib/useVpn";

type Tab = "home" | "servers" | "settings" | "account" | "diagnostics";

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
  if (!user) return <SignIn locale={settings.locale} onLocale={(l) => update({ locale: l })} />;
  return <Main />;
}

function Main() {
  const [settings, update] = useSettings();
  const m = messages(settings.locale);
  const [tab, setTab] = useState<Tab>("home");
  const vpn = useVpn(settings);
  return (
    <div className="flex h-full flex-col">
      <header className="flex items-center justify-between border-b border-border px-4 py-3">
        <span className="font-semibold">{m.common.appName}</span>
        <Tabs<Tab>
          value={tab}
          onChange={setTab}
          items={[
            { value: "home", label: m.nav.home },
            { value: "servers", label: m.vpn.servers },
            { value: "settings", label: m.common.settings },
            { value: "account", label: m.dashboard.profile },
            { value: "diagnostics", label: m.vpn.diagnostics },
          ]}
        />
      </header>
      <main className="min-h-0 flex-1 overflow-y-auto p-5">
        {tab === "home" && <HomePage vpn={vpn} settings={settings} onPickServer={() => setTab("servers")} />}
        {tab === "servers" && <ServersPage vpn={vpn} settings={settings} update={update} onChosen={() => setTab("home")} />}
        {tab === "settings" && <SettingsPage settings={settings} update={update} vpn={vpn} />}
        {tab === "account" && <AccountPage settings={settings} />}
        {tab === "diagnostics" && <DiagnosticsPage settings={settings} />}
      </main>
    </div>
  );
}

function SignIn({ locale, onLocale }: { locale: "en" | "fa"; onLocale: (l: "en" | "fa") => void }) {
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
    </div>
  );
}
