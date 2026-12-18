"use strict";
// Dropped items: what the server sees when an item hits the floor, and every
// one of its 20 bytes explained. Data comes from /api/drops (the server's
// log of 6x5F/6x5D/6x2A) and /api/items/explain (the byte breakdown, see
// internal/gamedata/itembytes.go).

const DR = {who: "", flagged: false, on: false, timer: null, drops: [], sel: null, hex: "", bd: null, built: false, hover: -1};

// Colours per part of the item (the dashboard's palette).
const DR_PARTS = {
  identity: {c: "#58a6ff", label: "what it is", d: "type, class and index: these pick the item from the disc's item table"},
  roll: {c: "#f0883e", label: "how it rolled", d: "grind, special, attributes, bonuses, stack size: the parts that differ between two copies"},
  id: {c: "#a371f7", label: "item ID", d: "unique within the game, so a pickup can say which item it means"},
  data2: {c: "#3fb950", label: "data2", d: "only mags (and meseta) use these four bytes"},
  unused: {c: "#484f58", label: "unused", d: "always zero in Ver.2"},
};

const DR_EXAMPLES = [
  ["Saber +3, 20% Native", "000100030000011400000000" + "07006100" + "00000000"],
  ["Unidentified rare", "000106008900021E04140000" + "03000100" + "00000000"],
  ["Frame, 4 slots", "010100000004020001000000" + "05002100" + "00000000"],
  ["Mag", "02000500F401000000000000" + "02000100" + "0A050100"],
  ["Monomates ×7", "030000000007000000000000" + "11000100" + "00000000"],
  ["Trigrinder", "030A02000001000000000000" + "12000100" + "00000000"],
  ["Foie Lv.5 disk", "030204000000000000000000" + "13000100" + "00000000"],
  ["Hacked Saber +99", "000100630000017800000000" + "80000100" + "00000000"],
  ["120 Meseta", "040000000000000000000000" + "14000100" + "78000000"],
];

// Per-kind layouts (newserv src/ItemData.hh), byte letters → part.
const DR_KINDS = [
  ["Weapon", "00 ZZ ZZ GG SS NN AA BB AA BB AA BB", "00 00 00 00", "ZZ class+index · GG grind · SS special (+0x80 unidentified) · NN present colour · AA/BB attribute type/percent ×3"],
  ["Armor", "01 01 ZZ 00 FF TT DD DD EE EE 00 00", "00 00 00 00", "ZZ index · FF flags · TT unit slots · DDDD DEF bonus · EEEE EVP bonus"],
  ["Shield", "01 02 ZZ 00 FF 00 DD DD EE EE 00 00", "00 00 00 00", "like armor without slots"],
  ["Unit", "01 03 ZZ 00 FF 00 RR RR 00 00 00 00", "00 00 00 00", "RRRR modifier (the + or − on its name)"],
  ["Mag", "02 ZZ LL WW HH HH II II JJ JJ KK KK", "YY QQ PP VV", "LL level · WW photon blasts · DEF/POW/DEX/MIND ×100 · YY synchro · QQ IQ · PP flags · VV colour"],
  ["Tool", "03 ZZ ZZ UU 00 CC 00 00 00 00 00 00", "00 00 00 00", "ZZZZ group+index · UU flags · CC stack size"],
  ["Tech disk", "03 02 LL UU TT CC 00 00 00 00 00 00", "00 00 00 00", "LL level−1 · TT technique"],
  ["Meseta", "04 00 00 00 00 00 00 00 00 00 00 00", "MM MM MM MM", "the amount, in data2"],
];

function drPartOf(tok, i, kind) {
  if (i === 0) return "identity";
  if (kind === "Tech disk" && tok === "TT") return "identity";
  if (i < 3 && /^0[1-3]$/.test(tok)) return "identity";
  if (tok === "00") return "unused";
  if (tok === "ZZ") return "identity";
  if (i >= 12) return "data2";
  return "roll";
}

function drBuild() {
  const t = $("tab-drops");
  t.innerHTML = `
  <div class="card">
    <h2>When something drops <span class="sub">who decides, what crosses the server, and the 20 bytes every item is made of</span></h2>
    <div class="dr-intro">
      <div>${drFlowSVG()}</div>
      <div class="dr-explain">
        <p><b>The server never rolls an item.</b> In Ver.2 the game leader's PSO decides every drop. When a monster dies on someone else's screen, that client asks with <code>6x60</code>. The leader rolls the item from the disc's drop tables and tells everyone with <code>6x5F</code>. BoGoma forwards these and keeps a copy, so this page can show it.</p>
        <p>Picking an item up works the same way: the player asks with <code>6x5A</code>, the leader confirms with <code>6x59</code>, and every client moves the item into that player's inventory. A player putting something down sends <code>6x2A</code> (or <code>6x5D</code> for part of a stack).</p>
        <p>Every item is <b>20 bytes</b>, on the floor and in inventories alike:</p>
        ${drStrip()}
      </div>
    </div>
  </div>
  <div class="dr-cols">
    <div class="card">
      <h2>Recent drops <span class="sub" id="dr-count"></span></h2>
      <div class="sub" id="dr-nodisc" style="margin-bottom:6px"></div>
      <label class="dr-flt"><input type="checkbox" id="dr-flagged"> only items no unmodified game could make <span class="sub" id="dr-nflag"></span></label>
      <div id="dr-who" hidden></div>
      <div id="dr-list" class="dr-list"></div>
    </div>
    <div class="card" id="dr-detail">
      <h2>Byte by byte <span class="sub" id="dr-dsub">click a drop, or decode any item below</span></h2>
      <div id="dr-bd"><div class="sub">Nothing picked yet.</div></div>
      <div class="dr-decode">
        <input id="dr-hex" spellcheck="false" placeholder="paste 12, 16 or 20 bytes of hex, e.g. 00 01 00 03 …">
        <button class="btn sec2 small" id="dr-go">Decode</button>
      </div>
      <div class="dr-ex">${DR_EXAMPLES.map(([n, h]) => `<button class="btn sec2 small" data-hex="${h}">${esc(n)}</button>`).join("")}</div>
    </div>
  </div>
  <div class="card" id="dr-obs-card">
    <h2>Drops vs the drop tables <span class="sub">every enemy kill and drop since the server started, against your disc's ITEMPT/ITEMRT</span> <a class="ov-go" href="?tab=loot">the tables →</a></h2>
    <p class="dr-obs-intro">The leader's console rolls each enemy's drop from the table for the game's difficulty and <b>the leader's Section ID</b>. The server can't see the roll, but it sees every kill and every drop, so it can ask: if the table decided these drops, how likely is what we saw? A tiny chance (under <span id="dr-obs-th">0.1%</span>) means something else decided them, most likely a modified game. Small counts prove nothing either way.</p>
    <div id="dr-obs"></div>
  </div>
  <div class="card">
    <h2>Layout per kind of item <span class="sub">the first byte picks the layout · after newserv's ItemData.hh</span></h2>
    ${drKindTable()}
  </div>`;
  $("dr-flagged").onchange = e => { DR.flagged = e.target.checked; drRenderList(); };
  $("dr-go").onclick = () => drDecode($("dr-hex").value, null);
  $("dr-hex").onkeydown = e => { if (e.key === "Enter") drDecode($("dr-hex").value, null); };
  t.querySelectorAll(".dr-ex button").forEach(b => b.onclick = () => { $("dr-hex").value = drSpaced(b.dataset.hex); drDecode(b.dataset.hex, null); });
  DR.built = true;
}

function drSpaced(h) { return (h.replace(/\s+/g, "").match(/../g) || []).join(" "); }

function drFlowSVG() {
  // Three lanes: a client, the server, the leader's client.
  const W = 380, H = 280, X = [55, 190, 325];
  const lane = (x, label, sub) => `<g><rect x="${x - 48}" y="6" width="96" height="34" rx="6" class="dr-node"/><text x="${x}" y="22" class="dr-nt">${label}</text><text x="${x}" y="34" class="dr-ns">${sub}</text>
    <line x1="${x}" y1="40" x2="${x}" y2="${H - 6}" class="dr-life"/></g>`;
  const msg = (y, a, b, label, cls, note) => {
    const x1 = X[a], x2 = X[b], dir = x2 > x1 ? 1 : -1;
    return `<g class="dr-msg ${cls}"><line x1="${x1 + dir * 4}" y1="${y}" x2="${x2 - dir * 8}" y2="${y}"/><path d="M${x2 - dir * 2} ${y} l${-dir * 8} -4 v8z"/>
      <text x="${(x1 + x2) / 2}" y="${y - 5}">${label}</text>${note ? `<text x="${(x1 + x2) / 2}" y="${y + 12}" class="dr-mn">${note}</text>` : ""}</g>`;
  };
  return `<svg viewBox="0 0 ${W} ${H}" class="dr-flow" role="img" aria-label="Drop and pickup sequence">
    ${lane(X[0], "a player", "any client")}${lane(X[1], "BoGoma", "forwards, logs")}${lane(X[2], "the leader", "rolls drops")}
    ${msg(62, 0, 1, "6x60 drop request", "send", "a monster died here")}
    ${msg(92, 1, 2, "6x60", "send")}
    ${msg(122, 2, 1, "6x5F item dropped", "relay", "20 item bytes, floor, x, z")}
    ${msg(150, 1, 0, "6x5F to everyone", "relay")}
    ${msg(186, 0, 1, "6x5A may I pick it up?", "send")}
    ${msg(206, 1, 2, "6x5A", "send")}
    ${msg(234, 2, 1, "6x59 picked up by …", "recv")}
    ${msg(262, 1, 0, "6x59 to everyone", "recv")}
  </svg>`;
}

function drStrip() {
  const cells = [];
  for (let i = 0; i < 20; i++) {
    const part = i < 12 ? (i < 3 ? "identity" : "roll") : i < 16 ? "id" : "data2";
    cells.push(`<div class="dr-sc" style="--c:${DR_PARTS[part].c}">${i}</div>`);
  }
  return `<div class="dr-strip">${cells.join("")}</div>
  <div class="dr-strip-l"><span style="grid-column:span 12">data1 (12): what the item is and how it rolled</span><span style="grid-column:span 4">item ID</span><span style="grid-column:span 4">data2</span></div>
  <div class="dr-legend">${Object.entries(DR_PARTS).map(([k, p]) => `<span title="${esc(p.d)}"><i style="background:${p.c}"></i>${p.label}</span>`).join("")}</div>`;
}

function drKindTable() {
  const row = ([kind, d1, d2, note]) => {
    const toks = (d1 + " " + d2).split(" ");
    return `<tr><td><b>${kind}</b></td><td><div class="dr-ktoks">${toks.map((t, i) => `<span class="dr-kt${i === 12 ? " gap" : ""}" style="--c:${DR_PARTS[drPartOf(t, i, kind)].c}">${t}</span>`).join("")}</div></td><td class="sub">${esc(note)}</td></tr>`;
  };
  return `<table class="dr-kinds"><thead><tr><th>kind</th><th>data1 (12 bytes) · data2 (4 bytes) <span class="sub">(the item ID sits between them)</span></th><th>letters</th></tr></thead><tbody>${DR_KINDS.map(row).join("")}</tbody></table>`;
}

function drAgo(t) {
  const s = Math.max(0, (Date.now() - new Date(t)) / 1000);
  return s < 60 ? `${Math.round(s)}s ago` : s < 3600 ? `${Math.round(s / 60)}m ago` : `${Math.round(s / 3600)}h ago`;
}

function drItemName(it, amount) {
  if (it.kind === "Meseta") return `${amount || 0} Meseta`;
  return esc(it.name || it.kind || "item") + (it.detail ? ` <span class="sub">${esc(it.detail)}</span>` : "");
}

function drIcon(it) {
  return it.image ? itemImg(it.image, "ico") : `<span class="dr-kdot" style="background:${drKindColour(it.kind)}"></span>`;
}
function drKindColour(k) { return ({Weapon: "#f0883e", Armor: "#58a6ff", Shield: "#58a6ff", Unit: "#58a6ff", Mag: "#3fb950", Tool: "#a371f7", Meseta: "#f0b429"})[k] || "#8b949e"; }

async function drPoll() {
  try {
    const r = await fetch("/api/drops");
    const d = await r.json();
    DR.drops = d.drops || [];
    $("dr-nodisc").textContent = d.available ? "" : "No disc data extracted, so items show only their kind. The bytes below still decode.";
    drRenderList();
    if (!DR.sel && !DR.hex && DR.drops.length) drPick(DR.drops[0].seq);
    drRenderObserved(await (await fetch("/api/loot/observed")).json());
  } catch (e) { /* server restarting */ }
}

// drChance writes a probability for people: "1 in 4", "0.02%".
function drChance(p) {
  if (p >= 0.5) return "likely";
  if (p >= 0.01) return `1 in ${Math.round(1 / p)}`;
  if (p >= 1e-6) return `${(p * 100).toPrecision(2)}%`;
  return "under one in a million";
}

function drRenderObserved(d) {
  const el = $("dr-obs");
  $("dr-obs-th").textContent = `${(d.threshold || 0.001) * 100}%`;
  if (!d.available) { el.innerHTML = `<div class="empty">Needs the drop tables and enemy lists from your disc: start the server with <code>-disc path/to/your/pso.cdi</code>.</div>`; return; }
  if (!d.rows.length) { el.innerHTML = `<div class="empty">No kills of known enemies yet. Play a game (quests don't count: their enemies aren't the standard layouts).</div>`; return; }
  const cls = ["Weapon", "Armor", "Shield", "Unit", "Tool", "Meseta", "other"];
  el.innerHTML = `<table class="dr-obs"><thead><tr><th>enemy</th><th>table</th><th class="num">kills</th><th>drops: seen vs table</th><th>rare</th><th></th></tr></thead><tbody>${d.rows.map(o => {
    const seenPct = o.kills ? 100 * Math.min(o.drops, o.kills) / o.kills : 0;
    const p = Math.min(o.p_high, o.p_low);
    const seenCls = o.classes.map((n, k) => n ? `${cls[k]} ${n}` : "").filter(Boolean).join(", ");
    const v = o.verdict ? `<span class="lgv ${o.verdict.startsWith("too few") ? "lgv-suspicious" : "lgv-illegal"}">${o.verdict}</span>` : "";
    return `<tr class="${o.verdict ? "dr-flag-illegal" : ""}">
      <td><b>${esc(o.name || "kind " + o.kind)}</b></td>
      <td>${esc(o.difficulty_name)}<div class="sub">${esc(o.section_name)} leader</div></td>
      <td class="num">${o.kills}</td>
      <td>${o.unknown_table ? `<span class="sub">not in the table: it never drops anything</span>${o.drops ? ` · <b>${o.drops} seen</b>` : ""}` : `
        <div class="dr-rate" title="seen ${seenPct.toFixed(0)}% · table ${o.drop_percent}%"><i style="width:${seenPct}%"></i><b style="left:${o.drop_percent}%"></b></div>
        <div class="sub"><b class="dr-fg">${o.drops}</b> seen · ${o.expected_drops.toFixed(1)} expected (${o.drop_percent}%) · chance: ${drChance(p)}</div>
        <div class="sub">table class ${esc(o.table_class)}${seenCls ? ` · seen ${esc(seenCls)}` : ""}</div>`}</td>
      <td>${o.rare_code ? `${esc(o.rare_name || o.rare_code)}<div class="sub"><b class="dr-fg">${o.rare_seen}</b> seen · ${o.rare_expected < 0.01 ? o.rare_expected.toExponential(1) : o.rare_expected.toFixed(2)} expected${o.rare_seen ? ` · chance ${drChance(o.p_rare)}` : ""}</div>` : `<span class="sub">none</span>`}</td>
      <td>${v}</td></tr>`;
  }).join("")}</tbody></table>
  <div class="dr-legend"><span><i style="background:#58a6ff"></i>drop rate seen</span><span><i style="background:var(--fg);width:2px"></i>the table's rate</span></div>`;
}

function drRenderList() {
  $("dr-count").textContent = DR.drops.length ? `${DR.drops.length} remembered · newest first · polled every 3 s` : "";
  const nFlag = DR.drops.filter(d => d.verdict).length;
  $("dr-nflag").textContent = `(${nFlag} of ${DR.drops.length})`;
  const who = DR.who.toLowerCase(), mine = d => !who || [d.by, d.picked_by].some(n => (n || "").toLowerCase() === who);
  const rows = DR.drops.filter(d => (!DR.flagged || d.verdict) && mine(d));
  $("dr-who").hidden = !DR.who;
  $("dr-who").innerHTML = DR.who ? `Only drops by or picked up by <b>${esc(DR.who)}</b> <button class="btn sec2 small" onclick="dropsBy('')">show everyone's</button>` : "";
  if (!rows.length) {
    $("dr-list").innerHTML = `<div class="empty">${DR.who ? `Nothing dropped or picked up by ${esc(DR.who)} among the remembered drops.` : DR.drops.length ? "Nothing flagged: every item here could have come from an unmodified game." : "No drops since the server started. Kill something in a game; the leader's 6x5F shows up here."}</div>`;
    return;
  }
  $("dr-list").innerHTML = `<table><thead><tr><th>item</th><th>from</th><th>where</th><th>via</th><th>picked up</th></tr></thead><tbody>${rows.map(d =>
    `<tr class="clickable${DR.sel === d.seq ? " dr-sel" : ""}${d.verdict ? " dr-flag-" + d.verdict : ""}" data-seq="${d.seq}" title="${esc(drSpaced(d.raw))}">
      <td>${drIcon(d.item)} ${drItemName(d.item, d.amount)} ${drVerdict(d.verdict)}</td>
      <td>${esc(d.source)}</td>
      <td>${esc(d.floor)}<div class="sub"><a class="roomlink" title="this game's map and timeline" onclick="event.stopPropagation();openMatch(${d.room_id})">${esc(d.room)}</a> · ${drAgo(d.time)}</div></td>
      <td><code>${d.via}</code><div class="sub">${esc(d.by)}</div></td>
      <td>${d.picked_by ? `<span class="dr-picked">${esc(d.picked_by)}</span>` : `<span class="sub">on the floor</span>`}</td></tr>`).join("")}</tbody></table>`;
  $("dr-list").querySelectorAll("tr[data-seq]").forEach(tr => tr.onclick = () => drPick(+tr.dataset.seq));
}

// dropsBy shows the drop list for one player (from search), or everyone's.
function dropsBy(name) {
  DR.who = name || "";
  if (TAB !== "drops") showTab("drops"); else drRenderList();
}

// drVerdict is the badge for an item no unmodified game could make.
function drVerdict(v) { return v ? `<span class="lgv lgv-${v}" title="${v === "illegal" ? "no unmodified game can make this" : "possible, but not from an ordinary drop"}">${v}</span>` : ""; }

// openItemBytes shows any item's bytes on this page (inventories link here).
function openItemBytes(hex) {
  showTab("drops");
  $("dr-hex").value = drSpaced(hex);
  drDecode(hex, null);
  setTimeout(() => $("dr-detail").scrollIntoView({behavior: "smooth", block: "start"}), 50);
}

function drPick(seq) {
  const d = DR.drops.find(x => x.seq === seq);
  if (!d) return;
  DR.sel = seq;
  drRenderList();
  $("dr-hex").value = drSpaced(d.raw);
  drDecode(d.raw, d);
}

async function drDecode(hex, drop) {
  if (!drop) { DR.sel = null; if (DR.built) drRenderList(); }
  DR.hex = hex.replace(/\s+/g, "");
  let bd;
  try {
    const r = await fetch("/api/items/explain?hex=" + encodeURIComponent(DR.hex));
    bd = await r.json();
    if (!r.ok) { $("dr-bd").innerHTML = `<div class="bad">${esc(bd.error || "could not decode")}</div>`; return; }
  } catch (e) { return; }
  DR.bd = bd;
  drRenderBreakdown(bd, drop);
}

function drRenderBreakdown(bd, drop) {
  const bytes = bd.hex.match(/../g);
  bd.fields.sort((a, b) => a.o - b.o);
  const owner = new Array(20).fill(-1);
  bd.fields.forEach((f, k) => { for (let i = f.o; i < f.o + f.l; i++) owner[i] = k; });
  // Alternate shade within a part so neighbouring fields stay apart.
  const shade = bd.fields.map((f, k) => k > 0 && bd.fields[k - 1].p === f.p && bd.fields[k - 1].o + bd.fields[k - 1].l === f.o ? (k % 2) : 0);
  // Problems from the bytes, plus the drop log's own (a duplicated item ID).
  const probs = [...(bd.problems || [])];
  for (const p of (drop?.problems || [])) if (!probs.some(q => q.text === p.text)) probs.push(p);
  const bad = new Set(probs.map(p => p.field));
  const boxes = bytes.map((b, i) => {
    const k = owner[i], f = bd.fields[k] || {p: "unused", n: "?"};
    const first = !bd.fields[owner[i - 1]] || owner[i - 1] !== k;
    return `<div class="dr-b${first ? " first" : ""}${i === 12 || i === 16 ? " gap" : ""}${shade[k] ? " alt" : ""}${bad.has(f.n) ? " bad" : ""}" data-f="${k}" style="--c:${DR_PARTS[f.p].c}" title="byte ${i}: ${esc(f.n)}">
      <span class="dr-bx">${b}</span><span class="dr-bi">${i}</span></div>`;
  }).join("");
  const it = bd.item;
  const s = bd.stats;
  const facts = [];
  if (drop) facts.push(`<span>dropped by <b>${esc(drop.source)}</b> on ${esc(drop.floor)}, ${drAgo(drop.time)}</span>`, `<span>announced with <code>${drop.via}</code> by ${esc(drop.by)}'s client</span>`,
    drop.picked_by ? `<span>picked up by <b>${esc(drop.picked_by)}</b></span>` : `<span>still on the floor at x ${Math.round(drop.x)}, z ${Math.round(drop.z)}</span>`);
  let statLine = "";
  if (s) {
    const bits = [];
    if (s.atp_max) bits.push(`ATP ${s.atp_min}–${s.atp_max}`);
    if (s.ata) bits.push(`ATA ${s.ata}`);
    if (s.atp_req) bits.push(`needs ATP ${s.atp_req}`);
    if (s.mst_req) bits.push(`needs MST ${s.mst_req}`);
    if (s.ata_req) bits.push(`needs ATA ${s.ata_req}`);
    if (s.dfp || s.evp) bits.push(`DFP ${s.dfp} (+0–${s.dfp_range})`, `EVP ${s.evp} (+0–${s.evp_range})`);
    if (s.level) bits.push(`level ${s.level}+`);
    if (bits.length) statLine = `<div class="dr-stats"><span class="sub">base stats from the disc's item table:</span> ${bits.map(b => `<span class="dr-pill">${b}</span>`).join("")}</div>`;
  }
  const unid = bytes[0] === "00" && (parseInt(bytes[4], 16) & 0x80);
  $("dr-dsub").textContent = drop ? `drop #${drop.seq}` : "decoded from hex";
  $("dr-bd").innerHTML = `
    <div class="dr-head">${drIcon(it)}<div><div class="dr-name">${drItemName(it, bytes[0] === "04" ? parseInt(bytes.slice(16).reverse().join(""), 16) : 0)}
      ${unid ? `<span class="dr-badge">unidentified</span>` : ""}</div>
      <div class="sub">${esc(it.kind || "unknown")}${it.code ? ` · item code <code>${it.code}</code> (bytes 0–2)` : ""}</div></div></div>
    ${facts.length ? `<div class="dr-facts">${facts.join("")}</div>` : ""}
    ${probs.length ? `<div class="dr-probs lg-box-${probs.some(p => p.level === "illegal") ? "illegal" : "suspicious"}"><b>${probs.some(p => p.level === "illegal") ? "No unmodified game can make this item" : "Possible, but not from an ordinary drop"}</b>
      <ul>${probs.map(p => `<li>${drVerdict(p.level)} ${esc(p.text)} <span class="sub">(${esc(p.field)})</span></li>`).join("")}</ul>
      <div class="sub">The leader's client rolls every drop and the server only forwards it, so a modified client can announce anything. These checks compare the bytes with what the game and this disc's item table allow.</div></div>` : ""}
    <div class="dr-bytes">${boxes}</div>
    <div class="dr-bytes-l"><span style="grid-column:span 12">data1</span><span style="grid-column:span 4">item ID</span><span style="grid-column:span 4">data2</span></div>
    ${statLine}
    ${bd.max_grind || bytes[0] === "00" ? drGrind(bd) : ""}
    <table class="dr-fields"><thead><tr><th>bytes</th><th>field</th><th>value</th><th>meaning</th></tr></thead><tbody>${bd.fields.map((f, k) =>
      `<tr data-f="${k}" class="${f.p === "unused" ? "dr-un" : ""}${bad.has(f.n) ? " dr-badrow" : ""}"><td><i class="dr-dot" style="background:${DR_PARTS[f.p].c}"></i>${f.l > 1 ? `${f.o}–${f.o + f.l - 1}` : f.o}</td><td>${esc(f.n)}</td><td><b>${esc(f.v)}</b></td><td class="sub">${esc(f.d || "")}</td></tr>`).join("")}</tbody></table>
    ${bd.notes?.length ? `<ul class="dr-notes">${bd.notes.map(n => `<li>${esc(n)}</li>`).join("")}</ul>` : ""}`;
  // Hover a byte or a row: light up the other.
  const root = $("dr-bd");
  root.querySelectorAll("[data-f]").forEach(el => {
    el.onmouseenter = () => root.querySelectorAll(`[data-f="${el.dataset.f}"]`).forEach(x => x.classList.add("hl"));
    el.onmouseleave = () => root.querySelectorAll(".hl").forEach(x => x.classList.remove("hl"));
  });
  root.querySelectorAll(".dr-grinder").forEach(b => b.onclick = () => {
    const by = bd.hex.match(/../g);
    const g = parseInt(by[3], 16), add = +b.dataset.add;
    by[3] = Math.min(g + add, bd.max_grind || 255).toString(16).padStart(2, "0").toUpperCase();
    const h = by.join("");
    $("dr-hex").value = drSpaced(h);
    drDecode(h, null);
  });
}

function drGrind(bd) {
  const max = bd.max_grind, g = bd.grind || 0;
  const full = max > 0 && g >= max;
  const meter = max ? `<div class="dr-grow"><span>Grind <b>+${g}</b> of +${max}</span><span class="sub">${full ? "fully ground" : `${max - g} to go`}</span></div>
    <div class="dr-gbar" title="byte 3 = ${g}; this weapon's maximum (ITEMPMT max_grind) = ${max}"><div style="width:${Math.min(100, 100 * g / max)}%"></div>${[0.25, 0.5, 0.75].map(t => `<i style="left:${t * 100}%"></i>`).join("")}</div>`
    : `<div class="dr-grow"><span>Grind <b>+${g}</b> (byte 3)</span><span class="sub">maximum unknown: it comes from the disc's item table (ITEMPMT), which isn't extracted</span></div>`;
  return `<div class="dr-grind">
    ${meter}
    <div class="dr-grow"><span class="sub">Try a grinder on it (each use raises byte 3; the game stops at the maximum):</span></div>
    <div class="dr-gbtn">${[["Monogrinder", 1], ["Digrinder", 2], ["Trigrinder", 3]].map(([n, a]) => `<button class="btn sec2 small dr-grinder" data-add="${a}"${full ? " disabled" : ""}>${n} <span class="sub">+${a}</span></button>`).join("")}</div>
  </div>`;
}

function drStart() {
  if (!DR.built) drBuild();
  DR.on = true;
  drPoll();
  clearInterval(DR.timer);
  DR.timer = setInterval(drPoll, 3000);
}
function drStop() { DR.on = false; clearInterval(DR.timer); DR.timer = null; }

const DR_QS = new URLSearchParams(location.search);
document.addEventListener("tabchange", e => {
  if (e.detail === "drops") {
    const first = !DR.built;
    drStart();
    const h = DR_QS.get("hex");
    if (first && h) { $("dr-hex").value = drSpaced(h); drDecode(h, null); }
  } else if (DR.on) drStop();
});
