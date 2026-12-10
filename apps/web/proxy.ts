import { NextResponse, type NextRequest } from "next/server";
import { isLocale, negotiate } from "@patrik/i18n";

/** Pages that need the PATRIK API (accounts). */
const ACCOUNT_PAGES = new Set(["login", "register", "dashboard", "forgot-password", "reset-password", "verify-email"]);

/** Accounts are available only when the build was given an API origin. */
export function accountsEnabled(): boolean {
  return process.env.NEXT_PUBLIC_ACCOUNTS !== "0";
}

// Locale routing + a per-request nonce-based Content-Security-Policy.
export function proxy(request: NextRequest) {
  const { pathname } = request.nextUrl;
  const first = pathname.split("/")[1];
  const section = pathname.split("/")[2];
  if (isLocale(first) && section && ACCOUNT_PAGES.has(section) && !accountsEnabled()) {
    // No API behind this deployment: send visitors to the download page
    // (own-server mode works without an account) instead of a broken form.
    const url = request.nextUrl.clone();
    url.pathname = `/${first}/download`;
    url.search = "";
    return NextResponse.redirect(url);
  }
  if (!isLocale(first)) {
    const preferred = request.cookies.get("pv_locale")?.value;
    const locale = isLocale(preferred) ? preferred : negotiate(request.headers.get("accept-language"));
    const url = request.nextUrl.clone();
    url.pathname = `/${locale}${pathname === "/" ? "" : pathname}`;
    return NextResponse.redirect(url);
  }
  const nonce = btoa(crypto.randomUUID());
  const dev = process.env.NODE_ENV !== "production";
  const csp = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${dev ? " 'unsafe-eval'" : ""}`,
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data:",
    "font-src 'self'",
    "connect-src 'self'",
    "frame-ancestors 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "object-src 'none'",
  ].join("; ");
  const headers = new Headers(request.headers);
  headers.set("x-nonce", nonce);
  headers.set("Content-Security-Policy", csp);
  const res = NextResponse.next({ request: { headers } });
  res.headers.set("Content-Security-Policy", csp);
  return res;
}

export const config = {
  // Skip API proxying, Next internals and static files.
  matcher: ["/((?!v1/|_next/|favicon.ico|robots.txt|.*\\..*).*)"],
};
