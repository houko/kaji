import { Compass } from "../ui/Compass";
import { pill } from "../ui/Button";
import { PageLink } from "./PageLink";
import { useSite } from "./SiteContext";

export function NotFoundPage() {
  const { t } = useSite();
  return (
    <>
      {/* Any address can end up here, so no route could supply these. */}
      <title>{`${t.notFound.title} | Kaji`}</title>
      <meta name="robots" content="noindex" />
      <section className="relative grid min-h-[70dvh] place-items-center overflow-hidden bg-night-950 px-5 text-center text-white">
        <div className="stars absolute inset-0 opacity-60" />
        <Compass className="compass-turn absolute w-[44rem] max-w-none text-star/15" />
        <div className="relative">
          <h1 className="text-4xl font-semibold sm:text-6xl">{t.notFound.title}</h1>
          <PageLink page="/" className={`${pill("white")} mt-8`}>
            {t.notFound.home}
          </PageLink>
        </div>
      </section>
    </>
  );
}
