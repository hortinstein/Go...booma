"use strict";
// Player views on the Network map:
//
//   hover card  - pointing at a client node shows its portrait, who and
//                 where it is, and a live window of the packets passing
//                 between it and the server (and relayed to/from it).
//   detail view - clicking a client opens everything captured for it:
//                 character, look, stats, inventory, location, combat and
//                 its full live traffic with the annotated hex.
//
// Traffic comes from the packet stream already open on this tab (PK); the
// rest from the snapshot (hover) and /api/players/{session} (detail).

const PV = {session: 0, data: null, timer: 0, open: ""};

// Packets that involve a session: sent by it, sent to it, or relayed to it.
const pvMatch = s => r => r.session === s || r.from === s;

function pvTraffic(session, limit) {
  const m = pvMatch(session), quiet = $("net-noise")?.checked, out = [];
  for (let i = PK.records.length - 1; i >= 0 && out.length < limit; i--) {
    const r = PK.records[i];
    if (m(r) && !(quiet && isNoise(r))) out.push(r);
  }
  return out;
}

function pvTrafficRow(r, session) {
  const who = r.from ? (r.from === session ? `→ ${esc(r.player || "s" + r.session)}` : `from ${esc(r.from_name || "s" + r.from)}`) : "";
  return `<div class="pv-row"><span class="t">${tm(r.time)}</span>${dirBadge(r)}<span class="mono cmd">${hex2(r.command)}</span>
    <span class="nm">${esc(r.name || "?")}</span><span class="who">${who}</span><div class="sum">${esc(r.summary)}</div></div>`;
}

// ---------------------------------------------------------------- hover card

const PH = {session: 0, timer: 0, x: 0, y: 0};

function pvHoverRender() {
  const card = $("net-hover"), s = PH.session;
  const v = (SNAP?.players || []).find(p => p.session_id === s);
  if (!v) { card.hidden = true; return; }
  const where = [v.room, v.stage === "game" ? v.floor : ""].filter(Boolean).join(" · ") || v.stage;
  const rows = pvTraffic(s, 7);
  card.innerHTML = `<div class="ph-top">${avatarHTML(v, "face", 64)}
      <div><b>${esc(v.name || "s" + s)}</b> ${sec(v.section_id)}${v.bot ? ' <span class="pill">bot</span>' : ""}
      <div class="sub">${esc(v.class || "no character yet")}${v.level ? " · Lv " + v.level : ""}${v.current_hp != null ? " · " + v.current_hp + " HP" : ""}</div>
      <div class="sub">${esc(where)}</div></div></div>
    <div class="ph-h">live traffic${$("net-noise")?.checked ? " (pings & movement hidden)" : ""}</div>
    ${rows.map(r => pvTrafficRow(r, s)).join("") || `<div class="sub">no packets yet</div>`}
    <div class="ph-foot">click for everything captured</div>`;
  card.hidden = false;
  pvHoverPlace();
}

function pvHoverPlace() {
  const card = $("net-hover"), wrap = card.parentElement.getBoundingClientRect();
  let x = PH.x - wrap.left + 18, y = PH.y - wrap.top + 12;
  if (x + card.offsetWidth > wrap.width - 8) x = PH.x - wrap.left - card.offsetWidth - 18;
  if (y + card.offsetHeight > wrap.height - 8) y = Math.max(8, wrap.height - card.offsetHeight - 8);
  card.style.left = x + "px"; card.style.top = y + "px";
}

function pvHover(e) {
  const g = e.target.closest?.("[data-id^='c']");
  PH.x = e.clientX; PH.y = e.clientY;
  if (!g) { pvHoverEnd(); return; }
  const s = +g.dataset.id.slice(1);
  if (s !== PH.session) {
    PH.session = s;
    clearInterval(PH.timer);
    PH.timer = setInterval(pvHoverRender, 500);
    pvHoverRender();
  } else pvHoverPlace();
}

function pvHoverEnd() {
  if (!PH.session) return;
  PH.session = 0; clearInterval(PH.timer); PH.timer = 0;
  $("net-hover").hidden = true;
}

// --------------------------------------------------------------- detail view

function openPlayer(session) {
  pvHoverEnd();
  closePlayer();
  Object.assign(PV, {session, data: null, open: ""});
  $("player").hidden = false;
  $("pv-body").innerHTML = `<div class="empty">Loading session ${session}…</div>`;
  pvPoll();
  PV.timer = setInterval(pvPoll, 1000);
}

function closePlayer() {
  clearInterval(PV.timer); PV.timer = 0;
  $("player").hidden = true;
}

async function pvPoll() {
  const s = PV.session;
  let r;
  try { r = await fetch(`/api/players/${s}`); } catch { return; }
  if (s !== PV.session) return;
  if (r.status === 404) PV.gone = true;
  else { PV.data = await r.json(); PV.gone = false; }
  pvRender();
}

function pvRender() {
  const d = PV.data, s = PV.session;
  if (!d) { $("pv-body").innerHTML = `<div class="empty">Session ${s} is not connected.</div>`; return; }
  const kv = rows => `<table class="kv">${rows.filter(x => x[1] !== undefined && x[1] !== "" && x[1] !== null).map(([k, v]) => `<tr><th>${k}</th><td>${v}</td></tr>`).join("")}</table>`;
  const L = d.look || {};
  const rgb = L.hair_rgb || [0, 0, 0];
  const nameColor = L.name_color ? "#" + (L.name_color & 0xFFFFFF).toString(16).padStart(6, "0") : "";
  const pct = f => f == null ? "" : `${Math.round(f * 100)}%`;
  $("pv-title").innerHTML = `${esc(d.name || "Session " + s)} ${sec(d.section_id)}${PV.gone ? ` <span class="pill" style="color:var(--bad)">disconnected</span>` : ""}`;
  const stats = d.stats ? Object.entries(d.stats).map(([k, v]) => `<span class="pill">${esc(k)} ${v}</span>`).join(" ") : "";
  const inv = (d.inventory || []).map(i => `<tr><td class="num">${i.slot}</td><td>${itemIcon(i)}</td>
      <td>${i.name ? `<b>${esc(i.name)}</b> ${esc(i.detail || "")}` : ""}${i.equipped ? ' <span class="pill">equipped</span>' : ""} ${drVerdict(i.verdict)}<div class="sub">${esc(i.category)}</div>${(i.problems || []).map(p => `<div class="sub">${esc(p.text)}</div>`).join("")}</td>
      <td class="mono"><span class="inv-raw" title="every byte explained" onclick="closePlayer();openItemBytes('${i.raw}')">${i.data.replace(/(..)/g, "$1 ")}</span></td><td class="mono">${i.id}</td></tr>`).join("");
  const ev = (d.events || []).slice(-30).reverse().map(e => `<tr><td>${tm(e.time)}</td><td>${esc(e.kind)}</td><td>${esc(e.floor)}</td><td class="num">${e.amount || ""}</td><td>${esc(e.details)}</td></tr>`).join("");
  // Keep an expanded packet expanded (and the list still) while it's open.
  const traffic = PV.open && $("pv-traffic") ? null : pvTraffic(s, 150);
  $("pv-body").innerHTML = `<div class="pv-grid">
    <div class="pv-figure card">${avatarHTML(d, "body", 300)}<div class="sub" style="text-align:center">${avatarURL(d, "body", 300) ? "model from your disc, dressed from the appearance data" : "sketch from the character's appearance data"}</div></div>
    <div class="pv-meta">
      <div class="card"><h2>Who</h2>${kv([
        ["Session", "s" + d.session_id], ["Address", d.addr ? `<span class="mono">${esc(d.addr)}</span>` : ""], ["Connected for", esc(d.connected)],
        ["Guild card", d.guild_card || ""], ["Stage", esc(d.stage)], ["Bot", d.bot ? "yes (mock client)" : ""]])}</div>
      <div class="card"><h2>Character</h2>${kv([
        ["Class", esc(d.class)], ["Level", d.level], ["EXP", d.exp], ["Meseta", d.meseta], ["Current HP", d.current_hp ?? "not reported yet"], ["Stats", stats]])}</div>
      <div class="card"><h2>Look</h2>${d.look ? kv([
        ["Costume", L.costume], ["Skin", L.skin], ["Face", L.face], ["Head", L.head], ["Hair style", L.hair],
        ["Hair colour", `<i class="sw" style="background:rgb(${rgb.join(",")})"></i><span class="mono">${rgb.join(", ")}</span>`],
        ["Height", pct(L.proportion_y)], ["Build", pct(L.proportion_x)],
        ["Name colour", nameColor ? `<i class="sw" style="background:${nameColor}"></i><span class="mono">${nameColor}</span>` : ""],
        ["Class flags", `<span class="mono">0x${(L.class_flags >>> 0).toString(16).padStart(8, "0")}</span>`]]) : `<div class="sub">no character data yet</div>`}</div>
      <div class="card"><h2>Where</h2>${kv([
        ["Ship / block", d.ship >= 0 ? `${d.ship + 1} / ${d.block}` : ""],
        ["Room", d.room_label ? `${esc(d.room_label)}${d.room_id ? ` <a class="roomlink" onclick="closePlayer();openMatch(${d.room_id})">match view</a>` : ""}` : ""],
        ["Slot", d.room_label ? d.client_id : ""], ["With", (d.room_members || []).filter(n => n !== d.name).map(esc).join(", ")],
        ["Floor", esc(d.floor)], ["Position", d.position ? `<span class="mono">${d.position.map(p => p.toFixed(1)).join(", ")}</span>` : ""]])}</div>
      <div class="card"><h2>Combat</h2>${kv([["Damage dealt", d.combat.damage_dealt], ["Hits", d.combat.hits], ["Kills", d.combat.kills],
        ["Damage taken", d.combat.damage_taken], ["Times hit", d.combat.times_hit], ["Deaths", d.combat.deaths]])}
        ${ev ? `<table><tr><th>Time</th><th>Event</th><th>Floor</th><th class="num">Amount</th><th>Details</th></tr>${ev}</table>` : ""}</div>
      <div class="card"><h2>Inventory <span class="sub">(${(d.inventory || []).length} items${(d.inventory || []).some(i => i.name) ? "; names and pictures from your disc" : "; start the server with -disc for names"})</span></h2>
        ${inv ? `<table><tr><th class="num">Slot</th><th></th><th>Item</th><th>Item code</th><th>ID</th></tr>${inv}</table>` : `<div class="sub">empty</div>`}
        ${d.guild_card ? `<div class="sub"><a class="roomlink" onclick="closePlayer();openStats(${d.guild_card})">lifetime stats and log</a></div>` : ""}</div>
      <div class="card"><h2>Picked up <span class="sub">this connection (6x59), with where each item came from</span></h2>
        ${(d.picked_up || []).length ? `<table><tr><th>Time</th><th></th><th>Item</th><th>From</th><th>Floor</th></tr>${d.picked_up.slice().reverse().map(p => `<tr><td>${tm(p.time)}</td><td>${itemIcon(p.item)}</td>
          <td><b>${esc(p.item.kind === "Meseta" ? p.amount + " Meseta" : p.item.name)}</b> ${esc(p.item.detail || "")}</td><td>${esc(p.source)}</td><td>${esc(p.floor)}</td></tr>`).join("")}</table>` : `<div class="sub">nothing yet</div>`}</div>
    </div>
    <div class="pv-traffic card"><h2>Live traffic <span class="sub">to, from and relayed for this player · click a packet for its hex</span></h2>
      <div id="pv-traffic"></div></div>
  </div>`.replace('<div id="pv-traffic"></div>', `<div id="pv-traffic">${traffic ? pvTrafficList(traffic) : PV.frozen}</div>`);
}

function pvTrafficList(rows) {
  const html = rows.map(r => `<div class="nt-row${String(r.seq) === PV.open ? " open" : ""}" data-seq="${r.seq}" onclick="pvToggle(${r.seq}, event)">
      <span class="t">${tm(r.time)}</span>${dirBadge(r)}<span class="mono cmd">${hex2(r.command)}</span>
      <span class="nm">${esc(r.name)}</span><span class="who">${esc(r.from ? (r.from_name || "s" + r.from) + " → " + (r.player || "") : "")}</span>
      <div class="sum">${esc(r.summary)}</div></div>
      ${String(r.seq) === PV.open ? renderPacketDetail(r, {stack: true, link: true, cols: 16}) : ""}`).join("")
    || `<div class="empty">No packets yet. The stream only carries packets while this tab is open.</div>`;
  PV.frozen = html;
  return html;
}

function pvToggle(seq, e) {
  if (e && e.target.closest(".pd")) return;
  PV.open = PV.open === String(seq) ? "" : String(seq);
  $("pv-traffic").innerHTML = pvTrafficList(pvTraffic(PV.session, 150));
}

document.addEventListener("keydown", e => { if (e.key === "Escape" && !$("player").hidden) closePlayer(); });
(() => {
  const svg = $("net-svg");
  svg.addEventListener("mousemove", pvHover);
  svg.addEventListener("mouseleave", pvHoverEnd);
  svg.addEventListener("click", e => {
    const g = e.target.closest("[data-id^='c']");
    if (g) openPlayer(+g.dataset.id.slice(1));
  });
})();
