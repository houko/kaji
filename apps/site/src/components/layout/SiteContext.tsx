import { useParams } from "@tanstack/react-router";
import { localeFromPrefix, MESSAGES, type Locale, type LocaleInfo, type Messages } from "../../i18n";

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
  const { locale: prefix } = useParams({ strict: false });
  const locale = localeFromPrefix(prefix);
  return { locale, t: MESSAGES[locale.code] };
}
