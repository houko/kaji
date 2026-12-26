// What the browser keeps for the page, and which token the reader signs in with. The control page (../page.js) uses the same keys, so one link opens both.

// Storage can be blocked, full or hold anything. The page then works with what it has in memory.
export const stored = {
  get(area, key) { try { return window[area].getItem(key); } catch { return null; } },
  set(area, key, value) { try { value ? window[area].setItem(key, value) : window[area].removeItem(key); } catch { /* kept in memory only */ } },
};

const fragment = "#token=";

// tokenIn takes the token out of a pasted link. Anything else is a token or a password itself.
export const tokenIn = value => value.slice(value.includes(fragment) ? value.indexOf(fragment) + fragment.length : 0).trim();

// isPageToken tells a link or a paired device from a password.
export const isPageToken = value => /^kji_(web|dev)_/.test(value);

// A link's token can only read the pages and stays until it expires, so that a bookmark works. A password can do anything and goes with the tab.
const places = [["localStorage", "kaji-web-token"], ["sessionStorage", "kaji-status-password"]];
let held = "";

export const credentials = {
  // Read anew each time, because another tab may have signed in with a newer link.
  current: () => places.map(([area, key]) => stored.get(area, key)).find(Boolean) || held,
  keep(value) {
    held = value;
    const link = value.startsWith("kji_web_");
    places.forEach(([area, key], i) => stored.set(area, key, (i === 0) === link ? value : ""));
  },
  // drop forgets the value alone, not what another tab has put in its place.
  drop(value) {
    if (held === value) held = "";
    for (const [area, key] of places) if (stored.get(area, key) === value) stored.set(area, key, "");
  },
};
