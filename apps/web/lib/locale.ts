import { isLocale, type Locale } from "@patrik/i18n";
import { notFound } from "next/navigation";

/** Resolves the [locale] route parameter or 404s. */
export async function resolveLocale(params: Promise<{ locale: string }>): Promise<Locale> {
  const { locale } = await params;
  if (!isLocale(locale)) notFound();
  return locale;
}

export const API_ORIGIN = process.env.API_ORIGIN ?? "http://localhost:8080";

/** Server-side fetch of a public API resource; returns null when unavailable. */
export async function fetchPublic<T>(path: string, revalidate = 60): Promise<T | null> {
  try {
    const res = await fetch(API_ORIGIN + path, { next: { revalidate }, signal: AbortSignal.timeout(4000) });
    if (!res.ok) return null;
    return (await res.json()) as T;
  } catch {
    return null;
  }
}
