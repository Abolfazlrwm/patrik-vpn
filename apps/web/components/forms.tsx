"use client";

import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { ApiError, describeError } from "@patrik/api-client";
import { isLocale, messages, type Locale } from "@patrik/i18n";
import { Alert, Button, Field, Input } from "@patrik/ui";
import { useAuth } from "@/lib/auth";

export function useLocale(): Locale {
  const p = useParams<{ locale: string }>();
  return isLocale(p?.locale) ? p.locale : "en";
}

function AuthCard({ title, children, footer }: { title: string; children: ReactNode; footer?: ReactNode }) {
  return (
    <div className="mx-auto flex min-h-[70vh] max-w-md flex-col justify-center px-4 py-12">
      <div className="rounded-2xl border border-border bg-surface p-8">
        <h1 className="mb-6 text-2xl font-semibold">{title}</h1>
        {children}
      </div>
      {footer && <p className="mt-4 text-center text-sm text-muted">{footer}</p>}
    </div>
  );
}

const emailOk = (e: string) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(e.trim());

/** Only same-site relative paths are accepted as post-login targets. */
function safeNext(next: string | null, locale: Locale) {
  return next && next.startsWith(`/${locale}/`) && !next.startsWith("//") ? next : `/${locale}/dashboard`;
}

export function LoginForm() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const router = useRouter();
  const next = useSearchParams()?.get("next") ?? null;
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [mfa, setMfa] = useState(false);
  const [recovery, setRecovery] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!emailOk(email) || !password) {
      setError(m.common.required);
      return;
    }
    setBusy(true);
    try {
      await client.auth.login({ email, password, ...(mfa ? (recovery ? { recovery_code: code } : { totp_code: code }) : {}) });
      router.push(safeNext(next, locale));
    } catch (err) {
      if (err instanceof ApiError && err.code === "mfa_required") {
        setMfa(true);
      } else {
        setError(describeError(err));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <AuthCard
      title={m.auth.loginTitle}
      footer={
        <>
          {m.auth.noAccount}{" "}
          <Link href={`/${locale}/register`} className="text-brand-strong hover:underline">
            {m.common.signUp}
          </Link>
        </>
      }
    >
      <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
        {!mfa ? (
          <>
            <Field label={m.common.email} htmlFor="email">
              <Input id="email" type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} required />
            </Field>
            <Field label={m.common.password} htmlFor="password">
              <Input id="password" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />
            </Field>
          </>
        ) : (
          <>
            <p className="text-sm text-muted">{m.auth.mfaPrompt}</p>
            <Field label={recovery ? m.auth.recoveryCode : m.auth.totpCode} htmlFor="code">
              <Input id="code" inputMode={recovery ? "text" : "numeric"} autoComplete="one-time-code" value={code}
                onChange={(e) => setCode(e.target.value)} autoFocus />
            </Field>
            <button type="button" className="self-start text-sm text-brand-strong hover:underline" onClick={() => setRecovery(!recovery)}>
              {recovery ? m.auth.totpCode : m.auth.useRecovery}
            </button>
          </>
        )}
        {error && <Alert tone="danger">{error}</Alert>}
        <Button type="submit" loading={busy}>
          {m.common.signIn}
        </Button>
        <Link href={`/${locale}/forgot-password`} className="text-center text-sm text-muted hover:text-text">
          {m.auth.forgotLink}
        </Link>
      </form>
    </AuthCard>
  );
}

export function RegisterForm() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const router = useRouter();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    const f: Record<string, string> = {};
    if (!emailOk(email)) f.email = m.common.required;
    if (password.length < 10) f.password = m.auth.passwordHint;
    setFields(f);
    setError(null);
    if (Object.keys(f).length) return;
    setBusy(true);
    try {
      await client.auth.register(email, password, locale);
      router.push(`/${locale}/dashboard`);
    } catch (err) {
      if (err instanceof ApiError && err.fields) setFields(err.fields);
      setError(describeError(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <AuthCard
      title={m.auth.registerTitle}
      footer={
        <>
          {m.auth.haveAccount}{" "}
          <Link href={`/${locale}/login`} className="text-brand-strong hover:underline">
            {m.common.signIn}
          </Link>
        </>
      }
    >
      <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
        <Field label={m.common.email} htmlFor="email" error={fields.email}>
          <Input id="email" type="email" autoComplete="email" value={email} invalid={!!fields.email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <Field label={m.common.password} htmlFor="password" hint={m.auth.passwordHint} error={fields.password}>
          <Input id="password" type="password" autoComplete="new-password" value={password} invalid={!!fields.password}
            onChange={(e) => setPassword(e.target.value)} />
        </Field>
        {error && <Alert tone="danger">{error}</Alert>}
        <Button type="submit" loading={busy}>
          {m.common.signUp}
        </Button>
      </form>
    </AuthCard>
  );
}

export function ForgotForm() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const [email, setEmail] = useState("");
  const [done, setDone] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!emailOk(email)) {
      setError(m.common.required);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await client.auth.forgotPassword(email);
      setDone(true);
    } catch (err) {
      setError(describeError(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <AuthCard title={m.auth.forgotTitle}>
      {done ? (
        <Alert tone="ok">{m.auth.resetSent}</Alert>
      ) : (
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <Field label={m.common.email} htmlFor="email">
            <Input id="email" type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
          </Field>
          {error && <Alert tone="danger">{error}</Alert>}
          <Button type="submit" loading={busy}>
            {m.common.continue}
          </Button>
        </form>
      )}
    </AuthCard>
  );
}

export function ResetForm() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const token = useSearchParams()?.get("token") ?? "";
  const [password, setPassword] = useState("");
  const [done, setDone] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (password.length < 10) {
      setError(m.auth.passwordHint);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await client.auth.resetPassword(token, password);
      setDone(true);
    } catch (err) {
      setError(describeError(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <AuthCard title={m.auth.resetTitle}>
      {done ? (
        <div className="flex flex-col gap-4">
          <Alert tone="ok">{m.auth.resetDone}</Alert>
          <Link href={`/${locale}/login`}>
            <Button className="w-full">{m.common.signIn}</Button>
          </Link>
        </div>
      ) : (
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <Field label={m.auth.newPassword} htmlFor="password" hint={m.auth.passwordHint}>
            <Input id="password" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          {error && <Alert tone="danger">{error}</Alert>}
          <Button type="submit" loading={busy} disabled={!token}>
            {m.common.save}
          </Button>
        </form>
      )}
    </AuthCard>
  );
}

export function VerifyEmail() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const token = useSearchParams()?.get("token") ?? "";
  const [state, setState] = useState<"pending" | "ok" | "error">("pending");
  const [error, setError] = useState("");
  useEffect(() => {
    if (!token) {
      setState("error");
      return;
    }
    client.auth
      .verifyEmail(token)
      .then(() => setState("ok"))
      .catch((e) => {
        setError(describeError(e));
        setState("error");
      });
  }, [client, token]);
  return (
    <AuthCard title={m.auth.verifyTitle}>
      {state === "pending" && <p className="text-muted">{m.auth.verifying}</p>}
      {state === "ok" && (
        <div className="flex flex-col gap-4">
          <Alert tone="ok">{m.auth.verified}</Alert>
          <Link href={`/${locale}/dashboard`}>
            <Button className="w-full">{m.nav.dashboard}</Button>
          </Link>
        </div>
      )}
      {state === "error" && <Alert tone="danger">{error || m.state.error}</Alert>}
    </AuthCard>
  );
}
