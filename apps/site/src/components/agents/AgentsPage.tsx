import {
  BUILT_IN_AGENTS,
  PLUGIN_AGENTS,
  PRESET_AGENTS,
  type BuiltInAgent,
  type OptionalAgent,
} from "../../data/agents";
import { BrandMark } from "../brand/BrandMarks";
import { PageHeader } from "../layout/PageHeader";
import { useSite } from "../layout/SiteContext";
import { Command } from "../ui/Command";
import { CheckIcon } from "../ui/icons";

function Mark({ value }: { value: boolean }) {
  const { t } = useSite();
  return value ? (
    <>
      <CheckIcon className="size-5 text-royal" />
      <span className="sr-only">{t.agents.yes}</span>
    </>
  ) : (
    <span className="text-ink-soft">{t.agents.no}</span>
  );
}

function AgentName({ agent }: { agent: BuiltInAgent }) {
  const { t } = useSite();
  return (
    <span className="flex items-center gap-3">
      <BrandMark id={agent.mark} className="size-6" />
      <span className="font-semibold">
        {agent.name}
        {agent.note ? (
          <span className="block text-sm font-normal text-ink-soft">{t.agents.notes[agent.note]}</span>
        ) : null}
      </span>
    </span>
  );
}

function OptionalAgents({ agents }: { agents: OptionalAgent[] }) {
  return (
    <ul className="mt-6 flex flex-wrap gap-2.5">
      {agents.map((agent) => (
        <li
          key={agent.id}
          className="flex min-h-11 items-center gap-2.5 rounded-full bg-white px-4 font-medium ring-1 ring-line ring-inset"
        >
          {agent.mark ? <BrandMark id={agent.mark} className="size-5" /> : null}
          {agent.name}
        </li>
      ))}
    </ul>
  );
}

export function AgentsPage() {
  const { t } = useSite();
  const columns = [
    { key: "approvals", label: t.agents.columns.approvals },
    { key: "kajiTools", label: t.agents.columns.kajiTools },
    { key: "steer", label: t.agents.columns.steer },
    { key: "importSessions", label: t.agents.columns.importSessions },
    { key: "rewind", label: t.agents.columns.rewind },
  ] as const;

  function cell(agent: BuiltInAgent, key: (typeof columns)[number]["key"]) {
    if (key === "approvals") {
      return agent.approvals === "full" ? (
        <Mark value />
      ) : (
        <span className="text-ink-soft">{t.agents.approvalsLimited}</span>
      );
    }
    if (key === "rewind") return agent.rewind === "native" ? t.agents.rewindNative : t.agents.rewindReseeded;
    return <Mark value={agent[key]} />;
  }

  return (
    <>
      <PageHeader title={t.agents.title}>
        <p className="text-lg leading-relaxed text-moon sm:text-xl">{t.agents.lead}</p>
      </PageHeader>

      <section className="bg-white py-16 sm:py-20">
        <div className="wrap">
          <h2 className="text-3xl font-semibold sm:text-4xl">{t.agents.builtIn}</h2>
          <p className="mt-3 text-lg text-ink-soft">{t.agents.builtInText}</p>

          <table className="mt-8 hidden w-full border-collapse text-left lg:table">
            <thead>
              <tr className="border-b-2 border-ink/20 align-bottom text-[0.9375rem]">
                <th scope="col" className="py-3 pr-4 font-semibold">
                  {t.agents.columns.agent}
                </th>
                {columns.map((column) => (
                  <th key={column.key} scope="col" className="max-w-44 px-4 py-3 font-semibold text-balance">
                    {column.label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {BUILT_IN_AGENTS.map((agent) => (
                <tr key={agent.id} className="border-b border-line">
                  <th scope="row" className="py-4 pr-4 text-lg">
                    <AgentName agent={agent} />
                  </th>
                  {columns.map((column) => (
                    <td key={column.key} className="max-w-52 px-4 py-4 leading-snug">
                      {cell(agent, column.key)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>

          <ul className="mt-8 grid gap-4 sm:grid-cols-2 lg:hidden">
            {BUILT_IN_AGENTS.map((agent) => (
              <li key={agent.id} className="rounded-2xl p-5 ring-1 ring-line ring-inset">
                <h3 className="font-sans text-lg tracking-normal">
                  <AgentName agent={agent} />
                </h3>
                <dl className="mt-3">
                  {columns.map((column) => (
                    <div
                      key={column.key}
                      className="grid grid-cols-2 items-center gap-4 border-t border-line py-2.5 leading-snug"
                    >
                      <dt className="text-ink-soft">{column.label}</dt>
                      <dd>{cell(agent, column.key)}</dd>
                    </div>
                  ))}
                </dl>
              </li>
            ))}
          </ul>
        </div>
      </section>

      <section className="bg-ice py-16 sm:py-20">
        <div className="wrap grid gap-14">
          <div>
            <h2 className="text-3xl font-semibold">{t.agents.plugins}</h2>
            <p className="mt-3 text-lg text-ink-soft">{t.agents.pluginsText}</p>
            <OptionalAgents agents={PLUGIN_AGENTS} />
          </div>
          <div>
            <h2 className="text-3xl font-semibold">{t.agents.presets}</h2>
            <p className="mt-3 text-lg text-ink-soft">{t.agents.presetsText}</p>
            <OptionalAgents agents={PRESET_AGENTS} />
            <Command command="kaji provider acp add grok" className="mt-6 max-w-lg" />
          </div>
          <div className="max-w-2xl">
            <h2 className="text-3xl font-semibold">{t.agents.custom}</h2>
            <p className="mt-3 text-lg text-ink-soft">{t.agents.customText}</p>
          </div>
        </div>
      </section>
    </>
  );
}
