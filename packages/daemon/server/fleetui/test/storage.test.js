import assert from "node:assert/strict";
import { afterEach, beforeEach, test } from "node:test";
import { credentials, isPageToken, tokenIn } from "../storage.js";

const area = () => {
  const m = new Map();
  return { getItem: k => m.get(k) ?? null, setItem: (k, v) => m.set(k, v), removeItem: k => m.delete(k) };
};
beforeEach(() => { globalThis.window = { localStorage: area(), sessionStorage: area() }; });
afterEach(() => { credentials.drop(credentials.current()); delete globalThis.window; });
const kept = () => [window.localStorage.getItem("kaji-web-token"), window.sessionStorage.getItem("kaji-status-password")];

test("a pasted link gives its token", () => {
  for (const [pasted, want] of [
    ["http://desk:6768/control#token=kji_web_a", "kji_web_a"], ["#token=kji_web_a ", "kji_web_a"], [" kji_dev_b\n", "kji_dev_b"],
    ["hunter2", "hunter2"], ["#token=", ""], ["  ", ""],
  ]) assert.equal(tokenIn(pasted), want, pasted);
  assert.deepEqual(["kji_web_a", "kji_dev_a", "kji_inv_a", "hunter2", "x kji_web_a"].map(isPageToken), [true, true, false, false, false]);
});

test("a link stays in the browser and a password goes with the tab", () => {
  credentials.keep("kji_web_a");
  assert.deepEqual(kept(), ["kji_web_a", null]);
  credentials.keep("hunter2");
  assert.deepEqual(kept(), [null, "hunter2"]);
  assert.equal(credentials.current(), "hunter2");
  credentials.keep("kji_dev_b");
  assert.deepEqual(kept(), [null, "kji_dev_b"]);
  credentials.drop("kji_dev_b");
  assert.deepEqual([kept(), credentials.current()], [[null, null], ""]);
});

test("a refused link does not take the newer one of another tab along", () => {
  credentials.keep("kji_web_old");
  window.localStorage.setItem("kaji-web-token", "kji_web_new");
  credentials.drop("kji_web_old");
  assert.equal(credentials.current(), "kji_web_new");
});

test("without storage the token is kept in memory", () => {
  globalThis.window = { get localStorage() { throw new Error("blocked"); }, get sessionStorage() { throw new Error("blocked"); } };
  credentials.keep("kji_web_a");
  assert.equal(credentials.current(), "kji_web_a");
  credentials.drop("kji_web_a");
  assert.equal(credentials.current(), "");
});
