// The charts of the page, drawn as SVG.

/**
 * createChart draws one metric over time with its limit, and updates in place.
 * @returns {{el: Element, update(metric: import("./model.js").Metric, t: object): void}}
 */
export function createChart() {
  const root = document.createElement("div");
  root.className = "chart";
  return { el: root, update(m) { root.textContent = `${m.text} / ${m.limitText}`; } };
}
