import type { en } from "./en";
import type { Locale } from "./locale";

/** English is the source: the other languages must have the same keys. */
type Widen<T> = T extends string
  ? string
  : T extends readonly (infer U)[]
    ? readonly Widen<U>[]
    : { [K in keyof T]: Widen<T[K]> };
export type Messages = Widen<typeof en>;

const cache = new Map<Locale, Messages>();

/** Dynamically loads only the requested locale bundle and caches it. */
export async function loadMessages(code: Locale): Promise<Messages> {
  const hit = cache.get(code);
  if (hit) return hit;
  let messages: Messages;
  if (code === "ja") {
    messages = (await import("./ja")).ja;
  } else if (code === "zh-Hans") {
    messages = (await import("./zh-Hans")).zhHans;
  } else {
    messages = (await import("./en")).en;
  }
  cache.set(code, messages);
  return messages;
}
