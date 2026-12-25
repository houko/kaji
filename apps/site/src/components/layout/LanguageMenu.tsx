import { Link, useMatches } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { LOCALES, localizedPath, PAGES, type PagePath } from "../../i18n/locale";
import { CheckIcon, GlobeIcon } from "../ui/icons";
import { saveLocale, useSite } from "./SiteContext";

/** The page being read, without its language segment. */
function useCurrentPage(): PagePath {
  const { locale } = useSite();
  const path = useMatches({ select: (matches) => matches.at(-1)?.pathname ?? "/" }).replace(/(.)\/$/, "$1");
  return PAGES.find((page) => localizedPath(page, locale.prefix) === path) ?? "/";
}

export function LanguageMenu() {
  const { locale, t } = useSite();
  const page = useCurrentPage();
  const menu = useRef<HTMLDetailsElement>(null);
  const [open, setOpen] = useState(false);

  useEffect(() => {
    if (!open) return;
    function close(event: MouseEvent | KeyboardEvent) {
      const el = menu.current;
      if (!el?.open) return;
      if (event instanceof KeyboardEvent) {
        if (event.key !== "Escape") return;
        el.open = false;
        el.querySelector("summary")?.focus();
      } else if (!el.contains(event.target as Node)) {
        el.open = false;
      }
    }
    document.addEventListener("click", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("click", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);

  return (
    <details
      ref={menu}
      className="relative"
      onToggle={(event) => setOpen(event.currentTarget.open)}
      onBlur={(event) => {
        if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false;
      }}
    >
      <summary
        aria-label={`${t.nav.language}: ${locale.name}`}
        className="flex min-h-10 cursor-pointer list-none items-center gap-2 rounded-full px-3 text-[0.9375rem] font-medium text-moon transition-colors hover:bg-white/10 hover:text-white [&::-webkit-details-marker]:hidden"
      >
        <GlobeIcon className="size-[1.125rem]" />
        <span className="hidden sm:inline">{locale.name}</span>
      </summary>
      <ul className="absolute right-0 z-20 mt-2 w-44 rounded-2xl bg-white p-1.5 text-ink shadow-day">
        {LOCALES.map((item) => (
          <li key={item.code}>
            <Link
              to={localizedPath(page, item.prefix)}
              lang={item.code}
              aria-current={item.code === locale.code ? "true" : undefined}
              onClick={() => {
                saveLocale(item.code);
                if (!menu.current) return;
                menu.current.open = false;
                menu.current.querySelector("summary")?.focus();
              }}
              className="flex min-h-10 items-center justify-between rounded-xl px-3 text-[0.9375rem] font-medium hover:bg-ice"
            >
              {item.name}
              {item.code === locale.code ? <CheckIcon className="size-4 text-royal" /> : null}
            </Link>
          </li>
        ))}
      </ul>
    </details>
  );
}
