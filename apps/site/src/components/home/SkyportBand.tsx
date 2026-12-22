import { SHOTS } from "../../data/shots";
import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { ArrowIcon } from "../ui/icons";
import { Shot } from "../ui/Shot";

export function SkyportBand() {
  const { t } = useSite();
  return (
    <section className="bg-night-950 text-white">
      <div className="relative">
        <Shot
          source={SHOTS.gate}
          alt={t.home.skyport.imageAlt}
          sizes="100vw"
          className="aspect-[4/3] object-cover object-[50%_40%] mask-b-from-60% sm:aspect-[2/1]"
        />
        <div className="wrap relative -mt-6 pb-24 sm:-mt-12 sm:pb-32">
          <div className="max-w-[40rem]">
            <h2 className="text-4xl leading-[1.05] font-semibold sm:text-6xl">{t.home.skyport.title}</h2>
            <p className="mt-5 text-lg leading-relaxed text-moon sm:text-xl">{t.home.skyport.text}</p>
            <PageLink page="/skyport" className={`${pill("white")} mt-8`}>
              {t.home.skyport.more}
              <ArrowIcon className="size-[1.125rem]" />
            </PageLink>
          </div>
        </div>
      </div>
    </section>
  );
}
