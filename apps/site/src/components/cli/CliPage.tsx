import { useDeferredValue, useId, useMemo, useRef, useState } from "react";
import { CLI_GROUPS } from "../../data/cli";
import { PageHeader } from "../layout/PageHeader";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { Command } from "../ui/Command";
import { SearchIcon } from "../ui/icons";

export function CliPage() {
  const { t } = useSite();
  const [query, setQuery] = useState("");
  const deferredQuery = useDeferredValue(query);
  const searchId = useId();
  const input = useRef<HTMLInputElement>(null);

  const indexedGroups = useMemo(
    () =>
      CLI_GROUPS.map((group) => {
        const groupLabel = t.cli.groups[group.id];
        return {
          ...group,
          commands: group.commands.map((item) => ({
            item,
            searchable: `${item.command} ${t.cli.commands[item.id]} ${groupLabel}`.toLowerCase(),
          })),
        };
      }),
    [t],
  );

  const { groups, count } = useMemo(() => {
    const words = deferredQuery.toLowerCase().split(/\s+/).filter(Boolean);
    if (words.length === 0) {
      const total = CLI_GROUPS.reduce((sum, group) => sum + group.commands.length, 0);
      return { groups: CLI_GROUPS, count: total };
    }
    const filtered: typeof CLI_GROUPS = [];
    let total = 0;
    for (const group of indexedGroups) {
      const commands = group.commands
        .filter((entry) => words.every((word) => entry.searchable.includes(word)))
        .map((entry) => entry.item);
      if (commands.length > 0) {
        filtered.push({ id: group.id, commands });
        total += commands.length;
      }
    }
    return { groups: filtered, count: total };
  }, [indexedGroups, deferredQuery]);

  return (
    <>
      <PageHeader title={t.cli.title}>
        <p className="text-lg leading-relaxed text-moon sm:text-xl">{t.cli.lead}</p>
      </PageHeader>

      <div className="bg-white">
        <div className="wrap grid gap-x-16 pb-24 lg:grid-cols-[13rem_minmax(0,1fr)]">
          <nav aria-label={t.cli.contents} className="hidden pt-16 lg:block">
            <ul className="sticky top-24 grid gap-0.5">
              {groups.map((group) => (
                <li key={group.id}>
                  <a
                    href={`#${group.id}`}
                    className="flex min-h-10 items-center rounded-full px-4 font-medium text-ink-soft hover:bg-ice hover:text-ink"
                  >
                    {t.cli.groups[group.id]}
                  </a>
                </li>
              ))}
            </ul>
          </nav>

          <div className="min-w-0">
            <div className="relative -mt-8 flex items-center rounded-2xl bg-white shadow-day focus-within:outline-3 focus-within:outline-azure">
              <label htmlFor={searchId} className="pl-5 text-ink-soft">
                <SearchIcon />
                <span className="sr-only">{t.cli.search}</span>
              </label>
              <input
                ref={input}
                id={searchId}
                type="search"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder={t.cli.search}
                autoComplete="off"
                className="h-16 min-w-0 flex-1 bg-transparent px-4 text-lg outline-none placeholder:text-ink-soft"
              />
              <p role="status" className="sr-only text-ink-soft tabular-nums sm:not-sr-only sm:pr-5">
                {t.cli.results.replace("{count}", String(count))}
              </p>
            </div>
            <p className="mt-8 max-w-[44rem] leading-relaxed text-ink-soft">{t.cli.help}</p>

            {groups.length === 0 ? (
              <div className="py-20 text-center">
                <p className="text-lg">{t.cli.noResults.replace("{query}", query.trim())}</p>
                <button
                  type="button"
                  onClick={() => {
                    setQuery("");
                    input.current?.focus();
                  }}
                  className={`${pill("ghost-day", "md")} mt-5`}
                >
                  {t.cli.clear}
                </button>
              </div>
            ) : null}

            {groups.map((group) => (
              <section key={group.id} id={group.id} aria-labelledby={`${group.id}-title`} className="mt-14">
                <h2 id={`${group.id}-title`} className="mb-2 text-2xl font-semibold sm:text-3xl">
                  {t.cli.groups[group.id]}
                </h2>
                <ul>
                  {group.commands.map((item) => (
                    <li
                      key={item.id}
                      className="grid items-center gap-x-8 gap-y-3 border-t border-line py-5 md:grid-cols-[minmax(0,1fr)_minmax(0,1.35fr)]"
                    >
                      <div>
                        <h3 className="font-mono text-base font-semibold tracking-normal">{item.command}</h3>
                        <p className="mt-1 leading-snug text-ink-soft">{t.cli.commands[item.id]}</p>
                      </div>
                      <Command command={item.example} />
                    </li>
                  ))}
                </ul>
              </section>
            ))}
          </div>
        </div>
      </div>
    </>
  );
}
