import { useSite } from "../layout/SiteContext";

export function HostsBand() {
  const { t } = useSite();
  return (
    <section className="bg-ice py-20 sm:py-28">
      <div className="wrap grid gap-12 lg:grid-cols-[1fr_1.4fr] lg:gap-20">
        <div>
          <h2 className="text-3xl leading-[1.1] font-semibold sm:text-[2.75rem]">{t.home.hosts.title}</h2>
          <p className="mt-5 text-lg leading-relaxed text-ink-soft">{t.home.hosts.text}</p>
        </div>
        <dl className="grid gap-x-12 sm:grid-cols-2">
          {t.home.hosts.items.map((item) => (
            <div key={item.title} className="border-t border-ink/15 py-6 sm:last:odd:col-span-2">
              <dt className="font-display text-xl font-semibold">{item.title}</dt>
              <dd className="mt-2 leading-relaxed text-ink-soft">{item.text}</dd>
            </div>
          ))}
        </dl>
      </div>
    </section>
  );
}
