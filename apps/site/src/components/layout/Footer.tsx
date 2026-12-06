import { Link } from "@tanstack/react-router";
import { GITHUB_REPO } from "../../data/releases";
import { KajiMark } from "../brand/KajiMark";
import { useSite } from "./SiteContext";

export function Footer() {
  const { t } = useSite();

  return (
    <footer className="mt-20 border-t border-[var(--border-subtle)] bg-[var(--surface-panel)]">
      <div className="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-10 sm:px-6 md:flex-row md:items-center md:justify-between">
        <div className="flex flex-col gap-2">
          <div className="flex items-center gap-2 text-[var(--ink-primary)]">
            <KajiMark className="h-5 w-5" />
            <span className="font-semibold tracking-tight">Kaji</span>
          </div>
          <p className="text-xs text-[var(--ink-secondary)]">{t.footer.tagline}</p>
          <p className="font-mono text-[11px] text-[var(--ink-muted)]">{t.footer.stackNote}</p>
        </div>

        <div className="flex flex-wrap items-center gap-4 text-xs text-[var(--ink-secondary)]">
          <Link to="/" className="hover:text-[var(--ink-primary)]">
            {t.nav.overview}
          </Link>
          <Link to="/providers" className="hover:text-[var(--ink-primary)]">
            {t.nav.providers}
          </Link>
          <Link to="/cli" className="hover:text-[var(--ink-primary)]">
            {t.nav.cli}
          </Link>
          <Link to="/download" className="hover:text-[var(--ink-primary)]">
            {t.nav.download}
          </Link>
          <a
            href={`https://github.com/${GITHUB_REPO}`}
            target="_blank"
            rel="noreferrer"
            className="hover:text-[var(--ink-primary)]"
          >
            GitHub
          </a>
        </div>
      </div>
    </footer>
  );
}
