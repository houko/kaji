import { memo, useEffect, useRef, useState } from "react";
import { useSite } from "../layout/SiteContext";
import { CheckIcon, CopyIcon } from "./icons";

interface CommandProps {
  command: string;
  className?: string;
}

export const Command = memo(function Command({ command, className = "" }: CommandProps) {
  const { t } = useSite();
  const [copied, setCopied] = useState(false);
  const timer = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
    } catch {
      return; // Without clipboard access the text can still be selected.
    }
    setCopied(true);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setCopied(false), 1800);
  }

  return (
    <div
      className={`flex min-w-0 items-center gap-2 rounded-2xl py-1 pr-1 pl-4 bg-frost ring-1 ring-line ring-inset ${className}`}
    >
      <code
        tabIndex={0}
        className="min-w-0 flex-1 overflow-x-auto py-2 font-mono text-[0.8125rem] whitespace-nowrap [scrollbar-width:none]"
      >
        {command}
      </code>
      <button
        type="button"
        onClick={copy}
        aria-label={copied ? t.common.copied : t.common.copy}
        title={copied ? t.common.copied : t.common.copy}
        className="grid size-10 shrink-0 cursor-pointer place-items-center rounded-xl transition-colors hover:bg-pale"
      >
        {copied ? <CheckIcon className="size-4" /> : <CopyIcon className="size-4" />}
      </button>
      <span className="sr-only" role="status">
        {copied ? t.common.copied : ""}
      </span>
    </div>
  );
});
