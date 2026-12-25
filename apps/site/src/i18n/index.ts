import { en } from "./en";
import { ja } from "./ja";
import type { Messages } from "./loader";
import type { Locale } from "./locale";
import { zhHans } from "./zh-Hans";

export type { Messages } from "./loader";
export * from "./locale";

export const MESSAGES: Record<Locale, Messages> = { en, "zh-Hans": zhHans, ja };
