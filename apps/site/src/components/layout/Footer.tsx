import { GITHUB_URL, RELEASES_URL } from "../../data/releases";
import { KajiMark } from "../brand/KajiMark";
import { PageLink } from "./PageLink";
import { useSite } from "./SiteContext";

export function Footer() {
  const { t } = useSite();
  const link = "inline-flex min-h-9 items-center text-moon hover:text-white hover:underline underline-offset-4";
  return (
    <footer className="bg-night-950 text-white">
      <div className="wrap grid gap-10 border-t border-white/10 py-14 sm:grid-cols-[1fr_auto_auto] sm:gap-20">
        <p className="flex items-center gap-2 self-start font-display text-xl font-semibold tracking-tight">
          <KajiMark className="h-7 w-7" />
          Kaji
        </p>
        <nav aria-label={t.footer.product}>
          <h2 className="mb-2 font-semibold">{t.footer.product}</h2>
          <ul>
            <li>
              <PageLink page="/agents" className={link}>
                {t.nav.agents}
              </PageLink>
            </li>
            <li>
              <PageLink page="/skyport" className={link}>
                {t.nav.skyport}
              </PageLink>
            </li>
            <li>
              <PageLink page="/cli" className={link}>
                {t.nav.cli}
              </PageLink>
            </li>
            <li>
              <PageLink page="/download" className={link}>
                {t.nav.download}
              </PageLink>
            </li>
          </ul>
        </nav>
        <nav aria-label={t.footer.project}>
          <h2 className="mb-2 font-semibold">{t.footer.project}</h2>
          <ul>
            <li>
              <a href={GITHUB_URL} className={link}>
                GitHub
              </a>
            </li>
            <li>
              <a href={RELEASES_URL} className={link}>
                {t.footer.releases}
              </a>
            </li>
            <li>
              <a href={`${GITHUB_URL}/issues`} className={link}>
                {t.footer.issues}
              </a>
            </li>
            <li>
              <a href="/models/" className={link}>
                {t.footer.models}
              </a>
            </li>
          </ul>
        </nav>
      </div>
    </footer>
  );
}
