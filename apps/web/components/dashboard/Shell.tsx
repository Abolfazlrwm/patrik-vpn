"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, type ReactNode } from "react";
import { messages } from "@patrik/i18n";
import { Alert, Button, Spinner, useToast } from "@patrik/ui";
import { describeError } from "@patrik/api-client";
import { useAuth } from "@/lib/auth";
import { useLocale } from "@/components/forms";

const items = ["", "subscription", "devices", "history", "security", "profile", "downloads", "support", "billing"] as const;
const labels = {
  "": "overview",
  subscription: "subscription",
  devices: "devices",
  history: "history",
  security: "security",
  profile: "profile",
  downloads: "downloads",
  support: "support",
  billing: "billing",
} as const;

export function DashboardShell({ children }: { children: ReactNode }) {
  const locale = useLocale();
  const m = messages(locale);
  const { user, ready, client } = useAuth();
  const router = useRouter();
  const pathname = usePathname() ?? "";
  const toast = useToast();

  useEffect(() => {
    if (ready && !user) router.replace(`/${locale}/login?next=${encodeURIComponent(pathname)}`);
  }, [ready, user, router, locale, pathname]);

  if (!ready || !user) {
    return (
      <div className="grid min-h-[50vh] place-items-center text-muted">
        <Spinner label={m.common.loading} />
      </div>
    );
  }

  return (
    <div className="mx-auto grid max-w-6xl gap-8 px-4 py-10 md:grid-cols-[14rem_1fr]">
      <aside>
        <nav aria-label={m.nav.dashboard} className="flex gap-1 overflow-x-auto md:flex-col">
          {items.map((it) => {
            const href = `/${locale}/dashboard${it ? `/${it}` : ""}`;
            const active = it ? pathname.startsWith(href) : pathname === href;
            return (
              <Link
                key={it || "overview"}
                href={href}
                aria-current={active ? "page" : undefined}
                className="whitespace-nowrap rounded-lg px-3 py-2 text-sm text-muted hover:bg-surface-2 hover:text-text aria-[current=page]:bg-surface-2 aria-[current=page]:text-text"
              >
                {m.dashboard[labels[it]]}
              </Link>
            );
          })}
          <Button
            variant="ghost"
            className="justify-start"
            onClick={async () => {
              try {
                await client.auth.logout();
              } catch (e) {
                toast("danger", describeError(e));
              }
              router.push(`/${locale}`);
            }}
          >
            {m.common.signOut}
          </Button>
        </nav>
      </aside>
      <div className="min-w-0">
        {!user.email_verified && <VerifyBanner />}
        {children}
      </div>
    </div>
  );
}

function VerifyBanner() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const toast = useToast();
  return (
    <div className="mb-6">
      <Alert tone="warn">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <span>{m.auth.verifyBanner}</span>
          <Button
            size="sm"
            variant="secondary"
            onClick={async () => {
              try {
                await client.auth.resendVerification();
                toast("ok", m.auth.resent);
              } catch (e) {
                toast("danger", describeError(e));
              }
            }}
          >
            {m.auth.resend}
          </Button>
        </div>
      </Alert>
    </div>
  );
}

export function PageTitle({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-center justify-between gap-3">
      <h1 className="text-2xl font-semibold">{children}</h1>
      {actions}
    </div>
  );
}
