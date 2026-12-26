// The design half of the page: builds the DOM once and updates it in place, so that focus, hover, scroll and open details survive each new reading. Everything a daemon reports goes in as text, never as markup.
import { createChart, minutesOf, svg } from "./charts.js";

export function el(tag, cls, ...children) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...children.filter(c => c !== null && c !== undefined && c !== ""));
  return e;
}

// text writes only what changed, so that a selection in unchanged text survives.
function text(e, s) {
  if (e.textContent !== s) e.textContent = s;
}

// whole also gives the whole text as the title, for a text that may be cut.
function whole(e, s) {
  text(e, s);
  if (e.title !== s) e.title = s;
}

// keyed keeps one part for each item in the order of the items. A part moves only when the order changed.
function keyed(parent, parts, items, create, update) {
  const keys = new Set(items.map(i => i.key));
  for (const [key, part] of parts) if (!keys.has(key)) { part.el.remove(); parts.delete(key); }
  items.forEach((item, i) => {
    if (!parts.has(item.key)) parts.set(item.key, create());
    const part = parts.get(item.key);
    if (parent.children[i] !== part.el) parent.insertBefore(part.el, parent.children[i] || null);
    update(part, item);
  });
}

const ring = "M14.25 8a6.25 6.25 0 1 1-12.5 0 6.25 6.25 0 0 1 12.5 0Z";
const drawings = {
  active: ["M12.5 8a4.5 4.5 0 1 1-9 0 4.5 4.5 0 0 1 9 0Z"],
  draining: [ring, "M8 4.9v6M5.6 8.7 8 11.1l2.4-2.4"],
  updating: ["M13.6 8.6a5.7 5.7 0 1 1-1.5-4.6l1.6 1.6M13.9 2.4v3.3h-3.3"],
  standby: [ring, "M8 4.8V8l2.1 1.4"],
  failed: [ring, "m5.9 5.9 4.2 4.2M10.1 5.9l-4.2 4.2"],
  offline: [ring, "m3.7 3.7 8.6 8.6"],
  next: [ring, "M4.9 8h6M8.7 5.6 11.1 8l-2.4 2.4"],
  ready: [ring, "m5.3 8.2 1.9 1.9 3.6-4"],
  blocked: [ring, "M5.2 8h5.6"],
  waiting: [ring, "M8 4.8V8l2.1 1.4"],
  trouble: ["M8 2.2 14.3 13.3H1.7Z", "M8 6.4v3.2M8 11.4v.1"],
  more: ["m6 3.5 4.5 4.5L6 12.5"],
};
const sameDrawing = { running: "updating", done: "ready" }; // the states of a rollout

// createIcon is a drawing next to words that say the same, so it is hidden from a screen reader.
function createIcon(name = "") {
  const a = svg("path"), b = svg("path"), root = svg("svg", { class: "icon", viewBox: "0 0 16 16", "aria-hidden": "true" }, a, b);
  let shown = null;
  const set = state => {
    if (shown === state) return;
    shown = state;
    const kind = sameDrawing[state] || (Object.hasOwn(drawings, state) ? state : "standby"), d = drawings[kind];
    a.setAttribute("d", d[0]); b.setAttribute("d", d[1] || "");
    root.setAttribute("class", `icon is-${kind}`);
  };
  if (name) set(name);
  return { el: root, set };
}

// createMeter is a bar that turns to the warning colour when it is full.
function createMeter() {
  const fill = el("div", "fill"), root = el("div", "meter", fill);
  root.setAttribute("role", "meter");
  root.setAttribute("aria-valuemin", "0");
  root.setAttribute("aria-valuemax", "100");
  return {
    el: root,
    set(share, label) {
      const percent = Math.round(Math.min(1, Math.max(0, share || 0)) * 100);
      fill.style.width = `${percent}%`;
      root.classList.toggle("over", share >= 1);
      root.setAttribute("aria-valuenow", percent);
      root.setAttribute("aria-label", label);
    },
  };
}

function createMetric() {
  const label = el("span", "label"), value = el("b"), limit = el("span", "of"), chart = createChart();
  const root = el("div", "metric", el("div", "reading", label, el("div", "value", value, limit)), chart.el);
  return {
    el: root,
    update(m, t) {
      root.classList.toggle("over", m.over);
      text(label, m.label); text(value, m.text); text(limit, m.known ? t.limitLine(m.limitText) : "");
      chart.update(m, t);
    },
  };
}

function createFact() {
  const label = el("dt"), value = el("dd"), root = el("div", "", label, value);
  return { el: root, update(f) { text(label, f.label); text(value, f.value); root.classList.toggle("zero", f.value === "0"); } };
}

function createMember() {
  const icon = createIcon(), state = el("span", "state-word"), version = el("span", "version"), pid = el("span"), up = el("span"), work = el("span", "work"), counts = el("dl", "counts"), parts = new Map();
  const root = el("li", "", icon.el, el("div", "who", state, version, pid, up), work, counts);
  return {
    el: root,
    update(m, t) {
      icon.set(m.state); text(state, m.stateLabel); text(version, m.version); text(pid, `PID ${m.pid}`); text(up, t.up(m.uptime));
      text(work, m.receives ? t.newWork : "");
      const facts = m.facts.filter(f => f.value !== "0");
      counts.hidden = !facts.length;
      keyed(counts, parts, facts, createFact, (part, f) => part.update(f));
    },
  };
}

function createCluster() {
  const name = el("span", "name"), count = el("span", "count"), rolloutIcon = createIcon(), rolloutText = el("span"), rollout = el("span", "rollout", rolloutIcon.el, rolloutText);
  const error = el("p", "error"), action = el("p", "action"), balancer = el("p", "balancer"), list = el("ul"), parts = new Map();
  const details = el("details", "", el("summary", "", createIcon("more").el, el("span", "title", name, count), rollout), balancer, list);
  const root = el("section", "cluster", details, error, action);
  let first = true;
  return {
    el: root,
    update(c, t) {
      root.hidden = !c;
      if (!c) return;
      // A replacement under way is worth seeing at once; otherwise the summary says enough. After that only the reader opens and closes the list, so a rollout never moves the page.
      if (first) details.open = c.members.length > 1 && (c.rollout?.state === "running" || c.rollout?.state === "waiting");
      first = false;
      text(name, t.daemons); text(count, String(c.members.length)); text(balancer, c.title);
      rollout.hidden = !c.rollout;
      error.hidden = !c.rollout?.error;
      action.hidden = !c.rollout?.action; text(action, c.rollout?.action || "");
      if (c.rollout) { rolloutIcon.set(c.rollout.state); text(rolloutText, c.rollout.title); whole(error, c.rollout.error); }
      keyed(list, parts, c.members, createMember, (part, m) => part.update(m, t));
    },
  };
}

// createPlacement is what a reader needs first: how much fits now, what limits it and what to do.
function createPlacement() {
  const icon = createIcon(), title = el("b"), detail = el("p", "why"), action = el("p", "action"), meter = createMeter();
  const root = el("section", "placement", icon.el, el("div", "says", title, detail, action), meter.el);
  return {
    el: root,
    update(p, t) {
      root.hidden = !p;
      if (!p) return;
      icon.set(p.wrong ? "trouble" : p.kind);
      root.className = `placement ${p.kind}${p.wrong ? " wrong" : ""}`;
      text(title, p.title); text(detail, p.detail); text(action, p.action);
      detail.hidden = !p.detail; action.hidden = !p.action; meter.el.hidden = p.used === null;
      meter.set(p.used, `${t.limitsUsed} ${p.used === null ? "" : Math.round(p.used * 100) + "%"}`);
    },
  };
}

/**
 * createCard builds the card of one host.
 * @returns {{el: HTMLElement, update(host: import("./model.js").Host, t: object): void}}
 */
export function createCard() {
  const name = el("h2"), icon = createIcon(), word = el("span"), state = el("p", "state", icon.el, word);
  const self = el("span", "self"), version = el("span"), up = el("span"), problem = el("p", "problem"), action = el("p", "action"), error = el("p", "error"), trouble = el("div", "trouble", problem, action, error);
  const head = el("header", "", name, state, el("p", "meta", self, version, up));
  const metrics = el("div", "metrics-grid"), range = el("p", "range"), measured = el("section", "metrics", metrics, range), charts = new Map();
  const placement = createPlacement(), facts = el("dl", "facts"), factParts = new Map(), cluster = createCluster();
  const root = el("article", "card", el("div", "top", head, trouble), placement.el, measured, facts, cluster.el);
  return {
    el: root,
    update(h, t) {
      const down = h.state === "failed" || h.state === "offline";
      root.classList.toggle("down", down);
      root.dataset.state = h.state;
      whole(name, h.name); icon.set(h.icon); text(word, h.stateLabel);
      text(self, h.self ? t.self : ""); text(version, h.version); text(up, h.uptime && t.up(h.uptime));
      trouble.hidden = !h.problem && !h.error; text(problem, h.problem); text(action, h.action);
      problem.hidden = !h.problem; action.hidden = !h.action; error.hidden = !h.error; whole(error, h.error);
      const known = !down && h.metrics.length > 0;
      measured.hidden = !known;
      if (known) {
        keyed(metrics, charts, h.metrics, createMetric, (part, m) => part.update(m, t));
        const n = minutesOf(h.metrics[0].series);
        text(range, n ? t.lastMinutes(n) : "");
      }
      placement.update(down ? null : h.placement, t);
      facts.hidden = down || !h.facts.length;
      keyed(facts, factParts, h.facts, createFact, (part, f) => part.update(f));
      cluster.update(down ? null : h.cluster, t);
    },
  };
}

function createStat(cls, ...foot) {
  const label = el("dt"), value = el("b"), of = el("span", "of"), root = el("div", `stat ${cls}`, label, el("dd", "", el("div", "figure", value, of), ...foot));
  return { el: root, set(l, v, o = "") { text(label, l); text(value, v); text(of, o); } };
}

/**
 * createOverview builds the totals above the cards.
 * @returns {{el: HTMLElement, update(summary: import("./model.js").Summary, t: object): void}}
 */
export function createOverview() {
  const work = el("span"), names = el("span", "names"), room = el("span"), why = el("p", "foot why");
  const slots = createStat("slots", el("p", "foot", work)), hosts = createStat("hosts");
  const attention = createStat("attention", el("p", "foot", names)), next = createStat("next", el("p", "foot", room), why);
  const root = el("section", "overview", el("dl", "stats", slots.el, hosts.el, attention.el, next.el));
  return {
    el: root,
    update(s, t) {
      slots.set(t.freeNow, String(s.slots));
      slots.el.classList.toggle("none", !s.slots);
      text(work, [t.runningCount(s.running), s.queued && t.queuedCount(s.queued)].filter(Boolean).join(" · "));
      hosts.set(t.hostsOnline, String(s.online), t.ofCapacity(s.hosts));
      attention.set(t.needAttention, String(s.attention.length));
      attention.el.classList.toggle("some", s.attention.length > 0);
      const rest = s.attention.length - 2;
      text(names, [s.attention.slice(0, 2).join(", "), rest > 0 && t.more(rest)].filter(Boolean).join(", "));
      if (names.title !== s.attention.join(", ")) names.title = s.attention.join(", ");
      next.set(t.nextTask, s.next || t.nowhere);
      next.el.classList.toggle("nowhere", !s.next);
      text(room, s.nextRoom);
      text(why, s.why);
      const value = next.el.querySelector("b");
      if (value.title !== value.textContent) value.title = value.textContent;
    },
  };
}
