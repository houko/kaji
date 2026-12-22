import { en } from "./en";
import { ja } from "./ja";
import type { Locale } from "./locale";
import { zhHans } from "./zh-Hans";

export * from "./locale";

/** English is the source: the other languages must have the same keys. */
type Widen<T> = T extends string
  ? string
  : T extends readonly (infer U)[]
    ? readonly Widen<U>[]
    : { [K in keyof T]: Widen<T[K]> };
export type Messages = Widen<typeof en>;

export const MESSAGES: Record<Locale, Messages> = { en, "zh-Hans": zhHans, ja };
