// Health tab (synthetic probe and SLOs, connection quality, traces, metrics)
// and the Runtime tab's profiler. Server side: internal/dashboard/obs.go and
// internal/obs.
"use strict";

const HL = {timer: null, traces: [], trace: null, metrics: [], probe: null};

// One shared hover tooltip.
function obTip(e, html) {
  let t = $("ob-tip");
  if (!t) { t = document.createElement("div"); t.id = "ob-tip"; document.body.appendChild(t); }
  if (!html) { t.hidden = true; return; }
  t.innerHTML = html; t.hidden = false;
  const r = t.getBoundingClientRect();
  t.style.left = Math.min(e.clientX + 14, innerWidth - r.width - 8) + "px";
  t.style.top = Math.min(e.clientY + 14, innerHeight - r.height - 8) + "px";
}
const msFmt = v => v == null ? "—" : v >= 1000 ? (v / 1000).toFixed(v >= 10000 ? 0 : 2) + " s" : (v >= 100 ? Math.round(v) : v.toFixed(1)) + " ms";
const pctFmt = v => v < 0 ? "—" : (v >= 99.995 || v === Math.round(v) ? v.toFixed(0) : v.toFixed(2)) + "%";

// ---------------------------------------------------------------------------
// Probe and SLOs

async function hpLoad() {
  const r = await fetch("/api/obs/probe").then(r => r.json()).catch(() => null);
  if (!r) return;
  HL.probe = r;
  if (r.disabled) { $("hp-slos").innerHTML = `<div class="empty">The probe is not running in this process.</div>`; return; }
  $("hp-every").textContent = r.interval_s ? `every ${Math.round(r.interval_s / 60)} min · change in Settings` : "paused · turn it on in Settings";
  $("hp-every").onclick = () => showTab("controls");
  const res = r.results || [];
  const last = res[res.length - 1];
  $("hp-last").innerHTML = r.running ? "probing…" : last ?
    `last run ${tm(last.time)}: ${last.ok ? `<b style="color:var(--ok)">✓ ok</b> in ${msFmt(last.total_ms)}` : `<b style="color:var(--bad)">✕ failed</b> ${esc(last.error || "")}`}` +
    (last.steps ? ` <span class="sub">(${last.steps.map(s => `${esc(s.name)} ${msFmt(s.ms)}`).join(" · ")})</span>` : "") : "no runs yet";
  $("hp-slos").innerHTML = (r.windows || []).map(w => hpWindow(w, r)).join("");
  hpChart(res, r.target_ms);
  const fails = res.filter(x => !x.ok).slice(-8).reverse();
  $("hp-fails").innerHTML = fails.length ? `<h3 class="hp-h3">Recent failures</h3>` + table(fails, [
    {h: "When", f: x => tm(x.time)}, {h: "Error", f: x => esc(x.error || "")},
    {h: "Trace", f: x => x.trace ? `<a onclick="htOpen('${x.trace}', true)">open</a>` : ""}]) : "";
}

function hpWindow(w, r) {
  if (!w.runs) return `<div class="hp-slo"><div class="ov-l">${esc(w.label)}</div><div class="sub">no probes in this window</div></div>`;
  const good = w.availability >= r.target_success;
  const budget = Math.max(-100, Math.min(100, w.budget_left));
  const status = w.budget_left < 0 ? ["bad", "✕ budget overspent"] : w.burn_rate > 1 ? ["warn", "▲ burning fast"] : ["ok", "✓ within budget"];
  return `<div class="hp-slo">
    <div class="ov-l">${esc(w.label)} <b>${w.runs} probes</b></div>
    <div class="hp-big"><span class="ov-v">${pctFmt(w.availability)}</span> <span class="sub">succeeded · target ${pctFmt(r.target_success)} ${good ? "✓" : "✕"}</span></div>
    <div class="sub">${w.fast_pct < 0 ? "—" : pctFmt(w.fast_pct)} within ${msFmt(r.target_ms)} · p50 ${msFmt(w.p50_ms)} · p95 ${msFmt(w.p95_ms)} · p99 ${msFmt(w.p99_ms)}</div>
    <div class="hp-budget" title="Error budget left: ${w.budget_left}%"><i class="${status[0]}" style="width:${Math.max(0, budget)}%"></i></div>
    <div class="sub"><span class="hp-st ${status[0]}">${status[1]}</span> · ${w.budget_left < 0 ? "" : pctFmt(w.budget_left) + " of the error budget left · "}burn rate ${w.burn_rate.toFixed(2)}&times;</div>
  </div>`;
}

// Latency of each probe over the last day: dots for successes, ✕ for
// failures along the top, a dashed line at the latency target.
function hpChart(res, target) {
  const el = $("hp-chart");
  if (!res.length) { el.innerHTML = ""; return; }
  const W = Math.max(320, el.clientWidth || 800), H = 170, L = 52, R = 10, T = 18, B = 24;
  // The x axis spans the probes we have (at least 10 minutes); the y axis
  // fits the latencies, with the target line drawn only when it is in range.
  const now = Date.now(), first = new Date(res[0].time).getTime();
  const t0 = Math.min(now - 600e3, first - (now - first) * 0.03);
  const okMs = res.filter(x => x.ok).map(x => x.total_ms);
  const ymax = Math.max(1, ...okMs) * 1.25;
  const x = t => L + (W - L - R) * (t - t0) / (now - t0), y = v => T + (H - T - B) * (1 - v / ymax);
  const yl = v => v === 0 ? "0 ms" : msFmt(v);
  const ticks = [0, ymax / 2, ymax].map(v => `<line x1="${L}" x2="${W - R}" y1="${y(v)}" y2="${y(v)}" class="hp-grid"/><text x="${L - 6}" y="${y(v) + 4}" text-anchor="end" class="hp-ax">${yl(v)}</text>`).join("");
  const span = now - t0;
  const ago = t => { const m = (now - t) / 60e3; return m >= 120 ? Math.round(m / 60) + " h ago" : Math.round(m) + " min ago"; };
  const xt = [0, 0.5, 1].map(f => { const t = t0 + f * span; return `<text x="${x(t)}" y="${H - 6}" text-anchor="${f === 0 ? "start" : f === 1 ? "end" : "middle"}" class="hp-ax">${f === 1 ? "now" : ago(t)}</text>`; }).join("");
  const targetLine = target <= ymax
    ? `<line x1="${L}" x2="${W - R}" y1="${y(target)}" y2="${y(target)}" class="hp-target"/><text x="${W - R}" y="${y(target) - 4}" text-anchor="end" class="hp-ax">target ${msFmt(target)}</text>`
    : `<text x="${W - R}" y="${T + 10}" text-anchor="end" class="hp-ax">every probe under the ${msFmt(target)} target</text>`;
  const dots = res.map((p, i) => {
    const cx = x(new Date(p.time).getTime());
    return p.ok ? `<circle cx="${cx}" cy="${y(p.total_ms)}" r="4" class="hp-dot" data-i="${i}"/>`
      : `<text x="${cx}" y="${T - 4}" text-anchor="middle" class="hp-fail" data-i="${i}">✕</text>`;
  }).join("");
  el.innerHTML = `<svg viewBox="0 0 ${W} ${H}" width="100%" height="${H}" role="img" aria-label="Probe latency over time">${ticks}
    ${targetLine}${xt}${dots}</svg><div class="sub">● time to reach the lobby &nbsp; <span style="color:var(--bad)">✕</span> failed probe</div>`;
  el.querySelectorAll("[data-i]").forEach(n => {
    const p = res[+n.dataset.i];
    n.onmousemove = e => obTip(e, `<b>${tm(p.time)}</b><br>${p.ok ? "✓ reached the lobby in " + msFmt(p.total_ms) : "✕ " + esc(p.error || "failed")}` +
      (p.steps || []).map(s => `<br><span class="sub">${esc(s.name)}</span> ${msFmt(s.ms)}`).join(""));
    n.onmouseleave = () => obTip();
    if (p.trace) n.onclick = () => htOpen(p.trace, true);
  });
}

async function hpRun() {
  $("hp-run").disabled = true; $("hp-last").textContent = "probing…";
  await fetch("/api/obs/probe", {method: "POST"}).catch(() => {});
  $("hp-run").disabled = false;
  hpLoad(); htLoad();
}

// ---------------------------------------------------------------------------
// Connection quality

function spark(vals, w = 120, h = 26) {
  if (!vals || vals.length < 2) return "";
  const max = Math.max(...vals, 1), step = w / (vals.length - 1);
  const pts = vals.map((v, i) => `${(i * step).toFixed(1)},${(h - 2 - (h - 4) * v / max).toFixed(1)}`).join(" ");
  return `<svg width="${w}" height="${h}" class="hn-spark" aria-hidden="true"><polyline points="${pts}"/></svg>`;
}

async function hnLoad() {
  const rows = await fetch("/api/obs/net").then(r => r.json()).catch(() => null);
  if (!rows) return;
  const q = v => v >= 300 ? "bad" : v >= 120 ? "warn" : "ok";
  $("hn-table").innerHTML = rows.length ? table(rows, [
    {h: "Client", f: r => `${esc(r.name || "(logging in)")}${r.bot ? ' <span class="pill">bot</span>' : ""}<div class="sub mono">${esc(r.addr)}</div>`},
    {h: "Where", f: r => `<span class="pill">${esc(r.stage)}</span> ${esc(r.room || "")}`},
    {h: "RTT now", num: 1, f: r => r.net && r.net.answered ? `<span class="hp-st ${q(r.net.rtt_ms)}">${msFmt(r.net.rtt_ms)}</span>` : `<span class="sub">waiting for the first ping</span>`},
    {h: "Average", num: 1, f: r => r.net && r.net.answered ? msFmt(r.net.avg_ms) : ""},
    {h: "Jitter", num: 1, f: r => r.net && r.net.answered ? msFmt(r.net.jitter_ms) : ""},
    {h: "Min / max", num: 1, f: r => r.net && r.net.answered ? `${msFmt(r.net.min_ms)} / ${msFmt(r.net.max_ms)}` : ""},
    {h: "Lost", num: 1, f: r => r.net ? `${r.net.loss_pct}% <span class="sub">of ${r.net.sent}</span>` : ""},
    {h: "Last pings", f: r => r.net ? spark(r.net.history) : ""},
  ]) : `<div class="empty">Nobody is connected.</div>`;
}

// ---------------------------------------------------------------------------
// Traces

async function htLoad() {
  const r = await fetch("/api/obs/traces?n=60").then(r => r.json()).catch(() => null);
  if (!r) return;
  HL.traces = r.traces || [];
  const ex = r.export || {};
  $("ht-export").textContent = ex.endpoint ? `exporting to ${ex.endpoint} · ${ex.exported} spans sent${ex.last_error ? " · last error: " + ex.last_error : ""}` : "not exported · set an OTLP endpoint in Settings";
  $("ht-export").onclick = () => showTab("controls");
  $("ht-list").innerHTML = HL.traces.length ? HL.traces.map(t => `
    <div class="ht-item${HL.trace === t.id ? " on" : ""}" onclick="htOpen('${t.id}')">
      <b>${esc(t.player || "(no character)")}</b> ${t.error ? '<span class="hp-st bad">✕ error</span>' : ""} ${t.open ? '<span class="pill">live</span>' : ""}
      <div class="sub">${tm(t.start)} · ${msFmt(t.dur_ms)} · ${t.spans.length} spans · ${esc(t.name)}</div>
    </div>`).join("") : `<div class="empty">No traces yet: they start when someone connects.</div>`;
  if (HL.trace) htDraw(HL.traces.find(t => t.id === HL.trace));
}

function htOpen(id, scroll) {
  HL.trace = id;
  const t = HL.traces.find(t => t.id === id);
  document.querySelectorAll(".ht-item").forEach(n => n.classList.toggle("on", n.getAttribute("onclick").includes(id)));
  if (!t) { htLoad(); return; }
  htDraw(t);
  if (scroll) $("ht-view").scrollIntoView({behavior: "smooth", block: "center"});
}

function htDraw(t) {
  const el = $("ht-view");
  if (!t) { el.innerHTML = `<div class="empty">That trace has aged out (the last 4000 spans are kept).</div>`; return; }
  const kids = {}, depth = {};
  t.spans.forEach(s => (kids[s.parent || ""] = kids[s.parent || ""] || []).push(s));
  const order = [];
  const ids = new Set(t.spans.map(s => s.id));
  const walk = (s, d) => { depth[s.id] = d; order.push(s); (kids[s.id] || []).forEach(c => walk(c, d + 1)); };
  t.spans.filter(s => !s.parent || !ids.has(s.parent)).forEach(s => walk(s, 0));
  const total = Math.max(t.dur_ms, 1);
  const rows = order.map((s, i) => {
    const left = 100 * s.start_ms / total, width = Math.max(0.3, 100 * s.dur_ms / total);
    const evs = (s.events || []).map((e, j) => `<i class="ht-ev ${e.name === "error" || e.name === "death" ? "bad" : ""}" style="left:${100 * (e.at_ms - s.start_ms) / Math.max(s.dur_ms, 1)}%" data-s="${i}" data-e="${j}"></i>`).join("");
    return `<div class="ht-row" data-s="${i}">
      <div class="ht-name" style="padding-left:${depth[s.id] * 14}px">${esc(s.name)}${s.error ? ' <span class="hp-st bad">✕</span>' : ""}</div>
      <div class="ht-track"><div class="ht-bar${s.error ? " bad" : ""}${s.open ? " open" : ""}${depth[s.id] ? "" : " root"}" style="left:${left}%;width:${width}%">${evs}</div></div>
      <div class="ht-dur">${msFmt(s.dur_ms)}${s.open ? "…" : ""}</div></div>`;
  }).join("");
  el.innerHTML = `<div class="ht-head"><b>${esc(t.player || t.name)}</b> <span class="sub">trace ${t.id} · ${tm(t.start)} · ${msFmt(t.dur_ms)}${t.open ? " so far" : ""}</span></div>
    <div class="ht-rows">${rows}</div><div id="ht-attrs" class="sub">Point at a span for its attributes, or at a tick for its event.</div>`;
  const attrs = o => Object.entries(o || {}).map(([k, v]) => `<span class="mono">${esc(k)}</span> = ${esc(String(v))}`).join("<br>");
  el.querySelectorAll(".ht-row").forEach(n => {
    const s = order[+n.dataset.s];
    n.onmouseenter = () => { $("ht-attrs").innerHTML = `<b>${esc(s.name)}</b> · starts at ${msFmt(s.start_ms)} · lasts ${msFmt(s.dur_ms)}${s.error ? ` · <span style="color:var(--bad)">${esc(s.error)}</span>` : ""}<br>${attrs(s.attrs) || "no attributes"}${s.events ? `<br>${s.events.length} event(s)` : ""}`; };
  });
  el.querySelectorAll(".ht-ev").forEach(n => {
    const e = order[+n.dataset.s].events[+n.dataset.e];
    n.onmousemove = ev => obTip(ev, `<b>${esc(e.name)}</b> at ${msFmt(e.at_ms)}<br>${attrs(e.attrs)}`);
    n.onmouseleave = () => obTip();
  });
}

// ---------------------------------------------------------------------------
// Metrics

async function hmLoad() {
  HL.metrics = await fetch("/api/obs/metrics").then(r => r.json()).catch(() => []) || [];
  hmRender();
}

function hmRender() {
  const q = ($("hm-q").value || "").toLowerCase();
  const fams = HL.metrics.filter(f => !q || f.name.includes(q) || f.help.toLowerCase().includes(q));
  const val = v => Number.isInteger(v) ? fmtN(v) : v.toFixed(v < 1 ? 4 : 2);
  const show = f => {
    if (f.type === "histogram") {
      const s = Object.fromEntries(f.samples.filter(x => x.labels.suffix !== "_bucket").map(x => [x.labels.suffix, x.value]));
      return s._count ? `${fmtN(s._count)} observed · mean ${val(s._sum / s._count)}` : "none observed";
    }
    return f.samples.map(s => { const l = Object.entries(s.labels || {}).map(([k, v]) => `${k}="${esc(v)}"`).join(","); return l ? `<span class="sub">${l}</span> ${val(s.value)}` : val(s.value); }).join("<br>");
  };
  $("hm-table").innerHTML = table(fams, [
    {h: "Metric", f: f => `<span class="mono">${esc(f.name)}</span>`}, {h: "Type", f: f => `<span class="pill">${f.type}</span>`},
    {h: "Value", f: show}, {h: "Meaning", f: f => `<span class="sub">${esc(f.help)}</span>`}]);
}

function hlRefresh() { hpLoad(); hnLoad(); htLoad(); }

document.addEventListener("tabchange", e => {
  clearInterval(HL.timer); HL.timer = null;
  if (e.detail === "health") {
    hlRefresh(); hmLoad();
    HL.timer = setInterval(hlRefresh, 5000);
  }
  if (e.detail === "runtime") pfList();
});

// ---------------------------------------------------------------------------
// Profiles (Runtime tab)

const PF = {snap: null, zoom: null};

async function pfList(select) {
  const r = await fetch("/api/obs/profiles").then(r => r.json()).catch(() => null);
  if (!r) return;
  const ps = r.profiles || [];
  $("pf-list").innerHTML = ps.length ? ps.map(p => `<option value="${p.id}">#${p.id} ${p.kind}${p.seconds ? " " + p.seconds + " s" : ""} · ${tm(p.time)}</option>`).join("") : `<option value="">no profiles yet</option>`;
  if (select) $("pf-list").value = select;
  else if (!PF.snap && ps.length) pfOpen(ps[0].id);
}

async function pfCapture(kind) {
  document.querySelectorAll("#pf-tools .btn").forEach(b => b.disabled = true);
  $("pf-status").textContent = kind === "cpu" ? "sampling the CPU for 10 seconds…" : "capturing…";
  const r = await fetch(`/api/obs/profiles?kind=${kind}&seconds=10`, {method: "POST"});
  document.querySelectorAll("#pf-tools .btn").forEach(b => b.disabled = false);
  if (!r.ok) { $("pf-status").textContent = await r.text(); return; }
  const snap = await r.json();
  $("pf-status").textContent = "";
  pfShow(snap); pfList(snap.id);
}

async function pfOpen(id) {
  if (!id) return;
  const r = await fetch(`/api/obs/profiles/${id}`);
  if (r.ok) pfShow(await r.json());
}

function pfUnit(v, unit) {
  if (unit === "nanoseconds") return msFmt(v / 1e6);
  if (unit === "bytes") return fmtBytes(v).replace(/<\/?small>/g, "");
  return fmtN(v);
}
// Colour says whose code it is: this server, Go's runtime, or the rest of
// the standard library.
function pfKind(name) {
  if (name.startsWith("bogoma/")) return "pf-own";
  if (/^(runtime|internal\/|sync|syscall)/.test(name)) return "pf-rt";
  return "pf-std";
}

function pfShow(snap) {
  PF.snap = snap; PF.zoom = null;
  const what = {cpu: "CPU time", heap: "memory in use", allocs: "memory allocated since start", goroutine: "goroutines"}[snap.kind];
  $("pf-view").innerHTML = `
    <div class="pf-head"><b>#${snap.id} · ${what}</b> <span class="sub">${tm(snap.time)} · total ${pfUnit(snap.total, snap.unit)} (${esc(snap.sample)}) · ${fmtBytes(snap.bytes).replace(/<\/?small>/g, "")} file</span>
      <a class="btn sec2 small" href="/api/obs/profiles/${snap.id}/raw" download>Download for go tool pprof</a></div>
    <div class="sub pf-key"><i class="pf-own"></i> BoGoma <i class="pf-rt"></i> Go runtime <i class="pf-std"></i> standard library</div>
    <div id="pf-flame"></div>
    <h3 class="hp-h3">Top functions</h3>
    ${table(snap.top || [], [{h: "Function", f: t => `<span class="mono">${esc(t.name)}</span>`},
      {h: "Self", num: 1, f: t => `${pfUnit(t.flat, snap.unit)} <span class="sub">${(100 * t.flat / Math.max(1, snap.total)).toFixed(1)}%</span>`},
      {h: "With callees", num: 1, f: t => `${pfUnit(t.cum, snap.unit)} <span class="sub">${(100 * t.cum / Math.max(1, snap.total)).toFixed(1)}%</span>`}])}`;
  pfDraw();
}

function pfDraw() {
  const snap = PF.snap, el = $("pf-flame");
  if (!snap || !snap.tree) return;
  const root = PF.zoom || snap.tree;
  const W = Math.max(400, el.clientWidth || 900), RH = 18, rects = [];
  let maxDepth = 0;
  const lay = (n, x, d, w) => {
    if (w < 0.5) return;
    rects.push({n, x, d, w}); maxDepth = Math.max(maxDepth, d);
    let cx = x;
    (n.c || []).forEach(c => { const cw = w * c.v / n.v; lay(c, cx, d + 1, cw); cx += cw; });
  };
  lay(root, 0, 0, W);
  const short = s => s.replace(/^.*\//, "");
  el.innerHTML = `<svg viewBox="0 0 ${W} ${(maxDepth + 1) * RH}" width="100%" height="${(maxDepth + 1) * RH}" class="pf-svg">` + rects.map((r, i) => {
    const label = r.w > 40 ? `<text x="${r.x + 4}" y="${r.d * RH + 13}">${esc(short(r.n.n)).slice(0, Math.floor(r.w / 6.5))}</text>` : "";
    return `<g data-i="${i}"><rect x="${r.x}" y="${r.d * RH}" width="${Math.max(0, r.w - 1)}" height="${RH - 2}" rx="2" class="${r.d === 0 ? "pf-root" : pfKind(r.n.n)}"/>${label}</g>`;
  }).join("") + `</svg>`;
  el.querySelectorAll("g[data-i]").forEach(g => {
    const r = rects[+g.dataset.i];
    g.onmousemove = e => obTip(e, `<span class="mono">${esc(r.n.n)}</span><br>${pfUnit(r.n.v, snap.unit)} · ${(100 * r.n.v / Math.max(1, snap.total)).toFixed(1)}% of all`);
    g.onmouseleave = () => obTip();
    g.onclick = () => { PF.zoom = r.d === 0 ? pfParent(snap.tree, root) : r.n; obTip(); pfDraw(); };
  });
}

function pfParent(tree, node) {
  if (tree === node) return null;
  let found = null;
  const walk = (n, p) => { if (found !== null) return; if (n === node) { found = p; return; } (n.c || []).forEach(c => walk(c, n)); };
  walk(tree, null);
  return found === tree ? null : found;
}

// ---------------------------------------------------------------------------
// Checks (Combat tab): reports world/checks.go flagged.

async function ckLoad() {
  const flags = await fetch("/api/checks").then(r => r.json()).catch(() => null);
  if (!flags) return;
  const sev = n => [`<span class="hp-st ok">●</span> worth a look`, `<span class="hp-st warn">▲</span> suspicious`, `<span class="hp-st bad">✕</span> very unlikely`][Math.max(0, Math.min(2, n - 1))];
  $("ck-list").innerHTML = flags.length ? table(flags.slice().reverse().slice(0, 100), [
    {h: "When", f: x => tm(x.time)}, {h: "Player", f: x => esc(x.player)}, {h: "How sure", f: x => sev(x.severity)},
    {h: "What was reported", f: x => esc(x.detail) + (x.innocent ? `<div class="sub">Could also be: ${esc(x.innocent)}</div>` : "")},
    {h: "Where", f: x => x.room_id ? `<a class="roomlink" title="this game's map and timeline" onclick="openMatch(${x.room_id})">${esc(x.room)}</a>` : esc(x.room || "")}]) : `<div class="empty">Nothing flagged.</div>`;
}

document.addEventListener("tabchange", e => {
  clearInterval(HL.ckTimer); HL.ckTimer = null;
  if (e.detail === "combat") { ckLoad(); HL.ckTimer = setInterval(ckLoad, 5000); }
});
