import { Link } from "@tanstack/react-router";
import { PROVIDERS } from "../../data/providers";
import { BrandMark } from "../brand/BrandMarks";
import { useSite } from "../layout/SiteContext";

export function ProviderStrip() {
  const { t } = useSite();
  const featured = PROVIDERS.filter((p) => p.featured);

  return (
    <section className="border-y border-[var(--border-subtle)] bg-[var(--surface-panel)]">
      <div className="mx-auto max-w-6xl px-4 py-14 sm:px-6">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <p className="font-mono text-xs uppercase tracking-wider text-[var(--accent-primary)]">
              {t.providerStrip.eyebrow}
            </p>
            <h2 className="mt-1.5 text-xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-2xl">
              {t.providerStrip.title}
            </h2>
          </div>
          <Link to="/providers" className="font-mono text-xs font-medium text-[var(--accent-primary)] hover:underline">
            {t.providerStrip.viewMatrix}
          </Link>
        </div>

        <div className="mt-7 grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-5">
          {featured.map((provider) => (
            <Link
              key={provider.id}
              to="/providers"
              search={{ q: provider.name }}
              className="flex items-center gap-2.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-canvas)] px-3.5 py-3 transition-colors hover:border-[var(--accent-primary)]"
            >
              <BrandMark id={provider.markId} className="h-5 w-5" />
              <div className="min-w-0">
                <div className="truncate text-xs font-medium text-[var(--ink-primary)]">{provider.name}</div>
                <div className="font-mono text-[10px] uppercase text-[var(--ink-muted)]">{provider.transport}</div>
              </div>
            </Link>
          ))}
        </div>
      </div>
    </section>
  );
}
