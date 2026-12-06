import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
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
import { SpotlightCard } from "../common/SpotlightCard";
import { useSite } from "../layout/SiteContext";

export function DownloadPage() {
  const { t } = useSite();
  const [detected, setDetected] = useState<PlatformId>("macos");

  useEffect(() => {
    setDetected(detectPlatform(window.navigator.userAgent));
  }, []);

  const { data: release } = useQuery({
    queryKey: ["kaji-latest-release"],
    queryFn: fetchLatestRelease,
    staleTime: 1000 * 60 * 15,
  });

  return (
    <div className="mx-auto max-w-6xl px-4 py-12 sm:px-6 md:py-16">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="max-w-2xl">
          <h1 className="text-3xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-4xl">
            {t.downloadPage.title}
          </h1>
          <p className="mt-3 text-sm leading-relaxed text-[var(--ink-secondary)] sm:text-base">
            {t.downloadPage.subtitle}
          </p>
        </div>

        <a
          href={release?.html_url ?? RELEASES_URL}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-3.5 py-2 font-mono text-xs text-[var(--ink-secondary)] transition-colors hover:border-[var(--accent-primary)] hover:text-[var(--ink-primary)]"
        >
          <span className="h-2 w-2 rounded-full bg-[var(--color-dot-success)]" />
          <span>
            {release?.tag_name ? `${t.downloadPage.latestRelease}: ${release.tag_name}` : t.downloadPage.sourceFallback}
          </span>
        </a>
      </div>

      {/* Platform Grid */}
      <div className="mt-10 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {PLATFORM_CARDS.map((card, index) => {
          const isDetected = card.id === detected;
          const href = matchAssetUrl(release, card.assetPattern, card.fallbackHref);
          return (
            <SpotlightCard
              key={card.id}
              delay={index * 0.045}
              className={`rounded-xl border p-5 transition-colors ${
                isDetected
                  ? "border-[var(--accent-primary)] bg-[var(--surface-panel)]"
                  : "border-[var(--border-subtle)] bg-[var(--surface-panel)] hover:border-[var(--border-strong)]"
              }`}
            >
              <div>
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2.5">
                    <BrandMark id={card.id} className="h-5 w-5 text-[var(--ink-primary)]" />
                    <h2 className="text-base font-semibold text-[var(--ink-primary)]">{card.name}</h2>
                  </div>
                  {isDetected ? (
                    <span className="rounded bg-[var(--accent-soft)] px-2 py-0.5 font-mono text-[10px] font-medium text-[var(--accent-primary)]">
                      {t.downloadPage.recommendedBadge}
                    </span>
                  ) : null}
                </div>
                <p className="mt-2 font-mono text-xs text-[var(--ink-muted)]">{card.arch}</p>
                <p className="mt-1 text-xs text-[var(--ink-secondary)]">{card.format}</p>
              </div>

              <div className="mt-5 space-y-2.5">
                <a
                  href={href}
                  target="_blank"
                  rel="noreferrer"
                  className={`flex h-9 w-full items-center justify-center rounded-lg text-xs font-medium transition-colors ${
                    isDetected
                      ? "bg-[var(--accent-primary)] text-white hover:opacity-90"
                      : "border border-[var(--border-strong)] bg-[var(--surface-code)] text-[var(--ink-primary)] hover:border-[var(--accent-primary)]"
                  }`}
                >
                  {t.downloadPage.downloadAction}
                </a>
                <CopyCommand command={card.installHint} />
              </div>
            </SpotlightCard>
          );
        })}
      </div>

      {/* Docker & Source Build */}
      <div className="mt-10 grid grid-cols-1 gap-4 md:grid-cols-2">
        <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-panel)] p-6">
          <div className="flex items-center gap-2">
            <BrandMark id="docker" className="h-5 w-5 text-[var(--accent-primary)]" />
            <h2 className="text-base font-semibold text-[var(--ink-primary)]">{t.downloadPage.dockerSectionTitle}</h2>
          </div>
          <div className="mt-4 space-y-2.5">
            <CopyCommand command="docker build -f docker/Dockerfile -t kaji ." />
            <CopyCommand command="cp docker/docker-compose.example.yml docker-compose.yml && docker compose up -d" />
          </div>
        </div>

        <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-panel)] p-6">
          <h2 className="text-base font-semibold text-[var(--ink-primary)]">{t.downloadPage.sourceSectionTitle}</h2>
          <div className="mt-4 space-y-2.5">
            <CopyCommand label="Run native app" command="go tool nsgo dev apps/kaji" />
            <CopyCommand label="Build standalone CLI + daemon" command="go build -o bin/kaji ./apps/cli" />
          </div>
        </div>
      </div>
    </div>
  );
}
