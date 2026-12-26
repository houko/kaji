// The interactive half of the page: reads the data, keeps the choices of the reader and hands the model to the view.
import { createHeader, createNotice, createSignIn, createToolbar } from "./controls.js";
import { duration, fleetModel } from "./model.js";
import { credentials, isPageToken, stored, tokenIn } from "./storage.js";
import { createCard, createOverview, el } from "./view.js";
import { pickLanguage, words } from "./words.js";

const every = 5000, slowest = 30000, patience = 20000, old = 20000;

const running = h => h.metrics.some(m => m.key === "sessions" && m.value > 0);
const filters = { all: () => true, attention: h => h.attention, running };
const sorts = {
  given: null,
  load: (a, b) => (b.placement?.used ?? -1) - (a.placement?.used ?? -1),
  name: (a, b) => a.name.localeCompare(b.name, language, { numeric: true }),
};

const prefsKey = "kaji-status"; // theme.js reads it too
function readPrefs() {
  let p = null;
  try { p = JSON.parse(stored.get("localStorage", prefsKey)); } catch { /* not ours */ }
  const pick = (value, among, otherwise) => (typeof value === "string" && Object.hasOwn(among, value) ? value : otherwise);
  return { language: pick(p?.language, words, ""), theme: pick(p?.theme, words.en.themes, "auto"), filter: pick(p?.filter, filters, "all"), sort: pick(p?.sort, sorts, "given") };
}
const prefs = readPrefs();
function choose(key, value) {
  prefs[key] = value;
  // Another tab may have changed the other choices.
  stored.set("localStorage", prefsKey, JSON.stringify({ ...readPrefs(), [key]: value }));
}

let language, t, clock;
let status = null, fleet = null, readAt = null; // the last reading
let request = null, timer = 0, failures = 0, paused = false;
let signedOut = false, denied = false, submitted = false, linkOnly = false;
let query = "", shown = [], pointerInside = false, phase = "", empty = false;

const cards = new Map();
const header = createHeader({
  onPause() {
    paused = !paused;
    halt();
    refresh();
    drawShell();
  },
  onLanguage(value) {
    choose("language", value);
    speak();
    if (status) fleet = fleetModel(status, t);
    draw();
  },
  onTheme(value) {
    choose("theme", value);
    applyTheme();
    drawShell();
  },
});
const toolbar = createToolbar({
  onFilter(value) { choose("filter", value); draw(); },
  onSort(value) { choose("sort", value); draw(); },
  onSearch(value) { query = value; draw(); },
});
const lost = createNotice("ui-lost", retry), noMatch = createNotice("ui-empty", showAll);
const signIn = createSignIn(value => {
  const token = tokenIn(value);
  // A password that is not accepted here must not cross the network.
  if (!token || (linkOnly && !isPageToken(token))) {
    denied = token !== "";
    drawShell();
    signIn.focus();
    return;
  }
  enter(token);
});
function enter(token) {
  credentials.keep(token);
  failures = 0;
  denied = false;
  submitted = true;
  retry();
}

// takeFragment signs in with the token of a link. It must not stay in the address bar, the history or a shared address.
function takeFragment() {
  const token = location.hash.startsWith("#token=") && tokenIn(location.hash);
  if (token === false) return;
  history.replaceState(null, "", location.pathname + location.search);
  if (token) enter(token);
}
const loading = el("p", "ui-loading"), grid = el("section", "grid"), announcer = el("p", "ui-unseen"), control = el("a");
control.href = "control";
let overview = createOverview();
const main = el("main", "ui-main", lost.el, signIn.el, loading, overview.el, toolbar.el, grid, noMatch.el);
main.tabIndex = -1;
announcer.setAttribute("role", "status");
grid.addEventListener("pointerenter", () => { pointerInside = true; });
grid.addEventListener("pointerleave", () => { pointerInside = false; });

function speak() {
  language = pickLanguage(prefs.language, navigator.languages);
  t = words[language];
  // The region of the reader decides between 14:05 and 2:05 PM where it speaks the language of the page.
  clock = new Intl.DateTimeFormat(navigator.languages.find(l => l.slice(0, 2).toLowerCase() === language) || language, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  document.documentElement.lang = language;
  document.title = t.title;
  control.textContent = t.control;
}

function applyTheme() {
  if (prefs.theme === "auto") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = prefs.theme;
}

function showAll() {
  query = "";
  toolbar.clearSearch();
  choose("filter", "all");
  draw();
  toolbar.focusFilter();
}

// halt ends the reading under way, whose answer then counts for nothing.
function halt() {
  clearTimeout(timer);
  request?.abort();
  request = null;
}

function retry() {
  halt();
  refresh();
}

// read returns the status, or how the reader has to sign in. What the daemon refuses is forgotten; without it the page may still be open to this computer.
async function read(signal) {
  for (let refused = false; ; refused = true) {
    const token = credentials.current(), headers = {};
    // A header takes bytes only: this sends a password outside Latin-1 as the UTF-8 that the daemon compares.
    if (token) headers.Authorization = "Bearer " + String.fromCharCode(...new TextEncoder().encode(token));
    const resp = await fetch("status.json", { headers, signal });
    if (resp.ok) return { status: await resp.json() };
    if (resp.status !== 401) throw new Error(`${resp.status} ${resp.statusText}`);
    if (!token) return { refused, linkOnly: resp.headers.get("Kaji-Sign-In") === "link" };
    // An answer to a reading that was ended says nothing about the token kept since.
    signal.throwIfAborted();
    credentials.drop(token);
  }
}

async function refresh() {
  clearTimeout(timer);
  if (request || paused || document.hidden || (signedOut && !credentials.current())) return;
  const mine = request = new AbortController(), limit = setTimeout(() => mine.abort(new Error("no answer in time")), patience);
  if (failures || signedOut || age() > old) drawShell();
  let wait = every, focusPassword = false;
  try {
    const next = await read(mine.signal);
    if (request !== mine) return;
    if (next.status) {
      fleet = fleetModel(next.status, t);
      status = next.status;
      readAt = new Date();
      signedOut = false;
    } else {
      focusPassword = !signedOut || submitted;
      ({ refused: denied, linkOnly } = next);
      signedOut = true;
      forget();
      wait = 0;
    }
    failures = 0;
    submitted = false;
  } catch (err) {
    if (request !== mine) return;
    console.error(err);
    wait = Math.min(slowest, every * 2 ** failures++);
  } finally {
    clearTimeout(limit);
  }
  request = null;
  // Scheduled before anything is drawn, so an error there cannot stop the page.
  if (wait) timer = setTimeout(refresh, wait);
  draw(pointerInside || grid.contains(document.activeElement));
  if (focusPassword) signIn.focus();
}

// forget drops all that was read, also from the document: who has to sign in sees nothing of it.
function forget() {
  status = fleet = readAt = null;
  cards.clear();
  shown = [];
  grid.replaceChildren();
  pointerInside = false;
  const fresh = createOverview();
  overview.el.replaceWith(fresh.el);
  overview = fresh;
}

// age is how long ago the reading on the page was taken. After a pause, a lost connection or a sleeping computer it must not pass for the state of now.
const age = () => (readAt ? Date.now() - readAt : 0);

function drawShell() {
  const was = phase, time = readAt ? clock.format(readAt) : "", focused = document.activeElement;
  phase = signedOut ? "signin" : paused ? "paused" : failures ? "lost" : fleet ? "live" : "loading";
  header.update({ phase, time, age: age() > old ? duration(age() / 1000, t) : "", language, theme: prefs.theme }, t);
  lost.update(t.lost, t.retry, request !== null);
  signIn.update({ error: denied ? t.denied : failures ? t.lost : "", denied, linkOnly, busy: request !== null }, t);
  loading.textContent = t.loading;
  const focusLeaves = (phase !== "lost" && lost.el.contains(focused)) || (phase !== "signin" && signIn.el.contains(focused));
  lost.el.hidden = phase !== "lost";
  signIn.el.hidden = phase !== "signin";
  loading.hidden = phase !== "loading";
  overview.el.hidden = grid.hidden = !fleet;
  if (!fleet) toolbar.el.hidden = noMatch.el.hidden = true;
  main.classList.toggle("ui-stale", phase === "lost" || age() > old);
  if (focusLeaves && phase !== "signin") was === "signin" ? main.focus({ preventScroll: true }) : header.focus();
  if (phase !== was) announcer.textContent = phase === "lost" ? t.lost : phase === "paused" ? t.paused : phase === "live" && was !== "loading" ? t.updated(time) : "";
}

// draw shows the last reading. With hold the cards on the page keep their places, because the reader points at one of them or has the focus in it.
function draw(hold = false) {
  drawShell();
  if (!fleet) return;
  const { hosts } = fleet, count = pick => hosts.filter(pick).length;
  toolbar.update({ hosts: hosts.length, counts: { all: hosts.length, attention: count(filters.attention), running: count(filters.running) }, filter: prefs.filter, sort: prefs.sort }, t);
  attempt(() => overview.update(fleet.summary, t));
  // A choice that the page does not show must not hide anything.
  const chosen = hosts.length > 1, terms = chosen ? query.toLowerCase().split(/\s+/).filter(Boolean) : [];
  const matches = h => !chosen || (filters[prefs.filter](h) && terms.every(w => h.search.includes(w)));
  const list = hosts.filter(h => matches(h) || (hold && shown.includes(h.key)));
  if (sorts[prefs.sort]) list.sort(sorts[prefs.sort]);
  if (hold && prefs.sort === "load") {
    const place = h => (shown.includes(h.key) ? shown.indexOf(h.key) : shown.length);
    list.sort((a, b) => place(a) - place(b));
  }
  for (const key of cards.keys()) if (!hosts.some(h => h.key === key)) cards.delete(key);
  for (const h of list) if (!cards.has(h.key)) cards.set(h.key, createCard());
  place(list.map(h => cards.get(h.key).el));
  for (const h of list) attempt(() => cards.get(h.key).update(h, t));
  shown = list.map(h => h.key);
  noMatch.update(t.noMatch, t.showAll);
  noMatch.el.hidden = list.length > 0 || !chosen;
  if (empty !== (empty = !noMatch.el.hidden) && empty) announcer.textContent = t.noMatch;
}

// One computer that cannot be drawn leaves the others alone.
function attempt(f) {
  try { f(); } catch (err) { console.error(err); }
}

// place makes the elements the children of the grid and moves only those that stand elsewhere: a move ends hover and focus.
function place(wanted) {
  const focused = document.activeElement;
  for (const e of [...grid.children]) if (!wanted.includes(e)) e.remove();
  let next = grid.firstElementChild;
  for (const e of wanted) {
    if (e === next) next = next.nextElementSibling;
    else grid.insertBefore(e, next);
  }
  if (focused !== document.activeElement && grid.contains(focused)) focused.focus({ preventScroll: true });
}

document.addEventListener("visibilitychange", refresh);
window.addEventListener("online", refresh);
window.addEventListener("hashchange", takeFragment);
document.addEventListener("keydown", e => {
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || e.target.closest?.("input, select, textarea, [contenteditable]")) return;
  if (toolbar.focusSearch()) e.preventDefault();
});

setInterval(() => { if (!document.hidden && age() > old) drawShell(); }, 5000);

speak();
applyTheme();
document.getElementById("app").append(header.el, main, el("nav", "ui-foot", control), announcer);
draw();
takeFragment();
if (!request) refresh();
