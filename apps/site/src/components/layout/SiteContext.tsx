import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { MESSAGES, type Locale, type Messages } from "../../data/i18n";

export type ThemeMode = "dark" | "light";

interface SiteContextValue {
  locale: Locale;
  setLocale: (locale: Locale) => void;
  t: Messages;
  theme: ThemeMode;
  toggleTheme: () => void;
}

const SiteContext = createContext<SiteContextValue | null>(null);

const LOCALE_KEY = "kaji-site-locale";
const THEME_KEY = "kaji-site-theme";

function detectInitialLocale(): Locale {
  if (typeof window === "undefined") return "en";
  const saved = window.localStorage.getItem(LOCALE_KEY);
  if (saved === "en" || saved === "zh-Hans" || saved === "ja") return saved;
  const lang = window.navigator.language.toLowerCase();
  if (lang.startsWith("zh")) return "zh-Hans";
  if (lang.startsWith("ja")) return "ja";
  return "en";
}

function detectInitialTheme(): ThemeMode {
  if (typeof window === "undefined") return "dark";
  const saved = window.localStorage.getItem(THEME_KEY);
  if (saved === "dark" || saved === "light") return saved;
  return "dark";
}

export function SiteProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>("en");
  const [theme, setTheme] = useState<ThemeMode>("dark");

  useEffect(() => {
    const initialLocale = detectInitialLocale();
    const initialTheme = detectInitialTheme();
    setLocaleState(initialLocale);
    setTheme(initialTheme);
  }, []);

  useEffect(() => {
    document.documentElement.lang = locale;
    window.localStorage.setItem(LOCALE_KEY, locale);
  }, [locale]);

  useEffect(() => {
    document.documentElement.classList.toggle("dark", theme === "dark");
    window.localStorage.setItem(THEME_KEY, theme);
  }, [theme]);

  const value: SiteContextValue = {
    locale,
    setLocale: setLocaleState,
    t: MESSAGES[locale],
    theme,
    toggleTheme: () => setTheme((prev) => (prev === "dark" ? "light" : "dark")),
  };

  return <SiteContext.Provider value={value}>{children}</SiteContext.Provider>;
}

export function useSite(): SiteContextValue {
  const ctx = useContext(SiteContext);
  if (!ctx) {
    throw new Error("useSite must be used inside SiteProvider");
  }
  return ctx;
}
