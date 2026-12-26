// The controls around the cards: header, filters, notice and sign-in. Each is built once and updated in place; it reports what the reader did and holds no state of the page.
import { el } from "./view.js";
import { languages } from "./words.js";

const icons = {
  pause: "M9 5v14M15 5v14",
  play: "M7 5l12 7-12 7z",
  globe: "M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18M3 12h18M12 3c5 5 5 13 0 18M12 3c-5 5-5 13 0 18",
  auto: "M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18M12 3v18M12 8h7M12 12h9M12 16h7",
  light: "M12 8a4 4 0 1 0 0 8a4 4 0 0 0 0-8M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.4 1.4M17.6 17.6L19 19M5 19l1.4-1.4M17.6 6.4L19 5",
  dark: "M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5z",
  sort: "M7 4v16M3.5 16.5L7 20l3.5-3.5M13 6h8M13 12h6M13 18h4",
  search: "M10.5 4a6.5 6.5 0 1 0 0 13a6.5 6.5 0 0 0 0-13M15.5 15.5L20 20",
};

const svg = (tag, attrs) => {
  const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  return e;
};

function icon(name) {
  const path = svg("path", { d: icons[name] }), root = svg("svg", { viewBox: "0 0 24 24", class: "ui-icon", "aria-hidden": "true" });
  root.append(path);
  return { el: root, show: next => put(path, "d", icons[next]) };
}

// Both write only what differs: a write closes an open menu and makes a screen reader speak again.
const put = (e, name, value) => e.getAttribute(name) !== value && e.setAttribute(name, value);
const say = (e, text) => e.textContent !== text && (e.textContent = text);

function button(cls, onClick, ...children) {
  const b = el("button", cls, ...children);
  b.type = "button";
  b.addEventListener("click", onClick);
  return b;
}

// picker is a native select that a narrow page shows as its icon alone.
function picker(glyph, keys, onPick) {
  const mark = icon(glyph), select = el("select"), options = keys.map(k => Object.assign(el("option"), { value: k }));
  select.append(...options);
  select.addEventListener("change", () => onPick(select.value));
  return {
    el: el("label", "ui-pick", mark.el, select), options, mark,
    update(label, texts, value) {
      put(select, "aria-label", label);
      put(select, "title", label);
      for (const o of options) say(o, texts[o.value]);
      if (select.value !== value) select.value = value;
    },
  };
}

export function createHeader({ onPause, onLanguage, onTheme }) {
  const title = el("h1"), dot = el("span", "ui-dot"), note = el("span", "ui-note"), live = el("p", "ui-live", dot, note);
  const pauseIcon = icon("pause"), pauseText = el("span"), pause = button("ui-button", onPause, pauseIcon.el, pauseText);
  const language = picker("globe", Object.keys(languages), onLanguage), theme = picker("auto", ["auto", "light", "dark"], onTheme);
  for (const o of language.options) o.lang = o.value;
  return {
    el: el("header", "ui-header", el("div", "ui-title", title, live), el("div", "ui-actions", pause, language.el, theme.el)),
    focus: () => pause.focus({ preventScroll: true }),
    /** @param {{phase: "loading"|"live"|"lost"|"paused"|"signin", time: string, age: string, language: string, theme: string}} s */
    update(s, t) {
      const paused = s.phase === "paused";
      say(title, t.title);
      live.hidden = s.phase === "loading" || s.phase === "signin" || !(s.time || paused);
      put(live, "data-phase", s.phase);
      const when = s.time && (s.age ? t.updatedAgo(s.time, s.age) : t.updated(s.time));
      live.classList.toggle("ui-old", s.age !== "");
      say(note, paused ? [t.paused, when].filter(Boolean).join(" · ") : when);
      pause.hidden = s.phase === "signin";
      pauseIcon.show(paused ? "play" : "pause");
      say(pauseText, paused ? t.resume : t.pause);
      put(pause, "title", pauseText.textContent);
      language.update(t.language, languages, s.language);
      theme.update(t.theme, t.themes, s.theme);
      theme.mark.show(s.theme);
    },
  };
}

const filterWords = { all: "filterAll", attention: "filterAttention", running: "filterRunning" };

export function createToolbar({ onFilter, onSort, onSearch }) {
  const chips = Object.entries(filterWords).map(([key, word]) => {
    const text = el("span"), count = el("span", "ui-count");
    return { key, word, text, count, el: button("ui-chip", () => onFilter(key), text, count) };
  });
  const group = el("div", "ui-chips", ...chips.map(c => c.el)), sort = picker("sort", ["given", "load", "name"], onSort);
  group.setAttribute("role", "group");
  const input = Object.assign(el("input"), { type: "search", autocomplete: "off", spellcheck: false, enterKeyHint: "search" });
  input.setAttribute("aria-keyshortcuts", "/");
  input.addEventListener("input", () => onSearch(input.value));
  input.addEventListener("keydown", e => {
    if (e.key !== "Escape" || e.isComposing || !input.value) return;
    e.preventDefault();
    onSearch(input.value = "");
  });
  const search = el("label", "ui-search", icon("search").el, input), root = el("div", "ui-toolbar", group, search, sort.el);
  return {
    el: root,
    clearSearch: () => { input.value = ""; },
    focusFilter: () => chips[0].el.focus(),
    /** focusSearch reports whether there is a search to focus. */
    focusSearch() {
      if (!input.checkVisibility()) return false;
      input.focus();
      input.select();
      return true;
    },
    /** @param {{hosts: number, counts: Record<string, number>, filter: string, sort: string}} s */
    update(s, t) {
      root.hidden = s.hosts < 2;
      // A search in use stays, even when a computer leaves meanwhile.
      search.hidden = s.hosts < 6 && !input.value && document.activeElement !== input;
      put(group, "aria-label", t.hosts);
      for (const c of chips) {
        say(c.text, t[c.word]);
        say(c.count, String(s.counts[c.key]));
        put(c.el, "aria-pressed", String(s.filter === c.key));
        c.count.classList.toggle("ui-waits", c.key === "attention" && s.counts.attention > 0);
      }
      sort.update(t.sort, t.sorts, s.sort);
      put(input, "aria-label", t.search);
      put(input, "placeholder", t.search);
    },
  };
}

// createNotice is one sentence with the action that ends it: the lost connection, and the filter that nothing passes.
export function createNotice(cls, onAct) {
  const text = el("p"), act = button("ui-button", onAct);
  return {
    el: el("div", cls, text, act),
    update(message, action, busy = false) {
      say(text, message);
      say(act, action);
      put(act, "aria-busy", String(busy));
    },
  };
}

export function createSignIn(onSubmit) {
  const label = el("label"), input = el("input"), go = el("button", "ui-primary"), error = el("p", "ui-error"), root = el("form", "ui-signin", label, input, error, go);
  Object.assign(input, { id: "password", type: "password", autocomplete: "current-password", autocapitalize: "off", spellcheck: false, required: true });
  label.htmlFor = input.id;
  error.id = "password-error";
  error.setAttribute("role", "alert");
  input.setAttribute("aria-describedby", error.id);
  root.addEventListener("submit", e => {
    e.preventDefault();
    const value = input.value;
    input.value = "";
    onSubmit(value);
  });
  return {
    el: root,
    focus: () => input.focus(),
    /** @param {{error: string, denied: boolean, linkOnly: boolean, busy: boolean}} s */
    update(s, t) {
      say(label, s.linkOnly ? t.link : t.password);
      say(go, t.signIn);
      say(error, s.error);
      put(input, "aria-invalid", String(s.denied));
      put(go, "aria-busy", String(s.busy));
    },
  };
}
