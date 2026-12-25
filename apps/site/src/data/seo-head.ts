import type { Messages } from "../i18n/loader";
import { LOCALES, localeFromPrefix, localizedPath, type PagePath } from "../i18n/locale";
import { GITHUB_URL } from "./releases";

export const SITE_NAME = "Kaji";
export const SITE_URL = "https://kaji.yldm.ai";
export const OG_IMAGE = `${SITE_URL}/og.png`;

const KEYS = {
  "/": "home",
  "/agents": "agents",
  "/skyport": "skyport",
  "/cli": "cli",
  "/download": "download",
} as const satisfies Record<PagePath, string>;

export function absoluteUrl(path: string): string {
  return `${SITE_URL}${path}`;
}

export function buildPageHeadFor(page: PagePath, prefix: string | undefined, messages: Messages) {
  const locale = localeFromPrefix(prefix);
  const { title, description } = messages.seo[KEYS[page]];
  const url = absoluteUrl(localizedPath(page, locale.prefix));

  return {
    meta: [
      { title },
      { name: "description", content: description },
      { property: "og:type", content: "website" },
      { property: "og:site_name", content: SITE_NAME },
      { property: "og:title", content: title },
      { property: "og:description", content: description },
      { property: "og:url", content: url },
      { property: "og:image", content: OG_IMAGE },
      { property: "og:image:width", content: "1200" },
      { property: "og:image:height", content: "630" },
      { property: "og:image:alt", content: messages.seo.imageAlt },
      { property: "og:locale", content: locale.og },
      ...LOCALES.filter((item) => item !== locale).map((item) => ({
        property: "og:locale:alternate",
        content: item.og,
      })),
      { name: "twitter:card", content: "summary_large_image" },
    ],
    links: [
      { rel: "canonical", href: url },
      ...LOCALES.map((item) => ({
        rel: "alternate",
        hrefLang: item.code,
        href: absoluteUrl(localizedPath(page, item.prefix)),
      })),
      { rel: "alternate", hrefLang: "x-default", href: absoluteUrl(page) },
    ],
    scripts: page === "/" ? [{ type: "application/ld+json", children: buildStructuredDataFor(prefix, messages) }] : [],
  };
}

export function buildStructuredDataFor(prefix: string | undefined, messages: Messages): string {
  const locale = localeFromPrefix(prefix);
  return JSON.stringify({
    "@context": "https://schema.org",
    "@type": "SoftwareApplication",
    name: SITE_NAME,
    description: messages.seo.home.description,
    applicationCategory: "DeveloperApplication",
    operatingSystem: "macOS, Windows, Linux",
    inLanguage: locale.code,
    url: absoluteUrl(localizedPath("/", locale.prefix)),
    image: OG_IMAGE,
    downloadUrl: absoluteUrl(localizedPath("/download", locale.prefix)),
    offers: { "@type": "Offer", price: "0", priceCurrency: "USD" },
    sameAs: GITHUB_URL,
  });
}
