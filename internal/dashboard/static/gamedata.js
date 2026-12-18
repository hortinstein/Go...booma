"use strict";
// Player stats, Items and Enemies tabs, and the lifetime stats window.
//
// Items and enemies come from the user's own disc (data/items,
// data/enemies, built by internal/gamedata); player stats from
// data/players (internal/stats). Pictures are served from /gamedata/.

const GD = {items: null, enemies: null, statsTimer: 0, svTimer: 0, sv: 0};
const KIND_ICON = {Weapon: "⚔", Armor: "▣", Shield: "◈", Unit: "◉", Mag: "✦", Tool: "✚", Meseta: "◆"};

function itemImg(file, cls) { return file ? `<img class="${cls}" src="/gamedata/items/${encodeURIComponent(file)}" alt="" loading="lazy">` : ""; }
// itemIcon draws an inventory item: its model, or the box it drops as.
function itemIcon(i) {
  const kind = i.kind || i.category;
  if (i.image) return itemImg(i.image, "ico");
  const box = {Weapon: 0, Armor: 1, Shield: 1, Unit: 1, Mag: 1, Tool: 2, Meseta: 3}[kind];
  const boxes = GD.items?.boxes || [];
  if (box !== undefined && boxes[box]) return itemImg(boxes[box], "ico");
  return `<span class="pill">${KIND_ICON[kind] || "?"}</span>`;
}

function dur(sec) {
  sec = Math.round(sec || 0);
  const h = Math.floor(sec / 3600), m = Math.floor(sec % 3600 / 60), s = sec % 60;
  return h ? `${h}h ${String(m).padStart(2, "0")}m` : m ? `${m}m ${String(s).padStart(2, "0")}s` : `${s}s`;
}
// World units are centimetres-ish: a character runs roughly 60 units a second.
const dist = d => d >= 1000 ? `${(d / 1000).toFixed(1)}k` : `${Math.round(d || 0)}`;
const sum = o => Object.values(o || {}).reduce((a, b) => a + b, 0);
const ago = t => { const s = (Date.now() - new Date(t)) / 1000; return s < 90 ? "just now" : s < 5400 ? `${Math.round(s / 60)} min ago` : s < 129600 ? `${Math.round(s / 3600)} h ago` : `${Math.round(s / 86400)} days ago`; };

async function loadItems() {
  if (!GD.items) GD.items = await (await fetch("/api/items")).json();
  return GD.items;
}

// ---------- Items tab ----------
async function renderItems(refresh) {
  if (refresh) GD.items = null;
  const d = await loadItems();
  if (!d.available) { $("it-grid").innerHTML = `<div class="empty">No item data yet: start the server with <code>-disc path/to/your/pso.cdi</code> and it reads the item tables and models from your disc.</div>`; return; }
  const sel = $("it-kind");
  if (sel.options.length === 1) [...new Set(d.items.map(i => i.kind))].forEach(k => sel.add(new Option(k, k)));
  const q = $("it-q").value.trim().toLowerCase(), kind = sel.value, held = $("it-held").checked;
  const list = d.items.filter(i => (!kind || i.kind === kind) && (!q || i.name.toLowerCase().includes(q) || i.code.toLowerCase().includes(q)) && (!held || d.holders[i.code]));
  $("it-count").textContent = `${list.length} of ${d.items.length} items · ${Object.keys(d.holders || {}).length} kinds held by players so far`;
  $("it-boxes").innerHTML = d.boxes?.length ? `<div class="sub" style="margin-bottom:8px">Dropped items show as boxes: ${["weapon", "armor, shield, unit or mag", "tool", "meseta"].map((n, k) => d.boxes[k] ? `${itemImg(d.boxes[k], "ico")} ${n}` : "").join(" · ")}</div>` : "";
  $("it-grid").innerHTML = list.slice(0, 600).map(i => {
    const h = d.holders[i.code] || 0;
    return `<div class="gd-cell clickable${h ? " held" : ""}${GD.src === i.code ? " sel" : ""}" title="${i.desc ? esc(i.desc.replace(/\s*\n\s*/g, " ")) + "\n\n" : ""}item code ${i.code} · click to make one in the workshop and see where it drops" onclick="wsOpen('${i.code}'); lootSources('${i.code}')">${i.image ? itemImg(i.image, "") : `<div class="noimg">${itemIcon(i)}</div>`}
      <b>${esc(i.name)}</b><span class="sub">${esc(i.kind)} · <span class="mono">${i.code}</span>${h ? ` · held by ${h}` : ""}</span></div>`;
  }).join("") || `<div class="empty">nothing matches</div>`;
}
["it-q", "it-kind", "it-held"].forEach(id => $(id).addEventListener("input", () => renderItems()));

// ---------- Drop tables (Items tab) ----------
// The odds are the disc's own: an enemy first rolls "drops anything"
// (drop %), then its rare slot, else the common class. So the chance of
// the rare from one kill is drop % × rare rate.
async function loadLoot() {
  if (!GD.loot) GD.loot = await (await fetch("/api/loot")).json();
  return GD.loot;
}
const oneIn = r => !r ? "never" : r >= 0.5 ? `${Math.round(r * 100)}%` : `1/${Math.round(1 / r).toLocaleString()}`;
function lootItem(code) {
  const items = GD.items?.items || [];
  return items.find(i => i.code === code) || items.find(i => i.code === code.slice(0, 4)) || {code, name: `item ${code}`, kind: ""};
}
function lootItemCell(code) {
  const i = lootItem(code);
  return `<span class="clickable" title="every enemy and box that drops it" onclick="if (TAB !== 'items') { GD.src = ''; showTab('items'); } lootSources('${i.code}')">${i.image ? itemImg(i.image, "ico") : itemIcon(i)} ${esc(i.name)}</span>`;
}
function enemyName(d, kind, diff) {
  return (diff === 3 ? d.ultimate_names?.[kind] : d.enemy_names?.[kind]) || d.enemy_names?.[kind] || `enemy ${kind}`;
}

async function renderLoot() {
  const [d] = await Promise.all([loadLoot(), loadItems()]);
  document.querySelector("#lt-card .gd-tools").hidden = !d.available; // nothing to filter without tables
  if (!d.available) { $("lt-body").innerHTML = `<div class="empty">The drop tables come from your own PSO disc, so they need one: start the server with <code>-disc path/to/your/pso.cdi</code>.
      BoGoma then reads all 40 tables (four difficulties × ten Section IDs) and shows each enemy's drops here, every Section ID's rares side by side,
      and a page and spreadsheet of the lot. Data extracted by an older BoGoma is read again on the next start.</div>`; $("lt-note").textContent = ""; return; }
  const L = d.loot;
  const ds = $("lt-diff"), ss = $("lt-sec");
  if (!ds.options.length) {
    L.difficulties.forEach((n, k) => ds.add(new Option(n, k)));
    L.section_ids.forEach((n, k) => ss.add(new Option(n, k)));
  }
  const diff = +ds.value, sid = +ss.value, rareOnly = $("lt-rare").checked;
  const t = L.tables.find(t => t.difficulty === diff && t.section_id === sid);
  if (!t) { $("lt-body").innerHTML = `<div class="empty">no table for this difficulty and Section ID</div>`; return; }
  const cls = L.item_classes;
  $("lt-sec").disabled = $("lt-view").value === "all";
  if ($("lt-view").value === "all") {
    // One row per enemy, one column per Section ID: the rare each table
    // gives it, and the chance per kill. The best odds in a row are shaded.
    const tabs = L.section_ids.map((_, k) => L.tables.find(t => t.difficulty === diff && t.section_id === k));
    const kinds = [...new Set(tabs.flatMap(t => t ? t.enemies.map(e => e.kind) : []))];
    const rows = kinds.map(kind => {
      const cells = tabs.map(t => t && t.enemies.find(e => e.kind === kind));
      const odds = cells.map(e => e && e.rare ? e.rare.rate * e.drop_percent / 100 : 0);
      return {kind, cells, odds, best: Math.max(...odds)};
    }).filter(r => !rareOnly || r.best > 0);
    $("lt-note").textContent = `${rows.length} enemies · ${L.difficulties[diff]} · each Section ID's rare, and its chance per kill · best odds shaded`;
    $("lt-body").innerHTML = `<div style="overflow-x:auto"><table class="lt-all"><tr><th>Enemy</th>${L.section_ids.map(n => `<th>${sec(n)}</th>`).join("")}</tr>${rows.map(r => `
      <tr><td><b>${esc(enemyName(d, r.kind, diff))}</b></td>${r.cells.map((e, k) => !e || !e.rare ? `<td class="sub">none</td>`
        : `<td class="${r.odds[k] === r.best && r.odds.filter(o => o === r.best).length < r.odds.length ? "lt-best" : ""}">${lootItemCell(e.rare.code)}<div class="sub">${oneIn(r.odds[k])} per kill</div></td>`).join("")}</tr>`).join("")}</table></div>`;
    return;
  }
  if ($("lt-view").value === "enemies") {
    const list = t.enemies.filter(e => !rareOnly || e.rare);
    $("lt-note").textContent = `${list.length} enemies · ${L.difficulties[diff]} · ${L.section_ids[sid]} · "per kill" = drop % × rare rate`;
    $("lt-body").innerHTML = `<table><tr><th>Enemy</th><th class="num">Drops</th><th>Usually</th><th class="num">Meseta</th><th>Rare</th><th class="num">Rare rate</th><th class="num">Per kill</th></tr>${list.map(e => `
      <tr><td><b>${esc(enemyName(d, e.kind, diff))}</b></td><td class="num">${e.drop_percent}%</td><td>${esc(cls[e.item_class] || "Nothing")}</td>
      <td class="num">${e.meseta[1] ? `${e.meseta[0]}–${e.meseta[1]}` : "—"}</td>
      <td>${e.rare ? lootItemCell(e.rare.code) : '<span class="sub">none</span>'}</td>
      <td class="num">${e.rare ? oneIn(e.rare.rate) : ""}</td><td class="num">${e.rare ? oneIn(e.rare.rate * e.drop_percent / 100) : ""}</td></tr>`).join("")}</table>`;
  } else {
    $("lt-note").textContent = `${L.difficulties[diff]} · ${L.section_ids[sid]} · what an opened box gives, from the box weights`;
    $("lt-body").innerHTML = `<table><tr><th>Area</th><th class="num">Meseta</th>${cls.map((c, k) => `<th class="num">${k === 6 ? "Empty" : esc(c)}</th>`).join("")}<th>Rare finds</th></tr>${t.boxes.map(b => {
      const total = b.classes.reduce((a, w) => a + w, 0) || 1;
      const rares = (t.box_rares || []).filter(r => r.area === b.area);
      if (rareOnly && !rares.length) return "";
      return `<tr><td><b>${esc(L.areas[b.area] || `area ${b.area}`)}</b></td><td class="num">${b.meseta[1] ? `${b.meseta[0]}–${b.meseta[1]}` : "—"}</td>
        ${cls.map((c, k) => `<td class="num">${b.classes[k] ? `${Math.round(b.classes[k] * 100 / total)}%` : '<span class="sub">—</span>'}</td>`).join("")}
        <td>${rares.map(r => `<div>${lootItemCell(r.code)} <span class="sub">${oneIn(r.rate)}</span></div>`).join("") || '<span class="sub">none</span>'}</td></tr>`;
    }).join("")}</table>`;
  }
}
["lt-diff", "lt-sec", "lt-view", "lt-rare"].forEach(id => $(id).addEventListener("input", () => renderLoot()));

// lootSources lists every enemy and box, at every difficulty and Section ID,
// whose rare slot is this item.
async function lootSources(code) {
  if (GD.src === code) { GD.src = ""; $("it-src").innerHTML = ""; renderItems(); return; }
  GD.src = code;
  const [d] = await Promise.all([loadLoot(), loadItems()]);
  const it = lootItem(code);
  let rows = [];
  if (d.available) {
    const L = d.loot, match = c => c === code || c.slice(0, 4) === code;
    for (const t of L.tables) {
      for (const e of t.enemies) if (e.rare && match(e.rare.code))
        rows.push({t, from: enemyName(d, e.kind, t.difficulty), rate: e.rare.rate, kill: e.rare.rate * e.drop_percent / 100});
      for (const r of t.box_rares || []) if (match(r.code))
        rows.push({t, from: `box in ${L.areas[r.area] || `area ${r.area}`}`, rate: r.rate, kill: r.rate});
    }
    rows.sort((a, b) => b.kill - a.kill);
  }
  const L = d.loot || {};
  $("it-src").innerHTML = `<div class="card" style="margin:0 0 10px"><h2>${it.image ? itemImg(it.image, "ico") : ""} ${esc(it.name)} <span class="sub">where it drops as a rare · best odds first</span>
      <button class="btn sec2 small" style="float:right;text-transform:none;letter-spacing:0" onclick="lootSources('${code}')">Close</button></h2>
    ${!d.available ? `<div class="empty">no drop tables loaded</div>` : !rows.length ? `<div class="empty">not in any rare slot: it only comes from common drops, shops or quests (or not at all)</div>` :
    `<table><tr><th>Difficulty</th><th>Section ID</th><th>From</th><th class="num">Rare rate</th><th class="num">Per kill / box</th></tr>${rows.slice(0, 200).map(r => `
      <tr><td>${esc(L.difficulties[r.t.difficulty])}</td><td>${sec(L.section_ids[r.t.section_id])}</td><td>${esc(r.from)}</td><td class="num">${oneIn(r.rate)}</td><td class="num">${oneIn(r.kill)}</td></tr>`).join("")}</table>${rows.length > 200 ? `<div class="sub">…and ${rows.length - 200} more</div>` : ""}`}</div>`;
  renderItems();
  $("it-src").scrollIntoView({block: "nearest"});
}

// ---------- Enemies tab ----------
// Rare forms aren't in the set data: the game rolls them in place of the common one.
const RARE = new Set(["Hildeblue", "Al Rappy", "Nar Lily", "Pouilly Slime"]);
async function renderEnemies(cached) {
  const d = cached && GD.enemies ? GD.enemies : await (await fetch("/api/enemies")).json();
  GD.enemies = d;
  if (!d.available) { $("en-grid").innerHTML = `<div class="empty">No enemy data yet: start the server with <code>-disc path/to/your/pso.cdi</code>.</div>`; $("en-note").textContent = ""; return; }
  const kills = d.enemies.reduce((a, e) => a + e.kills, 0);
  $("en-note").textContent = `${d.enemies.length} enemies from your disc's maps · ${kills} defeated by players on this server · models shown in their bind pose (no animation)`;
  const diff = +$("en-diff").value, hasStats = d.enemies.some(e => e.stats);
  $("en-ctl").hidden = !hasStats;
  const st = e => e.stats && e.stats[diff];
  const nm = e => diff === 3 && e.ultimate_name ? e.ultimate_name : e.name;
  const asTable = hasStats && $("en-view").value === "table";
  $("en-grid").className = asTable ? "" : "gd-grid big";
  if (asTable) {
    const cols = [["hp", "HP"], ["atp", "ATP"], ["dfp", "DFP"], ["mst", "MST"], ["ata", "ATA"], ["evp", "EVP"], ["lck", "LCK"], ["exp", "EXP"], ["efr", "Fire"], ["eic", "Ice"], ["eth", "Thunder"], ["elt", "Light"], ["edk", "Dark"]];
    const key = GD.enSort || "hp";
    const rows = d.enemies.filter(st).sort((a, b) => st(b)[key] - st(a)[key]);
    const max = Object.fromEntries(cols.map(([k]) => [k, Math.max(1, ...rows.map(e => st(e)[k]))]));
    $("en-grid").innerHTML = `<div class="en-table"><table><tr><th>Enemy</th>${cols.map(([k, h]) => `<th class="num clickable${k === key ? " on" : ""}" onclick="GD.enSort='${k}';renderEnemies(true)" title="sort by ${h}">${h}</th>`).join("")}</tr>
      ${rows.map(e => `<tr><td>${e.image ? `<img src="/gamedata/enemies/${encodeURIComponent(e.image)}" alt="" class="en-thumb">` : ""}<b>${esc(nm(e))}</b><div class="sub">${esc(e.areas.join(", "))}</div></td>
      ${cols.map(([k]) => `<td class="num">${fmtN(st(e)[k])}${k === "hp" || k === "exp" ? `<div class="bar"><i style="width:${100 * st(e)[k] / max[k]}%"></i></div>` : ""}</td>`).join("")}</tr>`).join("")}</table></div>
      <p class="sub">From your disc's online battle parameters (BATTLEPARAMENTRY_ON.DAT). Resistances (Fire … Dark) reduce technique damage; the server uses HP to check kills players report (Combat tab).</p>`;
    return;
  }
  $("en-grid").innerHTML = d.enemies.map(e => `<div class="gd-cell${e.kills ? " held" : ""}">
      ${e.image ? `<img src="/gamedata/enemies/${encodeURIComponent(e.image)}" alt="" loading="lazy">` : `<div class="noimg" style="width:170px;height:170px">?</div>`}
      <b>${esc(e.name)}</b>${e.ultimate_name && e.ultimate_name !== e.name ? `<span class="sub">Ultimate: ${esc(e.ultimate_name)}</span><br>` : ""}
      <span class="sub">${esc(e.areas.join(", ")) || (RARE.has(e.name) ? "rare form, appears in place of its common one" : "")}</span><br>
      ${st(e) ? `<div class="en-st"><span>HP <b>${fmtN(st(e).hp)}</b></span><span>ATP <b>${fmtN(st(e).atp)}</b></span><span>DFP <b>${fmtN(st(e).dfp)}</b></span><span>EXP <b>${fmtN(st(e).exp)}</b></span></div>` : ""}
      <span class="sub">${e.kills} defeated · ${e.encountered} fought</span></div>`).join("");
}

// ---------- Player stats tab ----------
async function renderStats() {
  const list = await (await fetch("/api/stats")).json();
  if (!list.length) { $("st-list").innerHTML = `<div class="empty">No characters yet. Everyone who logs in gets a lifetime record here (bots and mock clients don't).</div>`; return; }
  $("st-list").innerHTML = `<table><tr><th>Character</th><th>Class</th><th class="num">Lv</th><th>Last seen</th><th class="num">Sessions</th><th class="num">Online</th><th class="num">In games</th>
    <th class="num">Distance</th><th class="num">Kills</th><th class="num">Fought</th><th class="num">Deaths</th><th class="num">Items gained</th></tr>${list.map(p => `
    <tr class="clickable" onclick="openStats(${p.guild_card})"><td><b>${esc(p.name)}</b> ${sec(p.section_id)} ${p.online ? '<span class="pill" style="color:var(--ok)">online</span>' : ""}<div class="sub">guild card ${p.guild_card}</div></td>
    <td>${esc(p.class)}</td><td class="num">${p.level}</td><td>${p.online ? "now" : ago(p.last_seen)}</td><td class="num">${p.sessions}</td>
    <td class="num">${dur(p.online_seconds)}</td><td class="num">${dur(p.game_seconds)}</td><td class="num">${dist(p.distance)}</td>
    <td class="num">${sum(p.kills)}</td><td class="num">${sum(p.encountered)}</td><td class="num">${p.deaths}</td><td class="num">${p.items_gained}</td></tr>`).join("")}</table>`;
}

document.addEventListener("tabchange", e => {
  clearInterval(GD.statsTimer); GD.statsTimer = 0;
  if (e.detail === "items") renderItems(true);
  if (e.detail === "loot") { GD.loot = null; renderLoot(); }
  if (e.detail === "enemies") renderEnemies();
  if (e.detail === "players") { renderStats(); GD.statsTimer = setInterval(renderStats, 5000); }
});

// ---------- lifetime stats window ----------
function openStats(gc) {
  closeStats();
  GD.sv = gc;
  $("stats").hidden = false;
  $("sv-body").innerHTML = `<div class="empty">Loading…</div>`;
  loadItems().then(svPoll);
  GD.svTimer = setInterval(svPoll, 3000);
}
function closeStats() { clearInterval(GD.svTimer); GD.svTimer = 0; $("stats").hidden = true; }

const LOG_TEXT = {
  login: e => `logged in (${esc(e.detail)})`, logout: e => `logged out after ${dur(e.amount)}${e.detail ? ` (${esc(e.detail)})` : ""}`,
  join: e => `${esc(e.detail)} ${esc(e.room)}`, leave: e => `left ${esc(e.room)} after ${dur(e.amount)}`,
  floor: e => `went to ${esc(e.floor)}`, kill: e => `defeated <b>${esc(e.name)}</b> on ${esc(e.floor)}`, death: e => `<span class="death">died</span> on ${esc(e.floor)}`,
  level: e => `<span class="kill">level up</span> ${esc(e.detail)}`, gained: e => `gained <b>${esc(e.name)}</b> ${esc(e.detail || "")}`,
  lost: e => `lost or used <b>${esc(e.name)}</b> ${esc(e.detail || "")}`,
  pickup: e => `picked up <b>${esc(e.name)}</b>${e.amount ? ` (${e.amount})` : ""} ${esc(e.detail || "")}${e.floor ? ` on ${esc(e.floor)}` : ""}`, meseta: e => `meseta ${e.amount > 0 ? "+" : ""}${e.amount} (${esc(e.detail)})`,
};

async function svPoll() {
  const gc = GD.sv;
  const r = await fetch(`/api/stats/${gc}?log=300`);
  if (gc !== GD.sv) return;
  if (!r.ok) { $("sv-body").innerHTML = `<div class="empty">No stats for guild card ${gc}.</div>`; return; }
  const {profile: p, log, kills} = await r.json();
  $("sv-title").innerHTML = `${esc(p.name)} ${sec(p.section_id)} <span class="sub">${esc(p.class)} Lv.${p.level} · guild card ${p.guild_card}${p.online ? ' · <span style="color:var(--ok)">online</span>' : ""}</span>`;
  const kv = rows => `<table class="kv">${rows.map(([k, v]) => `<tr><th>${k}</th><td>${v}</td></tr>`).join("")}</table>`;
  const floors = [...new Set([...Object.keys(p.floor_seconds || {}), ...Object.keys(p.floor_distance || {})])]
    .sort((a, b) => (p.floor_seconds[b] || 0) - (p.floor_seconds[a] || 0));
  const maxK = Math.max(1, ...kills.map(k => k.count));
  const fought = Object.entries(p.encountered || {}).sort((a, b) => b[1] - a[1]);
  const inv = (p.inventory || []).map(i => `<tr><td>${itemIcon(i)}</td><td><b>${esc(i.name)}</b> ${esc(i.detail || "")}${i.equipped ? ' <span class="pill">equipped</span>' : ""}<div class="sub">${esc(i.kind)}</div></td></tr>`).join("");
  const lg = log.slice().reverse().map(e => `<tr><td class="t">${new Date(e.t).toLocaleString()}</td><td><span class="pill log-k">${esc(e.kind)}</span></td><td>${(LOG_TEXT[e.kind] || (x => esc(x.detail)))(e)}</td></tr>`).join("");
  $("sv-body").innerHTML = `<div class="sv-grid">
    <div class="card"><h2>Time</h2>${kv([["First seen", new Date(p.first_seen).toLocaleString()], ["Last seen", p.online ? "now" : new Date(p.last_seen).toLocaleString()],
      ["Sessions", p.sessions], ["Online", dur(p.online_seconds)], ["In games", dur(p.game_seconds)], ["Games joined", `${p.games_joined} (${p.games_created} created)`]])}</div>
    <div class="card"><h2>Combat</h2>${kv([["Enemies defeated", sum(p.kills)], ["Enemies fought", sum(p.encountered)], ["Damage dealt", `${p.damage_dealt} in ${p.hits} hits`],
      ["Damage taken", `${p.damage_taken} in ${p.times_hit} hits`], ["Deaths", p.deaths], ["Level-ups seen", p.level_ups]])}</div>
    <div class="card"><h2>Character</h2>${kv([["Level", p.level], ["EXP", p.exp], ["Meseta", p.meseta], ["Items gained / lost", `${p.items_gained} / ${p.items_lost}`],
      ["Picked up", `${p.picked_up || 0} items, ${p.meseta_found || 0} Meseta${Object.keys(p.picked_from || {}).length ? `<div class="sub">from ${Object.entries(p.picked_from).sort((a, b) => b[1] - a[1]).slice(0, 6).map(([k, v]) => `${esc(k)} ${v}`).join(", ")}</div>` : ""}`],
      ["Distance moved", `${dist(p.distance)} units`]])}</div>
    <div class="card"><h2>Floors <span class="sub">time and distance in games</span></h2>${floors.length ? `<table><tr><th>Floor</th><th class="num">Time</th><th class="num">Distance</th></tr>${floors.map(f => `<tr><td>${esc(f)}</td><td class="num">${dur(p.floor_seconds[f])}</td><td class="num">${dist(p.floor_distance[f])}</td></tr>`).join("")}</table>` : `<div class="sub">not in a game yet</div>`}</div>
    <div class="card"><h2>Enemies defeated</h2>${kills.length ? `<table>${kills.map(k => `<tr><td style="width:40%">${esc(k.name)}</td><td><div class="sbar" style="width:${k.count / maxK * 100}%"></div></td><td class="num">${k.count}</td></tr>`).join("")}</table>` : `<div class="sub">none yet</div>`}
      ${fought.length ? `<div class="sub" style="margin-top:8px">Fought: ${fought.map(([n, c]) => `${esc(n)} ×${c}`).join(", ")}</div>` : ""}</div>
    <div class="card"><h2>Inventory <span class="sub">${p.inventory_at && p.inventory_at[0] !== "0" ? "as of " + new Date(p.inventory_at).toLocaleString() : ""}</span></h2>${inv ? `<table>${inv}</table>` : `<div class="sub">empty</div>`}</div>
  </div>
  <div class="card" style="margin-top:14px"><h2>Log <span class="sub">newest first · data/players/${p.guild_card}.jsonl</span></h2><div class="feed" style="max-height:480px">${lg ? `<table>${lg}</table>` : `<div class="sub">nothing yet</div>`}</div></div>`;
}

// ?stats=<guild card> opens a character's lifetime stats (a link to share).
{
  const gc = new URLSearchParams(location.search).get("stats");
  if (gc && /^\d+$/.test(gc)) openStats(Number(gc));
}
