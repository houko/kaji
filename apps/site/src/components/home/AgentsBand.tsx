import { BUILT_IN_AGENTS, PLUGIN_AGENTS, PRESET_AGENTS } from "../../data/agents";
import { BrandMark } from "../brand/BrandMarks";
import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { ArrowIcon } from "../ui/icons";

const FEATURED = ["antigravity", "goose", "amp-acp", "grok", "qwen-code", "cline"];

export function AgentsBand() {
  const { t } = useSite();
  const optional = [...PLUGIN_AGENTS, ...PRESET_AGENTS];
  const agents = [...BUILT_IN_AGENTS, ...FEATURED.flatMap((id) => optional.find((agent) => agent.id === id) ?? [])];
  return (
    <section className="bg-white py-20 sm:py-24">
      <div className="wrap grid gap-10 lg:grid-cols-[1fr_1.45fr] lg:items-center lg:gap-16">
        <div>
          <h2 className="text-3xl leading-tight font-semibold sm:text-[2.5rem]">{t.home.agents.title}</h2>
          <p className="mt-4 text-lg leading-relaxed text-ink-soft">{t.home.agents.text}</p>
          <PageLink
            page="/agents"
            className="mt-5 inline-flex min-h-11 items-center gap-2 font-semibold text-royal underline-offset-4 hover:underline"
          >
            {t.home.agents.more}
            <ArrowIcon className="size-[1.125rem]" />
          </PageLink>
        </div>
        <ul className="flex flex-wrap gap-2.5">
          {agents.map((agent) => (
            <li
              key={agent.id}
              className="flex min-h-12 items-center gap-2.5 rounded-full bg-frost pr-5 pl-4 font-medium ring-1 ring-line ring-inset"
            >
              <BrandMark id={agent.mark ?? agent.id} className="size-5" />
              {agent.name}
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}
