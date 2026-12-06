import {
  columnFilteringFeature,
  createFilteredRowModel,
  globalFilteringFeature,
  tableFeatures,
  useTable,
  type ColumnDef,
} from "@tanstack/react-table";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useMemo, useRef } from "react";
import { CLI_COMMANDS, CLI_GROUPS, type CliCommandEntry, type CliGroup } from "../../data/cli";
import { BrandMark } from "../brand/BrandMarks";
import { CopyCommand } from "../common/CopyCommand";
import { useSite } from "../layout/SiteContext";

const features = tableFeatures({
  columnFilteringFeature,
  globalFilteringFeature,
  filteredRowModel: createFilteredRowModel(),
});

export function CliPage() {
  const { t } = useSite();
  const search = useSearch({ from: "/cli" });
  const navigate = useNavigate({ from: "/cli" });

  const query = search.q ?? "";
  const activeGroup: "all" | CliGroup = search.group ?? "all";

  const groupFiltered = useMemo(
    () => (activeGroup === "all" ? CLI_COMMANDS : CLI_COMMANDS.filter((c) => c.group === activeGroup)),
    [activeGroup],
  );

  const columns = useMemo<ColumnDef<typeof features, CliCommandEntry>[]>(
    () => [
      { id: "command", accessorKey: "command", header: () => t.cliPage.colCommand },
      { id: "group", accessorKey: "group", header: () => t.cliPage.colGroup },
      { id: "description", accessorKey: "description", header: () => t.cliPage.colDescription },
      { id: "example", accessorKey: "example", header: () => t.cliPage.colExample },
    ],
    [t],
  );

  const table = useTable({
    features,
    columns,
    data: groupFiltered,
    state: { globalFilter: query },
    getColumnCanGlobalFilter: (col) => col.id === "command",
    globalFilterFn: (row, _columnId, filterValue: string) => {
      const needle = filterValue.trim().toLowerCase();
      if (!needle) return true;
      const item = row.original;
      return (
        item.command.toLowerCase().includes(needle) ||
        item.group.toLowerCase().includes(needle) ||
        item.description.toLowerCase().includes(needle) ||
        item.example.toLowerCase().includes(needle)
      );
    },
  });

  const rows = table.getRowModel().rows;
  const scrollContainerRef = useRef<HTMLDivElement>(null);

  const rowVirtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollContainerRef.current,
    estimateSize: () => 86,
    overscan: 6,
  });

  function updateSearch(next: { q?: string; group?: "all" | CliGroup }) {
    void navigate({
      replace: true,
      search: (prev) => ({
        q: next.q !== undefined ? next.q || undefined : prev.q,
        group: next.group !== undefined ? (next.group === "all" ? undefined : next.group) : prev.group,
      }),
    });
  }

  return (
    <div className="mx-auto max-w-6xl px-4 py-12 sm:px-6 md:py-16">
      <div className="max-w-2xl">
        <h1 className="text-3xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-4xl">
          {t.cliPage.title}
        </h1>
        <p className="mt-3 text-sm leading-relaxed text-[var(--ink-secondary)] sm:text-base">{t.cliPage.subtitle}</p>
      </div>

      {/* Filters + Search */}
      <div className="mt-8 flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={() => updateSearch({ group: "all" })}
            className={`cursor-pointer rounded-md border px-3 py-1.5 text-xs font-medium transition-colors ${
              activeGroup === "all"
                ? "border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]"
                : "border-[var(--border-subtle)] bg-[var(--surface-panel)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)]"
            }`}
          >
            {t.cliPage.allGroups}
          </button>
          {CLI_GROUPS.map((group) => {
            const active = activeGroup === group;
            return (
              <button
                key={group}
                type="button"
                onClick={() => updateSearch({ group })}
                className={`cursor-pointer rounded-md border px-3 py-1.5 text-xs font-medium transition-colors ${
                  active
                    ? "border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]"
                    : "border-[var(--border-subtle)] bg-[var(--surface-panel)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)]"
                }`}
              >
                {group}
              </button>
            );
          })}
        </div>

        <div className="flex items-center gap-3">
          <input
            type="search"
            value={query}
            onChange={(e) => updateSearch({ q: e.target.value })}
            placeholder={t.cliPage.searchPlaceholder}
            className="h-9 w-64 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-3 text-xs text-[var(--ink-primary)] outline-none placeholder:text-[var(--ink-muted)] focus:border-[var(--accent-primary)]"
          />
          <span className="font-mono text-xs tabular-nums text-[var(--ink-muted)]">
            {rows.length} {t.cliPage.commandCount}
          </span>
        </div>
      </div>

      {/* Virtualized Command Reference (@tanstack/react-virtual + @tanstack/react-table) */}
      <div
        ref={scrollContainerRef}
        className="mt-5 h-[520px] overflow-y-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-panel)]"
      >
        <div style={{ height: `${rowVirtualizer.getTotalSize()}px`, position: "relative" }}>
          {rowVirtualizer.getVirtualItems().map((virtualRow) => {
            const row = rows[virtualRow.index];
            if (!row) return null;
            const item = row.original;
            return (
              <div
                key={row.id}
                style={{
                  position: "absolute",
                  top: 0,
                  left: 0,
                  width: "100%",
                  transform: `translateY(${virtualRow.start}px)`,
                }}
                className="border-b border-[var(--border-subtle)] px-4 py-3.5 transition-colors hover:bg-[var(--surface-code)]"
              >
                <div className="flex flex-col gap-2 md:flex-row md:items-center md:justify-between">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <code className="font-mono text-xs font-semibold text-[var(--accent-primary)]">
                        {item.command}
                      </code>
                      <span className="rounded border border-[var(--border-subtle)] bg-[var(--surface-code)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--ink-muted)]">
                        {item.group}
                      </span>
                    </div>
                    <p className="mt-1 text-xs text-[var(--ink-secondary)]">{item.description}</p>
                  </div>
                  <div className="shrink-0 md:max-w-md">
                    <CopyCommand command={item.example} />
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Docker Self-Host Panel */}
      <section className="mt-12 rounded-xl border border-[var(--border-strong)] bg-[var(--surface-panel)] p-6">
        <div className="flex items-center gap-2.5">
          <BrandMark id="docker" className="h-5 w-5 text-[var(--accent-primary)]" />
          <h2 className="text-lg font-semibold text-[var(--ink-primary)]">{t.cliPage.dockerTitle}</h2>
        </div>
        <p className="mt-1.5 text-sm text-[var(--ink-secondary)]">{t.cliPage.dockerSubtitle}</p>
        <div className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-2">
          <CopyCommand
            label="Build daemon + embedded Web UI image"
            command="docker build -f docker/Dockerfile -t kaji ."
          />
          <CopyCommand
            label="Start with password protection"
            command='docker run -d -p 6767:6767 -e KAJI_PASSWORD="change-me" kaji'
          />
        </div>
      </section>
    </div>
  );
}
