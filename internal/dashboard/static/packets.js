"use strict";
// Live packet feed, shared by the "Packets" and "Network map" tabs.
//
// The server publishes packets only while someone watches /api/packets/stream
// (see dashboard.packetStream), so the stream is opened when one of those two
// tabs is showing and closed when neither is. Each record carries the
// decrypted bytes (header + payload) in `hex` and a list of annotated byte
// ranges in `fields`; renderPacketDetail() draws them side by side.
//
// Direction words follow the server's point of view:
//   RECV = C->S, the server read it from a client (shown after decryption)
//   SEND = S->C, the server wrote it to a client (shown before encryption)

const PK = {
  records: [],          // oldest first, at most PK.max
  bySeq: new Map(),
  max: 4000,
  lastSeq: 0,
  es: null,
  listeners: [],        // f(freshRecords, isBacklog)
  sessions: new Map(),  // session -> {name, rx, tx, rxBytes, txBytes, last}
  arrivals: [],         // timestamps of recent arrivals, for the rate
};

const hex2 = n => n.toString(16).toUpperCase().padStart(2, "0");
const isGameCmd = c => c === 0x60 || c === 0x62 || c === 0x6C || c === 0x6D;
const subOf = r => isGameCmd(r.command) && r.hex.length >= 10 ? parseInt(r.hex.slice(8, 10), 16) : -1;
const isRecv = r => r.dir === "C->S";
// Pings and the movement subcommands (6x20, 6x3E, 6x3F, 6x40, 6x42) are most
// of the traffic in a lobby; "hide noise" drops them from the list.
const NOISE_SUBS = new Set([0x20, 0x3E, 0x3F, 0x40, 0x42]);
const isNoise = r => r.command === 0x1D || NOISE_SUBS.has(subOf(r));
const dirBadge = r => r.from
  ? `<span class="dir relay" title="server sent data that came from session ${r.from}">SEND</span>`
  : isRecv(r) ? `<span class="dir recv" title="client → server">RECV</span>` : `<span class="dir send" title="server → client">SEND</span>`;

function pkWanted() {
  const t = document.querySelector("nav button.active")?.dataset.tab;
  return t === "packets" || t === "network";
}

function pkSync() {
  if (pkWanted() && !PK.es) pkOpen();
  if (!pkWanted() && PK.es) { PK.es.close(); PK.es = null; pkStatus("stream closed"); }
}

function pkOpen() {
  const es = new EventSource("/api/packets/stream?n=400");
  PK.es = es;
  es.onopen = () => pkStatus("live");
  es.onerror = () => pkStatus("reconnecting…");
  es.addEventListener("backlog", e => pkIngest(JSON.parse(e.data) || [], true));
  es.addEventListener("packets", e => pkIngest(JSON.parse(e.data) || [], false));
}

function pkStatus(s) { const el = $("pk-stream"); if (el) el.textContent = s; }

function pkIngest(list, backlog) {
  // A backlog older than what we hold means the server restarted.
  if (backlog && list.length && list[list.length - 1].seq < PK.lastSeq) {
    PK.records = []; PK.bySeq.clear(); PK.lastSeq = 0; PK.sessions.clear();
  }
  const fresh = [];
  const now = performance.now();
  for (const r of list) {
    if (r.seq <= PK.lastSeq) continue;
    PK.lastSeq = r.seq;
    PK.records.push(r);
    PK.bySeq.set(r.seq, r);
    const s = PK.sessions.get(r.session) || {name: "", rx: 0, tx: 0, rxBytes: 0, txBytes: 0, last: 0};
    if (r.player) s.name = r.player;
    if (isRecv(r)) { s.rx++; s.rxBytes += r.size; } else { s.tx++; s.txBytes += r.size; }
    s.last = now;
    PK.sessions.set(r.session, s);
    if (!backlog) PK.arrivals.push(now);
    fresh.push(r);
  }
  while (PK.records.length > PK.max) PK.bySeq.delete(PK.records.shift().seq);
  if (fresh.length) PK.listeners.forEach(f => f(fresh, backlog));
}

function pkRate() {
  const cut = performance.now() - 1000;
  while (PK.arrivals.length && PK.arrivals[0] < cut) PK.arrivals.shift();
  return PK.arrivals.length;
}

// ---------------------------------------------------------------------------
// Packets tab: filterable live list on the left, annotated hex on the right.

const PL = {paused: false, missed: 0, pending: [], selected: null, maxRows: 600, raf: 0};

function plFilter() {
  const dir = $("pk-dir").value, sess = $("pk-sess").value, q = $("pk-q").value.trim().toLowerCase();
  const noise = $("pk-noise").checked;
  return r => {
    if (noise && isNoise(r)) return false;
    if (dir === "recv" && !isRecv(r)) return false;
    if (dir === "send" && isRecv(r)) return false;
    if (dir === "relay" && !r.from) return false;
    if (sess && String(r.session) !== sess && String(r.from || "") !== sess) return false;
    if (q) {
      const hay = `${hex2(r.command)} ${r.name} ${r.summary} ${r.player} ${r.from_name || ""} ${r.room || ""}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  };
}

function plRow(r) {
  const who = r.from
    ? `<span class="who">${esc(r.from_name || "s" + r.from)} → ${esc(r.player || "s" + r.session)}</span>`
    : `<span class="who">${esc(r.player || "s" + r.session)}</span>`;
  const preview = r.hex.slice(0, 32).replace(/(..)/g, "$1 ");
  return `<div class="pk-row${PL.selected === r.seq ? " sel" : ""}" data-seq="${r.seq}">
    <span class="t">${tm(r.time)}</span><span class="pill">s${r.session}</span>${dirBadge(r)}
    <span class="mono cmd">${hex2(r.command)}</span><span class="nm">${esc(r.name || "?")}</span>${who}
    <span class="sz">${r.size} B</span>
    <div class="sum">${esc(r.summary)}</div><div class="hex">${preview}${r.size > 16 ? "…" : ""}</div></div>`;
}

function plRebuild() {
  const f = plFilter();
  const rows = [];
  for (let i = PK.records.length - 1; i >= 0 && rows.length < PL.maxRows; i--) {
    if (f(PK.records[i])) rows.push(plRow(PK.records[i]));
  }
  $("pk-list").innerHTML = rows.join("") || `<div class="empty">No packets match. Connect a Dreamcast or run <span class="mono">go run ./cmd/mockclient</span>.</div>`;
  PL.pending = []; PL.missed = 0; plCounts();
}

function plFlush() {
  PL.raf = 0;
  if (PL.paused || !PL.pending.length) return;
  const f = plFilter();
  const html = PL.pending.filter(f).reverse().map(plRow).join("");
  PL.pending = [];
  if (!html) return;
  const list = $("pk-list");
  list.querySelector(".empty")?.remove();
  list.insertAdjacentHTML("afterbegin", html);
  while (list.children.length > PL.maxRows) list.lastChild.remove();
  if ($("pk-follow").checked && list.firstElementChild) plSelect(+list.firstElementChild.dataset.seq);
}

function plCounts() {
  $("pk-count").textContent = `${PK.records.length} kept · ${pkRate()}/s` + (PL.paused && PL.missed ? ` · ${PL.missed} new while paused` : "");
}

function plSessions() {
  const sel = $("pk-sess"), cur = sel.value;
  const opts = [...PK.sessions.entries()].sort((a, b) => a[0] - b[0])
    .map(([id, s]) => `<option value="${id}">s${id} ${esc(s.name)}</option>`).join("");
  const html = `<option value="">all sessions</option>` + opts;
  if (sel.dataset.html !== html) { sel.innerHTML = html; sel.dataset.html = html; sel.value = cur; }
}

function plSelect(seq) {
  PL.selected = seq;
  document.querySelectorAll("#pk-list .pk-row.sel").forEach(x => x.classList.remove("sel"));
  document.querySelector(`#pk-list .pk-row[data-seq="${seq}"]`)?.classList.add("sel");
  const r = PK.bySeq.get(seq);
  $("pk-detail").innerHTML = r ? renderPacketDetail(r) : `<div class="empty">That packet has scrolled out of the buffer.</div>`;
}

PK.listeners.push((fresh, backlog) => {
  plSessions();
  if (backlog) { plRebuild(); return; }
  if (PL.paused) { PL.missed += fresh.length; return; }
  PL.pending.push(...fresh);
  if (!PL.raf) PL.raf = requestAnimationFrame(plFlush);
});

function plTogglePause() {
  PL.paused = !PL.paused;
  $("pk-pause").textContent = PL.paused ? "▶ Resume" : "⏸ Pause";
  if (!PL.paused) plRebuild();
}

function plClear() {
  PK.records = []; PK.bySeq.clear(); PK.sessions.clear(); PL.selected = null;
  $("pk-detail").innerHTML = `<div class="empty">Select a packet.</div>`;
  plSessions(); plRebuild();
}

async function plCapture() {
  await fetch("/api/packets", {method: "POST", headers: {"Content-Type": "application/json"},
    body: JSON.stringify({enabled: $("pk-on").checked})});
}

// ---------------------------------------------------------------------------
// Annotated hex view: offset | 16 bytes | ASCII, next to the field list.
// Pointing at a byte highlights its field and vice versa.

const fieldColor = i => `hsl(${(i * 67 + 200) % 360} 75% 58% / .30)`;

function renderPacketDetail(r, opts = {}) {
  const cols = opts.cols || 16;
  const bytes = [];
  for (let i = 0; i < r.hex.length; i += 2) bytes.push(parseInt(r.hex.slice(i, i + 2), 16));
  const fields = r.fields || [];
  // Map each byte to the smallest field covering it.
  const owner = new Array(bytes.length).fill(-1);
  fields.map((f, i) => [f, i]).sort((a, b) => b[0].l - a[0].l).forEach(([f, i]) => {
    for (let k = f.o; k < f.o + f.l && k < bytes.length; k++) owner[k] = i;
  });
  let hexRows = "";
  for (let off = 0; off < bytes.length; off += cols) {
    let h = "", a = "";
    for (let k = off; k < off + cols; k++) {
      if (k >= bytes.length) { h += `<span class="b pad">  </span>`; continue; }
      const fi = owner[k], b = bytes[k];
      const st = fi >= 0 ? ` style="background:${fieldColor(fi)}"` : "";
      const cls = fi >= 0 ? "b" : "b nf";
      h += `<span class="${cls}" data-f="${fi}"${st}>${hex2(b)}</span>`;
      const ch = b >= 0x20 && b < 0x7F ? esc(String.fromCharCode(b)) : "·";
      a += `<span class="${cls}" data-f="${fi}"${st}>${ch}</span>`;
    }
    hexRows += `<div class="hx-row"><span class="hx-off">${off.toString(16).padStart(4, "0")}</span><span class="hx-bytes">${h}</span><span class="hx-ascii">${a}</span></div>`;
  }
  let lastGroup = null, frows = "";
  fields.forEach((f, i) => {
    if ((f.g || "") !== lastGroup) {
      lastGroup = f.g || "";
      if (lastGroup) frows += `<tr class="grp"><td colspan="2">${esc(lastGroup)}</td></tr>`;
    }
    frows += `<tr data-f="${i}"><td class="mono off"><i class="sw" style="background:${fieldColor(i)}"></i>${f.o.toString(16).padStart(4, "0")}<span class="sub"> +${f.l}</span></td>
      <td><b>${esc(f.n)}</b> <span class="mono val">${esc(f.v)}</span>${f.d ? `<div class="sub">${esc(f.d)}</div>` : ""}</td></tr>`;
  });
  const where = [r.ship >= 0 && CFG && CFG.ships[r.ship] ? esc(CFG.ships[r.ship].name) : (r.stage === "login" || r.ship < 0 ? "login gate" : ""),
    r.block ? "block " + r.block : "", esc(r.room || "")].filter(Boolean).join(" · ");
  const dirText = isRecv(r) ? "client → server, shown after decryption" : "server → client, shown before encryption";
  return `<div class="pd" data-seq="${r.seq}">
    <div class="pd-head">${dirBadge(r)} <span class="mono">0x${hex2(r.command)}</span> <b>${esc(r.name || "unknown")}</b>
      <span class="sub">#${r.seq} · ${tm(r.time)} · ${r.size} bytes · flag 0x${hex2(r.flag)}</span>
      ${opts.link ? `<button class="btn sec2 small" style="margin-left:auto" onclick="showInPackets(${r.seq})">Open in Packets tab</button>` : ""}</div>
    <div class="pd-sum">${esc(r.summary)}</div>
    <div class="sub">${r.from ? `forwarded from <b>s${r.from} ${esc(r.from_name || "")}</b> to ` : ""}session <b>s${r.session} ${esc(r.player || "")}</b>${where ? " · " + where : ""} · ${dirText}</div>
    <div class="pd-body${opts.stack ? " stack" : ""}">
      <div class="hx">${hexRows}${r.truncated ? `<div class="sub">… showing the first ${bytes.length} of ${r.size} bytes</div>` : ""}</div>
      <div class="pd-fields"><table><tr><th>Offset</th><th>Field = value</th></tr>${frows}</table>
      ${r.more_fields ? `<div class="sub">More fields not listed (large packet).</div>` : ""}</div>
    </div></div>`;
}

// One delegated handler links bytes and field rows in every detail view.
document.addEventListener("mouseover", e => {
  const t = e.target.closest("[data-f]");
  const pd = e.target.closest(".pd");
  if (!pd) return;
  const fi = t ? t.dataset.f : "-1";
  if (pd.dataset.hl === fi) return;
  pd.querySelectorAll(".hl").forEach(x => x.classList.remove("hl"));
  pd.dataset.hl = fi;
  if (fi !== "-1") pd.querySelectorAll(`[data-f="${fi}"]`).forEach(x => x.classList.add("hl"));
});

function showInPackets(seq) {
  document.querySelector(`nav button[data-tab=packets]`).click();
  $("pk-q").value = ""; $("pk-sess").value = ""; $("pk-noise").checked = false; $("pk-dir").value = "";
  PL.selected = seq; plRebuild(); plSelect(seq);
  document.querySelector(`#pk-list .pk-row[data-seq="${seq}"]`)?.scrollIntoView({block: "center"});
}

(function plInit() {
  $("pk-list").addEventListener("click", e => {
    const row = e.target.closest(".pk-row");
    if (row) { $("pk-follow").checked = false; plSelect(+row.dataset.seq); }
  });
  ["pk-dir", "pk-sess", "pk-noise"].forEach(id => $(id).addEventListener("change", plRebuild));
  $("pk-q").addEventListener("input", plRebuild);
  setInterval(() => { if (pkWanted()) plCounts(); }, 1000);
  document.addEventListener("tabchange", pkSync);
})();
