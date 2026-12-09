import { ApiError } from "./client";

/** Formats an amount in minor units for display, e.g. 999 USD -> "$9.99". */
export function formatPrice(cents: number, currency: string, locale = "en"): string {
  return new Intl.NumberFormat(locale === "fa" ? "fa-IR" : "en-US", { style: "currency", currency }).format(cents / 100);
}

/** Returns a user-presentable message for any thrown value. */
export function describeError(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === "rate_limited" && e.retryAfter) return `${e.message} (retry in ${e.retryAfter}s)`;
    return e.message;
  }
  if (e instanceof Error) return e.message;
  return "Something went wrong.";
}
