import { resolveLocale } from "@/lib/locale";
import { siteCopy } from "@/lib/content";
import { PricingGrid } from "@/components/PricingGrid";

type Props = { params: Promise<{ locale: string }> };

export const dynamic = "force-dynamic";

export async function generateMetadata({ params }: Props) {
  return { title: siteCopy(await resolveLocale(params)).pricingTitle };
}

export default async function Pricing({ params }: Props) {
  const locale = await resolveLocale(params);
  return (
    <div className="mx-auto max-w-6xl px-4 py-14">
      <h1 className="text-3xl font-bold">{siteCopy(locale).pricingTitle}</h1>
      <PricingGrid locale={locale} />
    </div>
  );
}
