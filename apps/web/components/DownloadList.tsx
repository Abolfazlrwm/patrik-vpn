import Link from "next/link";
import type { Locale } from "@patrik/i18n";
import { siteCopy } from "@/lib/content";

// Release artifacts are only linked when RELEASES_BASE_URL points at a published,
// signed release; otherwise the page says so instead of showing dead buttons.
const releases = process.env.RELEASES_BASE_URL;

const platforms = [
  { id: "windows", name: "Windows 10 / 11", file: "PATRIK-VPN-setup-x64.exe" },
  { id: "macos", name: "macOS", file: "PATRIK-VPN.dmg" },
  { id: "linux", name: "Linux (AppImage / .deb)", file: "patrik-vpn_amd64.AppImage" },
  { id: "android", name: "Android 9+", file: "patrik-vpn.apk" },
];

export function DownloadList({ locale }: { locale: Locale }) {
  const c = siteCopy(locale);
  return (
    <>
      <p className="mt-3 text-muted">{c.downloadIntro}</p>
      {!releases && (
        <p role="status" className="mt-6 rounded-xl border border-warn/40 bg-warn/10 p-4 text-sm">
          {c.downloadNotPublished}{" "}
          <Link href={`/${locale}/docs`} className="text-brand-strong underline">
            {c.downloadBuild}
          </Link>
        </p>
      )}
      <ul className="mt-8 grid gap-4 sm:grid-cols-2">
        {platforms.map((p) => (
          <li key={p.id} className="flex items-center justify-between rounded-2xl border border-border bg-surface p-5">
            <span className="font-medium">{p.name}</span>
            {releases ? (
              <a className="rounded-xl bg-brand px-4 py-2 text-sm text-brand-contrast" href={`${releases}/${p.file}`}>
                {c.hero.download}
              </a>
            ) : (
              <span className="text-xs text-muted">—</span>
            )}
          </li>
        ))}
      </ul>
    </>
  );
}
