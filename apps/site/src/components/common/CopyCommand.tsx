import { useState } from "react";
import { useSite } from "../layout/SiteContext";

interface CopyCommandProps {
  command: string;
  label?: string;
  className?: string;
}

export function CopyCommand({ command, label, className = "" }: CopyCommandProps) {
  const { t } = useSite();
  const [copied, setCopied] = useState(false);

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(command);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard may be unavailable in restricted contexts.
    }
  }

  return (
    <div
      className={`flex flex-col gap-1.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-code)] px-3.5 py-2.5 ${className}`}
    >
      {label ? <span className="text-[11px] font-medium text-[var(--ink-muted)]">{label}</span> : null}
      <div className="flex items-center justify-between gap-3">
        <code className="overflow-x-auto whitespace-nowrap font-mono text-xs text-[var(--ink-primary)]">
          <span className="mr-2 select-none text-[var(--ink-muted)]">$</span>
          {command}
        </code>
        <button
          type="button"
          onClick={handleCopy}
          className="shrink-0 cursor-pointer rounded border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-2 py-0.5 font-mono text-[11px] text-[var(--ink-secondary)] transition-colors hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]"
        >
          {copied ? t.common.copied : t.common.copy}
        </button>
      </div>
    </div>
  );
}
