import githubSvg from "@yldm-ai/ai-logo-static-svg/icons/github.svg?raw";
import { useRef, useState } from "react";
import { GITHUB_URL } from "../../data/releases";
import type { PagePath } from "../../i18n";
import { KajiMark } from "../brand/KajiMark";
import { pill } from "../ui/Button";
import { CloseIcon, MenuIcon } from "../ui/icons";
import { LanguageMenu } from "./LanguageMenu";
import { PageLink } from "./PageLink";
import { useSite } from "./SiteContext";

export function Navbar() {
  const { t } = useSite();
  const [open, setOpen] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);
  function close() {
    setOpen(false);
    toggle.current?.focus();
  }
  const links: { page: PagePath; label: string }[] = [
    { page: "/agents", label: t.nav.agents },
    { page: "/skyport", label: t.nav.skyport },
    { page: "/cli", label: t.nav.cli },
  ];
  const linkClass =
    "flex min-h-10 items-center rounded-full px-4 font-medium text-moon transition-colors hover:bg-white/10 hover:text-white aria-[current=page]:text-white aria-[current=page]:bg-white/10";

  return (
    <header
      className="sticky top-0 z-30 bg-night-950 text-white"
      onKeyDown={(event) => {
        if (event.key === "Escape" && open && !(event.target as Element).closest("details")) close();
      }}
    >
      <a
        href="#content"
        className="sr-only focus:not-sr-only focus:absolute focus:top-3 focus:left-3 focus:z-40 focus:rounded-full focus:bg-white focus:px-4 focus:py-2 focus:text-ink"
      >
        {t.nav.skip}
      </a>
      <nav aria-label={t.nav.main} className="wrap flex h-16 items-center gap-2">
        <PageLink
          page="/"
          onClick={() => setOpen(false)}
          className="mr-3 flex min-h-10 items-center gap-2 font-display text-xl font-semibold tracking-tight"
        >
          <KajiMark className="h-7 w-7" />
          Kaji
        </PageLink>
        <div className="hidden items-center md:flex">
          {links.map((link) => (
            <PageLink key={link.page} page={link.page} className={linkClass}>
              {link.label}
            </PageLink>
          ))}
        </div>
        <div className="ml-auto flex items-center gap-1">
          <LanguageMenu />
          <a
            href={GITHUB_URL}
            aria-label="GitHub"
            className="hidden size-10 place-items-center rounded-full text-moon transition-colors hover:bg-white/10 hover:text-white sm:grid"
          >
            <span
              className="brand-svg block shrink-0 size-5"
              aria-hidden="true"
              dangerouslySetInnerHTML={{ __html: githubSvg }}
            />
          </a>
          <div className="ml-1 hidden sm:block">
            <PageLink page="/download" className={pill("white", "md")}>
              {t.nav.download}
            </PageLink>
          </div>
          <button
            ref={toggle}
            type="button"
            aria-expanded={open}
            aria-controls="mobile-nav"
            aria-label={open ? t.nav.close : t.nav.menu}
            onClick={() => setOpen((value) => !value)}
            className="grid size-11 cursor-pointer place-items-center rounded-full hover:bg-white/10 md:hidden"
          >
            {open ? <CloseIcon /> : <MenuIcon />}
          </button>
        </div>
      </nav>
      <div
        id="mobile-nav"
        hidden={!open}
        className="max-h-[calc(100dvh-4rem)] overflow-y-auto overscroll-contain border-t border-white/10 md:hidden"
      >
        <div className="wrap flex flex-col gap-1 py-3">
          {[...links, { page: "/download" as const, label: t.nav.download }].map((link) => (
            <PageLink key={link.page} page={link.page} onClick={close} className={`${linkClass} min-h-12 text-lg`}>
              {link.label}
            </PageLink>
          ))}
          <a href={GITHUB_URL} className={`${linkClass} min-h-12 text-lg`}>
            GitHub
          </a>
        </div>
      </div>
    </header>
  );
}
