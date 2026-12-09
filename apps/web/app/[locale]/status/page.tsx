import type { ServiceStatus } from "@patrik/api-client";
import { countryName, flag, formatDate, formatNumber } from "@patrik/i18n";
import { resolveLocale, fetchPublic } from "@/lib/locale";
import { siteCopy } from "@/lib/content";

type Props = { params: Promise<{ locale: string }> };

export const dynamic = "force-dynamic";

export async function generateMetadata({ params }: Props) {
  return { title: siteCopy(await resolveLocale(params)).statusTitle };
}

export default async function Status({ params }: Props) {
  const locale = await resolveLocale(params);
  const c = siteCopy(locale);
  const s = await fetchPublic<ServiceStatus>("/v1/status", 30);
  return (
    <div className="mx-auto max-w-3xl px-4 py-14">
      <h1 className="text-3xl font-bold">{c.statusTitle}</h1>
      <p className="mt-3 text-muted">{c.statusIntro}</p>
      {!s ? (
        <p role="alert" className="mt-8 rounded-xl border border-danger/40 bg-danger/10 p-5">
          {c.statusUnavailable}
        </p>
      ) : (
        <>
          <div className="mt-8 grid gap-4 sm:grid-cols-2">
            <div className="rounded-xl border border-border bg-surface p-5">
              <p className="text-sm text-muted">{c.statusApi}</p>
              <p className={`mt-1 text-xl font-semibold ${s.api === "operational" ? "text-ok" : "text-warn"}`}>{s.api}</p>
            </div>
            <div className="rounded-xl border border-border bg-surface p-5">
              <p className="text-sm text-muted">{c.statusServers}</p>
              <p className="mt-1 text-xl font-semibold">
                {formatNumber(s.servers_online, locale)} / {formatNumber(s.servers_total, locale)}
              </p>
            </div>
          </div>
          <ul className="mt-6 divide-y divide-border rounded-xl border border-border">
            {s.countries.map((cc) => (
              <li key={cc.country_code} className="flex items-center justify-between p-4">
                <span>
                  {flag(cc.country_code)} {countryName(cc.country_code, locale)}
                </span>
                <span className={cc.online > 0 ? "text-ok" : "text-danger"}>
                  {formatNumber(cc.online, locale)} / {formatNumber(cc.total, locale)}
                </span>
              </li>
            ))}
          </ul>
          <p className="mt-4 text-xs text-muted">{formatDate(s.checked_at, locale, true)}</p>
        </>
      )}
    </div>
  );
}
