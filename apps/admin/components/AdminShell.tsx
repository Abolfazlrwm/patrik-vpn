"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useState, type FormEvent, type ReactNode } from "react";
import { ApiError, describeError } from "@patrik/api-client";
import { Alert, Badge, Button, ErrorState, Field, Input, Spinner } from "@patrik/ui";
import { useAuth } from "@/lib/auth";

const nav = [
  ["/", "Overview"],
  ["/users", "Users"],
  ["/servers", "Servers"],
  ["/traffic", "Traffic"],
  ["/security", "Security"],
  ["/tickets", "Tickets"],
  ["/flags", "Feature flags"],
] as const;

export function AdminShell({ children }: { children: ReactNode }) {
  const { user, ready, client } = useAuth();
  const pathname = usePathname() ?? "/";
  const router = useRouter();
  if (!ready) {
    return (
      <div className="grid min-h-screen place-items-center text-muted">
        <Spinner />
      </div>
    );
  }
  if (!user) return <Login />;
  return (
    <div className="grid min-h-screen md:grid-cols-[15rem_1fr]">
      <aside className="border-e border-border bg-surface p-4">
        <p className="mb-6 font-semibold">PATRIK VPN · Admin</p>
        <nav aria-label="Admin" className="flex flex-col gap-1">
          {nav.map(([href, label]) => {
            const active = href === "/" ? pathname === "/" : pathname.startsWith(href);
            return (
              <Link key={href} href={href} aria-current={active ? "page" : undefined}
                className="rounded-lg px-3 py-2 text-sm text-muted hover:bg-surface-2 hover:text-text aria-[current=page]:bg-surface-2 aria-[current=page]:text-text">
                {label}
              </Link>
            );
          })}
        </nav>
        <div className="mt-8 border-t border-border pt-4 text-xs text-muted">
          <p className="truncate">{user.email}</p>
          <div className="mt-2 flex flex-wrap gap-1">
            {user.roles.map((r) => (
              <Badge key={r} tone="brand">{r}</Badge>
            ))}
          </div>
          <Button size="sm" variant="ghost" className="mt-3" onClick={async () => {
            await client.auth.logout().catch(() => undefined);
            router.push("/");
          }}>
            Sign out
          </Button>
        </div>
      </aside>
      <main className="min-w-0 p-6 md:p-8">{children}</main>
    </div>
  );
}

function Login() {
  const { client } = useAuth();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [mfa, setMfa] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await client.auth.login({ email, password, ...(mfa ? { totp_code: code } : {}) });
    } catch (err) {
      if (err instanceof ApiError && err.code === "mfa_required") setMfa(true);
      else if (err instanceof ApiError && err.code === "mfa_setup_required")
        setError("Administrative access requires two-factor authentication. Enable it in your account's Security page first.");
      else setError(describeError(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mx-auto flex min-h-screen max-w-sm flex-col justify-center px-4">
      <form onSubmit={submit} className="flex flex-col gap-4 rounded-2xl border border-border bg-surface p-8">
        <h1 className="text-xl font-semibold">Staff sign-in</h1>
        <Field label="E-mail" htmlFor="email">
          <Input id="email" type="email" autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} required />
        </Field>
        <Field label="Password" htmlFor="pw">
          <Input id="pw" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />
        </Field>
        {mfa && (
          <Field label="Authenticator code" htmlFor="code">
            <Input id="code" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} autoFocus />
          </Field>
        )}
        {error && <Alert tone="danger">{error}</Alert>}
        <Button type="submit" loading={busy}>
          Sign in
        </Button>
      </form>
    </div>
  );
}

/** Renders API errors; 403 means the role lacks the permission. */
export function ApiErrorView({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  if (error instanceof ApiError && error.status === 403 && error.code === "forbidden") {
    return <Alert tone="warn">Your role does not have access to this section.</Alert>;
  }
  if (error instanceof ApiError && error.code === "mfa_required") {
    return <Alert tone="warn">This session was not signed in with two-factor authentication. Sign out and sign in again with MFA.</Alert>;
  }
  return <ErrorState message={describeError(error)} onRetry={onRetry} />;
}

export function Title({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-center justify-between gap-3">
      <h1 className="text-2xl font-semibold">{children}</h1>
      {actions}
    </div>
  );
}
