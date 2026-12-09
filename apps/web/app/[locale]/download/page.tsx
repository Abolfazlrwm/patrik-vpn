import { resolveLocale } from "@/lib/locale";
import { siteCopy } from "@/lib/content";
import { DownloadList } from "@/components/DownloadList";

type Props = { params: Promise<{ locale: string }> };

export async function generateMetadata({ params }: Props) {
  return { title: siteCopy(await resolveLocale(params)).downloadTitle };
}

export default async function Download({ params }: Props) {
  const locale = await resolveLocale(params);
  return (
    <div className="mx-auto max-w-4xl px-4 py-14">
      <h1 className="text-3xl font-bold">{siteCopy(locale).downloadTitle}</h1>
      <DownloadList locale={locale} />
    </div>
  );
}
