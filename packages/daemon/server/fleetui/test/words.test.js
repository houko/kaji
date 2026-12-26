import assert from "node:assert/strict";
import { test } from "node:test";
import { pickLanguage, words } from "../words.js";

// shape lists every text with its kind, and the number of arguments of a function.
const shape = (texts, path = "") => Object.entries(texts).flatMap(([key, v]) =>
  (typeof v === "object" ? shape(v, `${path}${key}.`) : [`${path}${key}: ${typeof v}${typeof v === "function" ? ` of ${v.length}` : ""}`])).sort();

test("every language has the same texts", () => {
  assert.deepEqual(Object.keys(words), ["en", "zh", "ja"]);
  for (const lang of ["zh", "ja"]) assert.deepEqual(shape(words[lang]), shape(words.en), lang);
});

test("no text is empty or shows a missing value", () => {
  const check = (texts, path) => {
    for (const [key, v] of Object.entries(texts)) {
      if (typeof v === "object") { check(v, `${path}.${key}`); continue; }
      const args = typeof v === "function" ? Array.from({ length: v.length }, (_, i) => `<${i}>`) : [];
      const text = typeof v === "function" ? v(...args) : v;
      assert.equal(typeof text, "string", `${path}.${key}`);
      if (key !== "unitSpace") assert.notEqual(text.trim(), "", `${path}.${key}`);
      assert.doesNotMatch(text, /undefined|null|NaN/, `${path}.${key}`);
      for (const arg of args) assert.ok(text.includes(arg), `${path}.${key} leaves out ${arg}`);
    }
  };
  for (const [lang, texts] of Object.entries(words)) check(texts, lang);
});

test("the first language of the reader that the page has is taken", () => {
  for (const [preferred, want] of [
    [["ja-JP", "en"], "ja"], [["zh-Hant-TW"], "zh"], [["ZH-cn"], "zh"], [["fr-FR", "de", "ja"], "ja"], [["en-GB", "zh"], "en"],
    [["fr"], "en"], [[], "en"], [["jav"], "en"], [["constructor"], "en"], [[""], "en"],
  ]) assert.equal(pickLanguage(null, preferred), want, preferred.join());
  assert.equal(pickLanguage("zh", ["ja"]), "zh", "the saved choice");
  assert.equal(pickLanguage("toString", ["ja"]), "ja", "a saved choice the page does not have");
  assert.equal(pickLanguage(), "en");
});
