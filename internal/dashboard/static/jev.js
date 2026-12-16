"use strict";
// Jev view (Live section): the context harness (internal/jev, cmd/jevbot).
// Live: the newest question with what code read off the screen for it.
// Fights: HP at each step of each fight and the move Jev chose.
// What Jev picks: how often and how sure, none_good (a missing option),
// repeats that could be a loop. Then what would be asked now, and the log.

const JV = {timer: 0, live: 0, sel: 0, filter: "all", lastLive: ""};

const usd = v => v >= 1 ? `$${v.toFixed(2)}` : v >= 0.01 ? `$${v.toFixed(3)}` : `$${(v || 0).toFixed(5)}`;

// Move groups for the fight chart: three hues (the most a dot chart can
// carry distinguishably), each with its own marker shape as well.
const JV_GROUPS = [
  {name: "attack", color: "#338ced", keys: ["attack", "attack_other"], shape: "circle"},
  {name: "move", color: "#e76624", keys: ["close_in", "back_off", "sidestep"], shape: "triangle"},
  {name: "heal / wait", color: "#00a888", keys: ["heal", "wait", "none_good"], shape: "square"},
];
const jvGroup = k => JV_GROUPS.find(g => g.keys.includes(k)) || JV_GROUPS[2];

// Where the HUD bar and radar sit on a frame (internal/jev/sight.go).
const JV_GEOM = {hp: [0.153, 0.333, 0.126], radar: [0.7469, 0.9523, 0.1302, 0.4010]};
const RADAR_UNITS = 270; // world units per radar half-width (cmd/jevbot/fight.go)

async function renderJev() {
  const [d, st, snap] = await Promise.all([
    (await fetch("/api/jev/decisions?limit=60")).json(),
    (await fetch("/api/jev/stats")).json(),
    (await fetch("/api/snapshot")).json()]);
  const t = d.totals || {};
  const hours = t.first && t.last ? Math.max((new Date(t.last) - new Date(t.first)) / 3.6e6, 1 / 60) : 0;
  const perDec = t.asked ? t.cost_usd / t.asked : 0;
  const m = st.modes || {};
  const L = st.latency_ms || {};
  $("jv-tiles").innerHTML = [
    ovTile("Decisions", ovNum(t.decisions), `${ovNum(m.fight || 0)} fight steps · ${ovNum(m.plan || 0)} floor plans`),
    ovTile("Pace", st.per_minute ? st.per_minute.toFixed(1) + "<small> /min</small>" : "–", "questions a minute, last 5 minutes"),
    ovTile("Jev's answer time", L.p50 != null ? `${L.p50}<small> ms</small>` : "–", L.p95 != null ? `p95 ${L.p95} ms · max ${L.max} ms` : "no answers yet"),
    ovTile("Kills under Jev", ovNum(st.kills || 0), `${(st.fights || []).length} fights in memory`),
    ovTile("No good option", ovNum(st.none_good || 0), st.kept ? `${(100 * (st.none_good || 0) / st.kept).toFixed(0)}% of answers: a missing option` : ""),
    ovTile("Longest repeat", st.streak && st.streak.n ? `${st.streak.n}<small>×</small>` : "–", st.streak && st.streak.n ? `${esc(st.streak.choice)} in a row (${esc(st.streak.mode)})` : "loop watch"),
    ovTile("Spent on Jev", usd(t.cost_usd - (st.tiers?.claude_usd || 0)), `${usd(perDec)} a decision · $${d.price_per_mtok}/M tokens`),
    ovTile("A 100-hour run", usd((hours ? t.cost_usd / hours : 0) * 100), "at this run's pace"),
  ].join("") + jvTiers(st.tiers);

  // What Jev picks.
  const modes = Object.keys(st.choices || {}).sort();
  $("jv-choices").innerHTML = modes.length ? modes.map(mo => {
    const rows = st.choices[mo], tot = rows.reduce((a, r) => a + r.n, 0);
    return `<div class="sub" style="margin:6px 0 2px">${mo === "fight" ? "Jev's fight steps" : mo === "goal" ? "Claude's goals" : "Jev's floor plans"} · ${tot} answers</div>
      <table class="jv-tab"><tr><th>option</th><th>chosen</th><th class="num">share</th><th class="num">mean p</th></tr>
      ${rows.map(r => `<tr><td class="mono">${esc(r.key)}</td><td><span class="ov-track"><i style="width:${100 * r.n / tot}%"></i></span></td><td class="num">${r.n} · ${(100 * r.n / tot).toFixed(0)}%</td><td class="num">${r.mean_p.toFixed(2)}</td></tr>`).join("")}</table>`;
  }).join("") + (st.missing && st.missing.length ? `<div class="sub" style="margin-top:10px">Latest <b>none_good</b> answers (Jev saw no good option; code took the likeliest listed one):</div>
      ${st.missing.slice().reverse().map(x => `<div class="jv-miss"><span class="sub">${new Date(x.time).toLocaleTimeString()}</span> ${esc(x.mode)} · p ${x.p.toFixed(2)} · took <span class="mono">${esc(x.taken || "nothing")}</span> <span class="sub">${esc(x.facts)}</span></div>`).join("")}` : "")
    : `<div class="empty">No answers yet.</div>`;

  $("jv-fights").innerHTML = (st.fights || []).length ? jvLegend() + st.fights.slice().reverse().slice(0, 4).map(jvFight).join("")
    : `<div class="empty">No fights yet. When an enemy comes within about 120 units on the radar, jevbot asks Jev before every move.</div>`;

  // What would be asked now (the floor-level plan).
  const ps = (snap.players || []).filter(p => p.stage === "game");
  if (!ps.some(p => p.session_id === JV.sel)) JV.sel = ps.length ? ps[0].session_id : 0;
  $("jv-players").innerHTML = ps.length ? ps.map(p => `<button class="btn ${p.session_id === JV.sel ? "" : "sec2"} small" onclick="JV.sel=${p.session_id};renderJev()">${esc(p.name)}</button>`).join(" ")
    : `<span class="sub">no one is in a game</span>`;
  if (JV.sel) {
    const r = await fetch(`/api/jev/${JV.sel}`);
    const c = r.ok ? await r.json() : null;
    if (!c) $("jv-now").innerHTML = `<div class="empty">player left</div>`;
    else if (!c.context.playable) $("jv-now").innerHTML = `<div class="empty">Not asked: ${esc(c.context.why)}</div>`;
    else $("jv-now").innerHTML = `<div class="sub">${c.context.options.length} options · ≈ ${ovNum(c.estimated_tokens)} tokens · ≈ ${usd(c.estimated_cost_usd)} to ask · facts ${esc(c.context.facts)}</div>
      ${jvOptions(c.context.options)}
      <details style="margin-top:8px"><summary class="sub">state sent to Jev</summary><pre class="mono jv-pre">${esc(JSON.stringify(c.context.state, null, 1))}</pre></details>`;
  } else $("jv-now").innerHTML = "";

  // The log.
  $("jv-filter").innerHTML = ["all", "goal", "pilot", "fight", "plan"].map(f => `<button class="btn small ${JV.filter === f ? "" : "sec2"}" onclick="JV.filter='${f}';renderJev()">${f}</button>`).join(" ");
  const list = (d.decisions || []).slice().reverse().filter(x => JV.filter === "all" || (x.mode || "plan") === JV.filter).slice(0, 30);
  $("jv-list").innerHTML = list.length ? list.map(x => `<div class="jv-dec">
      ${x.screenshot ? `<a href="/api/jev/shots/${encodeURIComponent(x.screenshot)}" target="_blank"><img src="/api/jev/shots/${encodeURIComponent(x.screenshot)}" loading="lazy" alt=""></a>` : `<div class="jv-noshot">no screenshot</div>`}
      <div>${jvBadge(x)} <b>${esc(x.name)}</b> <span class="sub">${new Date(x.time).toLocaleTimeString()} · ${esc(x.by)} · ${x.latency_ms} ms · ${ovNum(x.tokens)} tokens${x.estimated ? " (est.)" : ""} · ${usd(x.cost_usd)}</span>
        ${x.sight ? `<div class="sub">${jvSightLine(x.sight)}</div>` : ""}
        ${x.error ? `<div style="color:var(--bad)">${esc(x.error)}</div>` : `<div>picked <b>${esc(x.choice)}</b>${x.taken && x.taken !== x.choice ? `, took <b>${esc(x.taken)}</b>` : ""}${x.outcome ? ` → <span class="sub">${esc(x.outcome)}</span>` : ""}</div>`}
        ${x.asked ? `<div class="sub">asked because: ${esc(x.asked)}</div>` : ""}
        ${x.why ? `<div class="jv-why">“${esc(x.why)}”</div>` : ""}
        ${jvOptions(x.options, x.probabilities, x.choice)}</div></div>`).join("")
    : `<div class="empty">No decisions yet. Run <code>go run ./cmd/jevbot -player NAME -dry-run</code> (stand-in, free) or with <code>TYPESAFE_API_KEY</code> set.</div>`;
}

// The three tiers, once Claude has been the strategist: the standing goal
// and why, how often Claude was asked and why, and what the pilot did.
function jvTiers(t) {
  if (!t || !t.claude_calls) return "";
  const asked = Object.entries(t.asked || {}).sort((a, b) => b[1] - a[1]).map(([k, n]) => `${n} ${esc(k)}`).join(" · ");
  const age = t.goal_at ? Math.round((Date.now() - new Date(t.goal_at)) / 60000) : 0;
  return `<div class="jv-tiers">
    <div class="jv-tier" style="border-color:#9b6bd6"><div class="sub">1 · Claude: the standing goal</div>
      <div><b>${esc(t.goal || "–")}</b> <span class="sub">set ${age} min ago${t.goal_asked ? ` · asked because: ${esc(t.goal_asked)}` : ""}</span></div>
      ${t.goal_why ? `<div class="jv-why">“${esc(t.goal_why)}”</div>` : ""}
      <div class="sub">${t.claude_calls} calls · ${usd(t.claude_usd)} · median ${(t.claude_p50_ms / 1000).toFixed(1)} s · asked: ${asked}</div></div>
    <div class="jv-tier" style="border-color:#00a888"><div class="sub">2 · Pilot: no model; measured stick presses along the map's route, reads the screen every 0.5 s</div>
      <div><b>${ovNum(t.pilot_runs)}</b> runs of the goal · <b>${ovNum(t.pilot_fails)}</b> failed (stalled, blocked, no route); two in a row go back to Claude</div></div>
  </div>`;
}

// The live panel: newest question, polled every second.
async function renderJevLive() {
  const r = await (await fetch("/api/jev/latest")).json();
  const x = r.decision;
  if (!x) { $("jv-live").innerHTML = `<div class="empty">Waiting for jevbot's first question.</div>`; return; }
  const key = x.time + x.choice;
  const age = (Date.now() - new Date(x.time)) / 1000;
  $("jv-live-sub").textContent = `asked ${age < 90 ? age.toFixed(0) + " s" : Math.round(age / 60) + " min"} ago`;
  if (key === JV.lastLive) return;
  JV.lastLive = key;
  const s = x.sight;
  $("jv-live").innerHTML = `<div class="jv-live">
      <div class="jv-frame">${x.screenshot ? `<img src="/api/jev/shots/${encodeURIComponent(x.screenshot)}" alt="">` : `<div class="jv-noshot">no screenshot</div>`}${s ? jvOverlay(s) : ""}</div>
      <div>${s && s.radar ? jvRadar(s) : `<div class="jv-noshot" style="width:180px;height:180px">no radar on screen</div>`}
        <div class="sub" style="margin-top:6px">${s ? jvSightLine(s) : "nothing read off the screen"}</div></div>
    </div>
    <div style="margin-top:8px">${jvBadge(x)} picked <b>${esc(x.choice || "–")}</b>${x.taken && x.taken !== x.choice ? `, took <b>${esc(x.taken)}</b>` : ""} <span class="sub">${x.latency_ms} ms · ${ovNum(x.tokens)} tokens · ${esc(x.facts)}</span></div>
    ${x.outcome ? `<div class="sub">→ ${esc(x.outcome)}</div>` : x.error ? `<div style="color:var(--bad)">${esc(x.error)}</div>` : ""}
    ${jvOptions(x.options, x.probabilities, x.choice)}`;
}

// Each tier wears its own badge: Claude's goals, the pilot's runs, Jev's
// fight steps, and Jev's floor plans (when Jev is the strategist).
const JV_TIER = {
  goal: ["Claude · goal", "#9b6bd6"],
  pilot: ["pilot", "#00a888"],
  fight: ["Jev · fight", "var(--bad)"],
  plan: ["Jev · plan", ""],
};
function jvBadge(x) {
  const mo = x.mode || "plan";
  const [label, col] = JV_TIER[mo] || [mo, ""];
  return `<span class="pill" style="${col ? `border-color:${col};color:${col}` : ""}">${label}${mo === "fight" && x.fight ? " " + x.fight : ""}</span>`;
}

function jvSightLine(s) {
  const hp = s.hp >= 0 ? `HUD HP ${(s.hp * 100).toFixed(0)}%${s.lost > 0.01 ? ` (−${(s.lost * 100).toFixed(0)}% just now)` : ""}` : "no HP bar";
  if (!s.radar) return `${hp} · no radar`;
  const bl = (s.blips || []).map(b => Math.hypot(b.x, b.y) * RADAR_UNITS).sort((a, b) => a - b);
  const doors = s.doors || [];
  return `${hp} · radar: ${bl.length ? `${bl.length} enemies, nearest ≈ ${bl[0].toFixed(0)} units` : "no enemies"}${doors.length ? ` · ${doors.filter(d => d.locked).length} locked / ${doors.filter(d => !d.locked).length} open doors` : ""}`;
}

// What code read, drawn over the frame (640x480 coordinates).
function jvOverlay(s) {
  const [rx0, rx1, ry0, ry1] = JV_GEOM.radar.map((v, i) => v * (i < 2 ? 640 : 480));
  const cx = (rx0 + rx1) / 2, cy = (ry0 + ry1) / 2, h = (rx1 - rx0) / 2;
  const [hx0, hx1, hy] = [JV_GEOM.hp[0] * 640, JV_GEOM.hp[1] * 640, JV_GEOM.hp[2] * 480];
  return `<svg viewBox="0 0 640 480" class="jv-ov">
    ${s.hp >= 0 ? `<rect x="${hx0 - 2}" y="${hy - 6}" width="${hx1 - hx0 + 4}" height="12" fill="none" stroke="#fff" stroke-width="1.5" rx="2"/>
      <text x="${hx1 + 6}" y="${hy + 4}" class="jv-ovt">${(s.hp * 100).toFixed(0)}%</text>` : ""}
    ${s.radar ? `<rect x="${rx0}" y="${ry0}" width="${rx1 - rx0}" height="${ry1 - ry0}" fill="none" stroke="#fff" stroke-width="1.5" stroke-dasharray="4 3"/>
      ${(s.blips || []).map(b => `<circle cx="${cx + b.x * h}" cy="${cy - b.y * h}" r="5" fill="none" stroke="#fff" stroke-width="2"/>`).join("")}` : ""}
  </svg>`;
}

// The radar as data: the character at the centre, enemies, doors, and the
// distances that matter (a combo's reach, where a fight starts).
function jvRadar(s) {
  const W = 180, c = W / 2, k = (W / 2 - 6); // px per radar half-width
  const ring = (units, label) => `<circle cx="${c}" cy="${c}" r="${units / RADAR_UNITS * k}" fill="none" stroke="var(--line)" stroke-dasharray="3 3"/>
    <text x="${c + 3}" y="${c - units / RADAR_UNITS * k - 2}" class="jv-rt">${label}</text>`;
  return `<svg viewBox="0 0 ${W} ${W}" width="${W}" height="${W}" class="jv-radar" role="img" aria-label="radar: ${(s.blips || []).length} enemies">
    <rect x="1" y="1" width="${W - 2}" height="${W - 2}" rx="6" fill="var(--panel2)" stroke="var(--line)"/>
    ${ring(45, "reach 45")}${ring(120, "fight 120")}
    ${(s.doors || []).map(d => `<rect x="${c + d.x * k - 6}" y="${c - d.y * k - 2}" width="12" height="4" rx="1" fill="${d.locked ? "var(--bad)" : "var(--ok)"}"><title>${d.locked ? "locked" : "open"} door</title></rect>`).join("")}
    ${(s.blips || []).map(b => `<circle cx="${c + b.x * k}" cy="${c - b.y * k}" r="5" fill="#e76624" stroke="var(--panel2)" stroke-width="2"><title>enemy ≈ ${(Math.hypot(b.x, b.y) * RADAR_UNITS).toFixed(0)} units</title></circle>`).join("")}
    <path d="M${c} ${c - 7} L${c + 5} ${c + 5} L${c} ${c + 2} L${c - 5} ${c + 5} Z" fill="var(--fg)"/>
  </svg>`;
}

function jvLegend() {
  return `<div class="jv-legend">${JV_GROUPS.map(g => `<span>${jvMark(g, 8, 8, 4.5)} ${g.name}</span>`).join("")}<span><svg width="16" height="16"><text x="3" y="13" class="jv-kill">✕</text></svg> kill</span><span><svg width="20" height="16"><line x1="1" y1="8" x2="19" y2="8" stroke="var(--fg)" stroke-width="2"/></svg> HP (HUD)</span></div>`;
}

function jvMark(g, x, y, r, title) {
  const t = title ? `<title>${esc(title)}</title>` : "";
  const st = `fill="${g.color}" stroke="var(--panel)" stroke-width="2"`;
  const shape = g.shape === "circle" ? `<circle cx="${x}" cy="${y}" r="${r}" ${st}>${t}</circle>`
    : g.shape === "triangle" ? `<path d="M${x} ${y - r - 1} L${x + r + 1} ${y + r} L${x - r - 1} ${y + r} Z" ${st}>${t}</path>`
    : `<rect x="${x - r}" y="${y - r}" width="${2 * r}" height="${2 * r}" rx="1" ${st}>${t}</rect>`;
  return title ? shape : `<svg width="16" height="16">${shape}</svg>`;
}

// One fight: HP over its seconds, a mark at every step coloured by the move.
function jvFight(f) {
  const W = 560, H = 130, L = 34, R = 8, T = 10, B = 22;
  const span = Math.max(f.seconds, 5);
  const X = t => L + (W - L - R) * t / span, Y = hp => T + (H - T - B) * (1 - hp);
  const pts = f.steps.filter(s => s.hp >= 0);
  const line = pts.map((s, i) => `${i ? "L" : "M"}${X(s.t).toFixed(1)} ${Y(s.hp).toFixed(1)}`).join(" ");
  const grid = [0, 0.5, 1].map(v => `<line x1="${L}" x2="${W - R}" y1="${Y(v)}" y2="${Y(v)}" stroke="var(--line)" stroke-width="1"/><text x="${L - 4}" y="${Y(v) + 4}" text-anchor="end" class="jv-rt">${v * 100}%</text>`).join("");
  const ticks = [0, span / 2, span].map(t => `<text x="${X(t)}" y="${H - 6}" text-anchor="middle" class="jv-rt">${t.toFixed(0)} s</text>`).join("");
  const marks = f.steps.map(s => {
    const g = jvGroup(s.taken || s.choice), y = Y(s.hp >= 0 ? s.hp : 1);
    const tip = `${s.t.toFixed(1)} s · picked ${s.choice} (${s.p.toFixed(2)})${s.taken !== s.choice ? `, took ${s.taken}` : ""} · ${s.enemies} on radar · HP ${s.hp >= 0 ? (s.hp * 100).toFixed(0) + "%" : "?"} · ${s.ms} ms → ${s.outcome}`;
    return jvMark(g, X(s.t), y, 4, tip) + (/defeated/.test(s.outcome) ? `<text x="${X(s.t)}" y="${y - 9}" text-anchor="middle" class="jv-kill">✕</text>` : "");
  }).join("");
  return `<div class="jv-fight"><div><b>${esc(f.name)} · fight ${f.fight}</b> <span class="sub">${new Date(f.start).toLocaleTimeString()} · ${f.seconds.toFixed(0)} s · ${f.steps.length} moves, every one Jev's · ${f.landed} of ${f.swings} combos landed · ${f.dealt} damage dealt · ${f.kills} kill${f.kills === 1 ? "" : "s"}</span></div>
    <svg viewBox="0 0 ${W} ${H}" class="jv-chart" role="img" aria-label="HP over fight ${f.fight}">${grid}${ticks}<path d="${line}" fill="none" stroke="var(--fg)" stroke-width="2" stroke-linejoin="round"/>${marks}</svg></div>`;
}

function jvOptions(opts, probs, choice) {
  return `<div class="jv-opts">${(opts || []).map(o => {
    const p = probs ? probs[o.key] || 0 : null;
    return `<div class="jv-opt${o.key === choice ? " pick" : ""}" title="${esc(o.description)}"><span class="mono">${esc(o.key)}</span>
      ${p === null ? `<span class="sub jv-desc">${esc(o.description)}</span>` : `<span class="ov-track"><i style="width:${p * 100}%"></i></span><span class="ov-val">${p.toFixed(2)}</span>`}</div>`;
  }).join("")}</div>`;
}

document.addEventListener("tabchange", e => {
  clearInterval(JV.timer); clearInterval(JV.live); JV.timer = JV.live = 0; JV.lastLive = "";
  if (e.detail === "jev") {
    renderJev(); renderJevLive();
    JV.timer = setInterval(renderJev, 3000);
    JV.live = setInterval(renderJevLive, 1000);
  }
});
