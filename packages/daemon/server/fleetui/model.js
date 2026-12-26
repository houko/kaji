// The data half of the page: turns a FleetStatus of packages/protocol/fleet.go into what the view shows, texts included. It knows neither the DOM nor the clock, so Node can test it.

/**
 * @typedef {{at: number, value: number|null}} Point  at is in ms; a null value is a gap
 * @typedef {{key: "cpu"|"memory"|"sessions", label: string, value: number|null, text: string, limit: number, limitText: string, max: number, over: boolean, series: Point[]}} Metric
 * @typedef {{key: string, label: string, value: string}} Fact
 * @typedef {{kind: "next"|"ready"|"blocked", reason: string, title: string, detail: string, used: number|null}} Placement  used is the share of its limits, 1 is full
 * @typedef {{key: string, pid: number, version: string, state: string, stateLabel: string, uptime: string, receives: boolean, facts: Fact[]}} Member
 * @typedef {{state: string, title: string, error: string}} Rollout
 * @typedef {{balancerPid: number, title: string, members: Member[], rollout: Rollout|null}} Cluster
 * @typedef {{key: string, name: string, self: boolean, state: string, stateLabel: string, attention: boolean, version: string, uptime: string, error: string, metrics: Metric[], facts: Fact[], placement: Placement|null, cluster: Cluster|null, search: string}} Host
 * @typedef {{hosts: number, active: number, attention: number, running: number, capacity: number, sessions: number, queued: number, next: string}} Summary
 * @typedef {{collectedAt: number, summary: Summary, hosts: Host[]}} Fleet
 */

const percent = v => `${Math.round(v)}%`;
const version = v => (v ? "v" + v.replace(/^v/, "") : "");

export function duration(sec) {
  sec = Math.max(0, Math.floor(sec));
  const d = Math.floor(sec / 86400), h = Math.floor(sec / 3600) % 24, m = Math.floor(sec / 60) % 60;
  return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : m ? `${m}m` : `${sec}s`;
}

function metrics(n, t) {
  const l = n.load;
  if (!l) return [];
  const series = pick => (n.history || []).map(s => ({ at: Date.parse(s.at), value: pick(s) ?? null }));
  const share = (key, label, value, limit, pick) => ({ key, label, value: value ?? null, text: value == null ? "–" : percent(value), limit, limitText: percent(limit), max: 100, over: value != null && value >= limit, series: series(pick) });
  const running = l.running + l.reserved, most = l.caps.maxSessions;
  return [
    share("cpu", t.cpu, l.cpuPercent, l.caps.maxCpuPercent, s => s.cpuPercent),
    share("memory", t.memory, l.memoryPercent, l.caps.maxMemoryPercent, s => s.memoryPercent),
    { key: "sessions", label: t.runningSessions, value: running, text: String(running), limit: most, limitText: String(most), max: most, over: running >= most, series: series(s => s.running) },
  ];
}

function placement(n, t) {
  if (n.state === "offline" || n.state === "failed") return null;
  const used = n.load ? n.load.score : null;
  if (n.reason) return { kind: "blocked", reason: n.reason, title: t.blocked, detail: t.reasons[n.reason] || n.reason, used };
  return { kind: n.next ? "next" : "ready", reason: "", title: n.next ? t.next : t.ready, detail: used === null ? "" : t.load(percent(used * 100)), used };
}

function cluster(c, now, t) {
  if (!c) return null;
  const r = c.rollout;
  return {
    balancerPid: c.balancerPid, title: t.balancer(c.balancerPid),
    members: c.members.map(m => ({
      key: String(m.pid), pid: m.pid, version: version(m.version), state: m.state, stateLabel: t[m.state] || m.state, receives: m.state === "active",
      uptime: duration((now - Date.parse(m.startedAt)) / 1000),
      facts: ["workers", "runningSessions", "terminals", "scripts"].map(key => ({ key, label: t[key], value: String(m[key]) })),
    })),
    rollout: r ? { state: r.state, title: t.with(t.rollout[r.state] || r.state, r.from.replace(/^v/, ""), r.to.replace(/^v/, "")), error: r.error || "" } : null,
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
    fact("disk", l.diskFree == null ? null : `${Math.floor(l.diskFree / 2 ** 30)} GB`);
    fact("cores", l.cores);
  }
  const p = placement(n, t), down = n.state === "failed" || n.state === "offline";
  return {
    key: n.id || "self", name: n.name, self: n.id === "", state: n.state, stateLabel: t[n.state] || n.state,
    attention: down || p?.kind === "blocked" || n.cluster?.rollout?.state === "failed",
    version: version(n.version), uptime: s ? duration(s.uptimeSec) : "", error: n.error || "",
    metrics: metrics(n, t), facts, placement: p, cluster: cluster(n.cluster, now, t),
    search: [n.name, n.serverId, n.version, t[n.state]].filter(Boolean).join(" ").toLowerCase(),
  };
}

/** @returns {Fleet} */
export function fleetModel(status, t) {
  const now = Date.parse(status.collectedAt), hosts = status.nodes.map(n => host(n, now, t));
  const total = pick => status.nodes.reduce((sum, n) => sum + (pick(n) || 0), 0);
  return {
    collectedAt: now, hosts,
    summary: {
      hosts: hosts.length, active: hosts.filter(h => h.state === "active").length, attention: hosts.filter(h => h.attention).length,
      running: total(n => n.load && n.load.running + n.load.reserved), capacity: total(n => n.load?.caps.maxSessions),
      sessions: total(n => n.status?.sessions), queued: total(n => n.load?.queued), next: status.nodes.find(n => n.next)?.name || "",
    },
  };
}
