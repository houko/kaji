import { localeFromPrefix, MESSAGES, type PagePath } from "../i18n";
import { buildPageHeadFor, buildStructuredDataFor } from "./seo-head";

export { absoluteUrl, buildPageHeadFor, buildStructuredDataFor, OG_IMAGE, SITE_NAME, SITE_URL } from "./seo-head";

export function buildPageHead(page: PagePath, prefix: string | undefined) {
  const locale = localeFromPrefix(prefix);
  return buildPageHeadFor(page, prefix, MESSAGES[locale.code]);
}

export function buildStructuredData(prefix: string | undefined): string {
  const locale = localeFromPrefix(prefix);
  return buildStructuredDataFor(prefix, MESSAGES[locale.code]);
}
