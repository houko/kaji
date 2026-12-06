import { Link } from "@tanstack/react-router";
import { LOCALES } from "../../data/i18n";
import { GITHUB_REPO } from "../../data/releases";
import { BrandMark } from "../brand/BrandMarks";
import { KajiMark } from "../brand/KajiMark";
import { useSite } from "./SiteContext";

export function Navbar() {
  const { locale, setLocale, t, theme, toggleTheme } = useSite();

  const linkClass =
    "rounded-md px-2.5 py-1.5 text-sm font-medium text-[var(--ink-secondary)] transition-colors hover:text-[var(--ink-primary)] [&.active]:bg-[var(--accent-soft)] [&.active]:text-[var(--accent-primary)]";

  return (
    <header className="sticky top-0 z-40 border-b border-[var(--border-subtle)] bg-[color-mix(in_srgb,var(--surface-canvas)_86%,transparent)] backdrop-blur-md">
      <div className="mx-auto flex h-14 max-w-6xl items-center justify-between gap-4 px-4 sm:px-6">
        <div className="flex items-center gap-6">
          <Link to="/" className="flex items-center gap-2.5 text-[var(--ink-primary)]">
            <KajiMark className="h-6 w-6" />
            <span className="text-base font-semibold tracking-tight">Kaji</span>
            <span className="hidden rounded border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--ink-muted)] sm:inline">
              v0.1
            </span>
          </Link>

          <nav className="hidden items-center gap-1 md:flex" aria-label="Main navigation">
            <Link to="/" activeOptions={{ exact: true }} className={linkClass}>
              {t.nav.overview}
            </Link>
            <Link to="/providers" className={linkClass}>
              {t.nav.providers}
            </Link>
            <Link to="/cli" className={linkClass}>
              {t.nav.cli}
            </Link>
            <Link to="/download" className={linkClass}>
              {t.nav.download}
            </Link>
          </nav>
        </div>

        <div className="flex items-center gap-2">
          <div
            className="flex items-center rounded-md border border-[var(--border-subtle)] bg-[var(--surface-panel)] p-0.5"
            role="group"
            aria-label="Language"
          >
            {LOCALES.map((item) => {
              const active = locale === item.code;
              return (
                <button
                  key={item.code}
                  type="button"
                  onClick={() => setLocale(item.code)}
                  className={`cursor-pointer rounded px-2 py-0.5 text-xs font-medium transition-colors ${
                    active
                      ? "bg-[var(--accent-soft)] text-[var(--accent-primary)]"
                      : "text-[var(--ink-muted)] hover:text-[var(--ink-primary)]"
                  }`}
                >
                  {item.nativeLabel}
                </button>
              );
            })}
          </div>

          <button
            type="button"
            onClick={toggleTheme}
            aria-label={t.nav.themeToggle}
            className="flex h-8 w-8 cursor-pointer items-center justify-center rounded-md border border-[var(--border-subtle)] bg-[var(--surface-panel)] text-[var(--ink-secondary)] transition-colors hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]"
          >
            {theme === "dark" ? (
              <svg className="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                <circle cx="12" cy="12" r="4" />
                <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
              </svg>
            ) : (
              <svg className="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
                <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
              </svg>
            )}
          </button>

          <a
            href={`https://github.com/${GITHUB_REPO}`}
            target="_blank"
            rel="noreferrer"
            className="inline-flex h-8 items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-2.5 text-xs font-medium text-[var(--ink-secondary)] transition-colors hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]"
          >
            <BrandMark id="github" className="h-3.5 w-3.5" />
            <span className="hidden sm:inline">{t.nav.github}</span>
          </a>
        </div>
      </div>

      {/* Compact mobile route bar */}
      <nav className="flex items-center gap-1 overflow-x-auto border-t border-[var(--border-subtle)] px-3 py-1.5 md:hidden">
        <Link to="/" activeOptions={{ exact: true }} className={linkClass}>
          {t.nav.overview}
        </Link>
        <Link to="/providers" className={linkClass}>
          {t.nav.providers}
        </Link>
        <Link to="/cli" className={linkClass}>
          {t.nav.cli}
        </Link>
        <Link to="/download" className={linkClass}>
          {t.nav.download}
        </Link>
      </nav>
    </header>
  );
}
