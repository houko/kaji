import { AnimatePresence, motion } from "motion/react";
import { useEffect, useRef, useState } from "react";
import { LOCALES } from "../../data/i18n";
import { useSite } from "./SiteContext";

export function LanguageDropdown() {
  const { locale, setLocale } = useSite();
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);

  const current = LOCALES.find((item) => item.code === locale) ?? LOCALES[0]!;

  useEffect(() => {
    if (!open) return;

    function handlePointerDown(event: MouseEvent) {
      if (containerRef.current && !containerRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    }

    function handleKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        setOpen(false);
      }
    }

    document.addEventListener("mousedown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("mousedown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, [open]);

  return (
    <div ref={containerRef} className="relative">
      <button
        type="button"
        onClick={() => setOpen((prev) => !prev)}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={`Language: ${current.label}`}
        className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--surface-panel)] px-2.5 text-xs font-medium text-[var(--ink-secondary)] transition-colors hover:border-[var(--border-strong)] hover:text-[var(--ink-primary)]"
      >
        <svg className="h-3.5 w-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
          <circle cx="12" cy="12" r="9.5" />
          <path d="M2.5 12h19" />
          <path d="M12 2.5a14.5 14.5 0 0 1 0 19 14.5 14.5 0 0 1 0-19Z" />
        </svg>
        <span className="hidden sm:inline">{current.fullNativeLabel}</span>
        <span className="sm:hidden">{current.nativeLabel}</span>
        <svg
          className={`h-3 w-3 shrink-0 text-[var(--ink-muted)] transition-transform duration-200 ${open ? "rotate-180" : ""}`}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
        >
          <path d="m6 9 6 6 6-6" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </button>

      <AnimatePresence>
        {open ? (
          <motion.ul
            initial={{ opacity: 0, y: -6, scale: 0.96 }}
            animate={{ opacity: 1, y: 0, scale: 1 }}
            exit={{ opacity: 0, y: -4, scale: 0.97 }}
            transition={{ duration: 0.16, ease: [0.22, 1, 0.36, 1] }}
            role="listbox"
            aria-label="Select language"
            className="absolute right-0 mt-1.5 min-w-[144px] origin-top-right overflow-hidden rounded-lg border border-[var(--border-strong)] bg-[var(--surface-elevated)] p-1 shadow-lg shadow-black/25 backdrop-blur-md"
          >
            {LOCALES.map((item) => {
              const selected = item.code === locale;
              return (
                <li key={item.code} role="option" aria-selected={selected}>
                  <button
                    type="button"
                    onClick={() => {
                      setLocale(item.code);
                      setOpen(false);
                    }}
                    className={`flex w-full cursor-pointer items-center justify-between gap-3 rounded-md px-2.5 py-1.5 text-left text-xs transition-colors ${
                      selected
                        ? "bg-[var(--accent-soft)] font-medium text-[var(--accent-primary)]"
                        : "text-[var(--ink-secondary)] hover:bg-[var(--surface-code)] hover:text-[var(--ink-primary)]"
                    }`}
                  >
                    <span>{item.fullNativeLabel}</span>
                    {selected ? (
                      <svg
                        className="h-3.5 w-3.5 shrink-0"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="2.2"
                      >
                        <path d="m5 12 4.5 4.5L19 7" strokeLinecap="round" strokeLinejoin="round" />
                      </svg>
                    ) : null}
                  </button>
                </li>
              );
            })}
          </motion.ul>
        ) : null}
      </AnimatePresence>
    </div>
  );
}
