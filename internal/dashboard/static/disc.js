"use strict";
// "Story quests" and "Text & art" tabs (Game data): what else the disc holds.
// The offline quests come from PSO/QUEST/*_E.BIN (script and text) and
// PSO/QUESTnn_J.DAT (enemies); the text from TEXTENGLISH.PR2; the pictures
// from the HUD and menu texture sets (gamedata/quests.go, ui.go).

const DQ = {quests: null, pick: 0, floor: 0, maps: null, sizes: {}, text: null, ui: null, col: 284};
const dqNeedDisc = what => `<div class="empty">${what} come from your PSO disc: start the server with <code>-disc path/to/your/pso.cdi</code>. If you already did, restart it once so the newer extraction (game data version 6) runs.</div>`;

async function renderStory() {
  if (!DQ.quests) {
    const r = await fetch("/api/disc/quests").then(r => r.json()).catch(() => ({}));
    if (!r.available) { $("sq-list").hidden = true; $("sq-view").innerHTML = dqNeedDisc("The offline story quests"); return; }
    DQ.quests = r.data;
    $("sq-list").hidden = false;
    DQ.maps = await fetch("/api/maps").then(r => r.json()).catch(() => ({fits: {}}));
  }
  $("sq-list").innerHTML = DQ.quests.map((q, i) => `<div class="ht-item${i === DQ.pick ? " on" : ""}" onclick="DQ.pick=${i};DQ.floor=0;renderStory()">
    <b>${q.number}. ${esc(q.name)}</b><div class="sub">${q.floors.filter(f => f.floor).map(f => esc(f.area)).join(" · ") || "Pioneer 2"} · ${q.enemies - (q.floors[0] && q.floors[0].floor === 0 ? q.floors[0].enemies.length : 0)} enemies</div></div>`).join("");
  sqDraw();
}

function sqDraw() {
  const q = DQ.quests[DQ.pick];
  if (!q) return;
  const floors = q.floors;
  const f = floors[Math.min(DQ.floor, floors.length - 1)];
  const clean = s => esc(s).replace(/\$C\d/g, "").replace(/\n/g, "<br>");
  const counts = {};
  (f.enemies || []).forEach(e => {
    if (e.name === "NPC") return;
    const c = counts[e.name] || (counts[e.name] = [0, 0]);
    c[0]++; c[1] += e.count || 1;
  });
  $("sq-view").innerHTML = `<h3 class="sq-title">${q.number}. ${esc(q.name)} <span class="sub mono">${esc(q.file)}</span></h3>
    <p>${clean(q.long || q.short)}</p>
    <div class="gl-tools">${floors.map((fl, i) => `<button class="btn ${i === DQ.floor ? "" : "sec2"} small" onclick="DQ.floor=${i};sqDraw()">${esc(fl.area)}</button>`).join("")}</div>
    <div class="sq-cols"><div id="sq-map"></div>
      <div><h3 class="hp-h3">${esc(f.area)}: ${f.enemies.filter(e => e.name !== "NPC").length} spawn points · ${f.waves} wave events · ${f.objects} objects</h3>
        ${Object.keys(counts).length ? table(Object.entries(counts).sort((a, b) => b[1][1] - a[1][1]), [{h: "Enemy", f: r => esc(r[0])}, {h: "Spawn points", num: 1, f: r => r[1][0]}, {h: "With children", num: 1, f: r => r[1][1] > r[1][0] ? r[1][1] : ""}]) : `<div class="sub">${f.floor === 0 ? "Pioneer 2: the people you talk to (NPC set entries)." : "No enemies on this floor."}</div>`}
      </div></div>
    <h3 class="hp-h3">Text in the quest script (${q.lines.length} lines)</h3>
    <div class="sq-lines">${q.lines.map(l => `<div>${clean(l)}</div>`).join("")}</div>`;
  sqMap(f);
}

// sqMap draws the floor plan with the quest's spawn points. Positions are
// room-relative in the quest file; extraction turned them into world
// coordinates with the floor's room table, so they line up with the plan.
function sqMap(f) {
  const el = $("sq-map");
  const fit = f.map && DQ.maps && DQ.maps.fits ? DQ.maps.fits[f.map] : null;
  const pts = f.enemies.filter(e => e.on_map);
  if (!pts.length) { el.innerHTML = `<div class="empty">No positions on this floor.</div>`; return; }
  let size = fit && DQ.sizes[fit.image];
  if (fit && size === undefined) {
    DQ.sizes[fit.image] = null;
    const img = new Image();
    img.onload = () => { DQ.sizes[fit.image] = {w: img.naturalWidth, h: img.naturalHeight}; sqMap(f); };
    img.src = "/maps/" + encodeURIComponent(fit.image);
  }
  let x0 = Math.min(...pts.map(p => p.x)), x1 = Math.max(...pts.map(p => p.x)), z0 = Math.min(...pts.map(p => p.z)), z1 = Math.max(...pts.map(p => p.z));
  const pad = Math.max(40, (x1 - x0 + z1 - z0) * 0.06);
  x0 -= pad; x1 += pad; z0 -= pad; z1 += pad;
  const u = Math.max(x1 - x0, z1 - z0) / 300; // world units per ~1/300 of the view, for marker sizes
  const bg = fit && size ? `<image href="/maps/${encodeURIComponent(fit.image)}" width="${size.w}" height="${size.h}" transform="translate(${fit.x} ${fit.z}) rotate(${fit.rotate || 0}) scale(${(fit.flip ? -1 : 1) * fit.scale} ${fit.scale})" opacity="${fit.opacity || 0.85}" preserveAspectRatio="none"/>` : "";
  el.innerHTML = `<svg viewBox="${x0} ${z0} ${x1 - x0} ${z1 - z0}" class="sq-svg" role="img" aria-label="Spawn points on ${esc(f.area)}">${bg}
    ${pts.map((p, i) => `<circle cx="${p.x}" cy="${p.z}" r="${(p.count > 1 ? 4.5 : 3.2) * u}" class="${p.name === "NPC" ? "sq-npc" : "sq-en"}" stroke-width="${1.2 * u}" data-i="${i}"/>`).join("")}</svg>
    <div class="sub"><span class="sq-key en"></span> enemy (bigger: a pack) <span class="sq-key npc"></span> person · ${fit ? `floor plan ${esc(f.map)}` : "no floor plan for this layout"} · point at a marker for details</div>`;
  el.querySelectorAll("circle").forEach(c => {
    const p = pts[+c.dataset.i];
    c.onmousemove = e => obTip(e, `<b>${esc(p.name)}</b>${p.count > 1 ? ` × ${p.count}` : ""}<br><span class="sub">room ${p.room} · wave ${p.wave}</span>`);
    c.onmouseleave = () => obTip();
  });
}

// ---------------------------------------------------------------------------
// Text & art

async function renderArt() {
  if (!DQ.text) {
    const [t, u] = await Promise.all([fetch("/api/disc/text").then(r => r.json()).catch(() => ({})), fetch("/api/disc/ui").then(r => r.json()).catch(() => ({}))]);
    if (!t.available) { $("ta-text").innerHTML = dqNeedDisc("The game's text and interface pictures"); $("ta-art").innerHTML = ""; return; }
    DQ.text = t.data; DQ.ui = u.available ? u.data : [];
  }
  const cols = DQ.text.collections.map((c, i) => ({i, n: (c || []).length, name: DQ.text.names[i] || ""})).filter(c => c.n > 0);
  const named = cols.filter(c => c.name), rest = cols.filter(c => !c.name);
  $("ta-col").innerHTML = `<optgroup label="Named">${named.map(c => `<option value="${c.i}"${c.i === DQ.col ? " selected" : ""}>${esc(c.name)} (${c.n})</option>`).join("")}</optgroup>
    <optgroup label="Other collections">${rest.map(c => `<option value="${c.i}"${c.i === DQ.col ? " selected" : ""}>#${c.i} (${c.n})</option>`).join("")}</optgroup>`;
  taText();
  const groups = {};
  DQ.ui.forEach(t => (groups[t.group] = groups[t.group] || []).push(t));
  $("ta-art").innerHTML = Object.entries(groups).map(([g, ts]) => `<h3 class="hp-h3">${esc(g)}</h3><div class="ta-grid">${ts.map(t => `
    <figure class="ta-fig"><a href="/gamedata/ui/${encodeURIComponent(t.file)}" target="_blank" rel="noopener"><img src="/gamedata/ui/${encodeURIComponent(t.file)}" alt="${esc(t.note || t.texture)}" loading="lazy"></a>
      <figcaption>${esc(t.note || t.texture)}<div class="sub mono">${esc(t.source)} · ${esc(t.texture)} · ${t.w}×${t.h}</div></figcaption></figure>`).join("")}</div>`).join("");
}

function taText() {
  if (!DQ.text) return;
  DQ.col = +$("ta-col").value || DQ.col;
  const q = ($("ta-q").value || "").toLowerCase();
  const list = (DQ.text.collections[DQ.col] || []).map((s, i) => [i, s]).filter(([, s]) => s && (!q || s.toLowerCase().includes(q)));
  const story = DQ.col === 284;
  $("ta-text").innerHTML = list.length ? (story
    ? `<div class="ta-story">${list.map(([, s]) => esc(s) || "<br>").join("<br>")}</div>`
    : `<table>${list.slice(0, 600).map(([i, s]) => `<tr><td class="num sub">${i}</td><td>${esc(s).replace(/\n/g, "<br>")}</td></tr>`).join("")}</table>${list.length > 600 ? `<div class="sub">${list.length - 600} more: narrow the search</div>` : ""}`)
    : `<div class="empty">no matches</div>`;
}

function taSearchAll() {
  const q = ($("ta-q").value || "").toLowerCase();
  if (!q || !DQ.text) return;
  const hits = [];
  DQ.text.collections.forEach((c, ci) => (c || []).forEach((s, i) => { if (s && s.toLowerCase().includes(q) && hits.length < 200) hits.push([ci, i, s]); }));
  $("ta-text").innerHTML = hits.length ? `<table><tr><th>Collection</th><th>#</th><th>Text</th></tr>${hits.map(([ci, i, s]) => `<tr><td>${esc(DQ.text.names[ci] || "#" + ci)}</td><td class="num sub">${i}</td><td>${esc(s).replace(/\n/g, "<br>")}</td></tr>`).join("")}</table>` : `<div class="empty">no matches anywhere</div>`;
}

document.addEventListener("tabchange", e => {
  if (e.detail === "story") renderStory();
  if (e.detail === "art") renderArt();
});
