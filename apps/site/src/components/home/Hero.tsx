import { SHOTS } from "../../data/shots";
import { DownloadButton } from "../download/DownloadButton";
import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { Compass } from "../ui/Compass";
import { Shot } from "../ui/Shot";

export function Hero() {
  const { t } = useSite();
  return (
    <section className="relative overflow-hidden bg-linear-to-b from-night-950 via-night-700 via-65% to-azure text-white">
      <div className="stars absolute inset-x-0 top-0 h-[38rem] mask-b-from-20%" />
      <div className="clear-of-text absolute inset-x-0 top-0 grid justify-center pt-24">
        <Compass className="compass-turn w-[56rem] max-w-none text-star/25 sm:w-[78rem]" />
      </div>
      <div className="wrap relative pt-16 text-center sm:pt-24">
        <h1 className="mx-auto max-w-[15em] text-[2.75rem] leading-[1.04] font-semibold sm:text-6xl lg:text-7xl">
          {t.home.hero.title}
        </h1>
        <p className="mx-auto mt-6 max-w-[38rem] text-balance text-lg leading-relaxed text-moon sm:text-xl">
          {t.home.hero.lead}
        </p>
        <div className="mt-9 flex flex-wrap items-center justify-center gap-3">
          <DownloadButton />
          <PageLink page="/agents" className={pill("ghost-night")}>
            {t.nav.agents}
          </PageLink>
          <p className="basis-full text-[0.9375rem] text-moon">{t.home.hero.platforms}</p>
        </div>
        <div className="mx-auto mt-14 max-w-[70rem] sm:mt-16">
          <Shot
            source={SHOTS.hero}
            alt={t.home.hero.imageAlt}
            sizes="(min-width: 1184px) 1120px, (min-width: 640px) 94vw, 150vw"
            eager
            className="rounded-t-xl max-sm:aspect-square max-sm:object-cover max-sm:object-[38%_50%] shadow-frame sm:rounded-t-2xl"
          />
        </div>
      </div>
    </section>
  );
}
