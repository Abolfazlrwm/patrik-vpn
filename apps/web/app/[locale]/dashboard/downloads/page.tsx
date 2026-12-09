import { DownloadList } from "@/components/DownloadList";
import { resolveLocale } from "@/lib/locale";
import { messages } from "@patrik/i18n";

export default async function Page({ params }: { params: Promise<{ locale: string }> }) {
  const locale = await resolveLocale(params);
  return (
    <>
      <h1 className="text-2xl font-semibold">{messages(locale).dashboard.downloads}</h1>
      <DownloadList locale={locale} />
    </>
  );
}
