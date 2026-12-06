import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { motion } from "motion/react";
import { useEffect, useRef, useState } from "react";
import {
  detectPlatform,
  fetchLatestRelease,
  matchAssetUrl,
  PLATFORM_CARDS,
  RELEASES_URL,
  type PlatformId,
} from "../../data/releases";
import { BrandMark } from "../brand/BrandMarks";
import { CopyCommand } from "../common/CopyCommand";
import { useSite } from "../layout/SiteContext";
import { HeroBackdrop } from "./HeroBackdrop";
import { InteractiveWorkbench } from "./InteractiveWorkbench";

const easeOutExpo = [0.22, 1, 0.36, 1] as const;

export function HeroSection() {
  const { t } = useSite();
  const sectionRef = useRef<HTMLElement>(null);
  const [platformId, setPlatformId] = useState<PlatformId>("macos");

  useEffect(() => {
    setPlatformId(detectPlatform(window.navigator.userAgent));
  }, []);

  const { data: release } = useQuery({
    queryKey: ["kaji-latest-release"],
    queryFn: fetchLatestRelease,
    staleTime: 1000 * 60 * 15,
  });

  const currentPlatform = PLATFORM_CARDS.find((p) => p.id === platformId) ?? PLATFORM_CARDS[0]!;
  const downloadHref = matchAssetUrl(release, currentPlatform.assetPattern, RELEASES_URL);

  return (
    <section ref={sectionRef} className="bg-helm-grid relative overflow-hidden border-b border-[var(--border-subtle)]">
      <HeroBackdrop containerRef={sectionRef} />

      <div className="relative z-10 mx-auto max-w-6xl px-4 pt-14 pb-16 sm:px-6 md:pt-20 md:pb-24">
        <div className="mx-auto max-w-3xl text-center">
          <motion.div
            initial={{ opacity: 0, y: 10 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.4, ease: easeOutExpo }}
            className="mb-5 inline-flex items-center gap-2 rounded-full border border-[var(--border-subtle)] bg-[color-mix(in_srgb,var(--surface-panel)_88%,transparent)] px-3 py-1 font-mono text-xs text-[var(--ink-secondary)] backdrop-blur-sm"
          >
            <span className="relative flex h-2 w-2">
              <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--accent-primary)] opacity-60" />
              <span className="relative inline-flex h-2 w-2 rounded-full bg-[var(--accent-primary)]" />
            </span>
            <span>{t.hero.eyebrow}</span>
            {release?.tag_name ? (
              <span className="rounded bg-[var(--accent-soft)] px-1.5 py-0.5 text-[10px] text-[var(--accent-primary)]">
                {release.tag_name}
              </span>
            ) : null}
          </motion.div>

          <motion.h1
            initial={{ opacity: 0, y: 16 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.5, delay: 0.06, ease: easeOutExpo }}
            className="text-4xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-5xl md:text-6xl"
          >
            {t.hero.titleLine1}
            <br />
            <span className="bg-gradient-to-r from-[#8ab4ff] via-[#5b8df8] to-[#3d72e8] bg-clip-text text-transparent">
              {t.hero.titleLine2}
            </span>
          </motion.h1>

          <motion.p
            initial={{ opacity: 0, y: 14 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.5, delay: 0.12, ease: easeOutExpo }}
            className="mx-auto mt-5 max-w-2xl text-base leading-relaxed text-[var(--ink-secondary)] sm:text-lg"
          >
            {t.hero.subtitle}
          </motion.p>

          <motion.div
            initial={{ opacity: 0, y: 14 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.45, delay: 0.18, ease: easeOutExpo }}
            className="mt-8 flex flex-wrap items-center justify-center gap-3"
          >
            <motion.a
              whileHover={{ y: -1 }}
              whileTap={{ scale: 0.985 }}
              href={downloadHref}
              target={downloadHref.startsWith("http") ? "_blank" : undefined}
              rel="noreferrer"
              className="inline-flex h-10 items-center gap-2 rounded-lg bg-[var(--accent-primary)] px-5 text-sm font-medium text-white shadow-md shadow-[#5b8df8]/20 transition-opacity hover:opacity-95"
            >
              <BrandMark id={currentPlatform.id} className="h-4 w-4 text-white" />
              <span>
                {t.hero.downloadFor} {currentPlatform.name}
              </span>
            </motion.a>

            <Link
              to="/download"
              className="inline-flex h-10 items-center rounded-lg border border-[var(--border-strong)] bg-[color-mix(in_srgb,var(--surface-panel)_90%,transparent)] px-4 text-sm font-medium text-[var(--ink-primary)] backdrop-blur-sm transition-all hover:-translate-y-0.5 hover:border-[var(--accent-primary)]"
            >
              {t.hero.allPlatforms}
            </Link>

            <Link
              to="/providers"
              className="inline-flex h-10 items-center rounded-lg px-3 text-sm font-medium text-[var(--ink-secondary)] transition-colors hover:text-[var(--ink-primary)]"
            >
              {t.hero.exploreProviders}
            </Link>
          </motion.div>

          <motion.div
            initial={{ opacity: 0, y: 12 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.45, delay: 0.24, ease: easeOutExpo }}
            className="mx-auto mt-6 max-w-xl text-left"
          >
            <CopyCommand
              label={t.hero.quickStartLabel}
              command='go run ./apps/cli run --provider demo "Summarize this repository"'
            />
          </motion.div>

          <motion.dl
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            transition={{ duration: 0.5, delay: 0.3 }}
            className="mt-8 grid grid-cols-2 gap-3 border-t border-[var(--border-subtle)] pt-6 font-mono text-xs text-[var(--ink-secondary)] sm:grid-cols-4"
          >
            <div>{t.hero.specs.platforms}</div>
            <div>{t.hero.specs.providers}</div>
            <div>{t.hero.specs.crypto}</div>
            <div>{t.hero.specs.runtime}</div>
          </motion.dl>
        </div>

        <motion.div
          initial={{ opacity: 0, y: 26, scale: 0.985 }}
          animate={{ opacity: 1, y: 0, scale: 1 }}
          transition={{ duration: 0.65, delay: 0.22, ease: easeOutExpo }}
          className="mt-12"
        >
          <InteractiveWorkbench />
        </motion.div>
      </div>
    </section>
  );
}
