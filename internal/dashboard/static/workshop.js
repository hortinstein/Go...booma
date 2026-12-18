"use strict";
// Item workshop (Items page): pick an item from the catalogue, give it rolls
// (grind, special, attributes, slots, DEF/EVP, unit modifier, stack,
// technique level, wrapping), see its bytes, then save it to the item library
// for bots to drop ("@id" in answers and scripts) or drop it right away from
// a running bot. Server side: POST /api/items/build (gamedata.Build) and
// /api/items/library (bots.Library), see dashboard/bots.go.

const WS = {code: null, spec: null, label: "", note: "", id: "", savedHex: "", built: null, err: "", timer: 0, lib: [], bots: [], libErr: ""};
const WS_ATTRS = ["none", "Native", "A.Beast", "Machine", "Dark", "Hit"];
const WS_UNIT = [[-2, "−− (−2)"], [-1, "− (−1)"], [0, "none"], [1, "+ (+1)"], [2, "++ (+2)"]];

const wsPickable = i => i.name && i.kind !== "Mag" && i.name !== "????" && (!i.code.startsWith("0302") || i.code === "030200");
const wsItem = code => (GD.items && GD.items.items || []).find(i => i.code === code);
const wsKind = code => code === "0302" ? "Disk" : code.startsWith("00") ? "Weapon" : code.startsWith("0101") ? "Armor" : code.startsWith("0102") ? "Shield" : code.startsWith("0103") ? "Unit" : "Tool";

// wsOpen starts a new item from catalogue code (the Items grid calls it).
async function wsOpen(code, keep) {
  await loadItems();
  const it = wsItem(code);
  if (!it || !wsPickable(it)) { wsRender(`${it ? esc(it.name) + ": m" : "M"}ags are made in the <a class="roomlink" href="?tab=mags">Mags tab</a>, with their stats, photon blasts and colour.`); return; }
  if (code === "030200") code = "0302";
  WS.code = code;
  if (!keep) { WS.spec = {code, level: code === "0302" ? 1 : 0, count: wsKind(code) === "Tool" ? 1 : 0, attrs: [{type: 0, amount: 0}, {type: 0, amount: 0}, {type: 0, amount: 0}]}; WS.id = ""; WS.label = ""; WS.note = ""; WS.savedHex = ""; }
  wsRender();
  wsPreview();
  $("ws-card").scrollIntoView({behavior: "smooth", block: "nearest"});
}

function wsEdit(id) {
  const it = WS.lib.find(x => x.id === id);
  if (!it) return;
  if (it.spec.code.startsWith("02")) { mgEdit(it); return; } // mags have their own maker
  WS.spec = JSON.parse(JSON.stringify(it.spec));
  WS.spec.attrs = WS.spec.attrs || [];
  while (WS.spec.attrs.length < 3) WS.spec.attrs.push({type: 0, amount: 0});
  WS.id = it.id; WS.label = it.label; WS.note = it.note || ""; WS.savedHex = it.hex;
  wsOpen(it.spec.code === "0302" ? "030200" : it.spec.code.padEnd(6, "0"), true);
}

const wsNum = (key, label, min, max, title) => `<div><label${title ? ` title="${esc(title)}"` : ""}>${label}</label><input type="number" data-w="${key}" min="${min}" max="${max}" value="${WS.spec[key] || 0}"></div>`;
const wsSel = (key, label, opts) => `<div><label>${label}</label><select data-w="${key}">${opts.map(([v, n]) => `<option value="${v}"${+v === +(WS.spec[key] || 0) ? " selected" : ""}>${esc(n)}</option>`).join("")}</select></div>`;
const wsChk = (key, label, title) => `<label class="ws-chk" title="${esc(title || "")}"><input type="checkbox" data-w="${key}" ${WS.spec[key] ? "checked" : ""}> ${label}</label>`;

function wsForm() {
  const kind = wsKind(WS.code), it = wsItem(WS.code === "0302" ? "030200" : WS.code) || {}, st = it.stats || {};
  const cat = GD.items || {};
  switch (kind) {
    case "Weapon": {
      const specials = (cat.specials && cat.specials.length ? cat.specials : [""]).map((n, i) => [i, i ? n : "none"]);
      return `<div class="row">${wsNum("grind", `Grind${st.max_grind ? ` (max +${st.max_grind})` : ""}`, 0, st.max_grind || 100, "byte 3; grinders add +1 to +3 up to the weapon's maximum")}${wsSel("special", "Special", specials)}</div>
        <label>Attributes <span class="sub">percent extra damage (Hit: accuracy) against that kind of enemy, −100 to 100. A third one takes the bytes a bot writes its tag in.</span></label>
        ${WS.spec.attrs.map((a, k) => `<div class="row ws-attr"><div><select data-a="${k}" data-k="type">${WS_ATTRS.map((n, i) => `<option value="${i}"${i === a.type ? " selected" : ""}>${n}</option>`).join("")}</select></div>
          <div><input type="number" data-a="${k}" data-k="amount" min="-100" max="100" value="${a.amount || 0}" ${a.type ? "" : "disabled"}></div><div class="sub">${k === 2 ? "bytes 10–11" : `bytes ${6 + 2 * k}–${7 + 2 * k}`}</div></div>`).join("")}
        <div>${wsChk("unidentified", "Unidentified", "shows as ???? until the Tekker reveals it")} ${wsChk("wrapped", "Wrapped as a present")}</div>`;
    }
    case "Armor":
    case "Shield": {
      const r = (k, n) => st[k] ? ` (drops: 0–${st[k]})` : "";
      return `<div class="row">${kind === "Armor" ? wsSel("slots", "Unit slots", [0, 1, 2, 3, 4].map(n => [n, String(n)])) : ""}
        ${wsNum("def", "DEF bonus" + r("dfp_range"), 0, 255, "added to the base DFP")}${wsNum("evp", "EVP bonus" + r("evp_range"), 0, 255, "added to the base EVP")}</div>
        <div>${wsChk("wrapped", "Wrapped as a present")}</div>`;
    }
    case "Unit":
      return `<div class="row">${wsSel("modifier", "Modifier", WS_UNIT)}</div><div>${wsChk("wrapped", "Wrapped as a present")}</div>`;
    case "Disk": {
      const techs = (cat.techniques && cat.techniques.length ? cat.techniques : Array.from({length: 19}, (_, i) => `#${i}`)).map((n, i) => [i, n]);
      return `<div class="row">${wsSel("tech", "Technique", techs)}${wsNum("level", "Level", 1, 30)}</div><div>${wsChk("wrapped", "Wrapped as a present")}</div>`;
    }
    default:
      return `<div class="row">${wsNum("count", "How many (stack)", 1, 10)}</div><div>${wsChk("wrapped", "Wrapped as a present", "only a single item (x1) can be wrapped")}</div>`;
  }
}

function wsRender(msg) {
  const card = $("ws-card");
  if (!WS.code) {
    card.innerHTML = `<h2>Item workshop <span class="sub">make items for bots to drop</span></h2>
      <div class="empty">${msg || "Click any item in the catalogue below to make one with your own grind, special, attributes, slots or bonuses, or edit a saved item."}</div>`;
    return;
  }
  const it = wsItem(WS.code === "0302" ? "030200" : WS.code) || {name: WS.code, kind: wsKind(WS.code)};
  const running = WS.bots.filter(b => b.running);
  const players = (SNAP && SNAP.players || []).filter(p => !p.npc && p.level).map(p => p.name);
  card.innerHTML = `<h2>Item workshop <span class="sub">${WS.id ? `editing <span class="mono">@${esc(WS.id)}</span>` : `new item from ${esc(it.name)}`}</span>
      <button class="btn small sec2" style="float:right" onclick="WS.code = null; wsRender()">Close</button></h2>
    <div class="ws-grid">
      <div>
        <div class="ws-base">${itemIcon(it)} <div><b>${esc(it.name)}</b><div class="sub">${esc(it.kind)} · <span class="mono">${esc(WS.code)}</span></div>${it.desc ? `<div class="ws-desc">${esc(it.desc.replace(/\s*\n\s*/g, " "))}</div>` : ""}</div></div>
        <div id="ws-form">${wsForm()}</div>
      </div>
      <div id="ws-prev"></div>
    </div>
    <div class="bt-sub"><h3>Save for bots</h3>
      <div class="row"><div><label>Name bots use for it in chat ({item})</label><input id="ws-label" maxlength="40" value="${esc(WS.label)}" placeholder="e.g. Gifty's Lucky Saber"></div>
        <div><label>Note (only you see it)</label><input id="ws-note" value="${esc(WS.note)}"></div></div>
      <button class="btn" onclick="wsSave(false)">${WS.id ? "Save changes" : "Save to item library"}</button>
      ${WS.id ? `<button class="btn sec2" onclick="wsSave(true)">Save as a new item</button>` : ""}
      <span class="msg" id="ws-msg"></span>
      <p class="sub">A saved item is <span class="mono">@its-name</span>: put that in a bot's chat answer, in a script line (<span class="mono">drop @its-name for nearest</span>) or pick it in the Bots tab. Changing it here changes what every bot drops.</p></div>
    <div class="bt-sub"><h3>Drop it now</h3>
      ${running.length ? `<div class="bt-row"><span class="sub">from</span><select id="ws-bot">${running.map(b => `<option value="${esc(b.id)}">${esc(b.name)}</option>`).join("")}</select>
        <span class="sub">for</span><select id="ws-target">${["nearest", "everyone", ...players].map(p => `<option>${esc(p)}</option>`).join("")}</select>
        <button class="btn small" onclick="wsDrop()">Drop</button><span class="msg" id="ws-dmsg"></span></div>`
        : `<div class="sub">No bot is running. Start one in the <a href="?tab=bots" class="roomlink">Bots tab</a> to drop this straight away.</div>`}</div>`;
  card.querySelectorAll("[data-w]").forEach(el => el.addEventListener("input", () => {
    WS.spec[el.dataset.w] = el.type === "checkbox" ? el.checked : +el.value;
    wsPreviewSoon();
  }));
  card.querySelectorAll("[data-a]").forEach(el => el.addEventListener("input", () => {
    const a = WS.spec.attrs[+el.dataset.a];
    a[el.dataset.k] = +el.value;
    if (el.dataset.k === "type") {
      if (!a.type) a.amount = 0; else if (!a.amount) a.amount = 10;
      wsRender(); // the amount box enables with a type
    }
    wsPreviewSoon();
  }));
  $("ws-label").addEventListener("input", e => { WS.label = e.target.value; });
  $("ws-note").addEventListener("input", e => { WS.note = e.target.value; });
  wsShowPreview();
}

function wsPreviewSoon() { clearTimeout(WS.timer); WS.timer = setTimeout(wsPreview, 150); }

// wsClean drops the fields that don't apply, so the server only sees rolls
// for this kind of item.
function wsClean() {
  const s = WS.spec, kind = wsKind(WS.code), out = {code: WS.code};
  const put = (...keys) => keys.forEach(k => { if (s[k]) out[k] = s[k]; });
  if (kind === "Weapon") { put("grind", "special", "unidentified", "wrapped"); out.attrs = s.attrs.filter(a => a.type).map(a => ({type: a.type, amount: a.amount})); while (out.attrs.length < 3) out.attrs.push({type: 0, amount: 0}); }
  if (kind === "Armor") put("slots", "def", "evp", "wrapped");
  if (kind === "Shield") put("def", "evp", "wrapped");
  if (kind === "Unit") put("modifier", "wrapped");
  if (kind === "Tool") put("count", "wrapped");
  if (kind === "Disk") { put("tech", "wrapped"); out.level = s.level || 1; }
  return out;
}

async function wsPreview() {
  if (!WS.code) return;
  try {
    const r = await fetch("/api/items/build", {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(wsClean())});
    const j = await r.json();
    if (!r.ok) { WS.err = j.error || r.statusText; WS.built = null; } else { WS.err = ""; WS.built = j; }
  } catch (e) { WS.err = e.message; WS.built = null; }
  wsShowPreview();
}

function wsShowPreview() {
  const box = $("ws-prev");
  if (!box) return;
  if (WS.err) { box.innerHTML = `<div class="ws-err">${esc(WS.err)}</div>`; return; }
  const j = WS.built;
  if (!j) { box.innerHTML = `<div class="empty">…</div>`; return; }
  const b = j.built, bd = j.breakdown, it = b.item;
  const kind = it.kind;
  const tagLine = kind !== "Weapon" ? `<span class="sub">Only weapons carry a bot's tag (armor, tools and data2 have no byte that survives).</span>`
    : j.taggable ? `<span class="ws-ok">✓ A bot writes its tag into byte 11 when it drops this.</span>` : `<span class="ws-warn">This weapon uses bytes 10–11, so a bot can't tag it.</span>`;
  const owner = new Array(12).fill(null);
  bd.fields.forEach(f => { for (let i = f.o; i < f.o + f.l && i < 12; i++) owner[i] = f; });
  const bytes = b.hex.match(/../g).map((x, i) => {
    const f = owner[i] || {p: "unused", n: "unused"};
    return `<div class="dr-b${i && owner[i - 1] === f ? "" : " first"}" style="--c:${DR_PARTS[f.p].c}" title="byte ${i}: ${esc(f.n)} = ${esc(f.v || "0")}"><span class="dr-bx">${x}</span><span class="dr-bi">${i}</span></div>`;
  }).join("");
  const changed = WS.id && WS.savedHex && WS.savedHex !== b.hex;
  box.innerHTML = `
    <div class="ws-name">${itemIcon(it)} <div><b>${esc(it.name)}</b> ${esc(it.detail || "")}<div class="sub">what players see in their inventory</div></div></div>
    <div class="ws-bytes">${bytes}</div>
    <div class="sub mono" style="margin:4px 0">data1 ${esc(b.hex.match(/..../g).join(" "))}${changed ? ` · <span class="ws-warn">not saved yet</span>` : ""}</div>
    <div>${tagLine}</div>
    ${(b.warnings || []).length ? `<ul class="ws-warns">${b.warnings.map(w => `<li>${esc(w)}</li>`).join("")}</ul>` : ""}
    <table class="dr-fields">${bd.fields.filter(f => f.o < 12 && f.p !== "unused").map(f => `<tr><td><i class="dr-dot" style="background:${DR_PARTS[f.p].c}"></i>${f.l > 1 ? `${f.o}–${f.o + f.l - 1}` : f.o}</td><td>${esc(f.n)}</td><td><b>${esc(f.v)}</b></td></tr>`).join("")}</table>`;
}

async function wsSave(asNew) {
  const msg = $("ws-msg");
  try {
    const r = await fetch("/api/items/library", {method: "POST", headers: {"Content-Type": "application/json"},
      body: JSON.stringify({id: asNew ? "" : WS.id, label: WS.label, note: WS.note, spec: wsClean()})});
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || r.statusText);
    WS.id = j.id; WS.savedHex = j.hex; WS.label = j.label;
    await wsLibrary();
    wsRender();
    $("ws-msg").className = "msg ok"; $("ws-msg").textContent = `saved as @${j.id}`;
  } catch (e) { msg.className = "msg err"; msg.textContent = e.message; }
}

async function wsDelete(id) {
  if (!confirm(`Delete @${id} from the item library?`)) return;
  const r = await fetch(`/api/items/library/${encodeURIComponent(id)}`, {method: "DELETE"});
  const j = await r.json().catch(() => ({}));
  if (!r.ok) { alert(j.error || r.statusText); return; }
  if (WS.id === id) { WS.id = ""; WS.savedHex = ""; }
  await wsLibrary();
  if (WS.code) wsRender();
}

// wsDrop drops what's in the workshop from a running bot: the saved item if
// it's unchanged, else these exact bytes.
async function wsDrop() {
  const msg = $("ws-dmsg"), b = WS.built && WS.built.built;
  if (!b) { msg.className = "msg err"; msg.textContent = WS.err || "nothing to drop"; return; }
  const item = WS.id && WS.savedHex === b.hex ? "@" + WS.id : b.hex;
  try {
    const r = await fetch(`/api/bots/${encodeURIComponent($("ws-bot").value)}/drop`, {method: "POST", headers: {"Content-Type": "application/json"},
      body: JSON.stringify({item, target: $("ws-target").value})});
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || r.statusText);
    msg.className = "msg ok"; msg.textContent = `dropping ${j.item}`;
  } catch (e) { msg.className = "msg err"; msg.textContent = e.message; }
}

async function wsLibrary() {
  try {
    const [lib, bots] = await Promise.all([fetch("/api/items/library").then(r => r.json()), fetch("/api/bots").then(r => r.json())]);
    WS.libErr = lib.error || ""; WS.lib = lib.items || []; WS.bots = bots.bots || [];
  } catch (e) { WS.libErr = e.message; }
  const box = $("ws-lib");
  box.innerHTML = `<h2>Item library <span class="sub">items bots can drop as <span class="mono">@name</span></span></h2>` + (WS.libErr ? `<div class="empty">${esc(WS.libErr)}</div>`
    : !WS.lib.length ? `<div class="empty">Nothing saved yet. Make an item in the workshop and save it.</div>`
    : `<table><tr><th></th><th>Name</th><th>In game</th><th>Use as</th><th>Dropped by</th><th></th></tr>${WS.lib.map(it => `
      <tr class="${it.id === WS.id ? "ws-cur" : ""}"><td>${itemIcon(it.item)}</td><td><b>${esc(it.label)}</b>${it.note ? `<div class="sub">${esc(it.note)}</div>` : ""}</td>
        <td>${esc(it.item.name)} <span class="sub">${esc(it.item.detail || "")}</span></td>
        <td><span class="mono">@${esc(it.id)}</span></td><td>${it.used_by && it.used_by.length ? it.used_by.map(esc).join(", ") : `<span class="sub">no bot yet</span>`}</td>
        <td style="white-space:nowrap"><button class="btn small sec2" onclick="wsEdit('${esc(it.id)}')">Edit</button>
          <button class="btn small sec2" onclick="wsDelete('${esc(it.id)}')" ${it.used_by && it.used_by.length ? `title="a bot drops it: change that bot first"` : ""}>Delete</button></td></tr>`).join("")}</table>`);
}

document.addEventListener("tabchange", e => {
  if (e.detail === "items") { wsRender(); wsLibrary(); }
});
