// The data half of the page: turns a FleetStatus of packages/protocol/fleet.go into what the view shows, texts included. It knows neither the DOM nor the clock, so Node can test it.

import { words } from "./words.js";

/**
 * A daemon answers with what its own version and that of each host know, so every field can be missing. A Metric of a host that does not report its limit has the limit at its max and "–" as limitText; one of a host out of reach has a null value and the series from before.
 *
 * @typedef {{at: number, value: number|null}} Point  at is in ms; a null value is a gap
 * @typedef {{key: "cpu"|"memory"|"sessions", label: string, value: number|null, text: string, limit: number, limitText: string, max: number, over: boolean, known: boolean, series: Point[]}} Metric  known is false without a load reading
 * @typedef {{key: string, label: string, value: string}} Fact
 * @typedef {{kind: "next"|"ready"|"blocked", wrong: boolean, reason: string, title: string, detail: string, action: string, slots: number|null, used: number|null}} Placement  used is the share of its limits, 1 is full; slots is the sessions that fit now, null when that is not known
 * @typedef {{key: string, pid: number, version: string, state: string, stateLabel: string, uptime: string, receives: boolean, facts: Fact[]}} Member
 * @typedef {{state: string, title: string, error: string, action: string}} Rollout
 * @typedef {{balancerPid: number, title: string, members: Member[], rollout: Rollout|null}} Cluster
 * @typedef {{key: string, name: string, self: boolean, state: string, stateLabel: string, icon: string, attention: boolean, version: string, uptime: string, problem: string, action: string, error: string, metrics: Metric[], facts: Fact[], placement: Placement|null, cluster: Cluster|null, search: string}} Host
 * @typedef {{hosts: number, online: number, attention: string[], running: number, slots: number, queued: number, next: string, nextRoom: string, why: string}} Summary  attention holds names
 * @typedef {{collectedAt: number, summary: Summary, hosts: Host[]}} Fleet
 */

const UNKNOWN = "–", GB = 2 ** 30;
// SESSION_DISK is protocol.DefaultPlacementSessionDiskGB, for a daemon that does not name its own.
const SESSION_DISK = 2;
// STEP is the time between two samples of a history. Samples further apart than GAP have a gap between them.
const STEP = 10_000, GAP = 3 * STEP;
const STATES = ["active", "draining", "updating", "failed", "offline", "standby"];

const number = v => (Number.isFinite(v) ? v : null);
const list = v => (Array.isArray(v) ? v : []);
const percent = v => `${Math.round(v)}%`;
const version = v => (v ? String(v).replace(/^v?(?=\d)/, "v") : "");
const word = (texts, key) => (Object.hasOwn(texts, key) ? texts[key] : key || "");
const stateLabel = (state, t) => (STATES.includes(state) ? t[state] : state || "");
// Free space rounds down and needed space up, so that "9.9 GB free, needs 10 GB" never reads as if there were enough.
const free = bytes => `${bytes < 10 * GB ? Math.floor(bytes / GB * 10) / 10 : Math.floor(bytes / GB)} GB`;
const needed = bytes => `${Math.ceil(Number((bytes / GB * 10).toFixed(6))) / 10} GB`;

/** duration writes seconds in the two largest units, in English without the texts t. */
export function duration(sec, t = words.en) {
  if (!Number.isFinite(sec)) return "";
  sec = Math.max(0, Math.floor(sec));
  const d = Math.floor(sec / 86400), h = Math.floor(sec / 3600) % 24, m = Math.floor(sec / 60) % 60;
  const parts = d ? { day: d, hour: h } : h ? { hour: h, minute: m } : m ? { minute: m } : { second: sec };
  return Object.entries(parts).filter(([unit, n]) => n || unit === "second").map(([unit, n]) => t.units[unit](n)).join(t.unitSpace);
}

// since is the time from an RFC 3339 time to now. Go writes the year 1 for a time that is not known.
function since(at, now, t) {
  const from = Date.parse(at);
  return from > 0 && now ? duration((now - from) / 1000, t) : "";
}

// series is one value of the history, with a null point where the host did not answer, and ends with the current value, so that the end of the line and the number beside it agree.
function series(n, now, value, pick) {
  const out = [];
  for (const s of list(n.history)) {
    const at = Date.parse(s?.at);
    if (!Number.isFinite(at)) continue;
    if (out.length && at - out.at(-1).at > GAP) out.push({ at: out.at(-1).at + STEP, value: null });
    out.push({ at, value: number(pick(s)) });
  }
  if (!now) return out;
  if (n.load && n.reason !== "no_answer") {
    if (out.length && now - out.at(-1).at > GAP) out.push({ at: out.at(-1).at + STEP, value: null });
    if (out.length && now - out.at(-1).at < STEP / 2) out.pop();
    out.push({ at: now, value });
  } else if (out.length && now - out.at(-1).at > GAP) {
    out.push({ at: now, value: null });
  }
  return out;
}

function metrics(n, now, t) {
  // The last load of a host that stopped answering is history, not its load now.
  const l = n.reason === "no_answer" ? null : n.load, caps = n.load?.caps ?? {};
  if (isDown(n) && !list(n.history).length) return [];
  const metric = (key, label, value, cap, write, pick, scale) => {
    const points = series(n, now, value, pick), known = cap > 0;
    const max = scale ?? (known ? cap : 1 + points.reduce((most, p) => Math.max(most, p.value ?? 0), 0));
    return { key, label, value, text: value === null ? UNKNOWN : write(value), limit: known ? cap : max, limitText: known ? write(cap) : UNKNOWN, max, over: known && value !== null && value >= cap, known: Boolean(l), series: points };
  };
  return [
    metric("cpu", t.cpu, number(l?.cpuPercent), caps.maxCpuPercent, percent, s => s.cpuPercent, 100),
    metric("memory", t.memory, number(l?.memoryPercent), caps.maxMemoryPercent, percent, s => s.memoryPercent, 100),
    metric("sessions", t.runningSessions, l ? running(l) : number(n.status?.runningSessions), caps.maxSessions, String, s => s.running),
  ];
}

const running = l => (number(l.running) ?? 0) + (number(l.reserved) ?? 0);

// blockedBy says why a host gets no work, with the numbers behind it. A host that reached a cap stays closed until it is clearly below it (reopenPercent, reopenShare and reopenDisk of packages/daemon/placement/gauge.go), so its reading may be fine again.
function blockedBy(reason, l, t) {
  const caps = l?.caps ?? {};
  const share = (value, limit, name) => {
    if (number(value) === null || !(limit > 0)) return "";
    if (value >= limit) return t.reached[name](percent(value), percent(limit));
    const reopen = Math.max(limit - 10, limit / 2);
    return value > reopen ? t.reopens[name](`${Math.ceil(value)}%`, `${Math.floor(reopen)}%`) : "";
  };
  let detail = "";
  if (reason === "cpu") detail = share(l?.cpuPercent, caps.maxCpuPercent, "cpu");
  if (reason === "memory") detail = share(l?.memoryPercent, caps.maxMemoryPercent, "memory");
  if (reason === "sessions" && caps.maxSessions > 0 && running(l) >= caps.maxSessions) detail = t.reached.sessions(running(l), caps.maxSessions);
  if (reason === "disk" && number(l?.diskFree) !== null && caps.minFreeDiskGb > 0) {
    const least = caps.minFreeDiskGb * GB, reopen = least * 1.2;
    if (l.diskFree < reopen) detail = t.reached.disk(free(l.diskFree), needed(l.diskFree < least ? least : reopen));
  }
  if (reason === "taint" && caps.taints?.length) detail = t.reached.taint(caps.taints.join(", "));
  return detail || word(t.reasons, reason);
}

const isDown = n => n.state === "offline" || n.state === "failed";

// A host that is about to restart, or was turned off or tainted on purpose, takes no tasks, but nothing is wrong with it.
const calmReasons = new Set(["off", "draining", "taint"]);

// room says how many more sessions fit now and which limit is closest. A session limit alone promises slots that a busy machine does not have, so the share of the closest limit that is left counts for the sessions too. It is an estimate: nobody knows what the next session will need. A daemon that counts its slots itself (freeSlots of packages/daemon/placement/gauge.go) is taken at its word, which can be none while it still takes tasks. One that does not has room for one at least.
function room(l, t) {
  const caps = l?.caps ?? {}, max = caps.maxSessions, taken = running(l ?? {}) + (number(l?.queued) ?? 0), limits = [];
  const limit = (value, cap, text) => number(value) !== null && cap > 0 && limits.push({ share: value / cap, text });
  limit(l?.cpuPercent, caps.maxCpuPercent, () => t.of.cpu(percent(l.cpuPercent), percent(caps.maxCpuPercent)));
  limit(l?.memoryPercent, caps.maxMemoryPercent, () => t.of.memory(percent(l.memoryPercent), percent(caps.maxMemoryPercent)));
  limit(l && taken, max, () => t.of.sessions(taken, max));
  const queue = l?.cores > 0 ? (number(l.load1) ?? 0) / l.cores : 0;
  if (queue > 1) limits.push({ share: queue, text: () => t.of.load(Math.round(l.load1), l.cores) });
  if (!limits.length) return { slots: null, title: t.ready, detail: "" };
  const closest = limits.reduce((a, b) => (b.share > a.share ? b : a));
  if (!(max > 0)) return { slots: null, title: t.ready, detail: t.closest(closest.text()) };
  const left = max - taken, told = number(l.slots), slots = told ?? Math.max(1, Math.min(left, Math.round(max * (1 - closest.share))));
  // The disk has no share of a limit, but it holds a host back when it has space for no more sessions than this.
  const disk = told !== null && told < left && number(l.diskFree) !== null && caps.minFreeDiskGb > 0 && Math.floor((l.diskFree / GB - caps.minFreeDiskGb) / (caps.sessionDiskGb > 0 ? caps.sessionDiskGb : SESSION_DISK)) <= told;
  const held = disk ? t.of.disk(free(l.diskFree), needed(caps.minFreeDiskGb * GB)) : closest.text();
  return { slots, title: slots ? (slots < left ? t.roomAbout : t.room)(slots) : t.full, detail: (slots < left ? t.heldBy : t.closest)(held) };
}

function placement(n, now, t) {
  if (isDown(n)) return null;
  const used = number(n.load?.score), { reason } = n;
  if (!reason) {
    const { slots, title, detail } = room(n.load, t);
    return { kind: n.next ? "next" : "ready", wrong: false, reason: "", title, detail, action: n.next ? t.next : "", slots, used };
  }
  const calm = calmReasons.has(reason), unread = reason === "no_answer" || reason === "outdated";
  let detail = blockedBy(reason, n.load, t);
  if (reason === "no_answer") {
    const last = list(n.history).at(-1)?.at;
    detail = since(last, now, t) ? t.oldReading(since(last, now, t)) : t.noReadingYet;
  }
  return { kind: "blocked", wrong: !calm, reason, title: calm ? t.blocked : unread ? t.unknownLoad : t.full, detail, action: Object.hasOwn(t.actions, reason) ? t.actions[reason] : "", slots: unread ? null : 0, used: unread ? null : used };
}

// badge is the state of a host in a word. A daemon that runs but takes no tasks because something is wrong is not simply online.
function badge(n, p, t) {
  if (n.state === "draining") return { icon: n.state, label: t.restarting };
  if (n.state !== "active") return { icon: n.state || "", label: stateLabel(n.state, t) };
  if (p?.wrong) return { icon: "trouble", label: Object.hasOwn(t.trouble, p.reason) ? t.trouble[p.reason] : t.blocked };
  if (n.cluster?.rollout?.state === "failed") return { icon: "trouble", label: t.updateFailed };
  return { icon: "active", label: t.online };
}

function rolloutTitle(r, t) {
  const label = word(t.rollout, r.state), from = version(r.from), to = version(r.to);
  // Draining replaces a daemon by one of the same version.
  if (!from || !to || from === to) return [label, to || from].filter(Boolean).join(" ");
  return t.with(label, from, to);
}

function cluster(c, now, t) {
  if (!c?.balancerPid) return null;
  const r = c.rollout;
  return {
    balancerPid: c.balancerPid, title: t.balancer(c.balancerPid),
    members: list(c.members).map(m => ({
      key: String(m.pid), pid: m.pid, version: version(m.version), state: m.state || "", stateLabel: stateLabel(m.state, t), receives: m.state === "active",
      uptime: since(m.startedAt, now, t),
      facts: ["workers", "runningSessions", "terminals", "scripts"].filter(key => number(m[key]) !== null).map(key => ({ key, label: t[key], value: String(m[key]) })),
    })),
    rollout: r ? { state: r.state || "", title: rolloutTitle(r, t), error: r.error || "", action: r.state === "failed" ? t.actions.rollout : "" } : null,
  };
}

function host(n, now, t) {
  const s = n.status, l = n.load, facts = [];
  const fact = (key, value) => value != null && facts.push({ key, label: t[key], value: String(value) });
  if (s) {
    fact("sessions", s.sessions);
    fact("workers", s.workers);
    fact("terminals", s.terminals);
  }
  if (l) {
    fact("queued", l.queued);
    fact("disk", number(l.diskFree) === null ? null : free(l.diskFree));
    fact("cores", l.cores || null);
  }
  const p = placement(n, now, t), name = n.name || n.id || n.serverId || UNKNOWN, { icon, label } = badge(n, p, t);
  return {
    key: n.id || "self", name, self: !n.id, state: n.state || "", stateLabel: label, icon,
    attention: isDown(n) || Boolean(p?.wrong) || n.cluster?.rollout?.state === "failed",
    version: version(n.version), uptime: s ? duration(s.uptimeSec, t) : "",
    problem: isDown(n) ? t.problems[n.state] : "", action: isDown(n) ? t.actions[n.state] : "", error: n.error || "",
    metrics: metrics(n, now, t), facts, placement: p, cluster: cluster(n.cluster, now, t),
    search: [name, n.serverId, n.version, label].filter(Boolean).join(" ").toLowerCase(),
  };
}

/** @returns {Fleet} */
export function fleetModel(status, t) {
  const now = Date.parse(status?.collectedAt) || 0, nodes = list(status?.nodes), hosts = nodes.map(n => host(n, now, t));
  const total = pick => nodes.reduce((sum, n) => sum + (number(pick(n)) ?? 0), 0), next = hosts[nodes.findIndex(n => n.next)];
  return {
    collectedAt: now, hosts,
    summary: {
      hosts: hosts.length, online: nodes.filter(n => !isDown(n)).length, attention: hosts.filter(h => h.attention).map(h => h.name),
      running: total(n => (n.load ? running(n.load) : n.status?.runningSessions)), slots: hosts.reduce((sum, h) => sum + (h.placement?.slots ?? 0), 0),
      queued: total(n => n.load?.queued), next: next?.name || "", nextRoom: next?.placement?.title || "", why: status?.why || "",
    },
  };
}
