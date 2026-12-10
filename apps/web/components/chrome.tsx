"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { messages, type Locale } from "@patrik/i18n";
import { Button, cx } from "@patrik/ui";
import { useAuth } from "@/lib/auth";

export function ThemeToggle({ locale }: { locale: Locale }) {
  const t = messages(locale).common;
  const [theme, setTheme] = useState<"dark" | "light">("dark");
  useEffect(() => {
    const saved = localStorage.getItem("pv_theme");
    if (saved === "light" || saved === "dark") setTheme(saved);
  }, []);
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    localStorage.setItem("pv_theme", theme);
  }, [theme]);
  return (
    <button
      type="button"
      onClick={() => setTheme(theme === "dark" ? "light" : "dark")}
      className="rounded-lg px-2 py-1 text-sm text-muted hover:text-text"
      aria-label={`${t.theme}: ${theme === "dark" ? t.dark : t.light}`}
    >
      {theme === "dark" ? "☾" : "☀"}
    </button>
  );
}

export function LanguageSwitch({ locale }: { locale: Locale }) {
  const pathname = usePathname() ?? `/${locale}`;
  const other: Locale = locale === "en" ? "fa" : "en";
  const target = pathname.replace(/^\/(en|fa)(?=\/|$)/, `/${other}`);
  return (
    <Link
      href={target}
      hrefLang={other}
      onClick={() => {
        document.cookie = `pv_locale=${other}; path=/; max-age=31536000; samesite=lax`;
      }}
      className="rounded-lg px-2 py-1 text-sm text-muted hover:text-text"
    >
      {other === "fa" ? "فارسی" : "English"}
    </Link>
  );
}

const navKeys = ["features", "security", "privacy", "pricing", "download"] as const;

export function SiteHeader({ locale }: { locale: Locale }) {
  const m = messages(locale);
  const { user, ready } = useAuth();
  const [open, setOpen] = useState(false);
  const pathname = usePathname();
  return (
    <header className="sticky top-0 z-40 border-b border-border/70 bg-bg/80 backdrop-blur">
      <div className="mx-auto flex h-16 max-w-6xl items-center justify-between gap-4 px-4">
        <Link href={`/${locale}`} className="flex items-center gap-2 font-semibold">
          <span aria-hidden className="grid h-8 w-8 place-items-center rounded-lg bg-brand text-brand-contrast">P</span>
          {m.common.appName}
        </Link>
        <nav aria-label="Main" className={cx("md:flex md:items-center md:gap-1", open ? "absolute inset-x-0 top-16 flex flex-col border-b border-border bg-surface p-4" : "hidden")}>
          {navKeys.map((k) => {
            const href = `/${locale}/${k}`;
            return (
              <Link
                key={k}
                href={href}
                aria-current={pathname === href ? "page" : undefined}
                className="rounded-lg px-3 py-2 text-sm text-muted hover:text-text aria-[current=page]:text-text"
                onClick={() => setOpen(false)}
              >
                {m.nav[k]}
              </Link>
            );
          })}
        </nav>
        <div className="flex items-center gap-1">
          <LanguageSwitch locale={locale} />
          <ThemeToggle locale={locale} />
          {ready && process.env.NEXT_PUBLIC_ACCOUNTS !== "0" && (
            <Link href={user ? `/${locale}/dashboard` : `/${locale}/login`} className="ms-1">
              <Button size="sm" variant={user ? "secondary" : "primary"}>
                {user ? m.nav.dashboard : m.common.signIn}
              </Button>
            </Link>
          )}
          <button type="button" className="ms-1 rounded-lg px-2 py-1 md:hidden" aria-expanded={open} aria-label="Menu" onClick={() => setOpen(!open)}>
            ☰
          </button>
        </div>
      </div>
    </header>
  );
}

export function SiteFooter({ locale, note }: { locale: Locale; note: string }) {
  const m = messages(locale).nav;
  const links: [string, string][] = [
    ["platforms", m.platforms], ["docs", m.docs], ["faq", m.faq], ["contact", m.contact], ["status", m.status],
    ["terms", m.terms], ["privacy-policy", m.privacyPolicy],
  ];
  return (
    <footer className="mt-20 border-t border-border">
      <div className="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-10 md:flex-row md:items-center md:justify-between">
        <nav aria-label="Footer" className="flex flex-wrap gap-x-5 gap-y-2 text-sm text-muted">
          {links.map(([href, label]) => (
            <Link key={href} href={`/${locale}/${href}`} className="hover:text-text">
              {label}
            </Link>
          ))}
        </nav>
        <p className="text-xs text-muted">{note}</p>
      </div>
    </footer>
  );
}
