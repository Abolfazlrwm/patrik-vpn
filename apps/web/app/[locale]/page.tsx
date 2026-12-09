import Link from "next/link";
import { messages } from "@patrik/i18n";
import { Button } from "@patrik/ui";
import { resolveLocale } from "@/lib/locale";
import { siteCopy } from "@/lib/content";
import { PricingGrid } from "@/components/PricingGrid";

type Props = { params: Promise<{ locale: string }> };

export default async function Home({ params }: Props) {
  const locale = await resolveLocale(params);
  const c = siteCopy(locale);
  const m = messages(locale);
  return (
    <>
      <section className="hero-glow">
        <div className="mx-auto grid max-w-6xl items-center gap-12 px-4 py-20 md:grid-cols-2">
          <div>
            <h1 className="text-4xl font-bold tracking-tight md:text-5xl">{c.hero.title}</h1>
            <p className="mt-5 text-lg text-muted">{c.hero.subtitle}</p>
            <div className="mt-8 flex flex-wrap gap-3">
              <Link href={`/${locale}/download`}>
                <Button size="lg">{c.hero.download}</Button>
              </Link>
              <Link href={`/${locale}/pricing`}>
                <Button size="lg" variant="secondary">
                  {c.hero.pricing}
                </Button>
              </Link>
            </div>
          </div>
          {/* Product preview: a static rendering of the app's main screen. */}
          <div aria-hidden className="mx-auto w-full max-w-sm rounded-3xl border border-border bg-surface p-6 shadow-2xl">
            <div className="flex items-center justify-between text-sm text-muted">
              <span>{m.common.appName}</span>
              <span className="inline-flex items-center gap-2 text-ok">
                <span className="h-2 w-2 rounded-full bg-ok" />
                {c.hero.previewConnected}
              </span>
            </div>
            <div className="my-10 grid place-items-center">
              <div className="grid h-36 w-36 place-items-center rounded-full border-4 border-ok bg-ok/10 text-lg font-semibold text-ok">
                {m.common.disconnect}
              </div>
            </div>
            <p className="text-center text-sm text-muted">{c.hero.previewServer}</p>
          </div>
        </div>
      </section>

      <section className="mx-auto max-w-6xl px-4 py-16">
        <div className="grid gap-4 md:grid-cols-3">
          {c.highlights.map((h) => (
            <div key={h.title} className="rounded-2xl border border-border bg-surface p-6">
              <h2 className="font-semibold">{h.title}</h2>
              <p className="mt-2 text-sm text-muted">{h.text}</p>
            </div>
          ))}
        </div>
      </section>

      <section className="mx-auto grid max-w-6xl gap-8 px-4 py-12 md:grid-cols-2">
        <div className="rounded-2xl border border-border bg-surface p-8">
          <h2 className="text-2xl font-semibold">{c.networkTitle}</h2>
          <p className="mt-3 text-muted">{c.networkText}</p>
          <Link href={`/${locale}/status`} className="mt-5 inline-block text-brand-strong hover:underline">
            {m.nav.status} →
          </Link>
        </div>
        <div className="rounded-2xl border border-border bg-surface p-8">
          <h2 className="text-2xl font-semibold">{c.devicesTitle}</h2>
          <p className="mt-3 text-muted">{c.devicesText}</p>
          <Link href={`/${locale}/platforms`} className="mt-5 inline-block text-brand-strong hover:underline">
            {m.nav.platforms} →
          </Link>
        </div>
      </section>

      <section className="mx-auto max-w-6xl px-4 py-12">
        <h2 className="text-2xl font-semibold">{c.protocolsTitle}</h2>
        <dl className="mt-6 grid gap-4 md:grid-cols-2">
          {c.protocols.map((p) => (
            <div key={p.name} className="rounded-xl border border-border p-5">
              <dt className="font-medium">{p.name}</dt>
              <dd className="mt-1 text-sm text-muted">{p.text}</dd>
            </div>
          ))}
        </dl>
      </section>

      <section className="mx-auto max-w-6xl px-4 py-12">
        <h2 className="text-2xl font-semibold">{c.pricingTitle}</h2>
        <PricingGrid locale={locale} />
      </section>

      <section className="mx-auto max-w-3xl px-4 py-12">
        <h2 className="text-2xl font-semibold">{c.faqTitle}</h2>
        <div className="mt-6 divide-y divide-border rounded-2xl border border-border">
          {c.pages.faq.sections.map((s) => (
            <details key={s.heading} className="group p-5">
              <summary className="cursor-pointer list-none font-medium">{s.heading}</summary>
              <p className="mt-2 text-sm text-muted">{s.body?.join(" ")}</p>
            </details>
          ))}
        </div>
      </section>
    </>
  );
}
