"use strict";
// Match view: one room's details, its players, and a top-down plot per floor
// of where everyone has walked and where combat happened.
//
// Open it with openMatch(roomId) (room nodes on the Network map, room names in
// Live Sessions). It polls /api/rooms/{id}?since=<n> every second; map
// samples and events arrive incrementally and are kept here, the rest of the
// room is replaced on every poll.
//
// The plot uses world coordinates as the client reports them: x to the
// right, z downwards, one unit = one world unit. There is no map artwork (it
// lives in the game's own files); the trails sketch the areas as players
// walk them.

const MV = {id: 0, room: null, quest: null, since: 0, floors: new Map(), floor: null, timer: 0, ended: false, follow: true,
  maps: {dir: "", images: [], fits: {}}, sizes: {}, cal: null};
// Palette for sessions without a Section ID colour (and to tell same-colour players apart).
const MV_COLORS = ["#ffa657", "#79c0ff", "#d2a8ff", "#56d364", "#ff7b72", "#e3b341", "#a5d6ff", "#f778ba"];

function openMatch(id) {
  closeMatch();
  Object.assign(MV, {id, room: null, quest: null, since: 0, floors: new Map(), floor: null, ended: false, follow: true, tl: []});
  $("mv-tl").innerHTML = "";
  $("match").hidden = false;
  $("mv-body").innerHTML = `<div class="empty">Loading room ${id}…</div>`;
  MV.cal = null;
  mvLoadMaps().then(() => MV.room && mvRender());
  mvPoll();
  MV.timer = setInterval(mvPoll, 1000);
  // The address bar names the game, so it can be shared or bookmarked.
  history.replaceState(history.state, "", `?tab=${TAB}&match=${id}`);
}

function mvCopyLink() {
  const url = `${location.origin}${location.pathname}?tab=sessions&match=${MV.id}`;
  (navigator.clipboard ? navigator.clipboard.writeText(url) : Promise.reject()).then(
    () => { $("mv-link").textContent = "Copied"; setTimeout(() => { $("mv-link").textContent = "Copy link"; }, 1500); },
    () => prompt("Link to this game:", url));
}

// ---- map backgrounds (data/maps/, see dashboard/maps.go) ----

async function mvLoadMaps() {
  try { MV.maps = await (await fetch("/api/maps")).json(); } catch { return; }
  Object.values(MV.maps.fits).forEach(f => mvSize(f.image));
}

// mvSize loads an image once to learn its pixel size, then re-renders.
function mvSize(name) {
  if (!name || MV.sizes[name]) return MV.sizes[name];
  MV.sizes[name] = null;
  const img = new Image();
  img.onload = () => {
    MV.sizes[name] = {w: img.naturalWidth, h: img.naturalHeight};
    if (MV.room && !$("match").hidden) mvRender(true);
    if (typeof HV !== "undefined" && HV.h && !$("hist").hidden) hvDraw();
  };
  img.src = "/maps/" + encodeURIComponent(name);
  return null;
}

// mvCorners: an image's four corners in world coordinates under a fit.
function mvCorners(fit, size) {
  const rad = fit.rotate * Math.PI / 180, c = Math.cos(rad), s = Math.sin(rad), k = fit.scale, fx = fit.flip ? -1 : 1;
  return [[0, 0], [size.w, 0], [0, size.h], [size.w, size.h]].map(([px, py]) => {
    const u = px * k * fx, v = py * k;
    return [fit.x + u * c - v * s, fit.z + u * s + v * c];
  });
}

function mvImageTransform(fit) {
  return `translate(${fit.x} ${fit.z}) rotate(${fit.rotate}) scale(${(fit.flip ? -1 : 1) * fit.scale} ${fit.scale})`;
}

// The fit shown for a floor: the one being calibrated, else the saved one.
// mvLayout: which map a floor uses in this room ({key: "03-02", name, layout,
// entities, scene, quest}); lobbies and unknown floors fall back to layout 0.
function mvLayout(floor) {
  const l = (MV.room?.layouts || []).find(x => x.floor === floor);
  if (l) return l;
  const h = n => n.toString(16).toUpperCase().padStart(2, "0");
  return {floor, key: `${h(floor)}-00`, layout: 0, entities: 0};
}

function mvLayoutNote(floor) {
  const l = mvLayout(floor), f = mvFit(floor);
  let t = ` · ${l.scene || "layout " + l.layout}${l.entities ? ", entity set " + l.entities : ""}${l.quest ? " (quest: layout 0 assumed)" : ""}`;
  if (f) t += ` · map ${esc(f.image)}${f.source === "disc" ? " (from your disc)" : " (hand-fitted)"}`;
  else if (MV.room?.kind === "game") t += " · no map image: run cmd/extract with your disc";
  return t;
}

function mvFit(floor) {
  if (MV.cal && MV.cal.floor === floor) return MV.cal.fit;
  // Older maps.json files were keyed by plain floor number.
  return MV.maps.fits[mvLayout(floor).key] || MV.maps.fits[String(floor)] || null;
}

function mvStartCal() {
  const floor = MV.floor;
  const saved = mvFit(floor);
  MV.cal = {floor, view: MV.view ? {...MV.view} : null, fit: saved ? {...saved} : null};
  if (!MV.cal.fit && MV.maps.images.length) mvCalImage(MV.maps.images[0], false);
  mvRender(true);
}

// Choosing an image for an uncalibrated floor stretches it across the view.
function mvCalImage(name, render = true) {
  const v = MV.cal.view || {x0: -200, z0: -200, x1: 200, z1: 200};
  const prev = MV.cal.fit;
  MV.cal.fit = {image: name, x: prev ? prev.x : v.x0, z: prev ? prev.z : v.z0, scale: prev ? prev.scale : 0, rotate: prev ? prev.rotate : 0, flip: prev ? prev.flip : false, opacity: prev ? prev.opacity : 0.6};
  const size = mvSize(name);
  const fill = sz => { if (!MV.cal.fit.scale) MV.cal.fit.scale = (v.x1 - v.x0) / sz.w; };
  if (size) fill(size);
  else { const t = setInterval(() => { const sz = MV.sizes[name]; if (sz && MV.cal && MV.cal.fit) { clearInterval(t); fill(sz); mvRender(true); } }, 100); setTimeout(() => clearInterval(t), 5000); }
  if (render) mvRender(true);
}

async function mvSaveCal(remove) {
  const body = remove ? {image: ""} : MV.cal.fit;
  const r = await fetch(`/api/maps/${mvLayout(MV.cal.floor).key}`, {method: "PUT", headers: {"Content-Type": "application/json"}, body: JSON.stringify(body)});
  if (!r.ok) { alert("Save failed: " + (await r.json()).error); return; }
  MV.maps.fits = await r.json();
  MV.cal = null;
  mvRender(true);
}

function mvCalBar() {
  const c = MV.cal, f = c.fit;
  if (!MV.maps.dir) return `<div class="mv-cal">The server has no map directory.</div>`;
  if (!MV.maps.images.length) return `<div class="mv-cal">No images in <span class="mono">${esc(MV.maps.dir)}</span>. Put one PNG/JPG per floor there (layout 0, the <span class="mono">_00</span> map), then <button class="btn sec2 small" onclick="mvLoadMaps().then(()=>{MV.cal=null;mvStartCal()})">reload</button> <button class="btn sec2 small" onclick="MV.cal=null;mvRender(true)">cancel</button></div>`;
  const opts = MV.maps.images.map(n => `<option${f && f.image === n ? " selected" : ""}>${esc(n)}</option>`).join("");
  return `<div class="mv-cal"><b>Calibrating ${esc(MV.floors.get(c.floor)?.name || "floor " + c.floor)}</b>
    <select onchange="mvCalImage(this.value)">${opts}</select>
    <span class="sub">drag to move · wheel to scale (shift: fine)</span>
    <button class="btn sec2 small" onclick="mvCalSet('rotate', (MV.cal.fit.rotate + 90) % 360)">⟳ 90°</button>
    <button class="btn sec2 small" onclick="mvCalSet('flip', !MV.cal.fit.flip)">⇋ mirror</button>
    <label>opacity <input type="range" min="0.1" max="1" step="0.05" value="${f ? f.opacity : 0.6}" oninput="mvCalSet('opacity', +this.value)"></label>
    <span class="mono sub" id="mv-cal-num"></span>
    <span style="margin-left:auto"></span>
    <button class="btn small" onclick="mvSaveCal(false)">Save</button>
    ${MV.maps.fits[mvLayout(c.floor).key] ? `<button class="btn sec2 small" onclick="mvSaveCal(true)">Remove map</button>` : ""}
    <button class="btn sec2 small" onclick="MV.cal=null;mvRender(true)">Cancel</button></div>`;
}

function mvCalSet(k, v) { if (!MV.cal.fit) return; MV.cal.fit[k] = v; mvCalApply(); }

// mvCalApply updates the image in place (no re-render while dragging).
function mvCalApply() {
  const img = document.querySelector(".mv-svg .m-bg"), f = MV.cal && MV.cal.fit;
  if (!f) return;
  if (img) { img.setAttribute("transform", mvImageTransform(f)); img.setAttribute("opacity", f.opacity); }
  const n = $("mv-cal-num");
  if (n) n.textContent = `x ${f.x.toFixed(1)} z ${f.z.toFixed(1)} · ${f.scale.toFixed(4)} u/px · ${f.rotate}°${f.flip ? " mirrored" : ""}`;
}

function mvWorld(svg, e) {
  const pt = svg.createSVGPoint(); pt.x = e.clientX; pt.y = e.clientY;
  const w = pt.matrixTransform(svg.getScreenCTM().inverse());
  return [w.x, w.y];
}

function mvBindCal() {
  const svg = document.querySelector(".mv-svg");
  if (!svg || !MV.cal || !MV.cal.fit) return;
  svg.classList.add("cal");
  let drag = null;
  svg.onpointerdown = e => { drag = {w: mvWorld(svg, e), x: MV.cal.fit.x, z: MV.cal.fit.z}; svg.setPointerCapture(e.pointerId); };
  svg.onpointermove = e => {
    if (!drag) return;
    const [wx, wz] = mvWorld(svg, e);
    MV.cal.fit.x = drag.x + wx - drag.w[0]; MV.cal.fit.z = drag.z + wz - drag.w[1];
    mvCalApply();
  };
  svg.onpointerup = () => { drag = null; };
  svg.onwheel = e => {
    e.preventDefault();
    const f = MV.cal.fit, [wx, wz] = mvWorld(svg, e);
    const k = Math.exp(-e.deltaY * (e.shiftKey ? 0.0002 : 0.0015));
    // Scale about the cursor so the point under it stays put.
    f.x = wx + (f.x - wx) * k; f.z = wz + (f.z - wz) * k; f.scale *= k;
    mvCalApply();
  };
  mvCalApply();
}

function closeMatch() {
  clearInterval(MV.timer);
  MV.timer = 0;
  if (!$("match").hidden && new URLSearchParams(location.search).has("match")) history.replaceState(history.state, "", TAB === "overview" ? location.pathname : `?tab=${TAB}`);
  $("match").hidden = true;
}

async function mvPoll() {
  const id = MV.id;
  let r;
  try { r = await fetch(`/api/rooms/${id}?since=${MV.since}`); } catch { return; }
  if (id !== MV.id) return;
  if (r.status === 404) {
    MV.ended = true; clearInterval(MV.timer); MV.timer = 0;
    mvTimeline(); // the timeline outlives the room
    if (!MV.room) { $("mv-body").innerHTML = `<div class="empty">That room has ended; its timeline is below.</div>`; return; }
    mvRender();
    return;
  }
  const j = await r.json();
  MV.room = j.room; MV.quest = j.quest || null; MV.since = j.room.clock; MV.recording = j.recording || "";
  for (const f of j.room.floors || []) {
    const cur = MV.floors.get(f.floor) || {floor: f.floor, name: f.name, points: [], events: []};
    cur.points.push(...f.points); cur.events.push(...f.events);
    MV.floors.set(f.floor, cur);
  }
  // Default floor: where most members are (ignoring nothing-yet floors).
  const members = MV.room.members || [];
  if (MV.floor === null || (MV.follow && !MV.floors.has(MV.floor))) {
    const count = new Map();
    members.forEach(m => count.set(m.floor, (count.get(m.floor) || 0) + 1));
    const best = [...count.entries()].sort((a, b) => b[1] - a[1])[0];
    MV.floor = best ? best[0] : (MV.floors.keys().next().value ?? null);
  }
  if (!MV.cal) mvRender();
  mvTimeline();
}

// The game's timeline: filters by kind, newest first. Every hit is left out
// unless asked for (there are hundreds).
const MV_TL_KINDS = [["all", "everything"], ["combat", "kills & deaths"], ["items", "drops & pickups"], ["chat", "chat"]];
async function mvTimeline() {
  const id = MV.id;
  let rows;
  try { rows = await (await fetch(`/api/rooms/${id}/timeline`)).json(); } catch { return; }
  if (id !== MV.id) return;
  MV.tl = rows;
  mvRenderTimeline();
}
function mvRenderTimeline() {
  const f = MV.tlKind || "all", rows = MV.tl || [];
  const want = e => e.kind === "damage" ? MV.tlHits : f === "all" ? true
    : f === "combat" ? ["kill", "death", "hit", "revive"].includes(e.kind)
    : f === "items" ? ["drop", "pickup"].includes(e.kind) : e.kind === f;
  $("mv-tl-tools").innerHTML = MV_TL_KINDS.map(([k, l]) => `<button class="btn sec2 small${k === f ? " on" : ""}" onclick="MV.tlKind='${k}';mvRenderTimeline()">${l}</button>`).join("") +
    `<label class="ch-chk" style="margin:0 0 0 8px"><input type="checkbox" ${MV.tlHits ? "checked" : ""} onchange="MV.tlHits=this.checked;mvRenderTimeline()"> every hit</label>`;
  const shown = rows.filter(want).reverse();
  $("mv-tl").innerHTML = shown.length ? shown.map(e => `<div class="mv-tl-row"><span class="t">${tm(e.time)}</span><span class="mv-tl-k ${esc(e.kind)}">${esc(e.kind)}</span>
      <b>${esc(e.who)}</b><span>${esc(e.text)}${e.floor ? ` <span class="sub">${esc(e.floor)}</span>` : ""}${e.verdict ? " " + drVerdict(e.verdict) : ""}${e.raw ? ` <a class="roomlink" onclick="closeMatch();openItemBytes('${e.raw}')">bytes</a>` : ""}</span></div>`).join("")
    : `<div class="empty">Nothing ${f === "all" ? "" : "of that kind "}yet.</div>`;
}

function mvColor(session) {
  const m = (MV.room?.members || []).find(x => x.session === session);
  if (m && m.section_id && SEC[m.section_id]) return SEC[m.section_id];
  return MV_COLORS[session % MV_COLORS.length];
}

function mvRender(force) {
  if (MV.cal && !force) return;
  const r = MV.room;
  const kv = rows => `<table class="kv">${rows.filter(x => x[1] !== undefined && x[1] !== "" && x[1] !== null).map(([k, v]) => `<tr><th>${k}</th><td>${v}</td></tr>`).join("")}</table>`;
  $("mv-title").innerHTML = `${esc(r.kind === "game" ? `“${r.name}”` : r.label)} <span class="pill">${esc(r.kind)}</span>` +
    (MV.ended ? ` <span class="pill" style="color:var(--bad)">ended</span>` : "");
  const shipName = CFG && CFG.ships[r.ship] ? CFG.ships[r.ship].name : "Ship " + (r.ship + 1);
  const meta = kv([
    ["Where", esc(`${shipName} · block ${r.block}`)], ["Difficulty", esc(r.difficulty)],
    ["Section ID", r.section_id ? sec(r.section_id) : ""], ["Random seed", r.seed ? `<span class="mono">${r.seed}</span>` : ""],
    ["Password", r.kind === "game" ? (r.locked ? "yes" : "no") : ""],
    ["Quest", MV.quest ? esc(MV.quest.name) : esc(r.quest)], ["Running for", esc(r.age)],
    ["Recording", MV.recording ? `<a class="roomlink" onclick="closeMatch();openHistory('${esc(MV.recording)}')">history and replay</a>` : ""],
    ["Damage dealt", r.totals.damage_dealt], ["Kills", r.totals.kills], ["Deaths", r.totals.deaths],
  ]);
  const members = (r.members || []).map(m => `<tr>
      <td><i class="sw" style="background:${mvColor(m.session)}"></i>${m.client_id}${m.leader ? " ★" : ""}</td>
      <td><b>${esc(m.name)}</b>${m.bot ? ' <span class="pill">bot</span>' : ""}<div class="sub">${esc(m.class || "")}${m.level ? " Lv " + m.level : ""} ${sec(m.section_id)}</div></td>
      <td>${esc(m.floor_name)}<div class="sub mono">${m.position[0].toFixed(0)}, ${m.position[2].toFixed(0)}</div></td>
      <td class="num">${m.current_hp ?? "—"}</td><td class="num">${m.combat.damage_dealt}</td><td class="num">${m.combat.kills}</td><td class="num">${m.combat.deaths}</td></tr>`).join("");
  const enemies = (r.enemies || []);
  const killed = enemies.filter(e => e.dead).length;
  const qfloors = MV.quest ? MV.quest.floors.map(f => `<div><b>${esc(f.name)}</b>: ${f.enemies} enemies <span class="sub">(${Object.entries(f.by_type).map(([n, c]) => `${c} ${esc(n)}`).join(", ")})</span></div>`).join("") : "";
  const floors = [...MV.floors.values()].sort((a, b) => a.floor - b.floor);
  $("mv-body").innerHTML = `
    <div class="mv-grid">
      <div class="mv-map card">
        <div class="mv-tabs">${floors.map(f => `<button class="btn sec2 small${f.floor === MV.floor ? " on" : ""}" onclick="MV.follow=false;MV.floor=${f.floor};mvRender()">${esc(f.name)} <span class="sub">${new Set(f.points.map(p => p.s)).size}p</span></button>`).join("") || `<span class="sub">No positions yet: players report them as they move.</span>`}
          ${MV.floor !== null && !MV.cal ? `<button class="btn sec2 small" onclick="mvStartCal()" title="line up a map image from data/maps with the world coordinates">${mvFit(MV.floor) ? "Recalibrate" : "Add"} map</button>` : ""}
          <label style="margin-left:auto"><input type="checkbox" id="mv-trails" ${MV.trails === false ? "" : "checked"} onchange="MV.trails=this.checked;mvRender()"> trails</label>
          <label><input type="checkbox" id="mv-dmg" ${MV.dmg ? "checked" : ""} onchange="MV.dmg=this.checked;mvRender()"> every hit</label></div>
        ${MV.cal ? mvCalBar() : ""}
        ${mvMap(MV.floors.get(MV.floor))}
        <div class="mv-legend"><span><i class="lg" style="background:#56d364"></i>kill</span><span><i class="lg" style="background:#f85149"></i>death</span><span><i class="lg" style="background:#d2a8ff"></i>player hit</span><span><i class="lg" style="background:#ffa657"></i>damage dealt</span><span>top-down, world units, z ↓ · positions from 6x20/3E/3F/40/42${MV.floor !== null ? mvLayoutNote(MV.floor) : ""}</span></div>
      </div>
      <div class="mv-side">
        <div class="card"><h2>Match</h2>${meta}</div>
        <div class="card"><h2>Players</h2>${members ? `<table><tr><th>Slot</th><th>Player</th><th>Floor / x, z</th><th class="num">HP</th><th class="num">Dmg</th><th class="num">Kills</th><th class="num">Deaths</th></tr>${members}</table>` : `<div class="empty">nobody left</div>`}</div>
        ${r.kind === "game" ? `<div class="card"><h2>Enemies</h2>
          <div class="sub">${enemies.length} hit, ${killed} killed (reported by 6x0A; ${MV.quest ? "the quest's spawn points are relative to map sections, so they are listed, not drawn" : (enemies.some(e => e.name) ? "free play: named from your disc's enemy lists" : "free play: start the server with -disc to name them")})</div>
          ${qfloors ? `<div style="margin:6px 0">${qfloors}</div>` : ""}
          <div class="mv-enemies">${enemies.map(e => `<span class="pill${e.dead ? " dead" : ""}" title="enemy #${e.index}, total damage ${e.damage}">${e.name ? esc(e.name) : "#" + e.index} · ${e.damage}${e.dead ? " ✝" : ""}</span>`).join(" ") || `<span class="sub">none hit yet</span>`}</div></div>` : ""}
      </div>
    </div>`;
  mvBindCal();
}

// mvMap draws one floor as SVG in world coordinates.
function mvMap(f) {
  if (!f) return `<div class="empty" style="height:420px">No map data on this floor yet.</div>`;
  const r = MV.room;
  const here = (r.members || []).filter(m => m.floor === f.floor);
  const xs = [], zs = [];
  f.points.forEach(p => { xs.push(p.x); zs.push(p.z); });
  f.events.forEach(e => { xs.push(e.x); zs.push(e.z); });
  here.forEach(m => { xs.push(m.position[0]); zs.push(m.position[2]); });
  const fit = mvFit(f.floor), size = fit && mvSize(fit.image);
  // Show the whole map when it's a sensible size; boss maps span several
  // far-apart arenas, so for those the view follows the players instead.
  if (size && !MV.cal) {
    const cs = mvCorners(fit, size), w = Math.max(...cs.map(c => c[0])) - Math.min(...cs.map(c => c[0])), h = Math.max(...cs.map(c => c[1])) - Math.min(...cs.map(c => c[1]));
    if (Math.max(w, h) <= 6000 || !xs.length) cs.forEach(([x, z]) => { xs.push(x); zs.push(z); });
  }
  if (!xs.length) return `<div class="empty" style="height:420px">No positions on this floor yet.</div>`;
  let x0, x1, z0, z1;
  if (MV.cal && MV.cal.view) ({x0, x1, z0, z1} = MV.cal.view);
  else {
    x0 = Math.min(...xs); x1 = Math.max(...xs); z0 = Math.min(...zs); z1 = Math.max(...zs);
    const minSpan = 160;
    if (x1 - x0 < minSpan) { const c = (x0 + x1) / 2; x0 = c - minSpan / 2; x1 = c + minSpan / 2; }
    if (z1 - z0 < minSpan) { const c = (z0 + z1) / 2; z0 = c - minSpan / 2; z1 = c + minSpan / 2; }
    const pad = Math.max(x1 - x0, z1 - z0) * 0.08;
    x0 -= pad; x1 += pad; z0 -= pad; z1 += pad;
  }
  MV.view = {x0, x1, z0, z1};
  if (MV.cal && !MV.cal.view) MV.cal.view = {...MV.view};
  const bg = fit && size ? `<image class="m-bg" href="/maps/${encodeURIComponent(fit.image)}" width="${size.w}" height="${size.h}" transform="${mvImageTransform(fit)}" opacity="${fit.opacity}" preserveAspectRatio="none" style="image-rendering:auto"/>` : "";
  const span = Math.max(x1 - x0, z1 - z0), u = span / 100; // u: one "UI unit" in world units
  // Grid with round steps.
  const step = [10, 20, 50, 100, 200, 500, 1000].find(s => span / s <= 12) || 2000;
  let grid = "";
  for (let x = Math.ceil(x0 / step) * step; x <= x1; x += step) grid += `<line x1="${x}" y1="${z0}" x2="${x}" y2="${z1}"/><text x="${x + u * 0.4}" y="${z0 + u * 2.2}">${x}</text>`;
  for (let z = Math.ceil(z0 / step) * step; z <= z1; z += step) grid += `<line x1="${x0}" y1="${z}" x2="${x1}" y2="${z}"/><text x="${x0 + u * 0.4}" y="${z - u * 0.5}">${z}</text>`;
  // Trails, split where a player jumped (warps, floor changes in and out).
  let trails = "";
  if (MV.trails !== false) {
    const bySession = new Map();
    f.points.forEach(p => { if (!bySession.has(p.s)) bySession.set(p.s, []); bySession.get(p.s).push(p); });
    bySession.forEach((pts, s) => {
      let seg = [];
      const flush = () => { if (seg.length > 1) trails += `<polyline points="${seg.join(" ")}" stroke="${mvColor(s)}"/>`; seg = []; };
      pts.forEach((p, i) => {
        if (i && Math.hypot(p.x - pts[i - 1].x, p.z - pts[i - 1].z) > 150) flush();
        seg.push(`${p.x.toFixed(1)},${p.z.toFixed(1)}`);
      });
      flush();
    });
  }
  const names = r.names || {};
  const marks = f.events.filter(e => MV.dmg || e.kind !== "damage").map(e => {
    const who = esc(e.player || names[e.s] || "s" + e.s);
    const tip = {kill: `${who} killed enemy #${e.enemy}`, death: `${who} died`, hit: `${who} was hit${e.amount ? " for " + e.amount : ""}`,
      damage: `${who} hit enemy #${e.enemy} for ${e.amount}`, revive: `${who} revived`, pickup: `${who} picked something up`}[e.kind] || e.kind;
    const t = `<title>${tip} · ${(e.t / 1000).toFixed(0)} s into the match</title>`;
    switch (e.kind) {
      case "kill": return `<path class="m-kill" d="M${e.x - u} ${e.z - u}L${e.x + u} ${e.z + u}M${e.x + u} ${e.z - u}L${e.x - u} ${e.z + u}">${t}</path>`;
      case "death": return `<g class="m-death">${t}<circle cx="${e.x}" cy="${e.z}" r="${u * 1.6}"/><path d="M${e.x - u} ${e.z}L${e.x + u} ${e.z}M${e.x} ${e.z - u}L${e.x} ${e.z + u}"/></g>`;
      case "hit": return `<circle class="m-hit" cx="${e.x}" cy="${e.z}" r="${u * 0.7}">${t}</circle>`;
      case "pickup": return `<rect class="m-pick" x="${e.x - u * 0.5}" y="${e.z - u * 0.5}" width="${u}" height="${u}">${t}</rect>`;
      case "damage": return `<circle class="m-dmg" cx="${e.x}" cy="${e.z}" r="${u * 0.45}">${t}</circle>`;
      default: return `<circle class="m-hit" cx="${e.x}" cy="${e.z}" r="${u * 0.7}">${t}</circle>`;
    }
  }).join("");
  const dots = here.map(m => `<g class="m-player"><title>${esc(m.name)} · ${m.position[0].toFixed(1)}, ${m.position[2].toFixed(1)}</title>
    <circle cx="${m.position[0]}" cy="${m.position[2]}" r="${u * 1.9}" fill="${mvColor(m.session)}"/>
    <text x="${m.position[0]}" y="${m.position[2] - u * 2.8}" font-size="${u * 2.6}" text-anchor="middle">${esc(m.name)}${m.current_hp != null ? ` · ${m.current_hp} HP` : ""}</text></g>`).join("");
  return `<svg class="mv-svg" viewBox="${x0} ${z0} ${x1 - x0} ${z1 - z0}" preserveAspectRatio="xMidYMid meet" style="--u:${u}">
    ${bg}<g class="m-grid${bg ? " over" : ""}" font-size="${u * 1.8}">${grid}</g><g class="m-trails">${trails}</g><g>${marks}</g><g>${dots}</g></svg>`;
}

document.addEventListener("keydown", e => { if (e.key === "Escape" && !$("match").hidden) closeMatch(); });
