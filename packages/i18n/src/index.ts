import { en, type Messages } from "./en";
import { fa } from "./fa";

export type Locale = "en" | "fa";
export const locales: Locale[] = ["en", "fa"];
export const defaultLocale: Locale = "en";
export type { Messages };

const dictionaries: Record<Locale, Messages> = { en, fa };

export function isLocale(v: unknown): v is Locale {
  return v === "en" || v === "fa";
}

/** Returns the messages for a locale. */
export function messages(locale: Locale): Messages {
  return dictionaries[locale] ?? en;
}

/** Text direction of a locale. */
export function dir(locale: Locale): "ltr" | "rtl" {
  return locale === "fa" ? "rtl" : "ltr";
}

/** BCP 47 tag used for Intl formatting (Persian uses the Solar Hijri calendar). */
export function intlTag(locale: Locale): string {
  return locale === "fa" ? "fa-IR" : "en-US";
}

/** Replaces {name} placeholders. */
export function fill(template: string, vars: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (_, k: string) => String(vars[k] ?? `{${k}}`));
}

export function formatNumber(n: number, locale: Locale, maxFractionDigits = 0): string {
  return new Intl.NumberFormat(intlTag(locale), { maximumFractionDigits: maxFractionDigits }).format(n);
}

const units = {
  en: ["B", "KB", "MB", "GB", "TB"],
  fa: ["بایت", "کیلوبایت", "مگابایت", "گیگابایت", "ترابایت"],
};

/** Human-readable byte size (1024-based). */
export function formatBytes(bytes: number, locale: Locale): string {
  let v = Math.max(0, bytes);
  let i = 0;
  while (v >= 1024 && i < 4) {
    v /= 1024;
    i++;
  }
  return `${formatNumber(v, locale, v < 10 && i > 0 ? 1 : 0)} ${units[locale][i]}`;
}

/** Throughput (bytes per second) as bits per second, as users expect. */
export function formatRate(bytesPerSecond: number, locale: Locale): string {
  const bits = Math.max(0, bytesPerSecond) * 8;
  const names = locale === "fa" ? ["بیت/ث", "کیلوبیت/ث", "مگابیت/ث", "گیگابیت/ث"] : ["bit/s", "kbit/s", "Mbit/s", "Gbit/s"];
  let v = bits;
  let i = 0;
  while (v >= 1000 && i < 3) {
    v /= 1000;
    i++;
  }
  return `${formatNumber(v, locale, v < 10 && i > 0 ? 1 : 0)} ${names[i]}`;
}

export function formatDate(iso: string | null | undefined, locale: Locale, withTime = false, timeZone?: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return new Intl.DateTimeFormat(intlTag(locale), {
    year: "numeric",
    month: "short",
    day: "numeric",
    ...(withTime ? { hour: "2-digit", minute: "2-digit" } : {}),
    ...(timeZone ? { timeZone } : {}),
  }).format(d);
}

/** h:mm:ss duration. */
export function formatDuration(totalSeconds: number, locale: Locale): string {
  const s = Math.max(0, Math.floor(totalSeconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  const pad = (n: number) => formatNumber(n, locale).padStart(2, locale === "fa" ? "۰" : "0");
  return `${formatNumber(h, locale)}:${pad(m)}:${pad(sec)}`;
}

/** Localized country name from an ISO 3166-1 alpha-2 code. */
export function countryName(code: string, locale: Locale): string {
  try {
    return new Intl.DisplayNames([intlTag(locale)], { type: "region" }).of(code.toUpperCase()) ?? code;
  } catch {
    return code;
  }
}

/** Unicode regional-indicator flag for a country code. */
export function flag(code: string): string {
  if (!/^[A-Za-z]{2}$/.test(code)) return "🏳";
  return String.fromCodePoint(...[...code.toUpperCase()].map((c) => 0x1f1e6 + c.charCodeAt(0) - 65));
}

/** Picks a supported locale from an Accept-Language header. */
export function negotiate(acceptLanguage: string | null | undefined): Locale {
  if (!acceptLanguage) return defaultLocale;
  for (const part of acceptLanguage.split(",")) {
    const tag = part.split(";")[0]?.trim().toLowerCase() ?? "";
    if (tag.startsWith("fa")) return "fa";
    if (tag.startsWith("en")) return "en";
  }
  return defaultLocale;
}
