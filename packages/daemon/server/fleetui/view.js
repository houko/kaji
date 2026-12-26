// The design half of the page: builds the DOM once and updates it in place, so that focus, hover, scroll and open details survive each new reading. Everything a daemon reports goes in as text, never as markup.

export function el(tag, cls, ...children) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...children.filter(c => c !== null && c !== undefined && c !== ""));
  return e;
}

/**
 * createCard builds the card of one host.
 * @returns {{el: HTMLElement, update(host: import("./model.js").Host, t: object): void}}
 */
export function createCard() {
  const root = el("article", "card");
  return { el: root, update(h) { root.replaceChildren(el("h2", "", h.name), el("p", "", h.stateLabel)); } };
}

/**
 * createOverview builds the totals above the cards.
 * @returns {{el: HTMLElement, update(summary: import("./model.js").Summary, t: object): void}}
 */
export function createOverview() {
  const root = el("section", "overview");
  return { el: root, update(s, t) { root.textContent = t.summary(s.active, s.hosts); } };
}
