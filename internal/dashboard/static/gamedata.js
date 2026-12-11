"use strict";
// Player stats, Items and Enemies tabs, and the lifetime stats window.
//
// Items and enemies come from the user's own disc (data/items,
// data/enemies, built by internal/gamedata); player stats from
// data/players (internal/stats). Pictures are served from /gamedata/.

const GD = {items: null, enemies: null, statsTimer: 0, svTimer: 0, sv: 0};
const KIND_ICON = {Weapon: "⚔", Armor: "🛡", Shield: "◈", Unit: "⚙", Mag: "✦", Tool: "✚", Meseta: "◆"};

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
    return `<div class="gd-cell${h ? " held" : ""}" title="item code ${i.code}">${i.image ? itemImg(i.image, "") : `<div class="noimg">${itemIcon(i)}</div>`}
      <b>${esc(i.name)}</b><span class="sub">${esc(i.kind)} · <span class="mono">${i.code}</span>${h ? ` · held by ${h}` : ""}</span></div>`;
  }).join("") || `<div class="empty">nothing matches</div>`;
}
["it-q", "it-kind", "it-held"].forEach(id => $(id).addEventListener("input", () => renderItems()));

// ---------- Enemies tab ----------
// Rare forms aren't in the set data: the game rolls them in place of the common one.
const RARE = new Set(["Hildeblue", "Al Rappy", "Nar Lily", "Pouilly Slime"]);
async function renderEnemies() {
  const d = await (await fetch("/api/enemies")).json();
  if (!d.available) { $("en-grid").innerHTML = `<div class="empty">No enemy data yet: start the server with <code>-disc path/to/your/pso.cdi</code>.</div>`; $("en-note").textContent = ""; return; }
  const kills = d.enemies.reduce((a, e) => a + e.kills, 0);
  $("en-note").textContent = `${d.enemies.length} enemies from your disc's maps · ${kills} defeated by players on this server · models shown in their bind pose (no animation)`;
  $("en-grid").innerHTML = d.enemies.map(e => `<div class="gd-cell${e.kills ? " held" : ""}">
      ${e.image ? `<img src="/gamedata/enemies/${encodeURIComponent(e.image)}" alt="" loading="lazy">` : `<div class="noimg" style="width:170px;height:170px">?</div>`}
      <b>${esc(e.name)}</b>${e.ultimate_name && e.ultimate_name !== e.name ? `<span class="sub">Ultimate: ${esc(e.ultimate_name)}</span><br>` : ""}
      <span class="sub">${esc(e.areas.join(", ")) || (RARE.has(e.name) ? "rare form, appears in place of its common one" : "")}</span><br>
      <span class="sub">${e.kills} defeated · ${e.encountered} fought</span></div>`).join("");
}

// ---------- Player stats tab ----------
async function renderStats() {
  const list = await (await fetch("/api/stats")).json();
  if (!list.length) { $("st-list").innerHTML = `<div class="empty">No characters yet. Everyone who logs in gets a lifetime record here.</div>`; return; }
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
    <div class="card"><h2>Enemies defeated</h2>${kills.length ? `<table>${kills.map(k => `<tr><td style="width:40%">${esc(k.name)}</td><td><div class="bar" style="width:${k.count / maxK * 100}%"></div></td><td class="num">${k.count}</td></tr>`).join("")}</table>` : `<div class="sub">none yet</div>`}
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
