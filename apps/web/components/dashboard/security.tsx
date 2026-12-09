"use client";

import { useRouter } from "next/navigation";
import { useState, type FormEvent } from "react";
import { describeError } from "@patrik/api-client";
import { formatDate, messages } from "@patrik/i18n";
import { Alert, Badge, Button, Card, ConfirmDialog, ErrorState, Field, Input, Select, Skeleton, Switch, Table, useToast } from "@patrik/ui";
import { useAuth, useLoad } from "@/lib/auth";
import { useLocale } from "@/components/forms";
import { PageTitle } from "./Shell";

export function SecurityPage() {
  const locale = useLocale();
  const m = messages(locale);
  const { client, user, setUser } = useAuth();
  const toast = useToast();
  const sessions = useLoad(() => client.me.sessions(), [client]);
  const events = useLoad(() => client.me.securityEvents(), [client]);
  const [setup, setSetup] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [code, setCode] = useState("");
  const [recovery, setRecovery] = useState<string[] | null>(null);
  const [disablePw, setDisablePw] = useState("");
  const [cur, setCur] = useState("");
  const [next, setNext] = useState("");
  const [busy, setBusy] = useState<string | null>(null);

  async function run(key: string, f: () => Promise<void>) {
    setBusy(key);
    try {
      await f();
    } catch (e) {
      toast("danger", describeError(e));
    } finally {
      setBusy(null);
    }
  }

  return (
    <>
      <PageTitle>{m.dashboard.security}</PageTitle>
      <div className="flex flex-col gap-6">
        <Card title={m.dashboard.mfa} actions={<Badge tone={user?.mfa_enabled ? "ok" : "warn"}>{user?.mfa_enabled ? m.dashboard.mfaOn : m.dashboard.mfaOff}</Badge>}>
          {recovery ? (
            <div className="flex flex-col gap-3">
              <Alert tone="warn">{m.dashboard.mfaRecovery}</Alert>
              <pre className="grid grid-cols-2 gap-2 rounded-xl bg-surface-2 p-4 font-mono text-sm" dir="ltr">
                {recovery.map((r) => (
                  <span key={r}>{r}</span>
                ))}
              </pre>
              <Button variant="secondary" onClick={() => setRecovery(null)}>
                {m.common.close}
              </Button>
            </div>
          ) : user?.mfa_enabled ? (
            <form
              className="flex flex-col gap-3 sm:max-w-sm"
              onSubmit={(e: FormEvent) => {
                e.preventDefault();
                void run("disable", async () => {
                  await client.auth.mfaDisable(disablePw, code);
                  setUser(user ? { ...user, mfa_enabled: false } : null);
                  setCode("");
                  setDisablePw("");
                  toast("ok", m.common.saved);
                });
              }}
            >
              <Field label={m.common.password} htmlFor="mfa-pw">
                <Input id="mfa-pw" type="password" value={disablePw} onChange={(e) => setDisablePw(e.target.value)} autoComplete="current-password" />
              </Field>
              <Field label={`${m.auth.totpCode} / ${m.auth.recoveryCode}`} htmlFor="mfa-code">
                <Input id="mfa-code" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" />
              </Field>
              <Button type="submit" variant="danger" loading={busy === "disable"} disabled={!disablePw || !code}>
                {m.dashboard.mfaDisable}
              </Button>
            </form>
          ) : setup ? (
            <form
              className="flex flex-col gap-3 sm:max-w-md"
              onSubmit={(e: FormEvent) => {
                e.preventDefault();
                void run("enable", async () => {
                  const r = await client.auth.mfaEnable(code.trim());
                  setRecovery(r.recovery_codes);
                  setSetup(null);
                  setCode("");
                  setUser(user ? { ...user, mfa_enabled: true } : null);
                });
              }}
            >
              <p className="text-sm text-muted">{m.dashboard.mfaScan}</p>
              <code className="break-all rounded-xl bg-surface-2 p-3 font-mono text-sm" dir="ltr">{setup.secret}</code>
              <a href={setup.otpauth_url} className="text-sm text-brand-strong underline">otpauth://</a>
              <Field label={m.auth.totpCode} htmlFor="totp">
                <Input id="totp" inputMode="numeric" maxLength={6} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))} />
              </Field>
              <Button type="submit" loading={busy === "enable"} disabled={code.length !== 6}>
                {m.common.confirm}
              </Button>
            </form>
          ) : (
            <Button loading={busy === "setup"} onClick={() => run("setup", async () => setSetup(await client.auth.mfaSetup()))}>
              {m.dashboard.mfaSetup}
            </Button>
          )}
        </Card>

        <Card title={m.dashboard.changePassword}>
          <form
            className="flex flex-col gap-3 sm:max-w-sm"
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void run("password", async () => {
                await client.auth.changePassword(cur, next);
                setCur("");
                setNext("");
                toast("ok", m.auth.resetDone);
                await sessions.reload();
              });
            }}
          >
            <Field label={m.auth.currentPassword} htmlFor="cur">
              <Input id="cur" type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} />
            </Field>
            <Field label={m.auth.newPassword} htmlFor="new" hint={m.auth.passwordHint}>
              <Input id="new" type="password" autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} />
            </Field>
            <Button type="submit" loading={busy === "password"} disabled={!cur || next.length < 10}>
              {m.common.save}
            </Button>
          </form>
        </Card>

        <Card
          title={m.dashboard.sessions}
          actions={
            <Button size="sm" variant="secondary" loading={busy === "others"}
              onClick={() => run("others", async () => {
                await client.me.revokeOtherSessions();
                await sessions.reload();
              })}>
              {m.dashboard.revokeOthers}
            </Button>
          }
        >
          {sessions.loading ? (
            <Skeleton className="h-20" />
          ) : sessions.error ? (
            <ErrorState message={describeError(sessions.error)} onRetry={sessions.reload} />
          ) : (
            <Table
              columns={[{ key: "client", header: "Client" }, { key: "ip", header: "IP" }, { key: "last", header: m.dashboard.lastSeen }, { key: "a", header: "" }]}
              rows={(sessions.data?.sessions ?? []).map((s) => ({
                client: (
                  <span className="flex items-center gap-2">
                    {s.client_kind} {s.current && <Badge tone="brand">{m.common.current}</Badge>} {s.mfa && <Badge tone="ok">MFA</Badge>}
                  </span>
                ),
                ip: <span dir="ltr">{s.ip_prefix || "—"}</span>,
                last: formatDate(s.last_used_at, locale, true),
                a: !s.current && (
                  <Button size="sm" variant="ghost" onClick={() => run(s.id, async () => {
                    await client.me.revokeSession(s.id);
                    await sessions.reload();
                  })}>
                    {m.dashboard.revoke}
                  </Button>
                ),
              }))}
            />
          )}
        </Card>

        <Card title={m.dashboard.events}>
          {events.loading ? (
            <Skeleton className="h-20" />
          ) : (
            <Table
              empty={m.common.none}
              columns={[{ key: "kind", header: m.dashboard.statusCol }, { key: "ip", header: "IP" }, { key: "date", header: m.dashboard.date }]}
              rows={(events.data?.events ?? []).slice(0, 50).map((ev) => ({
                kind: ev.kind.replaceAll("_", " "),
                ip: <span dir="ltr">{ev.ip_prefix || "—"}</span>,
                date: formatDate(ev.created_at, locale, true),
              }))}
            />
          )}
        </Card>
      </div>
    </>
  );
}

export function ProfilePage() {
  const locale = useLocale();
  const m = messages(locale);
  const { client, setUser } = useAuth();
  const toast = useToast();
  const router = useRouter();
  const { data, error, loading, reload, setData } = useLoad(() => client.me.get(), [client]);
  const [name, setName] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [pw, setPw] = useState("");
  const [busy, setBusy] = useState<string | null>(null);

  if (loading) return <Skeleton className="h-64" />;
  if (error || !data) return <ErrorState message={describeError(error)} onRetry={reload} retryLabel={m.common.retry} />;
  const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : ["UTC"];

  async function update(key: string, f: () => Promise<typeof data>) {
    setBusy(key);
    try {
      setData(await f());
      toast("ok", m.common.saved);
    } catch (e) {
      toast("danger", describeError(e));
    } finally {
      setBusy(null);
    }
  }

  return (
    <>
      <PageTitle>{m.dashboard.profile}</PageTitle>
      <div className="flex flex-col gap-6">
        <Card title={m.dashboard.profile}>
          <form
            className="flex flex-col gap-4 sm:max-w-md"
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void update("profile", () => client.me.updateProfile({ display_name: name ?? data.display_name }));
            }}
          >
            <Field label={m.common.email} htmlFor="email">
              <Input id="email" value={data.email} disabled dir="ltr" />
            </Field>
            <Field label={m.dashboard.displayName} htmlFor="dn">
              <Input id="dn" maxLength={80} value={name ?? data.display_name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field label={m.common.language} htmlFor="lang">
              <Select id="lang" value={data.locale} onChange={async (e) => {
                const l = e.target.value as "en" | "fa";
                await update("locale", () => client.me.updateProfile({ locale: l }));
                document.cookie = `pv_locale=${l}; path=/; max-age=31536000; samesite=lax`;
                router.push(`/${l}/dashboard/profile`);
              }}>
                <option value="en">English</option>
                <option value="fa">فارسی</option>
              </Select>
            </Field>
            <Field label={m.dashboard.timezone} htmlFor="tz">
              <Select id="tz" value={data.timezone} onChange={(e) => update("tz", () => client.me.updateProfile({ timezone: e.target.value }))}>
                {zones.map((z) => (
                  <option key={z} value={z}>
                    {z}
                  </option>
                ))}
              </Select>
            </Field>
            <Button type="submit" loading={busy === "profile"}>
              {m.common.save}
            </Button>
          </form>
        </Card>

        <Card title={m.dashboard.privacyPrefs}>
          <Switch label={m.dashboard.connectionHistory} checked={data.connection_history_enabled}
            onChange={(v) => update("hist", () => client.me.updatePrivacy({ connection_history_enabled: v }))} />
          <Switch label={m.dashboard.analytics} checked={data.analytics_opt_in}
            onChange={(v) => update("an", () => client.me.updatePrivacy({ analytics_opt_in: v }))} />
          <Switch label={m.dashboard.marketing} checked={data.marketing_opt_in}
            onChange={(v) => update("mk", () => client.me.updatePrivacy({ marketing_opt_in: v }))} />
        </Card>

        <Card title={m.dashboard.exportData}>
          <Button
            variant="secondary"
            loading={busy === "export"}
            onClick={async () => {
              setBusy("export");
              try {
                const blob = new Blob([JSON.stringify(await client.me.exportData(), null, 2)], { type: "application/json" });
                const a = document.createElement("a");
                a.href = URL.createObjectURL(blob);
                a.download = "patrik-vpn-export.json";
                a.click();
                URL.revokeObjectURL(a.href);
              } catch (e) {
                toast("danger", describeError(e));
              } finally {
                setBusy(null);
              }
            }}
          >
            {m.dashboard.exportData}
          </Button>
        </Card>

        <Card title={m.dashboard.deleteAccount}>
          <p className="mb-4 text-sm text-muted">{m.dashboard.deleteWarning}</p>
          <Button variant="danger" onClick={() => setDeleting(true)}>
            {m.dashboard.deleteAccount}
          </Button>
        </Card>
      </div>
      <ConfirmDialog
        open={deleting}
        title={m.dashboard.deleteAccount}
        danger
        busy={busy === "delete"}
        confirmLabel={m.common.delete}
        cancelLabel={m.common.cancel}
        onClose={() => setDeleting(false)}
        onConfirm={async () => {
          setBusy("delete");
          try {
            await client.me.deleteAccount(pw);
            setUser(null);
            router.push(`/${locale}`);
          } catch (e) {
            toast("danger", describeError(e));
          } finally {
            setBusy(null);
          }
        }}
        message={
          <div className="flex flex-col gap-3">
            <p>{m.dashboard.deleteWarning}</p>
            <Field label={m.common.password} htmlFor="del-pw">
              <Input id="del-pw" type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="current-password" />
            </Field>
          </div>
        }
      />
    </>
  );
}
