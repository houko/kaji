import { useRouteContext } from "@tanstack/react-router";
import type { Messages } from "../../i18n/loader";
import type { Locale, LocaleInfo } from "../../i18n/locale";

const LOCALE_KEY = "kaji-site-locale";

// Browsers that block site data throw on any use of localStorage. The address still carries the language.
export function savedLocale(): string | null {
  try {
    return window.localStorage.getItem(LOCALE_KEY);
  } catch {
    return null;
  }
}

export function saveLocale(code: Locale) {
  try {
    window.localStorage.setItem(LOCALE_KEY, code);
  } catch {
    // Not remembered for the next visit.
  }
}

interface Site {
  locale: LocaleInfo;
  t: Messages;
}

/** The address decides the language, so prerendered pages are already in it. */
export function useSite(): Site {
  return useRouteContext({ from: "__root__" });
}
