import { SHOTS } from "../../data/shots";
import { DownloadButton } from "../download/DownloadButton";
import { useSite } from "../layout/SiteContext";
import { Compass } from "../ui/Compass";
import { Shot, type ShotSource } from "../ui/Shot";

function Place({
  title,
  text,
  shot,
  className = "",
}: {
  title: string;
  text: string;
  shot: ShotSource;
  className?: string;
}) {
  return (
    <figure className={className}>
      <Shot
        source={shot}
        alt=""
        sizes="(min-width: 1024px) 760px, 94vw"
        className="rounded-xl shadow-frame sm:rounded-2xl"
      />
      <figcaption className="mt-4">
        <h3 className="text-xl font-semibold">{title}</h3>
        <p className="mt-1 text-moon">{text}</p>
      </figcaption>
    </figure>
  );
}

export function SkyportPage() {
  const { t } = useSite();
  const { places, steps } = t.skyport;
  return (
    <>
      <section className="bg-night-950 text-white">
        <div className="wrap pt-16 pb-12 text-center sm:pt-24">
          <h1 className="mx-auto max-w-[14em] text-[2.75rem] leading-[1.04] font-semibold sm:text-7xl">
            {t.skyport.title}
          </h1>
          <p className="mx-auto mt-6 max-w-[38rem] text-balance text-lg leading-relaxed text-moon sm:text-xl">
            {t.skyport.lead}
          </p>
        </div>
        <Shot
          source={SHOTS.gate}
          alt={t.skyport.gateAlt}
          sizes="100vw"
          eager
          className="mx-auto max-w-[96rem] 2xl:rounded-t-3xl"
        />
      </section>

      <section className="bg-linear-to-b from-pale to-white py-20 sm:py-28">
        <div className="wrap">
          <h2 className="text-4xl leading-[1.06] font-semibold sm:text-5xl">{steps.title}</h2>
          <ol className="mt-12 grid gap-x-12 gap-y-10 md:grid-cols-3">
            {steps.items.map((step, index) => (
              <li key={step.title}>
                <span className="font-display text-5xl font-medium text-azure" aria-hidden="true">
                  {index + 1}
                </span>
                <h3 className="mt-3 text-2xl font-semibold">{step.title}</h3>
                <p className="mt-3 leading-relaxed text-ink-soft">{step.text}</p>
              </li>
            ))}
          </ol>
          <p className="mt-14 max-w-[46rem] rounded-2xl bg-white p-6 leading-relaxed ring-1 ring-line">
            {t.skyport.demo}
          </p>
        </div>
      </section>

      <section className="relative overflow-hidden bg-linear-to-b from-night-700 to-night-950 py-20 text-white sm:py-28">
        <div className="stars absolute inset-0 opacity-60" />
        <Compass className="compass-turn absolute -top-52 -right-64 w-[52rem] max-w-none text-star/15" />
        <div className="wrap relative">
          <h2 className="text-4xl leading-[1.06] font-semibold sm:text-5xl">{places.title}</h2>
          <div className="mt-12 grid gap-10 lg:grid-cols-2">
            <Place
              title={places.waterfront}
              text={places.waterfrontText}
              shot={SHOTS.waterfront}
              className="lg:col-span-2"
            />
            <Place title={places.guild} text={places.guildText} shot={SHOTS.guild} />
            <Place title={places.atlas} text={places.atlasText} shot={SHOTS.atlas} />
          </div>
          <div className="mt-20 text-center">
            <DownloadButton />
            <p className="mx-auto mt-6 max-w-[34rem] text-moon">{t.skyport.skip}</p>
            <a
              href="/models/"
              className="mt-3 inline-flex min-h-11 items-center font-semibold underline underline-offset-4"
            >
              {t.skyport.models}
            </a>
          </div>
        </div>
      </section>
    </>
  );
}
