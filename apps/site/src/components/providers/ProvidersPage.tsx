import {
  columnFilteringFeature,
  createFilteredRowModel,
  globalFilteringFeature,
  tableFeatures,
  useTable,
  type ColumnDef,
} from "@tanstack/react-table";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useMemo } from "react";
import { PROVIDERS, type ProviderEntry, type ProviderTransport } from "../../data/providers";
import { BrandMark } from "../brand/BrandMarks";
import { useSite } from "../layout/SiteContext";

const features = tableFeatures({
  columnFilteringFeature,
  globalFilteringFeature,
  filteredRowModel: createFilteredRowModel(),
});

export function ProvidersPage() {
  const { t } = useSite();
  const search = useSearch({ from: "/providers" });
  const navigate = useNavigate({ from: "/providers" });

  const query = search.q ?? "";
  const transportFilter: "all" | ProviderTransport = search.transport ?? "all";

  const filteredData = useMemo(
    () => (transportFilter === "all" ? PROVIDERS : PROVIDERS.filter((p) => p.transport === transportFilter)),
    [transportFilter],
  );

  const columns = useMemo<ColumnDef<typeof features, ProviderEntry>[]>(
    () => [
      { id: "name", accessorKey: "name", header: () => t.providersPage.colProvider },
      { id: "transport", accessorKey: "transport", header: () => t.providersPage.colTransport },
      { id: "permissions", accessorKey: "permissions", header: () => t.providersPage.colPermissions },
      { id: "mcp", accessorKey: "mcp", header: () => t.providersPage.colMcp },
      { id: "forkRewind", accessorKey: "forkRewind", header: () => t.providersPage.colForkRewind },
      { id: "schedules", accessorKey: "schedules", header: () => t.providersPage.colSchedules },
      { id: "notes", accessorKey: "notes", header: () => t.providersPage.colNotes },
    ],
    [t],
  );

  const table = useTable({
    features,
    columns,
    data: filteredData,
    state: { globalFilter: query },
    getColumnCanGlobalFilter: (col) => col.id === "name",
    globalFilterFn: (row, _columnId, filterValue: string) => {
      const needle = filterValue.trim().toLowerCase();
      if (!needle) return true;
      const item = row.original;
      return (
        item.name.toLowerCase().includes(needle) ||
        item.id.toLowerCase().includes(needle) ||
        item.transport.toLowerCase().includes(needle) ||
        item.notes.toLowerCase().includes(needle)
      );
    },
  });

  const rows = table.getRowModel().rows;

  const filterTabs: { id: "all" | ProviderTransport; label: string }[] = [
    { id: "all", label: t.providersPage.filterAll },
    { id: "native", label: t.providersPage.filterNative },
    { id: "acp", label: t.providersPage.filterAcp },
    { id: "builtin", label: t.providersPage.filterBuiltin },
  ];

  function updateSearch(next: { q?: string; transport?: "all" | ProviderTransport }) {
    void navigate({
      replace: true,
      search: (prev) => ({
        q: next.q !== undefined ? next.q || undefined : prev.q,
        transport:
          next.transport !== undefined ? (next.transport === "all" ? undefined : next.transport) : prev.transport,
      }),
    });
  }

  return (
    <div className="mx-auto max-w-6xl px-4 py-12 sm:px-6 md:py-16">
      <div className="max-w-2xl">
        <h1 className="text-3xl font-semibold tracking-tight text-[var(--ink-primary)] sm:text-4xl">
          {t.providersPage.title}
        </h1>
        <p className="mt-3 text-sm leading-relaxed text-[var(--ink-secondary)] sm:text-base">
          {t.providersPage.subtitle}
        </p>
      </div>

      {/* Filter & Search bar synced to TanStack Router search params */}
      <div className="mt-8 flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-1.5">
          {filterTabs.map((tab) => {
            const active = transportFilter === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => updateSearch({ transport: tab.id })}
                className={`cursor-pointer rounded-md border px-3 py-1.5 text-xs font-medium transition-colors ${
                  active
                    ? "border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]"
                    : "border-[var(--border-subtle)] bg-[var(--surface-panel)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]"
                }`}
              >
                {tab.label}
              </button>
            );
          })}
        </div>

        <div className="flex items-center gap-3">
          <input
            type="search"
            value={query}
            onChange={(e) => updateSearch({ q: e.target.value })}
            placeholder={t.providersPage.searchPlaceholder}
            className="h-9 w-64 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-3 text-xs text-[var(--ink-primary)] outline-none placeholder:text-[var(--ink-muted)] focus:border-[var(--accent-primary)]"
          />
          <span className="font-mono text-xs tabular-nums text-[var(--ink-muted)]">
            {rows.length} {t.providersPage.countLabel}
          </span>
        </div>
      </div>

      {/* TanStack Table v9 Matrix */}
      <div className="mt-5 overflow-x-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--surface-panel)]">
        <table className="w-full border-collapse text-left text-xs">
          <thead>
            <tr className="border-b border-[var(--border-subtle)] bg-[var(--surface-sidebar)] font-mono text-[11px] uppercase tracking-wider text-[var(--ink-muted)]">
              <th className="px-4 py-3 font-medium">{t.providersPage.colProvider}</th>
              <th className="px-4 py-3 font-medium">{t.providersPage.colTransport}</th>
              <th className="px-4 py-3 font-medium">{t.providersPage.colPermissions}</th>
              <th className="px-4 py-3 font-medium">{t.providersPage.colMcp}</th>
              <th className="px-4 py-3 font-medium">{t.providersPage.colForkRewind}</th>
              <th className="px-4 py-3 font-medium">{t.providersPage.colSchedules}</th>
              <th className="px-4 py-3 font-medium">{t.providersPage.colNotes}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-[var(--border-subtle)]">
            {rows.length === 0 ? (
              <tr>
                <td colSpan={7} className="px-4 py-10 text-center text-sm text-[var(--ink-muted)]">
                  {t.providersPage.noMatches}
                </td>
              </tr>
            ) : (
              rows.map((row) => {
                const p = row.original;
                return (
                  <tr key={row.id} className="transition-colors hover:bg-[var(--surface-code)]">
                    <td className="px-4 py-3">
                      <div className="flex items-center gap-2.5">
                        <BrandMark id={p.markId} className="h-5 w-5" />
                        <div>
                          <div className="font-medium text-[var(--ink-primary)]">{p.name}</div>
                          <div className="font-mono text-[10px] text-[var(--ink-muted)]">{p.id}</div>
                        </div>
                      </div>
                    </td>
                    <td className="px-4 py-3">
                      <span className="rounded border border-[var(--border-subtle)] bg-[var(--surface-code)] px-2 py-0.5 font-mono text-[10px] uppercase text-[var(--ink-secondary)]">
                        {p.transport}
                      </span>
                    </td>
                    <td className="px-4 py-3">
                      <span
                        className={`inline-flex items-center gap-1.5 font-mono text-[11px] ${
                          p.permissions === "full" ? "text-[var(--color-dot-success)]" : "text-[var(--ink-secondary)]"
                        }`}
                      >
                        <span
                          className={`h-1.5 w-1.5 rounded-full ${
                            p.permissions === "full" ? "bg-[var(--color-dot-success)]" : "bg-[var(--color-dot-running)]"
                          }`}
                        />
                        {p.permissions === "full" ? t.providersPage.supported : t.providersPage.partial}
                      </span>
                    </td>
                    <td className="px-4 py-3 font-mono text-[11px] text-[var(--color-dot-success)]">
                      {t.providersPage.supported}
                    </td>
                    <td className="px-4 py-3 font-mono text-[11px]">
                      {p.forkRewind ? (
                        <span className="text-[var(--color-dot-success)]">✓</span>
                      ) : (
                        <span className="text-[var(--ink-muted)]">—</span>
                      )}
                    </td>
                    <td className="px-4 py-3 font-mono text-[11px] text-[var(--color-dot-success)]">
                      {p.schedules ? "✓" : "—"}
                    </td>
                    <td className="max-w-xs px-4 py-3 text-[var(--ink-secondary)]">{p.notes}</td>
                  </tr>
                );
              })
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
