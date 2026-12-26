// The charts of the page, drawn as SVG. A chart keeps its elements for life and only changes their attributes, so the crosshair stays where the reader holds it while new readings arrive.

const SVG = "http://www.w3.org/2000/svg", GAP_MS = 45000, TOP = 5, BOTTOM = 1, SIDE = 4;
let charts = 0;

/** svg makes an SVG element with its attributes. */
export function svg(tag, attrs = {}, ...children) {
  const e = document.createElementNS(SVG, tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  e.append(...children);
  return e;
}

// runs splits a series where a reading is missing or two readings are too far apart to be joined.
function runs(series) {
  const out = [];
  let run = null, last = 0;
  for (const p of series) {
    if (p.value === null || !Number.isFinite(p.at)) { run = null; continue; }
    if (!run || p.at - last > GAP_MS) out.push(run = []);
    run.push(p);
    last = p.at;
  }
  return out;
}

// thin leaves the lowest and the highest reading of every step of the time axis, so that a peak stays visible when there are more readings than pixels. The steps start at fixed times, so the line does not flicker as it moves on.
function thin(run, step) {
  if (run.length < 4 || step <= run[1].at - run[0].at) return run;
  const out = [run[0]];
  for (let i = 1; i < run.length - 1;) {
    const bin = Math.floor(run[i].at / step);
    let low = run[i], high = run[i];
    for (; i < run.length - 1 && Math.floor(run[i].at / step) === bin; i++) {
      if (run[i].value < low.value) low = run[i];
      if (run[i].value > high.value) high = run[i];
    }
    out.push(...(low === high ? [low] : low.at < high.at ? [low, high] : [high, low]));
  }
  out.push(run.at(-1));
  return out;
}

/** minutesOf is the length of a series in whole minutes. */
export function minutesOf(series) {
  return series.length < 2 ? 0 : Math.max(1, Math.round((series.at(-1).at - series[0].at) / 60000));
}

/**
 * createChart draws one metric over time with its limit, and updates in place.
 * @returns {{el: Element, update(metric: import("./model.js").Metric, t: object): void}}
 */
export function createChart() {
  const id = `fleet-chart-${++charts}`;
  const over = svg("rect", { x: 0, y: 0 }), under = svg("rect", { x: 0 });
  const area = svg("path", { class: "area" }), areaOver = svg("path", { class: "area over", "clip-path": `url(#${id}-over)` });
  const line = svg("path", { class: "line", "clip-path": `url(#${id}-under)` }), lineOver = svg("path", { class: "line over", "clip-path": `url(#${id}-over)` });
  const base = svg("line", { class: "base", x1: 0 }), limit = svg("line", { class: "limit", x1: 0 });
  const now = svg("circle", { class: "dot", r: 3.5 }), cross = svg("line", { class: "cross", y1: 0 }), mark = svg("circle", { class: "dot", r: 4.5 });
  const held = svg("g", { class: "held" }, cross, mark);
  const plot = svg("svg", { role: "img" },
    svg("defs", {}, svg("clipPath", { id: `${id}-over` }, over), svg("clipPath", { id: `${id}-under` }, under)),
    base, area, areaOver, limit, line, lineOver, now, held);
  const empty = document.createElement("p"), tip = document.createElement("div"), tipValue = document.createElement("b"), tipTime = document.createElement("span");
  empty.className = "empty"; tip.className = "tip"; tip.append(tipValue, tipTime);
  const root = document.createElement("div");
  root.className = "chart";
  root.append(plot, empty, tip);

  let metric = null, points = [], width = 0, height = 0, start = 0, end = 1;
  let hold = null; // {x} while a pointer is over the chart, {at} while the keyboard reads it

  const x = at => SIDE + (at - start) / (end - start) * (width - 2 * SIDE);
  const y = v => height - BOTTOM - Math.min(1, Math.max(0, v / (metric.max || 1))) * (height - TOP - BOTTOM);
  const xy = p => `${x(p.at).toFixed(1)} ${y(p.value).toFixed(1)}`;

  function draw() {
    const drawn = metric && points.length > 1 && width > 0;
    if (!drawn) return showHeld();
    const floor = height - BOTTOM, cut = y(metric.limit) + 1.25; // a line that lies on its limit is over it
    const step = (end - start) / Math.max(1, width / 5);
    const parts = runs(metric.series).map(r => thin(r, step));
    plot.setAttribute("viewBox", `0 0 ${width} ${height}`);
    for (const e of [base, limit]) e.setAttribute("x2", width);
    for (const k of ["y1", "y2"]) { base.setAttribute(k, height - .5); limit.setAttribute(k, Math.round(y(metric.limit)) + .5); }
    over.setAttribute("width", width); over.setAttribute("height", cut);
    under.setAttribute("width", width); under.setAttribute("y", cut); under.setAttribute("height", Math.max(0, height - cut));
    const d = parts.map(r => `M${r.map(xy).join("L")}${r.length < 2 ? "h0" : ""}`).join("");
    const fill = parts.filter(r => r.length > 1).map(r => `M${x(r[0].at).toFixed(1)} ${floor}L${r.map(xy).join("L")}L${x(r.at(-1).at).toFixed(1)} ${floor}Z`).join("");
    line.setAttribute("d", d); lineOver.setAttribute("d", d); area.setAttribute("d", fill); areaOver.setAttribute("d", fill);
    place(now, points.at(-1));
    cross.setAttribute("y2", height);
    showHeld();
  }

  function place(dot, p) {
    dot.setAttribute("cx", x(p.at)); dot.setAttribute("cy", y(p.value));
    dot.classList.toggle("over", p.value >= metric.limit);
  }

  // heldIndex is the reading nearest to the crosshair.
  function heldIndex() {
    const at = hold.at ?? start + (hold.x - SIDE) / Math.max(1, width - 2 * SIDE) * (end - start);
    return points.reduce((best, p, i) => Math.abs(p.at - at) < Math.abs(points[best].at - at) ? i : best, 0);
  }

  function showHeld() {
    const on = hold !== null && metric && points.length > 1 && width > 0;
    root.classList.toggle("holding", !!on);
    if (!on) return;
    const p = points[heldIndex()], px = x(p.at);
    cross.setAttribute("x1", px); cross.setAttribute("x2", px);
    place(mark, p);
    tipValue.textContent = metric.key === "sessions" ? String(p.value) : `${Math.round(p.value)}%`;
    tipTime.textContent = new Date(p.at).toLocaleTimeString(document.documentElement.lang || [], { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
    tip.style.left = `${Math.min(Math.max(0, px - tip.offsetWidth / 2), Math.max(0, width - tip.offsetWidth))}px`;
  }

  function pointer(e) {
    root.classList.toggle("touch", e.pointerType !== "mouse");
    tip.setAttribute("aria-live", "off");
    hold = { x: e.clientX - plot.getBoundingClientRect().left };
    showHeld();
  }
  const release = () => { hold = null; showHeld(); };
  plot.addEventListener("pointerdown", pointer);
  plot.addEventListener("pointermove", pointer);
  plot.addEventListener("pointerleave", release);
  plot.addEventListener("pointercancel", release);
  plot.addEventListener("focus", () => {
    if (hold || !points.length || !plot.matches(":focus-visible")) return;
    root.classList.remove("touch");
    hold = { at: points.at(-1).at };
    showHeld();
  });
  plot.addEventListener("blur", release);
  plot.addEventListener("keydown", e => {
    if (e.key === "Escape") return release();
    const move = { ArrowLeft: -1, ArrowRight: 1, PageUp: -10, PageDown: 10, Home: -Infinity, End: Infinity }[e.key];
    if (!move || points.length < 2 || e.altKey || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    tip.setAttribute("aria-live", "polite");
    const from = hold ? heldIndex() : points.length - 1;
    hold = { at: points[Math.min(points.length - 1, Math.max(0, from + move))].at };
    showHeld();
  });
  new ResizeObserver(([e]) => { width = Math.floor(e.contentRect.width); height = Math.floor(e.contentRect.height); draw(); }).observe(root);

  return {
    el: root,
    update(m, t) {
      metric = m;
      points = m.series.filter(p => p.value !== null && Number.isFinite(p.at));
      const ready = points.length > 1;
      if (ready) { start = m.series[0].at; end = Math.max(start + 1, m.series.at(-1).at); }
      root.classList.toggle("none", !ready);
      const missing = m.value === null || !m.known ? t.noReading : t.collecting;
      if (empty.textContent !== missing) empty.textContent = missing;
      plot.setAttribute("aria-label", [`${m.label} ${m.value === null ? t.noReading : m.text}`, t.limitLine(m.limitText), ready ? t.lastMinutes(minutesOf(m.series)) : missing].join(", "));
      if (ready) plot.setAttribute("tabindex", "0"); else plot.removeAttribute("tabindex");
      draw();
    },
  };
}
