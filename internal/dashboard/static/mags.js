"use strict";
// "Mags" tab (Game data): every mag on the disc with its render, how a mag's
// 20 bytes are laid out down to the bits, and a mag maker whose result can
// be decoded, saved to the item library or dropped from a running bot like
// the item workshop's (POST /api/items/build with a "mag" spec).
// Layout after newserv's ItemData.hh/.cc; names mirror gamedata/mag.go.

const MAG_PB = ["Farlla", "Estlla", "Golla", "Pilla", "Leilla", "Mylla & Youlla"];
const MAG_COLORS = [["Red", "#d0393b"], ["Blue", "#3866d6"], ["Yellow", "#e3c537"], ["Green", "#3aa547"], ["Purple", "#8a49bf"], ["Black", "#262626"],
  ["White", "#f2f2f2"], ["Cyan", "#3cc8d8"], ["Brown", "#8b5a2b"], ["Orange", "#e5782a"], ["Slate blue", "#6a7cb5"], ["Olive", "#83833a"],
  ["Turquoise", "#36c2a2"], ["Fuchsia", "#d548a8"], ["Grey", "#8c8c8c"], ["Cream", "#efe3b4"], ["Pink", "#f2a7c5"], ["Dark green", "#245e30"]];
const MAG_STATS = [["def", "DEF", "defence"], ["pow", "POW", "attack"], ["dex", "DEX", "accuracy"], ["mind", "MIND", "technique power"]];

const MG = {code: "0200", spec: null, built: null, err: "", timer: 0, id: "", label: "", savedHex: "", bots: [], lib: []};
const mgNewSpec = () => ({def: 5, pow: 0, dex: 0, mind: 0, synchro: 20, iq: 0, pb: [-1, -1, -1], color: 0});
const mgMags = () => (GD.items && GD.items.items || []).filter(i => i.kind === "Mag");
const mgItem = code => mgMags().find(i => i.code === code);

async function renderMags() {
  const root = $("tab-mags");
  if (!MG.spec) MG.spec = mgNewSpec();
  if (!root.dataset.built) {
    root.dataset.built = 1;
    root.innerHTML = `
      <div class="card" id="mg-intro"><h2>Mags <span class="sub">the pet that floats behind every character</span></h2>
        <p>A mag is an item like any other, 20 bytes, but one that changes as it is fed: its four stats level up, it evolves into a different mag
        (the bytes then name a new one), and it learns photon blasts, the special attacks it fires when its gauge fills. Pick one below to make
        your own; the bytes and bits update as you change it.</p>
        <div id="mg-grid" class="gd-grid mg-grid"></div></div>
      <div class="mg-cols">
        <div class="card" id="mg-maker"></div>
        <div class="card" id="mg-out"></div>
      </div>
      <div class="card" id="mg-feed"></div>
      <div class="card" id="mg-bits"></div>
      <div class="card" id="mg-layout"></div>`;
  }
  await loadItems().catch(() => {});
  const mags = mgMags();
  $("mg-grid").innerHTML = mags.length ? mags.map(m => `<div class="gd-cell mg-cell${m.code === MG.code ? " held" : ""}" onclick="mgPick('${m.code}')" title="make a ${esc(m.name)}">
      ${m.image ? itemImg(m.image, "") : `<div class="noimg">?</div>`}<b>${esc(m.name)}</b><span class="sub mono">02 ${m.code.slice(2)}</span></div>`).join("")
    : `<div class="empty">The mags' names and pictures come from your disc: start the server with <code>-disc path/to/your/pso.cdi</code>.
       The maker below still works: it names mags by number until then.</div>`;
  mgRenderMaker();
  mgRenderLayout();
  mgBuild();
  mgLoadBots();
  mgFeedReset();
}

function mgPick(code, keep) {
  MG.code = code;
  if (!keep) { MG.id = ""; MG.label = ""; MG.savedHex = ""; }
  document.querySelectorAll(".mg-cell").forEach(c => c.classList.toggle("held", c.getAttribute("onclick").includes(`'${code}'`)));
  mgRenderMaker();
  mgBuild();
  mgFeedReset();
  $("mg-maker").scrollIntoView({behavior: "smooth", block: "nearest"});
}

// mgEdit opens a saved mag from the item library.
function mgEdit(it) {
  MG.spec = Object.assign(mgNewSpec(), JSON.parse(JSON.stringify(it.spec.mag || {})));
  MG.id = it.id; MG.label = it.label; MG.savedHex = it.hex + (it.hex2 || "");
  showTab("mags");
  setTimeout(() => mgPick(it.spec.code.slice(0, 4), true), 0);
}

function mgRenderMaker() {
  const s = MG.spec, it = mgItem(MG.code) || {name: `Mag ${MG.code}`};
  const total = s.def + s.pow + s.dex + s.mind;
  const kinds = mgMags().length ? mgMags().map(m => [m.code, m.name]) : Array.from({length: 64}, (_, i) => "02" + i.toString(16).toUpperCase().padStart(2, "0")).map(c => [c, `Mag ${c}`]);
  const pbSel = k => `<select data-pb="${k}"><option value="-1">empty</option>${MAG_PB.map((n, i) => `<option value="${i}"${s.pb[k] === i ? " selected" : ""}>${n}</option>`).join("")}</select>`;
  $("mg-maker").innerHTML = `<h2>Make a mag <span class="sub">${MG.id ? `editing <span class="mono">@${esc(MG.id)}</span>` : esc(it.name)}</span></h2>
    <div class="mg-make">
      <div class="mg-look" style="--mc:${MAG_COLORS[s.color][1]}">
        ${it.image ? `<div class="mg-tint">${itemImg(it.image, "mg-big")}<div class="mg-wash" style="-webkit-mask-image:url(/gamedata/items/${encodeURIComponent(it.image)});mask-image:url(/gamedata/items/${encodeURIComponent(it.image)})"></div></div>`
          : `<div class="mg-noimg">?</div>`}
        <div class="sub">${it.image ? "render from your disc; the colour wash only approximates the game's" : "no picture without disc data"}</div>
      </div>
      <div class="mg-form">
        <div><label>Which mag <span class="sub">byte 1</span></label><select id="mg-kind">${kinds.map(([c, n]) => `<option value="${c}"${c === MG.code ? " selected" : ""}>${esc(n)}</option>`).join("")}</select></div>
        <label>Stats <span class="sub">levels; together they make the mag's level (byte 2), at most 200 · now <b class="${total > 200 ? "ws-warn" : ""}">${total}</b></span></label>
        ${MAG_STATS.map(([k, n, what]) => `<div class="mg-stat"><span title="${what}">${n}</span><input type="range" min="0" max="200" data-s="${k}" value="${s[k]}"><input type="number" min="0" max="200" data-s="${k}" value="${s[k]}"></div>`).join("")}
        <div class="row"><div><label>Synchro <span class="sub">%, 0–120</span></label><input type="number" min="0" max="120" data-s="synchro" value="${s.synchro}"></div>
          <div><label>IQ <span class="sub">0–200</span></label><input type="number" min="0" max="200" data-s="iq" value="${s.iq}"></div></div>
        <label>Photon blasts <span class="sub">the game fills centre, then right, then left</span></label>
        <div class="row mg-pbs"><div><span class="sub">centre</span>${pbSel(0)}</div><div><span class="sub">right</span>${pbSel(1)}</div><div><span class="sub">left</span>${pbSel(2)}</div></div>
        <label>Colour <span class="sub">byte 19 · ${esc(MAG_COLORS[s.color][0])}</span></label>
        <div class="mg-colors">${MAG_COLORS.map(([n, c], i) => `<button class="mg-sw${i === s.color ? " on" : ""}" style="background:${c}" title="${i}: ${n}" data-c="${i}"></button>`).join("")}</div>
        <button class="btn sec2 small" onclick="MG.spec = mgNewSpec(); mgRenderMaker(); mgBuild()">Start over</button>
      </div>
    </div>`;
  const m = $("mg-maker");
  $("mg-kind").onchange = e => mgPick(e.target.value, true);
  m.querySelectorAll("[data-s]").forEach(el => el.addEventListener("input", () => {
    s[el.dataset.s] = Math.max(0, +el.value || 0);
    m.querySelectorAll(`[data-s="${el.dataset.s}"]`).forEach(o => { if (o !== el) o.value = el.value; });
    clearTimeout(MG.timer); MG.timer = setTimeout(() => { mgRenderMakerTotal(); mgBuild(); }, 120);
  }));
  m.querySelectorAll("[data-pb]").forEach(el => el.onchange = () => { s.pb[+el.dataset.pb] = +el.value; mgBuild(); });
  m.querySelectorAll("[data-c]").forEach(el => el.onclick = () => { s.color = +el.dataset.c; mgRenderMaker(); mgBuild(); });
}

function mgRenderMakerTotal() {
  const s = MG.spec, b = $("mg-maker").querySelector("label b");
  if (b) { const t = s.def + s.pow + s.dex + s.mind; b.textContent = t; b.className = t > 200 ? "ws-warn" : ""; }
}

const mgSpecOut = () => ({code: MG.code, mag: MG.spec});

async function mgBuild() {
  try {
    const r = await fetch("/api/items/build", {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(mgSpecOut())});
    const j = await r.json();
    if (!r.ok) { MG.err = j.error || r.statusText; MG.built = null; } else { MG.err = ""; MG.built = j; }
  } catch (e) { MG.err = e.message; MG.built = null; }
  mgRenderOut();
  mgRenderBits();
}

// mgHex is the made mag's 20 bytes: data1, an item ID of 0, data2.
const mgHex = () => MG.built ? MG.built.built.hex + "00000000" + MG.built.built.hex2 : "";

function mgRenderOut() {
  const box = $("mg-out");
  if (MG.err) { box.innerHTML = `<h2>The bytes</h2><div class="ws-err">${esc(MG.err)}</div>`; return; }
  if (!MG.built) { box.innerHTML = `<h2>The bytes</h2><div class="empty">…</div>`; return; }
  const b = MG.built.built, bd = MG.built.breakdown, hex = mgHex();
  const owner = new Array(20).fill(null);
  bd.fields.forEach(f => { for (let i = f.o; i < f.o + f.l && i < 20; i++) owner[i] = f; });
  const bytes = hex.match(/../g).map((x, i) => {
    const f = owner[i] || (i >= 12 && i < 16 ? {p: "id", n: "item ID (the server numbers it)"} : {p: "unused", n: "unused"});
    return `<div class="dr-b${i && owner[i - 1] === f && f.p !== "id" ? "" : " first"}" style="--c:${DR_PARTS[f.p].c}" title="byte ${i}: ${esc(f.n)}${f.v ? " = " + esc(f.v) : ""}"><span class="dr-bx">${x}</span><span class="dr-bi">${i}</span></div>`;
  }).join("");
  const running = MG.bots.filter(x => x.running), players = (SNAP && SNAP.players || []).filter(p => !p.npc && p.level).map(p => p.name);
  const changed = MG.id && MG.savedHex && MG.savedHex !== b.hex + b.hex2;
  box.innerHTML = `<h2>The bytes <span class="sub">what the server sends when a bot drops it</span></h2>
    <div class="ws-name">${b.item.image ? itemImg(b.item.image, "ico") : ""}<div><b>${esc(b.item.name)}</b> ${esc(b.item.detail || "")} ${drVerdict(bd.verdict)}
      <div class="sub">level ${MG.spec.def + MG.spec.pow + MG.spec.dex + MG.spec.mind}${changed ? ` · <span class="ws-warn">not saved yet</span>` : ""}</div></div></div>
    <div class="ws-bytes mg-bytes">${bytes}</div>
    <div class="sub mono" style="margin:4px 0">data1 ${esc(b.hex.match(/..../g).join(" "))} · data2 ${esc(b.hex2.match(/../g).join(" "))}</div>
    ${(bd.problems || []).length ? `<div class="dr-probs">${bd.problems.map(p => `<div>${drVerdict(p.level)} ${esc(p.text)}</div>`).join("")}</div>` : ""}
    ${(b.warnings || []).length ? `<ul class="ws-warns">${b.warnings.map(w => `<li>${esc(w)}</li>`).join("")}</ul>` : ""}
    <table class="dr-fields">${bd.fields.filter(f => f.p !== "unused").map(f => `<tr><td><i class="dr-dot" style="background:${DR_PARTS[f.p].c}"></i>${f.l > 1 ? `${f.o}–${f.o + f.l - 1}` : f.o}</td><td>${esc(f.n)}</td><td><b>${esc(f.v)}</b></td></tr>`).join("")}</table>
    <div class="mg-acts"><button class="btn sec2 small" onclick="openItemBytes(mgHex())">Open in the byte decoder</button></div>
    <div class="bt-sub"><h3>Save for bots</h3>
      <div class="bt-row"><input id="mg-label" maxlength="40" value="${esc(MG.label)}" placeholder="name, e.g. Lucky Varuna">
        <button class="btn small" onclick="mgSave(false)">${MG.id ? "Save changes" : "Save to item library"}</button>
        ${MG.id ? `<button class="btn small sec2" onclick="mgSave(true)">Save as new</button>` : ""}<span class="msg" id="mg-msg"></span></div>
      <div class="sub">Saved, it is <span class="mono">@its-name</span> for bots' answers and scripts, and listed with the other custom items on Items &amp; workshop.</div></div>
    <div class="bt-sub"><h3>Drop it now</h3>
      ${running.length ? `<div class="bt-row"><span class="sub">from</span><select id="mg-bot">${running.map(x => `<option value="${esc(x.id)}">${esc(x.name)}</option>`).join("")}</select>
        <span class="sub">for</span><select id="mg-target">${["nearest", "everyone", ...players].map(p => `<option>${esc(p)}</option>`).join("")}</select>
        <button class="btn small" onclick="mgDrop()">Drop</button><span class="msg" id="mg-dmsg"></span></div>`
        : `<div class="sub">No bot is running. Start one in the <a href="?tab=bots" class="roomlink">Bots tab</a> to drop this mag in a game.</div>`}</div>`;
  $("mg-label").addEventListener("input", e => { MG.label = e.target.value; });
}

// mgRenderBits draws the two bytes that hold the photon blasts, bit by bit.
function mgRenderBits() {
  const box = $("mg-bits");
  if (!MG.built) { box.innerHTML = ""; return; }
  const d1 = MG.built.built.hex.match(/../g).map(x => parseInt(x, 16)), d2 = MG.built.built.hex2.match(/../g).map(x => parseInt(x, 16));
  const w = d1[3], fl = d2[2], pb = MG.spec.pb;
  const bitRow = (v, segs) => `<div class="mg-bitrow">${[7, 6, 5, 4, 3, 2, 1, 0].map(i => {
      const s = segs.find(g => i >= g.lo && i <= g.hi) || {c: "#484f58", n: "unused"};
      return `<div class="mg-bit${v >> i & 1 ? " one" : ""}" style="--c:${s.c}" title="bit ${i}: ${esc(s.n)}"><b>${v >> i & 1}</b><span>${i}</span></div>`;
    }).join("")}</div>`;
  const free = MAG_PB.map((n, i) => i).filter(i => i !== pb[0] && i !== pb[1]);
  const pn = k => pb[k] < 0 ? "empty" : MAG_PB[pb[k]];
  box.innerHTML = `<h2>The photon blasts, bit by bit <span class="sub">bytes 3 and 18 together say which blast sits in which slot</span></h2>
    <div class="mg-bitgrid">
      <div><div class="mg-bh">byte 3 <span class="mono">${w.toString(16).toUpperCase().padStart(2, "0")}</span> = ${w.toString(2).padStart(8, "0")}</div>
        ${bitRow(w, [{lo: 0, hi: 2, c: "#58a6ff", n: "centre blast number"}, {lo: 3, hi: 5, c: "#f0883e", n: "right blast number"}, {lo: 6, hi: 7, c: "#a371f7", n: "left blast: which of the remaining ones"}])}
        <ul class="mg-bl">
          <li><i style="background:#58a6ff"></i>bits 0–2: centre = ${w & 7}${fl & 1 ? ` → <b>${pn(0)}</b>` : " (slot empty: ignored)"}</li>
          <li><i style="background:#f0883e"></i>bits 3–5: right = ${w >> 3 & 7}${fl & 2 ? ` → <b>${pn(1)}</b>` : " (slot empty: ignored)"}</li>
          <li><i style="background:#a371f7"></i>bits 6–7: left = ${w >> 6}${fl & 4 ? `, counting through the blasts the other slots don't use (${free.map(i => MAG_PB[i]).join(", ")}) → <b>${pn(2)}</b>` : " (slot empty: ignored)"}</li>
        </ul>
        <p class="sub">Two bits can only count four, so the left slot picks among the blasts left over, not all six. A mag with empty centre and right slots couldn't put the fifth or sixth blast on the left; the game never needs to, because it fills the slots in order.</p></div>
      <div><div class="mg-bh">byte 18 (data2) <span class="mono">${fl.toString(16).toUpperCase().padStart(2, "0")}</span> = ${fl.toString(2).padStart(8, "0")}</div>
        ${bitRow(fl, [{lo: 0, hi: 0, c: "#58a6ff", n: "centre slot used"}, {lo: 1, hi: 1, c: "#f0883e", n: "right slot used"}, {lo: 2, hi: 2, c: "#a371f7", n: "left slot used"}])}
        <ul class="mg-bl"><li><i style="background:#58a6ff"></i>bit 0: centre slot holds a blast</li><li><i style="background:#f0883e"></i>bit 1: right slot</li><li><i style="background:#a371f7"></i>bit 2: left slot</li></ul>
        <p class="sub">Without these flags byte 3's numbers mean nothing: 0 is Farlla, so an empty slot and a Farlla look the same in byte 3.</p>
        <div class="mg-bh">bytes 4–11: four stats, ×100</div>
        <p class="sub">${MAG_STATS.map(([k, n]) => `${n} ${MG.spec[k]} → ${(MG.spec[k] * 100)} = <span class="mono">${((MG.spec[k] * 100) & 255).toString(16).toUpperCase().padStart(2, "0")} ${((MG.spec[k] * 100) >> 8).toString(16).toUpperCase().padStart(2, "0")}</span>`).join(" · ")}.
          Each is a little-endian 16-bit number: the level times 100 plus the percent towards the next level, which is why feeding shows progress.</p></div>
    </div>`;
}

function mgRenderLayout() {
  const row = (cells) => cells.map(([t, p]) => `<span class="mg-lb" style="--c:${DR_PARTS[p].c}">${t}</span>`).join("");
  $("mg-layout").innerHTML = `<h2>How a mag is stored <span class="sub">the same 20 bytes as every item, after newserv's ItemData.hh</span></h2>
    <div class="mg-lay">${row([["02", "identity"], ["ZZ", "identity"], ["LL", "roll"], ["WW", "roll"], ["HH", "roll"], ["HH", "roll"], ["II", "roll"], ["II", "roll"], ["JJ", "roll"], ["JJ", "roll"], ["KK", "roll"], ["KK", "roll"]])}
      <span class="mg-gap"></span>${row([["ID", "id"], ["ID", "id"], ["ID", "id"], ["ID", "id"]])}<span class="mg-gap"></span>${row([["YY", "data2"], ["QQ", "data2"], ["PP", "data2"], ["VV", "data2"]])}</div>
    <table class="dr-fields mg-ltab">
      <tr><td>0</td><td><b>02</b></td><td>a mag</td></tr>
      <tr><td>1</td><td><b>ZZ</b></td><td>which mag: an index into the disc's mag list. Evolving rewrites it, so a Mag becomes a Varuna without becoming a new item.</td></tr>
      <tr><td>2</td><td><b>LL</b></td><td>level: always the four stat levels added up (BoGoma flags a mag where they disagree), at most 200</td></tr>
      <tr><td>3</td><td><b>WW</b></td><td>photon blasts, packed into bits (above)</td></tr>
      <tr><td>4–11</td><td><b>HHHH IIII JJJJ KKKK</b></td><td>DEF, POW, DEX, MIND: level ×100 + progress, 16-bit little-endian</td></tr>
      <tr><td>12–15</td><td><b>ID</b></td><td>the item ID, as for any item</td></tr>
      <tr><td>16</td><td><b>YY</b></td><td>synchro, 0–120%: how well the mag follows its owner</td></tr>
      <tr><td>17</td><td><b>QQ</b></td><td>IQ, 0–200</td></tr>
      <tr><td>18</td><td><b>PP</b></td><td>flags: which photon-blast slots are used</td></tr>
      <tr><td>19</td><td><b>VV</b></td><td>colour, 0–17 (${MAG_COLORS.map(c => c[0]).join(", ")})</td></tr>
    </table>
    <p class="sub">Mags are the only items besides meseta that use data2. On a real Ver.2 console data2 came back as zeros after an item was picked up and saved (tested 2026-12), so synchro, IQ, slots and colour of a mag a bot drops likely reset on pickup: the stats, level and blasts in data1 stay.</p>`;
}

async function mgLoadBots() {
  try { MG.bots = (await (await fetch("/api/bots")).json()).bots || []; } catch { MG.bots = []; }
  mgRenderOut();
}

async function mgSave(asNew) {
  const msg = $("mg-msg");
  try {
    const r = await fetch("/api/items/library", {method: "POST", headers: {"Content-Type": "application/json"},
      body: JSON.stringify({id: asNew ? "" : MG.id, label: MG.label, spec: mgSpecOut()})});
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || r.statusText);
    MG.id = j.id; MG.savedHex = j.hex + (j.hex2 || ""); MG.label = j.label;
    mgRenderOut();
    $("mg-msg").className = "msg ok"; $("mg-msg").textContent = `saved as @${j.id}`;
  } catch (e) { msg.className = "msg err"; msg.textContent = e.message; }
}

async function mgDrop() {
  const msg = $("mg-dmsg");
  if (!MG.built) { msg.className = "msg err"; msg.textContent = MG.err || "nothing to drop"; return; }
  const b = MG.built.built, item = MG.id && MG.savedHex === b.hex + b.hex2 ? "@" + MG.id : b.hex + b.hex2;
  try {
    const r = await fetch(`/api/bots/${encodeURIComponent($("mg-bot").value)}/drop`, {method: "POST", headers: {"Content-Type": "application/json"},
      body: JSON.stringify({item, target: $("mg-target").value})});
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || r.statusText);
    msg.className = "msg ok"; msg.textContent = `dropping ${j.item}`;
  } catch (e) { msg.className = "msg err"; msg.textContent = e.message; }
}

document.addEventListener("tabchange", e => { if (e.detail === "mags") renderMags(); });

// ---------------------------------------------------------------------------
// Feeding simulator. Each mag names one of eight feed tables in the disc's
// item table (ITEMPMT); a table says what each of the 11 foods does to DEF,
// POW, DEX, MIND (in hundredths of a level), IQ and synchro. The rules are
// newserv's (Items.cc, apply_mag_feed_result): a stat only drops by less
// than its progress within the level, a level 200 mag stops at 99% in each
// stat, synchro stays 0-120 and IQ 0-200. Evolution (a new form at levels
// 10, 35, 50 …) is hard-coded in the game client and not simulated.

const MAG_FOODS = ["Monomate", "Dimate", "Trimate", "Monofluid", "Difluid", "Trifluid", "Antidote", "Antiparalysis", "Sol Atomizer", "Moon Atomizer", "Star Atomizer"];
const MF_KEYS = [["def", "DEF"], ["pow", "POW"], ["dex", "DEX"], ["mind", "MIND"], ["iq", "IQ"], ["synchro", "Sync"]];

function mgFeedTable() {
  const it = mgItem(MG.code), cat = GD.items || {};
  if (!it || it.feed_table == null || !cat.mag_feed) return null;
  return {index: it.feed_table, rows: cat.mag_feed[it.feed_table]};
}

function mgFeedReset() {
  const s = MG.spec || mgNewSpec();
  MG.feed = {def: s.def * 100, pow: s.pow * 100, dex: s.dex * 100, mind: s.mind * 100, synchro: s.synchro, iq: s.iq, log: []};
  mgRenderFeed();
}

function mgFeedOne(f) {
  const st = MG.feed, lvl = () => Math.floor(st.def / 100) + Math.floor(st.pow / 100) + Math.floor(st.dex / 100) + Math.floor(st.mind / 100);
  for (const k of ["def", "pow", "dex", "mind"]) {
    let d = f[k];
    const cur = st[k] % 100;
    if (d > 0 || (d < 0 && -d < cur)) {
      if (lvl() >= 200 && 99 - cur < d) d = 99 - cur;
      st[k] += d;
    }
  }
  st.synchro = Math.min(120, Math.max(0, st.synchro + f.synchro));
  st.iq = Math.min(200, Math.max(0, st.iq + f.iq));
}

function mgFeed(food, times) {
  const t = mgFeedTable();
  if (!t) return;
  times = Math.max(1, Math.min(999, times | 0));
  const before = mgFeedLevel();
  for (let i = 0; i < times; i++) mgFeedOne(t.rows[food]);
  MG.feed.log.unshift(`${times} × ${MAG_FOODS[food]}: level ${before} → ${mgFeedLevel()}`);
  MG.feed.log = MG.feed.log.slice(0, 8);
  mgRenderFeed();
}

const mgFeedLevel = () => ["def", "pow", "dex", "mind"].reduce((a, k) => a + Math.floor(MG.feed[k] / 100), 0);

function mgFeedApply() {
  const f = MG.feed;
  Object.assign(MG.spec, {def: Math.floor(f.def / 100), pow: Math.floor(f.pow / 100), dex: Math.floor(f.dex / 100), mind: Math.floor(f.mind / 100), synchro: f.synchro, iq: f.iq});
  mgRenderMaker(); mgBuild();
  $("mg-maker").scrollIntoView({behavior: "smooth", block: "nearest"});
}

function mgRenderFeed() {
  const box = $("mg-feed");
  if (!box) return;
  const t = mgFeedTable(), it = mgItem(MG.code);
  if (!t) {
    box.innerHTML = `<h2>Feeding</h2><div class="empty">What each food does to a mag comes from your disc's item table: start the server with <code>-disc path/to/your/pso.cdi</code>${GD.items && GD.items.items && GD.items.items.length && !(GD.items.mag_feed) ? " (this extraction is older: restart the server to refresh it)" : ""}.</div>`;
    return;
  }
  const f = MG.feed, sign = v => v > 0 ? `<span class="mf-up">+${v}</span>` : v < 0 ? `<span class="mf-down">${v}</span>` : `<span class="sub">0</span>`;
  const statBar = k => { const v = f[k]; return `<div class="mf-stat"><span>${k.toUpperCase()}</span><b>${Math.floor(v / 100)}</b><div class="bar"><i style="width:${v % 100}%"></i></div><span class="sub">${v % 100}%</span></div>`; };
  box.innerHTML = `<h2>Feeding <span class="sub">${esc(it.name)} eats from feed table ${t.index} of 8</span></h2>
    <p class="sub">Click a food to feed it once (or the number in the box). Stats move in hundredths of a level, so +40 POW is 40% of a POW level. Starts from the maker's stats; evolution into a new mag at levels 10, 35 and 50 is decided by the game client and isn't simulated.</p>
    <div class="mf-cols">
      <div><table class="mf-table"><tr><th>Food</th>${MF_KEYS.map(([, h]) => `<th class="num">${h}</th>`).join("")}<th></th></tr>
        ${t.rows.map((r, i) => `<tr><td>${esc(MAG_FOODS[i])}</td>${MF_KEYS.map(([k]) => `<td class="num">${sign(r[k])}</td>`).join("")}
          <td><button class="btn small" onclick="mgFeed(${i}, +$('mf-n').value)">feed</button></td></tr>`).join("")}</table>
        <div class="bt-row"><label class="sub">feed <input id="mf-n" type="number" min="1" max="999" value="${$("mf-n") ? $("mf-n").value : 1}" style="width:64px"> at a time</label></div></div>
      <div><div class="mf-level">Level <b>${mgFeedLevel()}</b> <span class="sub">· synchro ${f.synchro}% · IQ ${f.iq}</span></div>
        ${["def", "pow", "dex", "mind"].map(statBar).join("")}
        <div class="bt-row"><button class="btn small" onclick="mgFeedApply()">Use these stats in the maker</button><button class="btn small sec2" onclick="mgFeedReset()">Start again</button></div>
        <div class="sub mf-log">${f.log.map(esc).join("<br>")}</div></div>
    </div>`;
}
