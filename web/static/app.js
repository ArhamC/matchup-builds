// Matchup Builds page. Plain JavaScript, no build step. Names from the API
// are inserted with textContent, never innerHTML.

const CDN = "https://ddragon.leagueoflegends.com/cdn";
const $ = (id) => document.getElementById(id);

let meta = null;
const champsByKey = new Map();
let opponent = 0; // champion key of the lane opponent, 0 = none picked

async function api(path) {
  const res = await fetch(path);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `Request failed (${res.status})`);
  return data;
}

// ---------- icons ----------

function img(src, alt, cls = "icon") {
  const el = document.createElement("img");
  el.src = src;
  el.alt = alt;
  el.title = alt;
  el.className = cls;
  el.loading = "lazy";
  return el;
}

const champSrc = (key) => `${CDN}/${meta.version}/img/champion/${champsByKey.get(key).id}.png`;
const champImg = (key, cls) => champsByKey.has(key) ? img(champSrc(key), champsByKey.get(key).name, cls) : text("?");
const itemImg = (id, cls) => img(`${CDN}/${meta.version}/img/item/${id}.png`, meta.items[id] || `Item ${id}`, cls);
const runeImg = (id, cls) => {
  const r = meta.runes[id];
  return r ? img(`${CDN}/img/${r.icon}`, r.name, cls) : text(meta.shards[id] || "?");
};
const spellImg = (id) => {
  const s = meta.spells[id];
  return s ? img(`${CDN}/${meta.version}/img/spell/${s.image}`, s.name) : text(`Spell ${id}`);
};

function text(s, cls) {
  const el = document.createElement("span");
  el.textContent = s;
  if (cls) el.className = cls;
  return el;
}

const pct = (x) => `${x.toFixed(1)}%`;

// "54% WR · 23 games", greyed out when there are too few games to trust.
function statLine(stat) {
  const el = text(`${pct(stat.win_rate)} WR · ${stat.games} game${stat.games === 1 ? "" : "s"}`, "stat");
  if (!stat.reliable) {
    el.classList.add("low");
    el.title = "Few games: treat with caution";
  }
  return el;
}

// ---------- champion picker ----------

function renderGrid() {
  const q = $("champ-search").value.trim().toLowerCase();
  const grid = $("champ-grid");
  grid.replaceChildren();
  for (const c of meta.champions) {
    if (q && !c.name.toLowerCase().includes(q)) continue;
    const b = document.createElement("button");
    b.type = "button";
    b.className = "champ" + (c.key === opponent ? " picked" : "");
    b.setAttribute("aria-pressed", String(c.key === opponent));
    b.append(img(champSrc(c.key), c.name, "champ-img"), text(c.name));
    b.addEventListener("click", () => pick(c.key));
    grid.append(b);
  }
}

function pick(key) {
  opponent = key;
  $("champ-search").value = "";
  update();
  if (key) $("result").scrollIntoView({ behavior: "smooth", block: "start" });
}

$("champ-search").addEventListener("input", renderGrid);
$("champ-search").addEventListener("keydown", (e) => {
  if (e.key !== "Enter") return;
  const first = $("champ-grid").querySelector(".champ");
  if (first) first.click();
});
$("clear").addEventListener("click", () => pick(0));

function update() {
  renderGrid();
  history.replaceState(null, "", opponent ? `?vs=${opponent}` : location.pathname);
  loadBuild();
}

// ---------- the recommendation ----------

let buildRequest = 0;

async function loadBuild() {
  const box = $("result");
  if (!opponent) {
    box.hidden = true;
    return;
  }
  const key = opponent;
  const id = ++buildRequest;
  let b;
  try {
    b = await api(`/api/build?vs=${key}`);
  } catch (err) {
    box.hidden = false;
    $("result-title").textContent = err.message;
    return;
  }
  if (id !== buildRequest) return; // a newer pick is loading

  box.hidden = false;
  $("result-icon").src = champSrc(key);
  $("result-icon").alt = champsByKey.get(key).name;
  $("result-title").textContent = `vs ${champsByKey.get(key).name}`;
  $("result-sub").textContent = `${b.games} game${b.games === 1 ? "" : "s"} · ${pct(b.win_rate)} win rate`;

  const warn = $("result-warn");
  warn.hidden = b.games >= 5;
  warn.textContent = b.games === 0
    ? "No games against this champion yet."
    : "Only a few games here, so take this with a grain of salt.";

  renderRunes(b.runes);
  renderPath(b.path);
  renderChoice("start", b.start, (s) => s.ids.map(id => itemImg(id)));
  renderChoice("boots", b.boots, (s) => [itemImg(s.ids[0])]);
  renderChoice("spells", b.spells, (s) => s.ids.map(spellImg));
  renderChoice("skills", b.skills, (s) => [text(s.key.replaceAll(">", " › "), "skill")]);
}

function runePage(page, big) {
  const el = document.createElement("div");
  el.className = "rune-page" + (big ? " big" : "");
  const primary = document.createElement("div");
  primary.className = "tree";
  primary.append(runeImg(page.primary_style, "tree-icon"), runeImg(page.perks[0], "keystone"),
    ...page.perks.slice(1, 4).map(id => runeImg(id)));
  const secondary = document.createElement("div");
  secondary.className = "tree";
  secondary.append(runeImg(page.sub_style, "tree-icon"), ...page.perks.slice(4).map(id => runeImg(id)));
  const shards = text(page.shards.map(id => meta.shards[id] || id).join(" · "), "shards");
  el.append(primary, secondary, shards, statLine(page));
  if (big) {
    const names = text(page.perks.map(id => meta.runes[id]?.name).filter(Boolean).join(", "), "rune-names");
    el.insertBefore(names, shards);
  }
  return el;
}

function renderRunes(pages) {
  $("runes").replaceChildren(...(pages.length ? [runePage(pages[0], true)] : [text("—")]));
  $("runes-alt").replaceChildren(...pages.slice(1, 4).map(p => runePage(p, false)));
  $("runes-alt").closest("details").hidden = pages.length < 2;
}

function renderPath(path) {
  const box = $("path");
  box.replaceChildren();
  if (!path.length) {
    box.append(text("—"));
    return;
  }
  path.forEach((slot, i) => {
    if (i > 0) box.append(text("›", "arrow"));
    const step = document.createElement("div");
    step.className = "step";
    step.append(itemImg(slot.best.ids[0], "item-big"), text(meta.items[slot.best.ids[0]] || "", "item-name"), statLine(slot.best));
    if (slot.alternatives.length) {
      const alts = document.createElement("div");
      alts.className = "step-alts";
      alts.append(text("or "), ...slot.alternatives.map(a => {
        const icon = itemImg(a.ids[0], "icon small");
        icon.title = `${meta.items[a.ids[0]]}: ${pct(a.win_rate)} WR · ${a.games} games`;
        return icon;
      }));
      step.append(alts);
    }
    box.append(step);
  });
}

function renderChoice(id, stats, icons) {
  const box = $(id);
  if (!stats.length) {
    box.replaceChildren(text("—"));
    return;
  }
  const row = document.createElement("div");
  row.className = "icons";
  row.append(...icons(stats[0]));
  box.replaceChildren(row, statLine(stats[0]));
}

// ---------- tables ----------

function cell(...children) {
  const td = document.createElement("td");
  td.append(...children);
  return td;
}

function numCell(s) {
  const td = cell(text(s));
  td.className = "num";
  return td;
}

function wrCell(wr) {
  const td = numCell(pct(wr));
  td.classList.add(wr >= 52 ? "good" : wr <= 48 ? "bad" : "even");
  return td;
}

async function loadMatchups() {
  const matchups = await api("/api/matchups");
  $("matchups").querySelector("tbody").replaceChildren(...matchups.map(m => {
    const tr = document.createElement("tr");
    const c = champsByKey.get(m.champion);
    tr.dataset.search = (c?.name || "").toLowerCase();
    tr.tabIndex = 0;
    tr.append(
      cell(champImg(m.champion), text(c?.name || "?")),
      numCell(m.games), wrCell(m.win_rate),
      cell(m.keystone ? runeImg(m.keystone) : text("—")),
      cell(m.first_item ? itemImg(m.first_item) : text("—")),
    );
    tr.addEventListener("click", () => pick(m.champion));
    tr.addEventListener("keydown", (e) => { if (e.key === "Enter") pick(m.champion); });
    return tr;
  }));
  $("matchups-empty").hidden = matchups.length > 0;
  filterMatchups();
}

function filterMatchups() {
  const q = $("matchup-search").value.trim().toLowerCase();
  for (const tr of $("matchups").querySelectorAll("tbody tr")) {
    tr.hidden = q && !tr.dataset.search.includes(q);
  }
}
$("matchup-search").addEventListener("input", filterMatchups);

async function loadPlayers() {
  const players = await api("/api/players");
  $("players").querySelector("tbody").replaceChildren(...players.map(p => {
    const tr = document.createElement("tr");
    const tier = p.tier.charAt(0) + p.tier.slice(1).toLowerCase();
    tr.append(cell(text(p.name)), cell(text(p.platform)), cell(text(`${tier} ${p.lp} LP`)),
      numCell(p.mastery.toLocaleString()), numCell(p.games), wrCell(p.win_rate));
    return tr;
  }));
}

// ---------- start ----------

async function start() {
  try {
    meta = await api("/api/meta");
  } catch (err) {
    $("summary").textContent = `Can't load data: ${err.message}`;
    return;
  }
  for (const c of meta.champions) champsByKey.set(c.key, c);
  document.title = `${meta.champion.name} Matchup Builds`;
  $("champ-name").textContent = meta.champion.name;
  $("champ-icon").src = `${CDN}/${meta.version}/img/champion/${meta.champion.id}.png`;
  $("champ-icon").alt = meta.champion.name;
  const patches = meta.patches.length > 1
    ? `patches ${meta.patches[0]}–${meta.patches[meta.patches.length - 1]}`
    : meta.patches.length ? `patch ${meta.patches[0]}` : "";
  $("summary").textContent = meta.games
    ? `Best runes and builds from ${meta.games.toLocaleString()} ranked games by top ${meta.champion.name} one-tricks (${pct(meta.win_rate)} win rate${patches ? ", " + patches : ""}).`
    : "No games collected yet.";

  // Restore a shared link like ?vs=122
  const vs = Number(new URLSearchParams(location.search).get("vs"));
  opponent = champsByKey.has(vs) ? vs : 0;
  update();

  loadMatchups().catch(() => {});
  loadPlayers().catch(() => {});
}

start();
