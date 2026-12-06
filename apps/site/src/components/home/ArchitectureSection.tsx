import { Link } from "@tanstack/react-router";
import { motion } from "motion/react";
import { SpotlightCard } from "../common/SpotlightCard";
import { useSite } from "../layout/SiteContext";

export function ArchitectureSection() {
  const { t } = useSite();

  return (
    <section className="mx-auto max-w-6xl px-4 py-16 sm:px-6 md:py-24">
      <motion.div
        initial={{ opacity: 0, y: 14 }}
        whileInView={{ opacity: 1, y: 0 }}
        viewport={{ once: true, amount: 0.3 }}
        transition={{ duration: 0.45, ease: [0.22, 1, 0.36, 1] }}
        className="max-w-2xl"
      >
        <p className="font-mono text-xs uppercase tracking-wider text-[var(--accent-primary)]">
          {t.architecture.eyebrow}
        </p>
        <h2 className="mt-2 text-2xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-3xl">
          {t.architecture.title}
        </h2>
        <p className="mt-3 text-sm leading-relaxed text-[var(--ink-secondary)]">{t.architecture.subtitle}</p>
      </motion.div>

      <div className="mt-10 grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
        {t.architecture.layers.map((layer, index) => (
          <SpotlightCard
            key={layer.path}
            delay={index * 0.05}
            className="rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-panel)] p-5 transition-colors hover:border-[var(--border-strong)]"
          >
            <div>
              <div className="flex items-center justify-between gap-2">
                <code className="font-mono text-xs font-semibold text-[var(--accent-primary)]">{layer.path}</code>
                <span className="font-mono text-[10px] tabular-nums text-[var(--ink-muted)]">0{index + 1}</span>
              </div>
              <h3 className="mt-2.5 text-sm font-semibold text-[var(--ink-primary)]">{layer.role}</h3>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--ink-secondary)]">{layer.summary}</p>
            </div>
          </SpotlightCard>
        ))}
      </div>

      {/* Bottom CTA panel with subtle aurora glow */}
      <motion.div
        initial={{ opacity: 0, y: 18 }}
        whileInView={{ opacity: 1, y: 0 }}
        viewport={{ once: true, amount: 0.25 }}
        transition={{ duration: 0.5, ease: [0.22, 1, 0.36, 1] }}
        className="relative mt-16 overflow-hidden rounded-2xl border border-[var(--border-strong)] bg-[var(--surface-panel)] px-6 py-10 text-center sm:px-10"
      >
        <div
          className="pointer-events-none absolute -top-24 left-1/2 h-56 w-[520px] -translate-x-1/2 rounded-full blur-[90px]"
          style={{ background: "radial-gradient(circle, rgba(91, 141, 248, 0.22), transparent 72%)" }}
          aria-hidden="true"
        />
        <div
          className="workbench-rim pointer-events-none absolute inset-x-0 top-0 h-px opacity-75"
          aria-hidden="true"
        />
        <div className="relative z-10">
          <h2 className="text-2xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-3xl">{t.cta.title}</h2>
          <p className="mx-auto mt-3 max-w-xl text-sm text-[var(--ink-secondary)]">{t.cta.subtitle}</p>
          <div className="mt-6 flex flex-wrap items-center justify-center gap-3">
            <Link
              to="/download"
              className="inline-flex h-10 items-center rounded-lg bg-[var(--accent-primary)] px-5 text-sm font-medium text-white shadow-md shadow-[#5b8df8]/20 transition-all hover:-translate-y-0.5 hover:opacity-95"
            >
              {t.cta.downloadBtn}
            </Link>
            <Link
              to="/cli"
              className="inline-flex h-10 items-center rounded-lg border border-[var(--border-strong)] bg-[var(--surface-code)] px-5 text-sm font-medium text-[var(--ink-primary)] transition-all hover:-translate-y-0.5 hover:border-[var(--accent-primary)]"
            >
              {t.cta.cliBtn}
            </Link>
          </div>
        </div>
      </motion.div>
    </section>
  );
}
