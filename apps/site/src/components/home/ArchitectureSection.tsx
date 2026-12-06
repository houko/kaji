import { Link } from "@tanstack/react-router";
import { useSite } from "../layout/SiteContext";

export function ArchitectureSection() {
  const { t } = useSite();

  return (
    <section className="mx-auto max-w-6xl px-4 py-16 sm:px-6 md:py-24">
      <div className="max-w-2xl">
        <p className="font-mono text-xs uppercase tracking-wider text-[var(--accent-primary)]">
          {t.architecture.eyebrow}
        </p>
        <h2 className="mt-2 text-2xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-3xl">
          {t.architecture.title}
        </h2>
        <p className="mt-3 text-sm leading-relaxed text-[var(--ink-secondary)]">{t.architecture.subtitle}</p>
      </div>

      <div className="mt-10 grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
        {t.architecture.layers.map((layer, index) => (
          <div
            key={layer.path}
            className="flex flex-col justify-between rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-panel)] p-5"
          >
            <div>
              <div className="flex items-center justify-between gap-2">
                <code className="font-mono text-xs font-semibold text-[var(--accent-primary)]">{layer.path}</code>
                <span className="font-mono text-[10px] tabular-nums text-[var(--ink-muted)]">0{index + 1}</span>
              </div>
              <h3 className="mt-2.5 text-sm font-semibold text-[var(--ink-primary)]">{layer.role}</h3>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--ink-secondary)]">{layer.summary}</p>
            </div>
          </div>
        ))}
      </div>

      {/* Bottom CTA panel */}
      <div className="mt-16 rounded-2xl border border-[var(--border-strong)] bg-[var(--surface-panel)] px-6 py-10 text-center sm:px-10">
        <h2 className="text-2xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-3xl">{t.cta.title}</h2>
        <p className="mx-auto mt-3 max-w-xl text-sm text-[var(--ink-secondary)]">{t.cta.subtitle}</p>
        <div className="mt-6 flex flex-wrap items-center justify-center gap-3">
          <Link
            to="/download"
            className="inline-flex h-10 items-center rounded-lg bg-[var(--accent-primary)] px-5 text-sm font-medium text-white transition-opacity hover:opacity-90"
          >
            {t.cta.downloadBtn}
          </Link>
          <Link
            to="/cli"
            className="inline-flex h-10 items-center rounded-lg border border-[var(--border-strong)] bg-[var(--surface-code)] px-5 text-sm font-medium text-[var(--ink-primary)] transition-colors hover:border-[var(--accent-primary)]"
          >
            {t.cta.cliBtn}
          </Link>
        </div>
      </div>
    </section>
  );
}
