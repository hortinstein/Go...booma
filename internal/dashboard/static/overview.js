"use strict";
// Overview tab (the landing page): the server right now, and totals from
// every character's lifetime record (GET /api/overview).

const OV = {timer: 0};

const ovNum = n => (n || 0).toLocaleString();
const ovBytes = b => b >= 1 << 30 ? `${(b / (1 << 30)).toFixed(1)} GB` : b >= 1 << 20 ? `${(b / (1 << 20)).toFixed(1)} MB` : `${Math.round((b || 0) / 1024)} KB`;
const ovHours = s => s >= 3600 ? `${(s / 3600).toFixed(1)} h` : dur(s);
function ovTile(label, value, sub) {
  return `<div class="ov-tile"><div class="ov-l">${esc(label)}</div><div class="ov-v">${value}</div>${sub ? `<div class="sub">${sub}</div>` : ""}</div>`;
}
// ovBars: a ranked horizontal bar list, one hue. Each bar is that row's
// share of `total` (so a lone row is a full bar), labelled with the value
// and the percentage; `what` names the total under the list.
function ovBars(rows, total, what, fmt = ovNum, label = r => esc(r.name)) {
  if (!rows.length) return `<div class="empty">nothing yet</div>`;
  total = total || rows.reduce((a, r) => a + r.v, 0) || 1;
  const pct = v => `${Math.round(v / total * 100)}%`;
  return `<div class="ov-bars">${rows.map(r => `<div class="ov-row" title="${esc(r.name)}: ${fmt(r.v)}, ${pct(r.v)} of ${esc(what)}">
    <span class="ov-name">${label(r)}</span><span class="ov-track"><i style="width:${Math.max(r.v / total * 100, r.v ? 1.5 : 0)}%"></i></span><span class="ov-val">${fmt(r.v)} <span class="sub">${pct(r.v)}</span></span></div>`).join("")}</div>
    <div class="sub ov-cap">bar = share of ${esc(what)}</div>`;
}
// ovDays: one small column chart per measure over the last 14 days.
function ovDays(days, key, title) {
  const max = Math.max(...days.map(d => d[key]), 1);
  const total = days.reduce((a, d) => a + d[key], 0);
  const lbl = d => new Date(d.day + "T12:00").toLocaleDateString(undefined, {month: "short", day: "numeric"});
  return `<div class="ov-days"><div class="ov-l">${esc(title)} <b>${ovNum(total)}</b></div>
    <div class="ov-cols">${days.map(d => `<div class="ov-col" title="${lbl(d)}: ${d[key]} ${esc(title.toLowerCase())}"><i style="height:${d[key] ? Math.max(d[key] / max * 100, 4) : 0}%"></i></div>`).join("")}</div>
    <div class="ov-axis"><span>${lbl(days[0])}</span><span>today</span></div></div>`;
}

async function renderOverview() {
  const o = await (await fetch("/api/overview")).json();
  const n = o.now, L = o.lifetime;
  $("ov-now").innerHTML = [
    ovTile("Players online", ovNum(n.players), n.bots ? `+ ${n.bots} mock bot${n.bots > 1 ? "s" : ""}` : "real clients"),
    ovTile("Games running", ovNum(n.games), `${n.in_games} in games · ${n.lobbies_in_use} lobb${n.lobbies_in_use === 1 ? "y" : "ies"} in use`),
    ovTile("Uptime", esc(n.uptime || "-")),
    ovTile("Traffic", `${ovNum(n.packets_per_sec)}<small> pkt/s</small>`, `${ovNum(n.packets_total)} packets · ${ovBytes(n.bytes_total)} since start`),
    ovTile("Dashboard viewers", ovNum(n.dashboard_viewers)),
  ].join("");
  $("ov-life").innerHTML = [
    ovTile("Characters", ovNum(L.characters), `${ovNum(L.sessions)} logins`),
    ovTile("Time online", ovHours(L.online_seconds), `${ovHours(L.game_seconds)} in games`),
    ovTile("Games", ovNum(L.games_created), `created · ${ovNum(L.games_joined)} joined`),
    ovTile("Enemies defeated", ovNum(L.kills), `${ovNum(L.damage_dealt)} damage dealt`),
    ovTile("Deaths", ovNum(L.deaths), `${ovNum(L.damage_taken)} damage taken`),
    ovTile("Level-ups", ovNum(L.level_ups), "seen by this server"),
    ovTile("Items gained", ovNum(L.items_gained)),
    ovTile("Distance", dist(L.distance), "world units walked in games"),
    ovTile("Meseta held", ovNum(L.meseta), "by all characters"),
  ].join("");
  $("ov-days").innerHTML = ovDays(o.days, "active_characters", "Active characters") + ovDays(o.days, "games", "Games recorded") + ovDays(o.days, "new_characters", "New characters");
  const who = p => `<b>${esc(p.name)}</b> ${sec(p.section_id)} ${p.online ? '<span class="pill" style="color:var(--ok)">online</span>' : ""}<div class="sub">${esc(p.class)} · Lv ${p.level}</div>`;
  $("ov-top").innerHTML = o.top_players.length ? `<table><tr><th>Character</th><th class="num">In games</th><th class="num">Kills</th></tr>${o.top_players.map(p => `
    <tr class="clickable" onclick="openStats(${p.guild_card})"><td>${who(p)}</td><td class="num">${dur(p.game_seconds)}</td><td class="num">${ovNum(p.kills)}</td></tr>`).join("")}</table>` : `<div class="empty">No characters yet.</div>`;
  $("ov-recent").innerHTML = o.recent_players.length ? `<table><tr><th>Character</th><th>Last seen</th></tr>${o.recent_players.map(p => `
    <tr class="clickable" onclick="openStats(${p.guild_card})"><td>${who(p)}</td><td>${p.online ? "now" : ago(p.last_seen)}</td></tr>`).join("")}</table>` : `<div class="empty">No one has logged in yet.</div>`;
  $("ov-enemies").innerHTML = ovBars(o.top_enemies.map(e => ({name: e.name, v: e.count})), L.kills, `all ${ovNum(L.kills)} kills`);
  $("ov-floors").innerHTML = ovBars(o.floors.map(f => ({name: f.name, v: f.amount})), L.game_seconds, `${ovHours(L.game_seconds)} in games`, ovHours);
  const dist2 = m => Object.entries(m).map(([name, v]) => ({name, v})).sort((a, b) => b.v - a.v);
  const chars = `${ovNum(L.characters)} character${L.characters === 1 ? "" : "s"}`;
  $("ov-classes").innerHTML = ovBars(dist2(o.classes), L.characters, chars);
  $("ov-secids").innerHTML = ovBars(dist2(o.section_ids), L.characters, chars, ovNum, r => sec(r.name));
  $("ov-levels").innerHTML = ovBars(o.levels.map(l => ({name: `Lv ${l.name}`, v: l.count})), L.characters, chars);
  const d = o.data;
  $("ov-data").innerHTML = `<table>
    <tr><td>Recorded games</td><td class="num">${ovNum(o.recorded.games)}</td><td class="sub">${ovBytes(o.recorded.bytes)} in data/sessions</td></tr>
    <tr><td>Quests offered</td><td class="num">${ovNum(d.quests)}</td><td></td></tr>
    <tr><td>Items</td><td class="num">${ovNum(d.items)}</td><td class="sub">${d.items ? "from your disc" : "no disc data"}</td></tr>
    <tr><td>Enemy kinds on maps</td><td class="num">${ovNum(d.enemies)}</td><td class="sub">${d.enemies ? "from your disc" : "no disc data"}</td></tr>
    <tr><td>Drop tables</td><td class="num">${ovNum(d.drop_tables)}</td><td class="sub">${d.drop_tables ? "4 difficulties × 10 Section IDs" : "no disc data"}</td></tr></table>`;
}

document.addEventListener("tabchange", e => {
  clearInterval(OV.timer); OV.timer = 0;
  if (e.detail === "overview") { renderOverview(); OV.timer = setInterval(renderOverview, 5000); }
});
// The Overview tab is open on load (no tabchange event for it).
if (TAB === "overview") { renderOverview(); OV.timer = setInterval(renderOverview, 5000); }
