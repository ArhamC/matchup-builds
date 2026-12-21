// Matchup Builds page. Plain JavaScript, no build step. Names from the API
// are inserted with textContent, never innerHTML.

const CDN = "https://ddragon.leagueoflegends.com/cdn";
const $ = (id) => document.getElementById(id);

let meta = null;
const champsByKey = new Map();
// slots[0] is the lane opponent, slots[1..4] the rest of the enemy team.
const slots = [0, 0, 0, 0, 0];
let activeSlot = 0;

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

const champImg = (key, cls) => {
  const c = champsByKey.get(key);
  return c ? img(`${CDN}/${meta.version}/img/champion/${c.id}.png`, c.name, cls) : text("?");
};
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

function renderSlots() {
  const box = $("slots");
  box.replaceChildren();
  slots.forEach((key, i) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "slot" + (i === activeSlot ? " active" : "") + (key ? " filled" : "");
    b.setAttribute("aria-label", i === 0 ? "Lane opponent" : `Enemy ${i}`);
    if (key) b.append(champImg(key, "slot-img"));
    b.append(text(key ? champsByKey.get(key).name : i === 0 ? "Lane opponent" : "Enemy", "slot-label"));
    b.addEventListener("click", () => {
      if (activeSlot === i && key) {
        slots[i] = 0; // clicking the selected, filled slot clears it
        update();
      }
      activeSlot = i;
      renderSlots();
    });
    box.append(b);
  });
}

function renderGrid() {
  const q = $("champ-search").value.trim().toLowerCase();
  const grid = $("champ-grid");
  grid.replaceChildren();
  for (const c of meta.champions) {
    if (q && !c.name.toLowerCase().includes(q)) continue;
    const b = document.createElement("button");
    b.type = "button";
    b.className = "champ" + (slots.includes(c.key) ? " picked" : "");
    b.append(img(`${CDN}/${meta.version}/img/champion/${c.id}.png`, c.name, "champ-img"), text(c.name));
    b.addEventListener("click", () => pick(c.key));
    grid.append(b);
  }
}

function pick(key) {
  const existing = slots.indexOf(key);
  if (existing !== -1) slots[existing] = 0;
  slots[activeSlot] = key;
  // Move on to the next empty slot.
  const next = slots.findIndex((k, i) => !k && i > 0);
  if (next !== -1) activeSlot = next;
  $("champ-search").value = "";
  update();
}

$("champ-search").addEventListener("input", renderGrid);
$("champ-search").addEventListener("keydown", (e) => {
  if (e.key !== "Enter") return;
  const first = $("champ-grid").querySelector(".champ");
  if (first) first.click();
});
$("clear").addEventListener("click", () => {
  slots.fill(0);
  activeSlot = 0;
  update();
});

function update() {
  renderSlots();
  renderGrid();
  const params = new URLSearchParams();
  if (slots[0]) params.set("vs", slots[0]);
  const team = slots.slice(1).filter(Boolean);
  if (team.length) params.set("team", team.join(","));
  history.replaceState(null, "", params.toString() ? `?${params}` : location.pathname);
  loadBuild(params);
}

// ---------- the recommendation ----------

let buildRequest = 0;

async function loadBuild(params) {
  const box = $("result");
  if (!params.toString()) {
    box.hidden = true;
    return;
  }
  const id = ++buildRequest;
  let b;
  try {
    b = await api(`/api/build?${params}`);
  } catch (err) {
    box.hidden = false;
    $("result-title").textContent = err.message;
    return;
  }
  if (id !== buildRequest) return; // a newer pick is loading

  box.hidden = false;
  const lane = slots[0] ? champsByKey.get(slots[0]).name : null;
  $("result-title").textContent = b.mode === "matchup"
    ? `vs ${lane}`
    : lane ? `vs ${lane} and their team` : "vs this enemy team";
  $("result-sub").textContent = b.mode === "matchup"
    ? `${b.games} games · ${pct(b.win_rate)} win rate`
    : `${b.games} games, weighted by how similar their enemy team was · ${pct(b.win_rate)} win rate`;
  $("traits").replaceChildren(...b.traits.map(t => text(t, "trait")));

  const warn = $("result-warn");
  warn.hidden = b.games >= 5;
  warn.textContent = b.games === 0
    ? "No games in this matchup yet. Add enemy teammates to find similar games."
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
  const icons_ = document.createElement("div");
  icons_.className = "icons";
  icons_.append(...icons(stats[0]));
  box.replaceChildren(icons_, statLine(stats[0]));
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

async function loadTables() {
  const { matchups, comps } = await api("/api/matchups");
  const body = $("matchups").querySelector("tbody");
  body.replaceChildren(...matchups.map(m => {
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
    const open = () => {
      slots.fill(0);
      slots[0] = m.champion;
      activeSlot = 1;
      update();
      $("result").scrollIntoView({ behavior: "smooth" });
    };
    tr.addEventListener("click", open);
    tr.addEventListener("keydown", (e) => { if (e.key === "Enter") open(); });
    return tr;
  }));
  $("matchups-empty").hidden = matchups.length > 0;
  filterMatchups();

  $("comps").querySelector("tbody").replaceChildren(...comps.map(r => {
    const tr = document.createElement("tr");
    tr.append(cell(text(r.trait)), numCell(r.games), wrCell(r.win_rate),
      cell(r.keystone ? runeImg(r.keystone) : text("—")),
      cell(r.first_item ? itemImg(r.first_item) : text("—")));
    return tr;
  }));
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

  // Restore a shared link like ?vs=122&team=238,22
  const params = new URLSearchParams(location.search);
  const vs = Number(params.get("vs"));
  if (champsByKey.has(vs)) slots[0] = vs;
  (params.get("team") || "").split(",").map(Number).filter(k => champsByKey.has(k)).slice(0, 4)
    .forEach((k, i) => { slots[i + 1] = k; });
  activeSlot = slots[0] ? Math.max(1, slots.findIndex((k, i) => !k && i > 0)) : 0;
  update();

  loadTables().catch(() => {});
  loadPlayers().catch(() => {});
}

start();
