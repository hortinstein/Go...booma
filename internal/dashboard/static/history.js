"use strict";
// Session history: every game the server recorded (data/sessions, see
// internal/recording), rebuilt from its packets by internal/history.
//
// The Session history tab lists the recordings. Opening one shows the
// game on a timeline: scrub or play it back and the map shows where
// everyone was at that moment, the trails behind them, and what happened
// (kills, deaths, drops, pickups). The traffic table lists every packet
// type seen and whether it is decoded yet, to see what to work on next.

const HV = {file: "", h: null, live: false, t: 0, floor: null, playing: false, speed: 8, timer: 0, anim: 0, last: 0,
  hide: new Set(["damage"]), trails: "upto", list: null, listTimer: 0};
const HV_KINDS = ["join", "leave", "floor", "wave", "kill", "damage", "hit", "death", "revive", "box", "drop", "pickup", "discard", "use", "equip", "tech", "level", "chat", "quest"];
const HV_KIND_COLOR = {kill: "#56d364", death: "#f85149", hit: "#d2a8ff", damage: "#ffa657", drop: "#e3b341", pickup: "#79c0ff", discard: "#e3b341",
  chat: "#a5d6ff", box: "#e3b341", wave: "#ff7b72", join: "#8b949e", leave: "#8b949e", floor: "#8b949e", level: "#56d364", revive: "#56d364"};

const mmss = s => { s = Math.max(0, Math.floor(s)); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`; };
const bytes = n => n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : n >= 1024 ? `${(n / 1024).toFixed(0)} kB` : `${n} B`;

// ---------- Session history tab ----------

async function renderSessions() {
  let j;
  try { j = await (await fetch("/api/sessions")).json(); } catch { return; }
  HV.list = j;
  if (!j.recording && !j.games.length) {
    $("hs-list").innerHTML = `<div class="empty">Recording is off (bogoma -record=false).</div>`;
    return;
  }
  const rows = j.games.map(g => `<tr class="clickable" onclick="openHistory('${esc(g.file)}')">
      <td>${new Date(g.created || g.modified).toLocaleString()}</td>
      <td><b>${esc(g.name || "?")}</b> ${g.live ? `<span class="pill" style="color:var(--ok)">live</span>` : g.closed ? "" : `<span class="pill" title="no close line: the server stopped without ending it">cut off</span>`}${g.error ? ` <span class="pill" style="color:var(--bad)">${esc(g.error)}</span>` : ""}</td>
      <td>${g.players.map(esc).join(", ")}</td><td class="num">${dur(g.seconds)}</td>
      <td class="num">${g.kills}</td><td class="num">${g.deaths}</td><td class="num">${g.drops}</td><td class="num">${g.packets}</td><td class="num">${bytes(g.size)}</td></tr>`).join("");
  const conns = (j.connections || []).map(c => `<a class="roomlink" href="/api/sessions/raw?file=${encodeURIComponent(c.file)}">${esc(c.file)}</a> <span class="sub">${bytes(c.size)}</span>`).join(" · ");
  $("hs-list").innerHTML = `<div class="sub" style="margin-bottom:8px">${j.games.length} games · ${bytes(j.total_bytes || 0)} in <span class="mono">${esc(j.dir)}</span></div>
    ${rows ? `<table><tr><th>Started</th><th>Game</th><th>Players</th><th class="num">Length</th><th class="num">Kills</th><th class="num">Deaths</th><th class="num">Drops</th><th class="num">Packets</th><th class="num">Size</th></tr>${rows}</table>` : `<div class="empty">No games recorded yet.</div>`}
    ${conns ? `<div class="sub" style="margin-top:10px">Login, menus and lobbies (JSON lines, credentials masked): ${conns}</div>` : ""}`;
}

document.addEventListener("tabchange", e => {
  clearInterval(HV.listTimer); HV.listTimer = 0;
  if (e.detail === "history") { renderSessions(); HV.listTimer = setInterval(renderSessions, 5000); }
});

// ---------- one game ----------

function openHistory(file) {
  closeHistory();
  Object.assign(HV, {file, h: null, t: 0, floor: null, playing: false});
  $("hist").hidden = false;
  $("hv-title").textContent = file;
  $("hv-body").innerHTML = `<div class="empty">Rebuilding ${esc(file)}…</div>`;
  if (!MV.maps.dir && !Object.keys(MV.maps.fits).length) mvLoadMaps().then(() => HV.h && hvRender());
  loadItems().catch(() => {});
  hvLoad(true);
}

function closeHistory() {
  clearInterval(HV.timer); HV.timer = 0;
  cancelAnimationFrame(HV.anim); HV.playing = false;
  $("hist").hidden = true;
}

async function hvLoad(first) {
  const file = HV.file;
  let r;
  try { r = await fetch(`/api/sessions/view?file=${encodeURIComponent(file)}`); } catch { return; }
  if (file !== HV.file) return;
  if (!r.ok) { $("hv-body").innerHTML = `<div class="empty">${esc((await r.json()).error || r.statusText)}</div>`; return; }
  const j = await r.json();
  const atEnd = !HV.h || HV.t >= HV.h.seconds - 0.5;
  HV.h = j.history; HV.live = j.live; HV.roomID = j.room_id;
  if (first || atEnd) HV.t = HV.h.seconds;
  if (first && HV.startT != null) { HV.t = Math.min(HV.startT, HV.h.seconds); HV.startT = null; }
  if (HV.floor === null) {
    const f = [...HV.h.floors].sort((a, b) => b.seconds - a.seconds).find(f => f.floor !== 0) || HV.h.floors[0];
    HV.floor = f ? f.floor : 0;
  }
  if (first && HV.live) HV.timer = setInterval(() => !HV.playing && hvLoad(false), 3000);
  if (!HV.live) { clearInterval(HV.timer); HV.timer = 0; }
  hvRender();
}

function hvPlayer(s) { return HV.h.players.find(p => p.session === s); }
function hvName(s) { return hvPlayer(s)?.name || (s ? "session " + s : ""); }
function hvColor(s) {
  const i = HV.h.players.findIndex(p => p.session === s);
  return MV_COLORS[(i < 0 ? s : i) % MV_COLORS.length];
}
function hvIcon(image) { return image ? `<img class="ico sm" src="/gamedata/items/${encodeURIComponent(image)}" alt="">` : ""; }

function hvRender() {
  const h = HV.h, room = h.room || {};
  const kv = rows => `<table class="kv">${rows.filter(x => x[1] !== undefined && x[1] !== "" && x[1] !== null).map(([k, v]) => `<tr><th>${k}</th><td>${v}</td></tr>`).join("")}</table>`;
  $("hv-title").innerHTML = `“${esc(room.name)}” <span class="sub">${new Date(h.start).toLocaleString()}</span> ` +
    (HV.live ? `<span class="pill" style="color:var(--ok)">live</span>` : h.closed ? `<span class="pill">ended${h.note ? ": " + esc(h.note) : ""}</span>` : `<span class="pill">cut off</span>`);
  const layouts = h.floors.filter(f => f.floor > 0).map(f => `${esc(f.name)} ${f.layout}/${f.entities}`).join(", ");
  const meta = kv([
    ["Length", dur(h.seconds)], ["Difficulty", ["Normal", "Hard", "Very Hard", "Ultimate"][room.difficulty] || room.difficulty],
    ["Section ID", sec(["Viridia", "Greenill", "Skyly", "Bluefull", "Purplenum", "Pinkal", "Redria", "Oran", "Yellowboze", "Whitill"][room.section_id])],
    ["Seed", `<span class="mono">${room.seed}</span>`], ["Maps used", layouts ? `<span class="sub">layout/entity set:</span> ${layouts}` : ""],
    ["Recorded", `${h.packets} packets (${bytes(h.bytes)} of packet data) · <a class="roomlink" href="/api/sessions/raw?file=${encodeURIComponent(h.file)}">download</a>`],
    ["Live room", HV.live ? `<a class="roomlink" onclick="closeHistory();openMatch(${HV.roomID})">open the match view</a>` : ""],
  ]);
  const players = h.players.map(p => `<tr>
      <td><i class="sw" style="background:${hvColor(p.session)}"></i><b>${esc(p.name)}</b>${p.bot ? ' <span class="pill">bot</span>' : ""}<div class="sub">${esc(p.class || "")} ${sec(p.section_id)} Lv.${p.level_start}${p.level_end > p.level_start ? "→" + p.level_end : ""}</div></td>
      <td class="num">${mmss(p.joined)}–${p.left < 0 ? "now" : mmss(p.left)}<div class="sub">${Object.entries(p.floor_seconds).filter(e => e[1] >= 1).map(([f, s]) => `${esc(f)} ${dur(s)}`).join(", ")}</div></td>
      <td class="num">${dist(p.distance)}</td><td class="num">${p.kills}</td><td class="num">${p.damage}<div class="sub">${p.hits} hits / ${p.attacks} swings</div></td>
      <td class="num">${p.damage_taken}<div class="sub">${p.times_hit} hits</div></td><td class="num">${p.deaths}</td><td class="num">${p.picked_up}<div class="sub">${p.boxes} boxes</div></td></tr>`).join("");
  const drops = h.drops.map(d => `<tr class="clickable" onclick="hvSeek(${d.t}, ${d.floor})">
      <td>${itemIcon(d.item)}</td><td><b>${esc(d.item.kind === "Meseta" ? d.amount + " Meseta" : d.item.name)}</b> <span class="sub">${esc(d.item.detail || "")}</span>
        <div class="sub">${esc(d.source)} · ${esc(FLOORS(d.floor))} ${d.x.toFixed(0)}, ${d.z.toFixed(0)}</div></td>
      <td class="num">${mmss(d.t)}</td><td>${d.picked_by ? `${esc(hvName(d.picked_by))} <span class="sub">${mmss(d.picked_at)}</span>` : `<span class="sub">left on the floor</span>`}</td></tr>`).join("");
  const enemies = [...h.enemies].sort((a, b) => a.first - b.first).map(e => `<span class="pill${e.killed ? " dead" : ""}" title="#${e.index} · ${e.hits} hits, ${e.damage} damage${e.killed ? `, defeated by ${esc(hvName(e.killed_by))} at ${mmss(e.killed_at)}` : ""}">${esc(e.name)} · ${e.damage}${e.killed ? " ✝" : ""}</span>`).join(" ");
  const traffic = h.traffic.map(c => `<tr><td class="mono">${esc(c.key)}</td><td>${esc(c.name)}</td><td class="num">${c.count}</td><td class="num">${bytes(c.bytes)}</td>
      <td>${c.known ? "✓" : `<span style="color:var(--warn)">not yet</span>`}</td><td class="mono sub hv-hex">${esc(c.last)}</td></tr>`).join("");
  $("hv-body").innerHTML = `
    <div class="mv-grid">
      <div class="mv-map card">
        <div class="mv-tabs" id="hv-floors"></div>
        <div id="hv-map"></div>
        <div class="hv-play">
          <button class="btn sec2 small" id="hv-playbtn" onclick="hvToggle()">${HV.playing ? "❚❚" : "▶"}</button>
          <input type="range" id="hv-slider" min="0" max="${h.seconds}" step="0.1" value="${HV.t}" oninput="hvSet(+this.value)">
          <span class="mono" id="hv-time"></span>
          <select onchange="HV.speed=+this.value">${[1, 4, 8, 16, 32, 64].map(s => `<option ${s === HV.speed ? "selected" : ""} value="${s}">${s}×</option>`).join("")}</select>
          <select onchange="HV.trails=this.value;hvDraw()"><option value="upto" ${HV.trails === "upto" ? "selected" : ""}>trails so far</option><option value="recent" ${HV.trails === "recent" ? "selected" : ""}>last 20 s</option><option value="all" ${HV.trails === "all" ? "selected" : ""}>whole game</option></select>
        </div>
        <div class="mv-legend"><span><i class="lg" style="background:#56d364"></i>kill</span><span><i class="lg" style="background:#f85149"></i>death</span><span><i class="lg" style="background:#d2a8ff"></i>player hit</span><span><i class="lg" style="background:#e3b341"></i>drop (hollow once picked up)</span><span>positions and events from the recorded packets</span></div>
      </div>
      <div class="mv-side">
        <div class="card"><h2>Game</h2>${meta}</div>
        <div class="card"><h2>Players</h2><table><tr><th>Player</th><th class="num">In game</th><th class="num">Moved</th><th class="num">Kills</th><th class="num">Dealt</th><th class="num">Taken</th><th class="num">Deaths</th><th class="num">Picked up</th></tr>${players}</table></div>
        <div class="card"><h2>Drops <span class="sub">${h.drops.length}</span></h2>${drops ? `<table class="hv-drops">${drops}</table>` : `<div class="empty">nothing dropped</div>`}</div>
        <div class="card"><h2>Enemies hit <span class="sub">${h.enemies.length}, ${h.enemies.filter(e => e.killed).length} defeated</span></h2><div class="mv-enemies">${enemies || `<span class="sub">none</span>`}</div></div>
      </div>
    </div>
    <div class="hv-lower">
      <div class="card"><h2>Timeline <span class="sub" id="hv-count"></span></h2>
        <div class="hv-chips">${HV_KINDS.filter(k => h.events.some(e => e.kind === k)).map(k => `<label><input type="checkbox" ${HV.hide.has(k) ? "" : "checked"} onchange="this.checked?HV.hide.delete('${k}'):HV.hide.add('${k}');hvTimeline()"> ${k} <span class="sub">${h.events.filter(e => e.kind === k).length}</span></label>`).join("")}</div>
        <div id="hv-events" class="hv-events"></div></div>
      <div class="card"><h2>Packets in this recording <span class="sub">what was sent, and whether the history reads it yet</span></h2>
        <div class="hv-traffic"><table><tr><th>Type</th><th>Name</th><th class="num">Count</th><th class="num">Bytes</th><th>Decoded</th><th>Latest (hex)</th></tr>${traffic}</table></div></div>
    </div>`;
  hvTimeline();
  hvDraw();
}

const FLOORS = f => (META.floors || [])[f] || "Floor " + f;

function hvTimeline() {
  const h = HV.h;
  const shown = h.events.filter(e => !HV.hide.has(e.kind));
  $("hv-count").textContent = `${shown.length} of ${h.events.length} events`;
  $("hv-events").innerHTML = shown.map((e, i) => `<div class="hv-ev${e.t > HV.t ? " future" : ""}" data-t="${e.t}" onclick="hvSeek(${e.t}, ${e.floor})">
      <span class="mono sub">${mmss(e.t)}</span><span class="pill" style="color:${HV_KIND_COLOR[e.kind] || "var(--fg)"}">${e.kind}</span>
      ${e.s ? `<i class="sw" style="background:${hvColor(e.s)}"></i>` : ""}${hvIcon(e.image)}<span>${esc(e.text)}</span>
      ${e.floor >= 0 && e.kind !== "floor" ? `<span class="sub">${esc(FLOORS(e.floor))}</span>` : ""}</div>`).join("") || `<div class="empty">nothing</div>`;
}

function hvSeek(t, floor) {
  if (floor >= 0 && HV.h.floors.some(f => f.floor === floor)) HV.floor = floor;
  hvSet(t);
}

function hvSet(t) {
  HV.t = Math.max(0, Math.min(HV.h.seconds, t));
  hvDraw();
  document.querySelectorAll("#hv-events .hv-ev").forEach(el => el.classList.toggle("future", +el.dataset.t > HV.t));
}

function hvToggle() {
  HV.playing = !HV.playing;
  if (HV.playing && HV.t >= HV.h.seconds - 0.1) HV.t = 0;
  $("hv-playbtn").textContent = HV.playing ? "❚❚" : "▶";
  HV.last = performance.now();
  if (HV.playing) HV.anim = requestAnimationFrame(hvStep);
}

function hvStep(now) {
  if (!HV.playing || $("hist").hidden) return;
  const dt = (now - HV.last) / 1000;
  HV.last = now;
  // Follow the players: switch to the floor most of them are on.
  hvSet(HV.t + dt * HV.speed);
  const here = hvPositions();
  if (here.length && !here.some(p => p.floor === HV.floor)) { HV.floor = here[0].floor; hvDraw(); }
  if (HV.t >= HV.h.seconds) { HV.playing = false; $("hv-playbtn").textContent = "▶"; return; }
  HV.anim = requestAnimationFrame(hvStep);
}

// hvPositions: where each player still in the game was at HV.t.
function hvPositions() {
  const out = [];
  for (const p of HV.h.players) {
    if (HV.t < p.joined || (p.left >= 0 && HV.t > p.left)) continue;
    let best = null, floor = null;
    for (const path of HV.h.paths) {
      if (path.s !== p.session || !path.points.length || path.points[0][0] > HV.t) continue;
      let lo = 0, hi = path.points.length - 1;
      while (lo < hi) { const mid = (lo + hi + 1) >> 1; if (path.points[mid][0] <= HV.t) lo = mid; else hi = mid - 1; }
      const pt = path.points[lo];
      if (!best || pt[0] >= best[0]) { best = pt; floor = path.floor; }
    }
    // A floor change after the last sample moves the player off this map.
    const fe = HV.h.events.filter(e => e.kind === "floor" && e.s === p.session && e.t <= HV.t).pop();
    if (fe && (!best || fe.t > best[0])) { out.push({p, floor: fe.floor, pos: null}); continue; }
    if (best) out.push({p, floor, pos: best});
  }
  return out;
}

function hvDraw() {
  const h = HV.h;
  if (!h || !$("hv-map")) return;
  $("hv-slider").value = HV.t;
  $("hv-time").textContent = `${mmss(HV.t)} / ${mmss(h.seconds)}`;
  const here = hvPositions();
  $("hv-floors").innerHTML = h.floors.map(f => `<button class="btn sec2 small${f.floor === HV.floor ? " on" : ""}" onclick="HV.floor=${f.floor};hvDraw()">${esc(f.name)} <span class="sub">${here.filter(x => x.floor === f.floor).length || ""}</span></button>`).join("");
  const fl = h.floors.find(f => f.floor === HV.floor);
  const paths = h.paths.filter(p => p.floor === HV.floor);
  const events = h.events.filter(e => e.pos && e.floor === HV.floor && ["kill", "death", "hit", "damage", "discard", "pickup", "drop"].includes(e.kind) && !HV.hide.has(e.kind));
  const drops = h.drops.filter(d => d.floor === HV.floor);
  const xs = [], zs = [];
  paths.forEach(p => p.points.forEach(pt => { xs.push(pt[1]); zs.push(pt[2]); }));
  drops.forEach(d => { xs.push(d.x); zs.push(d.z); });
  const fit = fl && MV.maps.fits[fl.key], size = fit && mvSize(fit.image);
  if (size) {
    const cs = mvCorners(fit, size), w = Math.max(...cs.map(c => c[0])) - Math.min(...cs.map(c => c[0])), hh = Math.max(...cs.map(c => c[1])) - Math.min(...cs.map(c => c[1]));
    if (Math.max(w, hh) <= 6000 || !xs.length) cs.forEach(([x, z]) => { xs.push(x); zs.push(z); });
  }
  if (!xs.length) { $("hv-map").innerHTML = `<div class="empty" style="height:420px">No positions on this floor.</div>`; return; }
  let x0 = Math.min(...xs), x1 = Math.max(...xs), z0 = Math.min(...zs), z1 = Math.max(...zs);
  const minSpan = 200;
  if (x1 - x0 < minSpan) { const c = (x0 + x1) / 2; x0 = c - minSpan / 2; x1 = c + minSpan / 2; }
  if (z1 - z0 < minSpan) { const c = (z0 + z1) / 2; z0 = c - minSpan / 2; z1 = c + minSpan / 2; }
  const pad = Math.max(x1 - x0, z1 - z0) * 0.06;
  x0 -= pad; x1 += pad; z0 -= pad; z1 += pad;
  const u = Math.max(x1 - x0, z1 - z0) / 100;
  const bg = fit && size ? `<image href="/maps/${encodeURIComponent(fit.image)}" width="${size.w}" height="${size.h}" transform="${mvImageTransform(fit)}" opacity="${fit.opacity}" preserveAspectRatio="none"/>` : "";
  const from = HV.trails === "recent" ? HV.t - 20 : -1, to = HV.trails === "all" ? Infinity : HV.t;
  let trails = "";
  for (const p of paths) {
    const pts = p.points.filter(pt => pt[0] >= from && pt[0] <= to);
    if (pts.length > 1) trails += `<polyline points="${pts.map(pt => `${pt[1].toFixed(1)},${pt[2].toFixed(1)}`).join(" ")}" stroke="${hvColor(p.s)}"/>`;
  }
  const tip = (e) => `<title>${mmss(e.t)} ${esc(e.text)}</title>`;
  const marks = events.filter(e => e.t <= HV.t && e.kind !== "drop" && e.kind !== "discard").map(e => {
    switch (e.kind) {
      case "kill": return `<path class="m-kill" d="M${e.x - u} ${e.z - u}L${e.x + u} ${e.z + u}M${e.x + u} ${e.z - u}L${e.x - u} ${e.z + u}">${tip(e)}</path>`;
      case "death": return `<g class="m-death">${tip(e)}<circle cx="${e.x}" cy="${e.z}" r="${u * 1.6}"/><path d="M${e.x - u} ${e.z}L${e.x + u} ${e.z}M${e.x} ${e.z - u}L${e.x} ${e.z + u}"/></g>`;
      case "hit": return `<circle class="m-hit" cx="${e.x}" cy="${e.z}" r="${u * 0.7}">${tip(e)}</circle>`;
      case "damage": return `<circle class="m-dmg" cx="${e.x}" cy="${e.z}" r="${u * 0.45}">${tip(e)}</circle>`;
      default: return "";
    }
  }).join("");
  const loot = drops.filter(d => d.t <= HV.t).map(d => {
    const taken = d.picked_by && d.picked_at <= HV.t;
    const label = d.item.kind === "Meseta" ? `${d.amount} Meseta` : d.item.name;
    return `<g class="m-drop${taken ? " taken" : ""}"><title>${mmss(d.t)} ${esc(label)} from ${esc(d.source)}${d.picked_by ? ` · picked up by ${esc(hvName(d.picked_by))} at ${mmss(d.picked_at)}` : ""}</title>
      <path d="M${d.x} ${d.z - u * 1.3}L${d.x + u * 1.3} ${d.z}L${d.x} ${d.z + u * 1.3}L${d.x - u * 1.3} ${d.z}Z"/>${taken ? "" : `<text x="${d.x + u * 1.8}" y="${d.z + u * 0.6}" font-size="${u * 2}">${esc(label)}</text>`}</g>`;
  }).join("");
  const dots = here.filter(x => x.floor === HV.floor && x.pos).map(({p, pos}) => `<g class="m-player"><title>${esc(p.name)} · ${pos[1].toFixed(0)}, ${pos[2].toFixed(0)} at ${mmss(pos[0])}</title>
      <circle cx="${pos[1]}" cy="${pos[2]}" r="${u * 1.9}" fill="${hvColor(p.session)}"/>
      <text x="${pos[1]}" y="${pos[2] - u * 2.8}" font-size="${u * 2.6}" text-anchor="middle">${esc(p.name)}</text></g>`).join("");
  $("hv-map").innerHTML = `<svg class="mv-svg" viewBox="${x0} ${z0} ${x1 - x0} ${z1 - z0}" preserveAspectRatio="xMidYMid meet">
    ${bg}<g class="m-trails">${trails}</g><g>${marks}</g><g>${loot}</g><g>${dots}</g></svg>`;
}

document.addEventListener("keydown", e => {
  if ($("hist").hidden) return;
  if (e.key === "Escape") closeHistory();
  if (e.key === " " && e.target.tagName !== "INPUT" && e.target.tagName !== "SELECT") { e.preventDefault(); hvToggle(); }
});

// ?history=<file>[&t=<seconds>] opens a recording directly (a link to share).
{
  const q = new URLSearchParams(location.search), f = q.get("history");
  if (f) { openHistory(f); if (q.get("t")) HV.startT = +q.get("t"); }
}
