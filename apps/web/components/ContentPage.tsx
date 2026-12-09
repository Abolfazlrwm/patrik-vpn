import type { Locale } from "@patrik/i18n";
import { siteCopy, type PageKey } from "@/lib/content";

/** Renders a long-form content page from the localized site copy. */
export function ContentPage({ locale, page }: { locale: Locale; page: PageKey }) {
  const p = siteCopy(locale).pages[page];
  return (
    <article className="mx-auto max-w-3xl px-4 py-14">
      <h1 className="text-3xl font-bold tracking-tight">{p.title}</h1>
      {p.intro && <p className="mt-3 text-muted">{p.intro}</p>}
      <div className="prose-pv mt-6">
        {p.sections.map((s) => (
          <section key={s.heading}>
            <h2>{s.heading}</h2>
            {s.body?.map((b) => <p key={b}>{b}</p>)}
            {s.bullets && (
              <ul>
                {s.bullets.map((b) => (
                  <li key={b}>{b}</li>
                ))}
              </ul>
            )}
          </section>
        ))}
      </div>
    </article>
  );
}

export async function contentMetadata(locale: Locale, page: PageKey) {
  return { title: siteCopy(locale).pages[page].title };
}
