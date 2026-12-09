import type { Metadata } from "next";
import type { ReactNode } from "react";
import { dir } from "@patrik/i18n";
import { ToastProvider } from "@patrik/ui";
import { AuthProvider } from "@/lib/auth";
import { resolveLocale } from "@/lib/locale";
import { siteCopy } from "@/lib/content";
import { SiteFooter, SiteHeader } from "@/components/chrome";
import "../globals.css";

// Every page is rendered per request so Next.js can stamp the per-request CSP
// nonce (set in proxy.ts) on its inline scripts; static HTML would carry no nonce
// and its scripts would be blocked by the policy.
export const dynamic = "force-dynamic";

export async function generateMetadata({ params }: { params: Promise<{ locale: string }> }): Promise<Metadata> {
  const locale = await resolveLocale(params);
  const c = siteCopy(locale);
  return {
    title: { default: "PATRIK VPN", template: "%s · PATRIK VPN" },
    description: c.hero.subtitle,
    alternates: { languages: { en: "/en", fa: "/fa" } },
  };
}

export default async function LocaleLayout({ children, params }: { children: ReactNode; params: Promise<{ locale: string }> }) {
  const locale = await resolveLocale(params);
  return (
    <html lang={locale} dir={dir(locale)} data-theme="dark" suppressHydrationWarning>
      <body className="min-h-screen bg-bg text-text">
        <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:start-4 focus:top-4 focus:z-50 focus:rounded-lg focus:bg-surface focus:px-3 focus:py-2">
          {locale === "fa" ? "رفتن به محتوا" : "Skip to content"}
        </a>
        <AuthProvider>
          <ToastProvider>
            <SiteHeader locale={locale} />
            <main id="main">{children}</main>
            <SiteFooter locale={locale} note={siteCopy(locale).footerNote} />
          </ToastProvider>
        </AuthProvider>
      </body>
    </html>
  );
}
