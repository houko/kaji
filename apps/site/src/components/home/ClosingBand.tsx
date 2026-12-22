import { DownloadButton } from "../download/DownloadButton";
import { useSite } from "../layout/SiteContext";
import { Compass } from "../ui/Compass";

export function ClosingBand() {
  const { t } = useSite();
  return (
    <section className="relative overflow-hidden bg-linear-to-b from-night-700 to-night-950 text-white">
      <div className="stars absolute inset-0 opacity-70" />
      <Compass className="compass-turn absolute top-24 left-1/2 -ml-[24rem] w-[48rem] max-w-none text-star/20" />
      <div className="wrap relative py-28 text-center sm:py-36">
        <h2 className="mx-auto max-w-[16em] text-4xl leading-[1.06] font-semibold sm:text-6xl">
          {t.home.closing.title}
        </h2>
        <p className="mx-auto mt-5 max-w-[34rem] text-balance text-lg leading-relaxed text-moon sm:text-xl">
          {t.home.closing.text}
        </p>
        <div className="mt-9">
          <DownloadButton />
        </div>
      </div>
    </section>
  );
}
