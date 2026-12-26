// The interactive half of the page: reads the data, keeps the choices of the reader and hands the model to the view.
import { fleetModel } from "./model.js";
import { createCard, createOverview, el } from "./view.js";
import { pickLanguage, words } from "./words.js";

const t = words[pickLanguage("", navigator.languages)];
const overview = createOverview(), grid = el("section", "grid"), cards = new Map();
document.getElementById("app").append(overview.el, grid);

async function refresh() {
  const fleet = fleetModel(await (await fetch("status.json")).json(), t);
  overview.update(fleet.summary, t);
  for (const h of fleet.hosts) {
    if (!cards.has(h.key)) cards.set(h.key, createCard());
    cards.get(h.key).update(h, t);
  }
  grid.replaceChildren(...fleet.hosts.map(h => cards.get(h.key).el));
}
refresh();
