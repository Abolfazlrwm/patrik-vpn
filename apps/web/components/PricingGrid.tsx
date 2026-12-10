import Link from "next/link";
import { formatPrice, type Plan } from "@patrik/api-client";
import { formatBytes, messages, type Locale } from "@patrik/i18n";
import { Button } from "@patrik/ui";
import { fetchPublic } from "@/lib/locale";
import { siteCopy } from "@/lib/content";

/** Plans come from the API so the site never shows stale or invented prices. */
export async function PricingGrid({ locale }: { locale: Locale }) {
  const c = siteCopy(locale);
  const m = messages(locale).common;
  if (process.env.NEXT_PUBLIC_ACCOUNTS === "0") {
    // Website deployed without the PATRIK API (MVP): no plans to sell yet.
    return (
      <div className="mt-6 rounded-2xl border border-brand/50 bg-surface p-6">
        <h3 className="text-lg font-semibold">{c.ownServerTitle}</h3>
        <p className="mt-2 text-muted">{c.ownServerBody}</p>
        <Link href={`/${locale}/download`} className="mt-4 inline-block">
          <Button size="sm">{c.hero.download}</Button>
        </Link>
      </div>
    );
  }
  const data = await fetchPublic<{ plans: Plan[] }>("/v1/plans", 300);
  if (!data) return <p className="mt-6 rounded-xl border border-border p-6 text-muted">{c.pricingUnavailable}</p>;
  return (
    <>
      <div className="mt-6 grid gap-4 md:grid-cols-3">
        {data.plans.map((p) => (
          <div key={p.id} className={`flex flex-col rounded-2xl border p-6 ${p.tier === "premium" ? "border-brand" : "border-border"} bg-surface`}>
            <h3 className="text-lg font-semibold">{p.name}</h3>
            <p className="mt-3 text-3xl font-bold">
              {p.price_cents === 0 ? m.free : formatPrice(p.price_cents, p.currency, locale)}
              {p.billing_interval !== "none" && <span className="text-sm font-normal text-muted"> {p.billing_interval === "month" ? m.perMonth : m.perYear}</span>}
            </p>
            <ul className="mt-5 flex-1 space-y-2 text-sm text-muted">
              <li>
                {p.device_limit} {c.devicesLabel}
              </li>
              <li>
                {p.monthly_data_limit_bytes ? formatBytes(p.monthly_data_limit_bytes, locale) : m.unlimited} {c.dataLabel}
              </li>
              <li>
                {c.multihopLabel}: {p.multihop ? m.yes : m.no}
              </li>
              <li>
                {c.obfuscationLabel}: {p.obfuscation ? m.yes : m.no}
              </li>
            </ul>
            <Link href={p.tier === "free" ? `/${locale}/register` : `/${locale}/dashboard/subscription?plan=${p.id}`} className="mt-6">
              <Button className="w-full" variant={p.tier === "premium" ? "primary" : "secondary"}>
                {c.choosePlan}
              </Button>
            </Link>
          </div>
        ))}
      </div>
      <p className="mt-4 text-xs text-muted">{c.pricingNote}</p>
    </>
  );
}
