import { SHOTS } from "../../data/shots";
import { useSite } from "../layout/SiteContext";
import { Points } from "../ui/Points";
import { Shot, type ShotSource } from "../ui/Shot";

interface FeatureProps {
  title: string;
  text: string;
  points: readonly string[];
  shot: ShotSource;
  alt: string;
  flip?: boolean;
}

function Feature({ title, text, points, shot, alt, flip = false }: FeatureProps) {
  return (
    <div className="grid items-center gap-9 lg:grid-cols-12 lg:gap-14">
      <div className={`lg:col-span-5 ${flip ? "lg:order-2" : ""}`}>
        <h2 className="text-3xl leading-[1.1] font-semibold sm:text-[2.75rem]">{title}</h2>
        <p className="mt-5 text-lg leading-relaxed text-ink-soft">{text}</p>
        <Points items={points} />
      </div>
      <div className="lg:col-span-7">
        <Shot
          source={shot}
          alt={alt}
          sizes="(min-width: 1024px) 700px, 94vw"
          className="rounded-xl shadow-day sm:rounded-2xl"
        />
      </div>
    </div>
  );
}

export function FeatureBands() {
  const { t } = useSite();
  const { crew, review, control, automation } = t.home;
  return (
    <div className="bg-linear-to-b from-white via-pale via-30% to-ice">
      <div className="wrap grid gap-24 py-20 sm:gap-32 sm:py-28">
        <section aria-label={crew.title}>
          <div className="mx-auto max-w-[46rem] text-center">
            <h2 className="text-4xl leading-[1.06] font-semibold sm:text-6xl">{crew.title}</h2>
            <p className="mt-6 text-balance text-lg leading-relaxed text-ink-soft sm:text-xl">{crew.text}</p>
          </div>
          <Shot
            source={SHOTS.crew}
            alt={crew.imageAlt}
            sizes="(min-width: 1248px) 1184px, (min-width: 640px) 94vw, 150vw"
            className="mt-12 max-sm:aspect-square max-sm:object-cover max-sm:object-[38%_50%] rounded-xl shadow-day sm:rounded-2xl"
          />
          <ul className="mt-10 grid gap-x-12 gap-y-6 md:grid-cols-3">
            {crew.points.map((point) => (
              <li key={point} className="border-t-2 border-azure/40 pt-4 leading-relaxed">
                {point}
              </li>
            ))}
          </ul>
        </section>
        <Feature {...review} shot={SHOTS.review} alt={review.imageAlt} />
        <Feature {...control} shot={SHOTS.control} alt={control.imageAlt} flip />
        <Feature {...automation} shot={SHOTS.board} alt={automation.imageAlt} />
      </div>
    </div>
  );
}
