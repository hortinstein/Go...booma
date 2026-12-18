"use strict";
// Analysis group: Checks & risk, Heatmaps, Query (dashboard/analytics.go,
// world/checks.go, internal/analytics).

const AN = {risk: [], flags: [], session: null, check: "", timer: null,
  heat: null, key: "", layer: "death", routes: false, bots: false, player: "", days: "",
  maps: null, sizes: {}, q: "", schema: null};

const anSev = n => [`<span class="hp-st ok">●</span> worth a look`, `<span class="hp-st warn">▲</span> suspicious`, `<span class="hp-st bad">✕</span> very unlikely`][Math.max(0, Math.min(2, n - 1))];
const anCheckName = {damage: "damage", movement: "movement", item: "item"};

// ---------------------------------------------------------------------------
// Checks & risk

async function ckLoad() {
  const [risk, flags] = await Promise.all([fetch("/api/risk").then(r => r.json()).catch(() => null), fetch("/api/checks").then(r => r.json()).catch(() => null)]);
  if (!risk || !flags) return;
  AN.risk = risk; AN.flags = flags;
  ckDraw();
}

function ckDraw() {
  const rows = AN.risk;
  $("rk-list").innerHTML = rows.length ? `<table><tr><th>Player</th><th class="num">Score</th><th></th><th>Why</th><th class="num">Flags</th><th>Last</th></tr>${rows.map(r => `
    <tr class="clickable${AN.session === r.session_id ? " sel" : ""}" onclick="AN.session=AN.session===${r.session_id}?null:${r.session_id};ckDraw()" title="show this session's flags">
      <td><b>${esc(r.player || "?")}</b> ${r.online ? '<span class="pill" style="color:var(--ok)">online</span>' : ""}<div class="sub">session ${r.session_id}${r.guild_card ? ` · guild card ${r.guild_card}` : ""}</div></td>
      <td class="num rk-score">${r.score}</td><td style="width:120px"><div class="bar"><i style="width:${r.score}%"></i></div></td>
      <td>${r.reasons.map(x => `<span class="rk-why" title="${esc(x.example)}">${anSev(x.severity).replace(/ [a-z ]+$/, "")} ${esc(anCheckName[x.check] || x.check)}${x.count > 1 ? ` ×${x.count}` : ""} <b>+${x.points}</b></span>`).join(" ")}</td>
      <td class="num">${r.flags}</td><td>${tm(r.last)}</td></tr>`).join("")}</table>`
    : `<div class="empty">No session has been flagged.</div>`;
  const list = AN.flags.filter(f => (AN.session === null || f.session_id === AN.session) && (!AN.check || f.check === AN.check)).reverse();
  const who = AN.session !== null ? (AN.risk.find(r => r.session_id === AN.session) || {}).player : "";
  $("ck-filter").innerHTML = `${["", "damage", "movement", "item"].map(c => `<button class="btn small ${AN.check === c ? "" : "sec2"}" onclick="AN.check='${c}';ckDraw()">${c || "all checks"}</button>`).join("")}
    ${AN.session !== null ? `<button class="btn small sec2" onclick="AN.session=null;ckDraw()">✕ only ${esc(who || "session " + AN.session)}</button>` : ""}`;
  $("ck-list").innerHTML = list.length ? table(list.slice(0, 200), [
    {h: "When", f: x => tm(x.time)}, {h: "Player", f: x => esc(x.player)}, {h: "Check", f: x => esc(x.check)}, {h: "How sure", f: x => anSev(x.severity)},
    {h: "What was reported", f: x => esc(x.detail) + (x.innocent ? `<div class="sub">Could also be: ${esc(x.innocent)}</div>` : "")},
    {h: "Where", f: x => x.room_id ? `<a class="roomlink" title="this game's map and timeline" onclick="openMatch(${x.room_id})">${esc(x.room)}</a>` : esc(x.room || "")}])
    : `<div class="empty">Nothing flagged${AN.session !== null || AN.check ? " for this filter" : ""}.</div>`;
}

// ---------------------------------------------------------------------------
// Heatmaps

async function hmLoad() {
  const p = new URLSearchParams();
  if (AN.bots) p.set("bots", "1");
  if (AN.player) p.set("player", AN.player);
  if (AN.days) p.set("days", AN.days);
  const [h, m] = await Promise.all([fetch("/api/analysis/heatmaps?" + p).then(r => r.json()).catch(() => null),
    AN.maps ? AN.maps : fetch("/api/maps").then(r => r.json()).catch(() => ({fits: {}}))]);
  AN.heat = h; AN.maps = m;
  if (!h) return;
  if (!h.maps.length) {
    $("hm-view").innerHTML = `<div class="empty">${h.recording ? `No positions in ${h.games ? "the recorded games" : "any recorded game yet"}${AN.player || AN.days || !AN.bots ? " for this filter" : ""}. Play a game: every recorded game adds to these maps.` : "Recording is off, so there are no games to draw. Turn it on in Settings."}</div>`;
    $("hm-side").innerHTML = ""; $("hm-key").innerHTML = "";
    return;
  }
  if (!h.maps.some(x => x.key === AN.key)) AN.key = (h.maps.find(x => x.floor > 0) || h.maps[0]).key;
  $("hm-key").innerHTML = h.maps.map(x => `<option value="${x.key}"${x.key === AN.key ? " selected" : ""}>${esc(x.area)} (${x.key}) · ${x.games} game${x.games === 1 ? "" : "s"}</option>`).join("");
  hmDraw();
}

function hmDraw() {
  const m = AN.heat && AN.heat.maps.find(x => x.key === AN.key);
  if (!m) return;
  $("hm-routes").checked = AN.routes; $("hm-bots").checked = AN.bots; $("hm-layer").value = AN.layer;
  const walk = m.layers.walk || [], ev = AN.layer ? m.layers[AN.layer] || [] : [];
  const pts = [...walk, ...ev];
  m.routes.forEach(r => r.points.forEach(p => pts.push([p[0], p[1], 0])));
  if (!pts.length) { $("hm-view").innerHTML = `<div class="empty">Nothing on this floor for this filter.</div>`; return; }
  let x0 = Math.min(...pts.map(p => p[0])), x1 = Math.max(...pts.map(p => p[0])), z0 = Math.min(...pts.map(p => p[1])), z1 = Math.max(...pts.map(p => p[1]));
  const pad = Math.max(60, (x1 - x0 + z1 - z0) * 0.05);
  x0 -= pad; x1 += pad; z0 -= pad; z1 += pad;
  const u = Math.max(x1 - x0, z1 - z0) / 300;
  const fit = AN.maps && AN.maps.fits ? AN.maps.fits[m.key] : null;
  let size = fit && AN.sizes[fit.image];
  if (fit && size === undefined) {
    AN.sizes[fit.image] = null;
    const img = new Image();
    img.onload = () => { AN.sizes[fit.image] = {w: img.naturalWidth, h: img.naturalHeight}; hmDraw(); };
    img.src = "/maps/" + encodeURIComponent(fit.image);
  }
  const bg = fit && size ? `<image href="/maps/${encodeURIComponent(fit.image)}" width="${size.w}" height="${size.h}" transform="translate(${fit.x} ${fit.z}) rotate(${fit.rotate || 0}) scale(${(fit.flip ? -1 : 1) * fit.scale} ${fit.scale})" opacity="0.55" preserveAspectRatio="none"/>` : "";
  // Walking: one blue ramp, log-scaled so corridors and rooms both show.
  const RAMP = ["#0f4a96", "#1757ac", "#1b64be", "#2370cd", "#257de0", "#338ced", "#519ced", "#6aabf1", "#84b9f3", "#9dc8f7", "#b6d5f8", "#cce3fd"];
  const wmax = Math.log1p(m.max.walk || 1);
  const half = m.cell / 2;
  const cells = walk.map((b, i) => {
    const t = Math.log1p(b[2]) / wmax;
    return `<rect x="${b[0] - half}" y="${b[1] - half}" width="${m.cell}" height="${m.cell}" fill="${RAMP[Math.min(RAMP.length - 1, Math.floor(t * RAMP.length))]}" fill-opacity="${0.35 + 0.55 * t}" data-w="${i}"/>`;
  }).join("");
  const routes = AN.routes ? m.routes.map(r => `<polyline points="${r.points.map(p => p.join(",")).join(" ")}" class="hm-route" stroke-width="${0.9 * u}"><title>${esc(r.player)} · ${esc(tm(r.start))}</title></polyline>`).join("") : "";
  const emax = m.max[AN.layer] || 1;
  const dots = ev.map((b, i) => `<circle cx="${b[0]}" cy="${b[1]}" r="${(2.5 + 6 * Math.sqrt(b[2] / emax)) * u}" class="hm-ev" stroke-width="${u}" data-e="${i}"/>`).join("");
  const label = {kill: "enemies defeated", hit: "times players were hit", death: "deaths", drop: "items dropped"}[AN.layer] || "";
  $("hm-view").innerHTML = `<svg viewBox="${x0} ${z0} ${x1 - x0} ${z1 - z0}" class="sq-svg hm-svg" role="img" aria-label="Heatmap of ${esc(m.area)}">${bg}<g>${cells}</g>${routes}<g>${dots}</g></svg>
    <div class="hm-legend"><span>walking: less</span><span class="hm-ramp" style="background:linear-gradient(90deg,${RAMP.join(",")})"></span><span>more time</span>
      ${AN.layer ? `<span class="hm-dot"></span><span>${label} (bigger: more)</span>` : ""}${AN.routes ? `<span class="hm-line"></span><span>one walk (newest ${m.routes.length})</span>` : ""}
      <span class="sub">· ${fit ? `floor plan ${esc(m.key)}` : "no floor plan for this layout (extract your disc to get one)"} · grid ${m.cell} units</span></div>`;
  const svg = $("hm-view").querySelector("svg");
  svg.onmousemove = e => {
    const t = e.target;
    if (t.dataset.w !== undefined) { const b = walk[+t.dataset.w]; obTip(e, `<b>${b[2]}</b> position samples<br><span class="sub">about ${Math.round(b[2] / 4)} s of walking</span>`); }
    else if (t.dataset.e !== undefined) { const b = ev[+t.dataset.e]; obTip(e, `<b>${b[2]}</b> ${label}`); }
    else obTip();
  };
  svg.onmouseleave = () => obTip();
  // Side panel: totals, and the busiest cells as the table view.
  const tot = l => (m.layers[l] || []).reduce((a, b) => a + b[2], 0);
  const hot = ev.slice().sort((a, b) => b[2] - a[2]).slice(0, 8);
  $("hm-side").innerHTML = `<div class="hm-stats">
      <div><b>${m.games}</b><span>games</span></div><div><b>${Math.round(m.seconds / 60)}</b><span>player-minutes</span></div>
      <div><b>${fmtN(tot("kill"))}</b><span>kills</span></div><div><b>${fmtN(tot("death"))}</b><span>deaths</span></div>
      <div><b>${fmtN(tot("hit"))}</b><span>hits taken</span></div><div><b>${fmtN(tot("drop"))}</b><span>drops</span></div></div>
    <div class="sub">Players: ${m.players.map(esc).join(", ") || "-"}</div>
    ${AN.layer ? `<h3 class="hp-h3">Busiest spots: ${label}</h3>${hot.length ? table(hot, [{h: "x", num: 1, f: b => Math.round(b[0])}, {h: "z", num: 1, f: b => Math.round(b[1])}, {h: "Count", num: 1, f: b => b[2]}]) : `<div class="sub">none on this floor</div>`}` : ""}`;
}

// ---------------------------------------------------------------------------
// Query console

const QY_EXAMPLES = [
  ["Deaths by floor", "kind:death | count by floor"],
  ["Who deals the most damage", "from:events kind:damage | sum amount by player"],
  ["Top killers per game", "from:players bot:no | sort kills desc | limit 10 | fields day,player,game,kills,deaths,minutes"],
  ["Longest games", "from:games | sort minutes desc | limit 10"],
  ["Chat mentioning items", "kind:chat mate"],
  ["Hits reported, by player", "from:packets dir:C sub:0A | count by player"],
  ["When people play", "from:games | count by day"],
];

async function qyInit() {
  if (!AN.schema) AN.schema = await fetch("/api/analysis/schema").then(r => r.json()).catch(() => []);
  $("qy-examples").innerHTML = QY_EXAMPLES.map(([t, q]) => `<button class="btn small sec2" onclick="$('qy-q').value=${esc(JSON.stringify(q))};qyRun()">${esc(t)}</button>`).join("");
  $("qy-help").innerHTML = `<p class="sub">Write <code>from:<i>source</i></code>, filters (<code>field:value</code>, <code>field!:value</code>, <code>field~part</code>, <code>field&gt;n</code>; <code>a,b</code> means either), free words to search the text, then pipe stages:
    <code>| count by f</code>, <code>| sum f by g</code> (also avg, min, max), <code>| sort f desc</code>, <code>| limit n</code>, <code>| fields a,b</code>. Quote values with spaces: <code>floor:"Cave 1"</code>.</p>
    ${AN.schema.map(s => `<details><summary><b>${s.name}</b> <span class="sub">${esc(s.doc)}</span></summary>
      <div class="qy-fields">${s.fields.map(f => `<span><code>${f.name}</code> ${esc(f.doc)}</span>`).join("")}</div></details>`).join("")}`;
  if (!$("qy-q").value) { $("qy-q").value = QY_EXAMPLES[0][1]; qyRun(); }
}

async function qyRun() {
  const q = $("qy-q").value.trim();
  if (!q) return;
  $("qy-meta").textContent = "running…";
  const r = await fetch("/api/analysis/query?q=" + encodeURIComponent(q)).then(r => r.json()).catch(e => ({error: String(e)}));
  if (r.error) { $("qy-meta").innerHTML = `<span style="color:var(--bad)">${esc(r.error)}</span>`; $("qy-out").innerHTML = ""; return; }
  const res = r.result;
  history.replaceState(null, "", "?tab=query&q=" + encodeURIComponent(q));
  $("qy-meta").innerHTML = `${fmtN(res.matched)} matching of ${fmtN(res.scanned)} looked at · ${r.ms} ms · <code>${esc(r.query)}</code>${res.note ? ` · ${esc(res.note)}` : ""}${res.capped ? " · stopped early: narrow the query" : ""}`;
  qyTable(res, $("qy-out"));
}

// qyTable draws a result. A grouped result (keys then one number) gets bars.
function qyTable(res, el) {
  if (!res.rows.length) { el.innerHTML = `<div class="empty">no rows</div>`; return; }
  const last = res.columns.length - 1;
  const grouped = /^(count|sum_|avg_|min_|max_)/.test(res.columns[last]) && res.rows.every(r => typeof r[last] === "number");
  const max = grouped ? Math.max(1, ...res.rows.map(r => r[last])) : 0;
  const cell = (c, v) => {
    if (v === null || v === undefined) return "";
    if (c === "file") return `<a class="roomlink" onclick="openHistory(${esc(JSON.stringify(v))})">${esc(v)}</a>`;
    if (typeof v === "number") return fmtN(v);
    return esc(String(v));
  };
  el.innerHTML = `<table><tr>${res.columns.map((c, i) => `<th class="${typeof res.rows[0][i] === "number" ? "num" : ""}">${esc(c)}</th>`).join("")}${grouped ? "<th></th>" : ""}</tr>
    ${res.rows.map(r => `<tr>${r.map((v, i) => `<td class="${typeof v === "number" ? "num" : ""}">${cell(res.columns[i], v)}</td>`).join("")}
      ${grouped ? `<td style="width:30%"><div class="bar"><i style="width:${100 * r[last] / max}%"></i></div></td>` : ""}</tr>`).join("")}</table>`;
}

document.addEventListener("tabchange", e => {
  clearInterval(AN.timer); AN.timer = null;
  if (e.detail === "checks") { ckLoad(); AN.timer = setInterval(ckLoad, 5000); }
  if (e.detail === "heatmaps") hmLoad();
  if (e.detail === "query") {
    const q = new URLSearchParams(location.search).get("q");
    if (q) $("qy-q").value = q;
    qyInit().then(() => q && qyRun());
  }
});
