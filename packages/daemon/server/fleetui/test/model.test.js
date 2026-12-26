import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { duration, fleetModel } from "../model.js";
import { words } from "../words.js";

const fixture = JSON.parse(readFileSync(new URL("../testdata/fleet.json", import.meta.url), "utf8"));
const now = Date.parse(fixture.collectedAt);
const GB = 2 ** 30;
const caps = { maxSessions: 4, maxCpuPercent: 80, maxMemoryPercent: 85, minFreeDiskGb: 10 };
const load = over => ({ cores: 8, cpuPercent: 20, memoryPercent: 30, diskFree: 100 * GB, running: 1, reserved: 0, workers: 1, queued: 0, caps, score: 0.25, accepting: true, ...over });
const node = over => ({ id: "a", serverId: "kaji-a", name: "a", version: "1.2.3", state: "active", load: load(), ...over });
const one = (n, t = words.en) => fleetModel({ collectedAt: fixture.collectedAt, nodes: [n] }, t).hosts[0];
const blocked = (reason, over, t) => one(node({ reason, load: load(over) }), t).placement.detail;
const at = ms => new Date(now + ms).toISOString();
const sample = (ms, cpuPercent = 5) => ({ at: at(ms), cpuPercent, memoryPercent: 6, running: 1 });
const points = (n, key = "cpu") => one(n).metrics.find(m => m.key === key).series.map(p => [p.at - now, p.value]);

// wellFormed checks what the JSDoc of model.js promises to the view.
function wellFormed(fleet) {
  const text = (v, what) => { assert.equal(typeof v, "string", what); assert.doesNotMatch(v, /undefined|null|NaN|Infinity|\[object/, what); };
  const maybeNumber = (v, what) => assert.ok(v === null || Number.isFinite(v), `${what}: ${v}`);
  assert.ok(Number.isFinite(fleet.collectedAt));
  for (const [key, v] of Object.entries(fleet.summary)) key === "next" ? text(v, key) : assert.ok(Number.isFinite(v), key);
  for (const h of fleet.hosts) {
    for (const key of ["key", "name", "state", "stateLabel", "version", "uptime", "error", "search"]) text(h[key], `${h.key}.${key}`);
    assert.equal(typeof h.attention, "boolean");
    for (const m of h.metrics) {
      for (const key of ["label", "text", "limitText"]) text(m[key], `${m.key}.${key}`);
      maybeNumber(m.value, m.key);
      assert.ok(m.limit > 0 && m.max > 0 && Number.isFinite(m.max), `${m.key} ${m.limit} of ${m.max}`);
      m.series.forEach((p, i) => {
        maybeNumber(p.value, m.key);
        assert.ok(Number.isFinite(p.at) && (!i || p.at > m.series[i - 1].at), `${m.key} point ${i}`);
      });
    }
    for (const f of [...h.facts, ...(h.cluster?.members ?? []).flatMap(m => m.facts)]) { text(f.label, f.key); text(f.value, f.key); }
    if (h.placement) { text(h.placement.title, "title"); text(h.placement.detail, "detail"); maybeNumber(h.placement.used, "used"); }
    for (const m of h.cluster?.members ?? []) for (const key of ["key", "version", "state", "stateLabel", "uptime"]) text(m[key], key);
    if (h.cluster?.rollout) for (const key of ["state", "title", "error"]) text(h.cluster.rollout[key], key);
  }
}

test("the fixture in every language", () => {
  for (const t of Object.values(words)) wellFormed(fleetModel(fixture, t));
  const { summary, hosts } = fleetModel(fixture, words.en);
  assert.deepEqual(summary, { hosts: 8, active: 4, attention: 4, running: 22, capacity: 66, sessions: 84, queued: 4, next: "oracle" });
  assert.deepEqual(hosts.map(h => [h.name.slice(0, 10), h.state, h.attention, h.placement && `${h.placement.kind}: ${h.placement.detail}`]), [
    ["build-serv", "active", false, "ready: 62% of its limits"],
    ["oracle", "active", false, "next: 26% of its limits"],
    ["macbook-pr", "active", true, "blocked: CPU 146%, limit 80%"],
    ["mac-studio", "updating", false, "blocked: restarting"],
    ["macbook-ai", "active", true, "blocked: memory 89%, limit 85%"],
    ["ci-runner", "draining", false, "blocked: restarting"],
    ["gpu-box", "failed", true, null],
    ["blackmac", "offline", true, null],
  ]);
});

test("each host of the fixture", () => {
  const [build, oracle, pro, studio, air, ci, gpu, black] = fleetModel(fixture, words.en).hosts;
  assert.ok(build.self && build.key === "self" && !oracle.self);
  assert.equal(build.uptime, "3d 4h");
  assert.equal(build.cluster.rollout.title, "Replaced v0.2.0.128 with v0.2.0.129");
  assert.ok(build.metrics.every(m => m.series.length >= 180 && !m.over));
  assert.equal(oracle.placement.kind, "next");
  const [cpu, , sessions] = pro.metrics;
  assert.deepEqual([cpu.over, cpu.text, cpu.limitText, cpu.max], [true, "146%", "80%", 100]);
  assert.deepEqual([sessions.over, sessions.text, sessions.limitText, sessions.max], [true, "12", "12", 12]);
  assert.equal(pro.facts.find(f => f.key === "disk").value, "14 GB");
  assert.ok(studio.cluster.members.some(m => m.receives) && studio.cluster.members.some(m => !m.receives));
  assert.ok(air.metrics[0].series.some(p => p.value === null), "the gap of the history is drawn");
  assert.match(air.cluster.rollout.error, /did not become ready/);
  assert.equal(ci.cluster, null);
  for (const h of [gpu, black]) assert.ok(h.error && !h.metrics.length && !h.facts.length && h.uptime === "" && h.placement === null, h.name);
});

test("the numbers behind a refusal", () => {
  assert.equal(blocked("cpu", { cpuPercent: 146 }), "CPU 146%, limit 80%");
  assert.equal(blocked("memory", { memoryPercent: 85 }), "memory 85%, limit 85%");
  assert.equal(blocked("sessions", { running: 3, reserved: 1 }), "4 of 4 sessions");
  assert.equal(blocked("disk", { diskFree: 8 * GB }), "8 GB of disk free, needs 10 GB");
  assert.equal(blocked("disk", { diskFree: 9.99 * GB }), "9.9 GB of disk free, needs 10 GB");
  assert.equal(blocked("cpu", { cpuPercent: 146 }, words.zh), "CPU 146%，上限 80%");
  assert.equal(blocked("memory", { memoryPercent: 89 }, words.ja), "メモリ 89%、上限 85%");
});

test("a host that is below its cap but not reopened yet", () => {
  assert.equal(blocked("cpu", { cpuPercent: 75 }), "CPU 75%, resumes at 70%");
  assert.equal(blocked("cpu", { cpuPercent: 70.2 }), "CPU 71%, resumes at 70%");
  assert.equal(blocked("memory", { memoryPercent: 6, caps: { ...caps, maxMemoryPercent: 8 } }), "memory 6%, resumes at 4%");
  assert.equal(blocked("disk", { diskFree: 11.5 * GB }), "11 GB of disk free, needs 12 GB");
});

test("a reading just below the limit never reads as if it were at it", () => {
  assert.equal(blocked("cpu", { cpuPercent: 79.7 }), "CPU 80%, resumes at 70%");
});

test("a refusal without numbers that explain it", () => {
  for (const reason of ["cpu", "memory", "disk", "sessions"]) {
    assert.equal(one(node({ reason, load: null })).placement.detail, words.en.reasons[reason], reason);
    assert.equal(blocked(reason, { caps: undefined }), words.en.reasons[reason], reason);
    assert.equal(blocked(reason, {}), words.en.reasons[reason], `${reason} with room`);
  }
  assert.equal(blocked("cpu", { cpuPercent: null }), "CPU limit reached");
  assert.equal(one(node({ reason: "outdated", load: null })).placement.detail, "its daemon needs an update");
  assert.equal(blocked("quota", {}), "quota");
  assert.equal(blocked("constructor", {}), "constructor");
});

test("a tainted host names its taints", () => {
  assert.equal(blocked("taint", { caps: { ...caps, taints: ["ci", "team=web"] } }), "only for tasks that tolerate ci, team=web");
  for (const taints of [undefined, null, []]) assert.equal(blocked("taint", { caps: { ...caps, taints } }), words.en.reasons.taint);
});

test("a host that is turned off, tainted or restarts is no reason to look", () => {
  assert.equal(one(node({ reason: "taint" })).attention, false);
  assert.equal(one(node({ reason: "draining" })).attention, false);
  assert.equal(one(node({ reason: "off" })).attention, false);
  assert.equal(one(node({ reason: "outdated" })).attention, true);
});

test("answers with parts missing", () => {
  for (const status of [undefined, null, {}, { nodes: null }, { collectedAt: "?", nodes: [] }]) {
    const fleet = fleetModel(status, words.en);
    wellFormed(fleet);
    assert.deepEqual(fleet.hosts, []);
  }
  for (const n of [
    {}, { id: "x", state: "active" }, node({ load: {} }), node({ load: load({ caps: {} }) }), node({ load: load({ cpuPercent: null, memoryPercent: null, diskFree: null, reserved: undefined }) }),
    node({ load: load({ caps: { maxSessions: 0, maxCpuPercent: 0, maxMemoryPercent: 0 }, running: 0 }) }), node({ status: {} }), node({ history: [{}, null, { at: "?" }] }),
    node({ cluster: { balancerPid: 1, members: null, rollout: {} } }), node({ cluster: { balancerPid: 1, members: [{ pid: 2 }] } }), node({ cluster: {} }), node({ state: "sleeping" }), node({ state: "toString" }),
  ]) for (const t of Object.values(words)) wellFormed(fleetModel({ collectedAt: fixture.collectedAt, nodes: [n] }, t));
});

test("what an older daemon does not know", () => {
  const h = one(node({ load: null, reason: "outdated", status: { uptimeSec: 60, sessions: 5, runningSessions: 2, terminals: 0 } }));
  assert.deepEqual(h.metrics, []);
  assert.deepEqual(h.facts.map(f => [f.key, f.value]), [["sessions", "5"], ["runningSessions", "2"], ["terminals", "0"]]);
  assert.equal(one(node({ state: "sleeping" })).stateLabel, "sleeping");
  assert.equal(one(node({ version: undefined })).version, "");
  assert.equal(one(node({ version: "dev" })).version, "dev");
});

test("a limit that is not known", () => {
  const [cpu, , sessions] = one(node({ load: load({ caps: {}, cpuPercent: 120, running: 3 }), history: [{ ...sample(-10_000), running: 7 }] })).metrics;
  assert.deepEqual([cpu.limitText, cpu.over, cpu.limit], ["–", false, 100]);
  assert.deepEqual([sessions.limitText, sessions.over, sessions.max, sessions.limit], ["–", false, 8, 8]);
});

test("the members of a cluster", () => {
  const { cluster } = one(node({ cluster: { balancerPid: 1, members: [
    { pid: 2, state: "active", startedAt: "0001-01-01T00:00:00Z", workers: 3 }, { pid: 3, version: "1.2.3", state: "standby", startedAt: at(5000) }, { pid: 4, version: "1.2.3", state: "draining", startedAt: at(-90_000) },
  ] } }));
  assert.deepEqual(cluster.members.map(m => [m.version, m.stateLabel, m.receives, m.uptime]), [["", words.en.active, true, ""], ["v1.2.3", words.en.standby, false, "0s"], ["v1.2.3", words.en.draining, false, "1m"]]);
  assert.deepEqual(cluster.members[0].facts.map(f => f.key), ["workers"]);
  assert.equal(cluster.rollout, null);
});

test("the title of a rollout", () => {
  const title = (from, to, t) => one(node({ cluster: { balancerPid: 1, rollout: { state: "running", from, to } } }), t).cluster.rollout.title;
  assert.equal(title("1.0", "1.1"), "Replacing v1.0 with v1.1");
  assert.equal(title("1.0", "1.1", words.zh), "正在替换：v1.0 → v1.1");
  assert.equal(title("1.0", "1.0"), "Replacing v1.0");
  assert.equal(title("1.0", ""), "Replacing v1.0");
  assert.equal(title(), "Replacing");
});

test("a series ends with the current value", () => {
  assert.deepEqual(points(node({ history: [sample(-20_000), sample(-10_000)] })), [[-20_000, 5], [-10_000, 5], [0, 20]]);
  assert.deepEqual(points(node({ history: [sample(-10_000), sample(-1000)] })), [[-10_000, 5], [0, 20]], "a sample as fresh as the reading");
  assert.deepEqual(points(node({ history: null })), [[0, 20]]);
});

test("a series has a gap where the host did not answer", () => {
  assert.deepEqual(points(node({ history: [sample(-100_000), sample(-10_000)] })), [[-100_000, 5], [-90_000, null], [-10_000, 5], [0, 20]]);
  assert.deepEqual(points(node({ history: [sample(-100_000)] })), [[-100_000, 5], [-90_000, null], [0, 20]]);
  assert.deepEqual(points(node({ history: [sample(-30_000, null), sample(-20_000)] })), [[-30_000, null], [-20_000, 5], [0, 20]]);
});

test("a host out of reach keeps the series from before", () => {
  const h = one(node({ state: "offline", reason: "offline", error: "refused", load: null, history: [sample(-300_000), sample(-290_000)] }));
  const cpu = h.metrics[0];
  assert.deepEqual([cpu.value, cpu.text, cpu.over, h.placement, h.error], [null, "–", false, null, "refused"]);
  assert.deepEqual(cpu.series.map(p => [p.at - now, p.value]), [[-300_000, 5], [-290_000, 5], [0, null]]);
});

test("duration", () => {
  const cases = [
    [0, "0s", "0秒", "0秒"], [40, "40s", "40秒", "40秒"], [60, "1m", "1分钟", "1分"], [5400, "1h 30m", "1小时30分钟", "1時間30分"], [7200, "2h", "2小时", "2時間"],
    [273_600, "3d 4h", "3天4小时", "3日4時間"], [86_400 + 120, "1d", "1天", "1日"], [-5, "0s", "0秒", "0秒"], [59.9, "59s", "59秒", "59秒"],
  ];
  for (const [sec, en, zh, ja] of cases) {
    assert.deepEqual([duration(sec), duration(sec, words.en), duration(sec, words.zh), duration(sec, words.ja)], [en, en, zh, ja], String(sec));
  }
  for (const sec of [undefined, null, NaN, Infinity]) assert.equal(duration(sec), "");
});
