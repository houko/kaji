export type Locale = "en" | "zh-Hans" | "ja";

/** The URL segment of each language. English is served without one. */
export type LocalePrefix = "zh" | "ja" | undefined;

export interface LocaleInfo {
  code: Locale;
  prefix: LocalePrefix;
  name: string;
  /** Open Graph's name for the language. */
  og: string;
}

export const LOCALES: LocaleInfo[] = [
  { code: "en", prefix: undefined, name: "English", og: "en_US" },
  { code: "zh-Hans", prefix: "zh", name: "简体中文", og: "zh_CN" },
  { code: "ja", prefix: "ja", name: "日本語", og: "ja_JP" },
];

export const PAGES = ["/", "/agents", "/skyport", "/cli", "/download"] as const;
export type PagePath = (typeof PAGES)[number];

export function isLocalePrefix(value: string | undefined): value is LocalePrefix {
  return LOCALES.some((locale) => locale.prefix === value);
}

export function localeFromPrefix(value: string | undefined): LocaleInfo {
  return LOCALES.find((locale) => locale.prefix === value) ?? LOCALES[0]!;
}

export function localizedPath(page: PagePath, prefix: LocalePrefix): string {
  if (!prefix) return page;
  return page === "/" ? `/${prefix}` : `/${prefix}${page}`;
}

/** Picks the language for a visitor who opened an address without one. Returns undefined when English is already right. */
export function preferredPrefix(saved: string | null, languages: readonly string[]): LocalePrefix {
  const known = LOCALES.find((locale) => locale.code === saved);
  if (known) return known.prefix;
  for (const language of languages) {
    const tag = language.toLowerCase();
    if (tag.startsWith("en")) return undefined;
    if (tag.startsWith("zh")) return "zh";
    if (tag.startsWith("ja")) return "ja";
  }
  return undefined;
}
