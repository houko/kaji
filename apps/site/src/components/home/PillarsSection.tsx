import { motion } from "motion/react";
import { SpotlightCard } from "../common/SpotlightCard";
import { useSite } from "../layout/SiteContext";

export function PillarsSection() {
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
        <p className="font-mono text-xs uppercase tracking-wider text-[var(--accent-primary)]">{t.pillars.eyebrow}</p>
        <h2 className="mt-2 text-2xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-3xl">
          {t.pillars.title}
        </h2>
      </motion.div>

      <div className="mt-10 grid grid-cols-1 gap-4 md:grid-cols-2">
        {t.pillars.items.map((item, index) => (
          <SpotlightCard
            key={item.tag}
            delay={index * 0.06}
            className="rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-panel)] p-6 transition-colors hover:border-[var(--border-strong)]"
          >
            <div>
              <span className="inline-block rounded border border-[var(--border-subtle)] bg-[var(--surface-code)] px-2 py-0.5 font-mono text-[11px] text-[var(--accent-primary)]">
                {item.tag}
              </span>
              <h3 className="mt-3.5 text-lg font-semibold tracking-tight text-[var(--ink-primary)]">{item.title}</h3>
              <p className="mt-2 text-sm leading-relaxed text-[var(--ink-secondary)]">{item.description}</p>
            </div>
            <div className="mt-5 border-t border-[var(--border-subtle)] pt-3 font-mono text-xs text-[var(--ink-muted)]">
              {item.metric}
            </div>
          </SpotlightCard>
        ))}
      </div>
    </section>
  );
}
