import { ContentPage, contentMetadata } from "@/components/ContentPage";
import { resolveLocale } from "@/lib/locale";

type Props = { params: Promise<{ locale: string }> };

export async function generateMetadata({ params }: Props) {
  return contentMetadata(await resolveLocale(params), "privacyPolicy");
}

export default async function Page({ params }: Props) {
  return <ContentPage locale={await resolveLocale(params)} page="privacyPolicy" />;
}
