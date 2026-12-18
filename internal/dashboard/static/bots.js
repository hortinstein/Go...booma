"use strict";
// Bots tab: name bots and spin them up, pick one from the list to see it
// (its render, where it is, who's with it), drive it, configure it (looks,
// script, chat answers) or kill it (GET/POST /api/bots, see dashboard/bots.go).
// Items come from the disc's item catalogue (/api/items) through a picker.

// ?tab=bots&bot=<id> opens with that bot selected.
const BT = {timer: 0, view: null, sel: new URLSearchParams(location.search).get("bot"), edit: null, dirty: false, meta: null,
  shown: null, pickFor: null, lookTimer: 0, lib: []};

async function btApi(path, method = "GET", body) {
  const r = await fetch(path, {method, headers: {"Content-Type": "application/json"}, body: body ? JSON.stringify(body) : undefined});
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || r.statusText);
  return j;
}

async function btRefresh() {
  try { BT.view = await btApi("/api/bots"); }
  catch (e) { $("bt-list").innerHTML = `<div class="empty">${esc(e.message)}</div>`; return; }
  if (!BT.meta) {
    BT.meta = await btApi("/api/bots/example");
    $("bt-spin-class").innerHTML = btOpts(BT.meta.classes, BT.meta.bot.class);
  }
  loadItems().catch(() => {});
  fetch("/api/items/library").then(r => r.json()).then(j => { BT.lib = j.items || []; }).catch(() => {});
  btRender();
}

const btCur = () => (BT.view && BT.view.bots || []).find(b => b.id === BT.sel);
const btOpts = (names, sel) => names.map((n, i) => `<option value="${i}"${i === sel ? " selected" : ""}>${esc(n)}</option>`).join("");

// ---------- looks ----------

// btLookURL renders a definition's look (works whether or not it's running).
function btLookURL(d, kind, size) {
  const l = d.look || {}, rgb = l.hair_rgb || [0, 0, 0];
  const q = new URLSearchParams({class: d.class, section: d.section_id, costume: l.costume || 0, skin: l.skin || 0, face: l.face || 0,
    head: l.head || 0, hair: l.hair || 0, r: rgb[0], g: rgb[1], b: rgb[2], kind, size});
  return `/api/avatar/preview?${q}`;
}
// Without extracted disc models the renders 404; show the class instead.
function btNoModel(img) {
  const d = document.createElement("div");
  d.className = img.className + " bt-noface";
  d.style.width = img.width + "px"; d.style.height = img.height + "px";
  d.title = "no character models: start the server with your disc to see renders";
  d.textContent = img.alt || "?";
  img.replaceWith(d);
}
function btImg(d, kind, size, cls) {
  const w = kind === "face" ? size : size / 2;
  return `<img class="${cls}" src="${btLookURL(d, kind, size * 2)}" width="${w}" height="${size}" alt="${esc((BT.meta.classes[d.class] || "?").slice(0, 2))}" onerror="btNoModel(this)">`;
}

function btRandomLook(cls) {
  const m = BT.meta.look_limits[cls] || {}, r = n => n ? Math.floor(Math.random() * n) : 0, c = () => 40 + r(216);
  return {name_color: 0xFFFFFFFF, costume: r(m.costumes), skin: r(m.skins), face: r(m.faces), head: r(m.heads), hair: r(m.hairs),
    hair_rgb: [c(), c(), c()], proportion_x: Math.round(Math.random() * 100) / 100, proportion_y: Math.round(Math.random() * 100) / 100};
}

const btHex2 = n => n.toString(16).padStart(2, "0");
const btRgbHex = a => "#" + a.map(v => btHex2(Math.min(255, v || 0))).join("");
const btHexRgb = h => [1, 3, 5].map(i => parseInt(h.substr(i, 2), 16));

// btLookForm draws the appearance controls for e's class, with a live render.
function btLookForm(e) {
  const m = BT.meta.look_limits[e.class] || {};
  e.look = e.look || btRandomLook(e.class);
  const l = e.look;
  const pick = (key, label, n) => n ? `<div><label>${label}</label><select data-l="${key}">${
    Array.from({length: n}, (_, i) => `<option value="${i}"${i === (l[key] || 0) % n ? " selected" : ""}>${i + 1}</option>`).join("")}</select></div>` : "";
  const nc = l.name_color >>> 0 || 0xFFFFFFFF;
  $("be-look").innerHTML = `
    <div class="grow">
      <div class="row">${pick("costume", "Costume", m.costumes)}${pick("skin", m.heads ? "Body colour" : "Skin", m.skins)}${pick("face", "Face", m.faces)}
        ${pick("head", "Head", m.heads)}${pick("hair", "Hair", m.hairs)}</div>
      <div class="row">
        ${m.hairs ? `<div><label>Hair colour</label><input type="color" data-l="hair_rgb" value="${btRgbHex(l.hair_rgb || [0, 0, 0])}"></div>` : ""}
        <div><label title="the name over its head; v1/v2 check a checksum the server writes">Name colour</label><input type="color" data-l="name_color" value="#${(nc & 0xFFFFFF).toString(16).padStart(6, "0")}"></div>
        <div><label>Build <span class="sub" id="be-px">${Math.round((l.proportion_x || 0) * 100)}</span></label><input type="range" min="0" max="100" data-l="proportion_x" value="${Math.round((l.proportion_x || 0) * 100)}"></div>
        <div><label>Height <span class="sub" id="be-py">${Math.round((l.proportion_y || 0) * 100)}</span></label><input type="range" min="0" max="100" data-l="proportion_y" value="${Math.round((l.proportion_y || 0) * 100)}"></div>
      </div>
      <button class="btn small sec2" onclick="btShuffle()">Random look</button>
      <span class="sub">Build and height don't show in the render; the game uses them.</span>
    </div>
    <div class="bt-prev" id="be-prev">${btImg(e, "face", 120, "")}${btImg(e, "body", 160, "")}</div>`;
  $("be-look").querySelectorAll("[data-l]").forEach(el => el.addEventListener("input", () => {
    BT.dirty = true; btReadLook();
    $("be-px").textContent = Math.round(BT.edit.look.proportion_x * 100); $("be-py").textContent = Math.round(BT.edit.look.proportion_y * 100);
    clearTimeout(BT.lookTimer); BT.lookTimer = setTimeout(btLookPreview, 200);
  }));
}
function btReadLook() {
  const l = BT.edit.look;
  $("be-look").querySelectorAll("[data-l]").forEach(el => {
    const k = el.dataset.l;
    if (k === "hair_rgb") l.hair_rgb = btHexRgb(el.value);
    else if (k === "name_color") l.name_color = (0xFF000000 | parseInt(el.value.slice(1), 16)) >>> 0;
    else if (k.startsWith("proportion")) l[k] = +el.value / 100;
    else l[k] = +el.value;
  });
}
function btLookPreview() { if (BT.edit) $("be-prev").innerHTML = btImg(BT.edit, "face", 120, "") + btImg(BT.edit, "body", 160, ""); }
function btShuffle() { const e = btRead(); e.look = btRandomLook(e.class); BT.dirty = true; btLookForm(e); }

// ---------- list ----------

function btRender() {
  const v = BT.view, list = v.bots || [];
  $("bt-list").innerHTML = list.length ? list.map(b => `
    <div class="bt-bot ${b.id === BT.sel ? "sel" : ""}" onclick="btSelect('${esc(b.id)}')">
      ${btImg(b, "face", 44, "bt-face")}
      <div class="grow"><b>${esc(b.name)}</b> ${sec(BT.meta.section_ids[b.section_id])}
        <div class="sub">${esc(BT.meta.classes[b.class])} Lv ${b.level} · tag ${b.tag || "off"}${b.autostart ? " · autostart" : ""}</div>
        <div class="sub">${b.running ? `<span class="bt-on">●</span> ${esc(b.room)}${b.room.startsWith("Game") ? " · " + esc(b.floor) : ""}${b.with ? ` · with ${b.with.length}` : ""}` : `<span class="bt-off">○ offline</span>`}</div></div>
      ${b.running ? `<button class="btn small sec2" onclick="event.stopPropagation(); btStartStop('${esc(b.id)}', 'stop')" title="take it out of the world">Kill</button>`
                  : `<button class="btn small" onclick="event.stopPropagation(); btStartStop('${esc(b.id)}', 'start')">Start</button>`}
    </div>`).join("") : `<div class="empty">No bots yet. Name one above and spin it up.</div>`;

  const cur = btCur();
  if (BT.sel && !cur && !BT.dirty) BT.sel = null;
  btView(cur);
  if (cur && !BT.dirty && (!BT.edit || BT.edit.id !== cur.id)) btEditor(cur);
  if (!cur && !BT.dirty) { $("bt-editor").hidden = true; BT.edit = null; }

  $("bt-act-who").textContent = cur ? cur.name : "all bots";
  const acts = (v.activity || []).filter(a => !cur || a.bot === cur.name).slice(-150).reverse();
  $("bt-activity").innerHTML = acts.length ? acts.map(a => `<div class="k-${esc(a.kind)}"><span class="sub">${tm(a.time)}</span> <b>${esc(a.bot)}</b> <span class="pill">${esc(a.kind)}</span> ${esc(a.text)}</div>`).join("")
    : `<div class="empty">nothing yet</div>`;
  $("bt-pending").innerHTML = table(v.pending, [
    {h: "For", f: p => esc(p.player)}, {h: "Item", f: p => esc(p.item)}, {h: "From", f: p => esc(p.bot_name)}, {h: "Queued", f: p => ago(p.queued)}]);
  $("bt-held").innerHTML = table(v.held, [
    {h: "Player", f: h => esc(h.player)}, {h: "Item", f: h => esc(h.item)}, {h: "Bot", f: h => esc(h.bot)},
    {h: "data1", f: h => `<span class="mono sub">${esc(h.data)}</span>`}]);
}

function btSelect(id) {
  if (BT.dirty && BT.sel !== id && !confirm("Discard your unsaved changes?")) return;
  BT.sel = id; BT.dirty = false; BT.edit = null;
  if (!new URLSearchParams(location.search).has("static")) history.replaceState(null, "", `?tab=bots&bot=${encodeURIComponent(id)}`);
  btRender();
}

function btNew() {
  if (BT.dirty && !confirm("Discard your unsaved changes?")) return;
  BT.sel = null; BT.dirty = true;
  const d = JSON.parse(JSON.stringify(BT.meta.bot));
  d.name = $("bt-spin-name").value.trim() || d.name;
  d.class = +$("bt-spin-class").value; d.look = btRandomLook(d.class);
  btEditor(d);
  btRender();
  $("bt-editor").scrollIntoView({behavior: "smooth", block: "start"});
}

// btSpin creates a bot from the example with the typed name and class and
// a random look, then starts it.
async function btSpin() {
  const msg = $("bt-spin-msg"), name = $("bt-spin-name").value.trim();
  if (!name) { msg.className = "msg err"; msg.textContent = "give it a name first"; return; }
  if (BT.dirty && !confirm("Discard your unsaved changes?")) return;
  const d = JSON.parse(JSON.stringify(BT.meta.bot));
  d.name = name; d.class = +$("bt-spin-class").value; d.section_id = Math.floor(Math.random() * 10); d.look = btRandomLook(d.class);
  try {
    const saved = await btApi("/api/bots", "POST", d);
    await btApi(`/api/bots/${encodeURIComponent(saved.id)}/start`, "POST");
    msg.className = "msg ok"; msg.textContent = `${saved.name} is in the lobby`;
    $("bt-spin-name").value = "";
    BT.sel = saved.id; BT.dirty = false; BT.edit = null;
  } catch (e) { msg.className = "msg err"; msg.textContent = e.message; }
  btRefresh();
}

async function btStartStop(id, what) {
  try { await btApi(`/api/bots/${encodeURIComponent(id)}/${what}`, "POST"); }
  catch (e) { alert(e.message); }
  btRefresh();
}

// ---------- the selected bot: see it, drive it, kill it ----------

function btView(b) {
  const box = $("bt-view");
  if (!b) {
    BT.shown = null;
    box.innerHTML = `<div class="empty">Pick a bot from the list to see it and drive it, or name one and spin it up.</div>`;
    return;
  }
  // Rebuild only when the bot, its look or its state changes, so the drive
  // inputs keep what's typed in them between refreshes.
  const key = JSON.stringify([b.id, b.name, b.class, b.section_id, b.look, b.running]);
  if (BT.shown !== key) {
    BT.shown = key;
    box.innerHTML = `
      <h2>${esc(b.name)} ${sec(BT.meta.section_ids[b.section_id])} <span class="pill" id="bv-state"></span></h2>
      <div class="bt-vw">
        ${btImg(b, "body", 260, "bt-body")}
        <div class="grow">
          <table class="bt-facts" id="bv-facts"></table>
          <div class="bt-acts">
            ${b.running ? `<button class="btn sec2" onclick="btStartStop('${esc(b.id)}', 'stop')" title="take it out of the world">Kill</button>
                           <button class="btn sec2" onclick="btRestart()">Restart</button>`
                        : `<button class="btn" onclick="btStartStop('${esc(b.id)}', 'start')">Spin up</button>`}
            <button class="btn sec2" onclick="$('bt-editor').scrollIntoView({behavior: 'smooth'})">Configure</button>
            <button class="btn sec2" onclick="btDelete('${esc(b.id)}')">Delete</button>
          </div>
        </div>
      </div>
      ${b.running ? `
      <div class="bt-sub"><h3>Say</h3>
        <div class="bt-row"><input id="bt-say" placeholder="Say something ($C6 colours work)" onkeydown="if (event.key === 'Enter') btAct('say')"><button class="btn small" onclick="btAct('say')">Say</button></div></div>
      <div class="bt-sub"><h3>Drop an item</h3>
        <div class="bt-row"><input id="bt-item" placeholder="Pick from the catalogue, or type: Saber +3, Monomate x5, 500 meseta" oninput="btItemShow(this)" onkeydown="if (event.key === 'Enter') btAct('drop')">
          <button class="btn small sec2" onclick="btPick('bt-item')" title="choose from your disc's item catalogue">Catalogue…</button></div>
        <div class="bt-row"><div class="bt-itemis grow" id="bt-item-is"></div><span class="sub">for</span><select id="bt-target"></select><button class="btn small" onclick="btAct('drop')">Drop</button></div></div>
      <div class="bt-sub"><h3>Move</h3>
        <div class="bt-row"><select id="bt-who"></select>
          <button class="btn small sec2" onclick="btAct('goto')" title="run over to them (same room)">Go to</button>
          <button class="btn small sec2" onclick="btAct('follow')" title="join the game they are in">Join their game</button>
          <button class="btn small sec2" onclick="btAct('home')" title="back to the bot's lobby">Home</button></div></div>
      <span class="msg" id="bt-cmsg"></span>` : `<p class="sub">Offline. Spin it up to put it in ship ${b.ship + 1}, block ${b.block}, lobby ${b.lobby}.</p>`}`;
  }
  $("bv-state").textContent = b.running ? "online" : "offline";
  $("bv-state").style.color = b.running ? "var(--ok)" : "var(--dim)";
  const ships = (CFG && CFG.ships) || [];
  const rows = [
    ["Class", `${esc(BT.meta.classes[b.class])} · Lv ${b.level} · ${esc(BT.meta.section_ids[b.section_id])}`],
    ["Home", `${esc(ships[b.ship] ? ships[b.ship].name : "Ship " + (b.ship + 1))} · block ${b.block} · lobby ${b.lobby}${b.autostart ? " · starts with the server" : ""}`],
    ["Weapon tag", b.tag ? `${b.tag} <span class="sub">(byte 11 of every weapon it drops)</span>` : "off"],
  ];
  if (b.running) {
    rows.push(["Where", `${esc(b.room)}${b.room.startsWith("Game") ? " · " + esc(b.floor) : ""} <span class="sub mono">(${Math.round(b.position[0])}, ${Math.round(b.position[1])})</span>`]);
    rows.push(["With", b.with ? b.with.map(esc).join(", ") : `<span class="sub">nobody</span>`]);
    rows.push(["Script", b.line ? `running line ${b.line}` : `<span class="sub">idle</span>`]);
    if (b.since) rows.push(["Up", `${dur((Date.now() - new Date(b.since)) / 1000)} <span class="sub">· session ${b.session}</span>`]);
  }
  $("bv-facts").innerHTML = rows.map(([k, v]) => `<tr><td>${k}</td><td>${v}</td></tr>`).join("");
  if (b.running) {
    const players = (SNAP && SNAP.players || []).filter(p => !p.npc && p.level).map(p => p.name);
    const keep = (id, opts) => { const el = $(id), was = el.value; el.innerHTML = opts.map(o => `<option>${esc(o)}</option>`).join(""); if (opts.includes(was)) el.value = was; };
    keep("bt-target", ["nearest", "everyone", ...players].map(String));
    keep("bt-who", ["nearest", ...players]);
  }
}

async function btRestart() {
  // Saving unchanged restarts a running bot (and re-reads its definition).
  try { await btApi("/api/bots", "POST", btCur()); } catch (e) { alert(e.message); }
  BT.shown = null; btRefresh();
}

// btAct runs a drive action for the selected bot.
async function btAct(action) {
  const body = {};
  if (action === "say") body.text = $("bt-say").value;
  if (action === "drop") { body.item = $("bt-item").value; body.target = $("bt-target").value; }
  if (action === "goto" || action === "follow") body.target = $("bt-who").value;
  const msg = $("bt-cmsg");
  try {
    const r = await btApi(`/api/bots/${encodeURIComponent(BT.sel)}/${action}`, "POST", body);
    msg.className = "msg ok"; msg.textContent = action === "drop" ? `dropping ${r.item}` : "ok";
    if (action === "say") $("bt-say").value = "";
  } catch (e) { msg.className = "msg err"; msg.textContent = e.message; }
  setTimeout(btRefresh, 300);
}

// ---------- configure ----------

function btEditor(b) {
  BT.edit = JSON.parse(JSON.stringify(b));
  const ships = (CFG && CFG.ships) || [];
  const e = BT.edit;
  const ed = $("bt-editor");
  ed.hidden = false;
  ed.innerHTML = `
    <h2>${e.id ? "Configure " + esc(e.name) : "New bot"}</h2>
    <div class="row">
      <div><label>Name (up to 12)</label><input id="be-name" maxlength="12" value="${esc(e.name)}"></div>
      <div><label>Class</label><select id="be-class">${btOpts(BT.meta.classes, e.class)}</select></div>
      <div><label>Section ID</label><select id="be-sec">${btOpts(BT.meta.section_ids, e.section_id)}</select></div>
      <div><label>Level</label><input id="be-level" type="number" min="1" max="200" value="${e.level}"></div>
    </div>
    <div class="bt-sub"><h3>Looks</h3><div class="bt-look" id="be-look"></div></div>
    <div class="bt-sub"><h3>Where it lives</h3>
    <div class="row">
      <div><label>Ship</label><select id="be-ship">${btOpts(ships.map(s => s.name), e.ship)}</select></div>
      <div><label>Block</label><input id="be-block" type="number" min="1" value="${e.block}"></div>
      <div><label>Lobby</label><input id="be-lobby" type="number" min="1" max="15" value="${e.lobby}"></div>
      <div><label title="written into byte 11 of every weapon it drops">Weapon tag (1-255, 0 off)</label><input id="be-tag" type="number" min="0" max="255" value="${e.tag}"></div>
    </div>
    <label><input type="checkbox" id="be-auto" ${e.autostart ? "checked" : ""}> Start when the server starts</label></div>
    <div class="bt-sub"><h3>Behaviour</h3>
    <label>Greeting, said when a player enters the bot's room ({name} = them; empty: none)</label>
    <input id="be-greet" value="${esc(e.greeting)}">
    <label>Script: runs top to bottom, then again. <span class="mono">${esc(BT.view.help)}</span></label>
    <textarea id="be-script" class="bt-script" spellcheck="false">${esc(e.script)}</textarea>
    <div class="bt-row"><input id="be-sitem" placeholder="item for a script drop line" oninput="btItemShow(this)"><button class="btn small sec2" onclick="btPick('be-sitem')" title="pick from the item catalogue">Pick…</button>
      <button class="btn small sec2" onclick="btScriptDrop()" title="append 'drop <item>' to the script">+ drop line</button></div>
    <div class="bt-itemis" id="be-sitem-is"></div></div>
    <div class="bt-sub"><h3>Chat answers</h3>
    <label>The first rule whose words appear in a line answers it. Words separated by |, * = any line. Reply may use {name}, {bot}, {item}.</label>
    <table class="bt-rules"><tr><th>When they say</th><th>Reply</th><th>Drop for them</th><th title="seconds before the same player can trigger it again">Cooldown s</th><th></th></tr>
      ${(e.rules || []).map((r, i) => `<tr>
        <td><input data-r="${i}" data-k="match" value="${esc(r.match)}"></td>
        <td><input data-r="${i}" data-k="reply" value="${esc(r.reply)}"></td>
        <td><div class="bt-row" style="margin:0"><input id="be-drop${i}" data-r="${i}" data-k="drop" value="${esc(r.drop)}" placeholder="(nothing)" oninput="btItemShow(this)">
          <button class="btn small sec2 pick" onclick="btPick('be-drop${i}')" title="pick from the item catalogue">Pick…</button></div>
          <div class="bt-itemis" id="be-drop${i}-is"></div></td>
        <td style="width:80px"><input data-r="${i}" data-k="cooldown" type="number" min="0" value="${r.cooldown || 0}"></td>
        <td><button class="btn small sec2" onclick="btRule(${i})" title="remove">✕</button></td></tr>`).join("")}
    </table>
    <button class="btn small sec2" style="margin-top:6px" onclick="btRule(-1)">+ Add answer</button></div>
    <div><button class="btn" onclick="btSave(false)">${e.id ? "Save" : "Create"}</button>
      ${e.id ? "" : `<button class="btn" onclick="btSave(true)">Create and spin up</button>`}
      ${e.id ? `<button class="btn sec2" onclick="btDelete('${esc(e.id)}')">Delete</button>` : `<button class="btn sec2" onclick="btCancel()">Cancel</button>`}
      <span class="msg" id="bt-msg"></span></div>
    <p class="sub">Saving a running bot restarts it with the new definition. Items exist only in games: a drop for someone in a lobby waits until they're in one.
      Weapons it drops carry its tag in data1 byte 11 (the amount of an empty third attribute), the one spare byte a real PSO Ver.2 client keeps through pickup and saving. Armor, tools and data2 have no byte that survives.</p>`;
  btLookForm(e);
  ed.querySelectorAll("input,select,textarea").forEach(el => el.addEventListener("input", () => { BT.dirty = true; }));
  ed.querySelectorAll("[data-k=drop]").forEach(btItemShow);
  $("be-class").addEventListener("change", () => { const x = btRead(); btLookForm(x); });
  $("be-sec").addEventListener("change", () => { btRead(); btLookPreview(); });
}

// btRead copies the form into BT.edit.
function btRead() {
  const e = BT.edit;
  e.name = $("be-name").value; e.class = +$("be-class").value; e.section_id = +$("be-sec").value; e.level = +$("be-level").value;
  e.ship = +$("be-ship").value || 0; e.block = +$("be-block").value; e.lobby = +$("be-lobby").value; e.tag = +$("be-tag").value;
  e.autostart = $("be-auto").checked; e.greeting = $("be-greet").value; e.script = $("be-script").value;
  document.querySelectorAll("#bt-editor [data-r]").forEach(el => {
    const r = e.rules[+el.dataset.r];
    r[el.dataset.k] = el.dataset.k === "cooldown" ? +el.value : el.value;
  });
  btReadLook();
  return e;
}

function btRule(i) {
  const e = btRead();
  e.rules = e.rules || [];
  if (i < 0) e.rules.push({match: "", reply: "", drop: "", cooldown: 0}); else e.rules.splice(i, 1);
  btEditor(e); BT.dirty = true;
}

function btScriptDrop() {
  const it = $("be-sitem").value.trim();
  if (!it) { btPick("be-sitem"); return; }
  const s = $("be-script");
  s.value = s.value.replace(/\s*$/, "\n") + `drop ${it}\n`;
  BT.dirty = true;
}

async function btSave(start) {
  const e = btRead();
  try {
    const saved = await btApi("/api/bots", "POST", e);
    if (start) await btApi(`/api/bots/${encodeURIComponent(saved.id)}/start`, "POST");
    BT.sel = saved.id; BT.dirty = false; BT.edit = null; BT.shown = null;
    await btRefresh();
    $("bt-msg").className = "msg ok"; $("bt-msg").textContent = start ? "created and started" : "saved";
  } catch (err) { $("bt-msg").className = "msg err"; $("bt-msg").textContent = err.message; }
}

function btCancel() {
  BT.dirty = false; BT.edit = null;
  $("bt-editor").hidden = true;
  btRender();
}

async function btDelete(id) {
  const b = (BT.view.bots || []).find(x => x.id === id);
  if (!confirm(`Delete ${b ? b.name : id}? ${b && b.running ? "It leaves the world now. " : ""}This can't be undone.`)) return;
  try { await btApi(`/api/bots/${encodeURIComponent(id)}`, "DELETE"); } catch (e) { alert(e.message); }
  BT.sel = null; BT.dirty = false; BT.edit = null;
  $("bt-editor").hidden = true;
  btRefresh();
}

// ---------- item catalogue picker ----------

const btPickable = i => i.name && i.kind !== "Mag" && !i.code.startsWith("0302") && i.name !== "????";

// btItemFor resolves an item text the way the server will, for display:
// "@library-item", "#CODE [+N|xN]", "N meseta" or a catalogue name.
function btItemFor(spec) {
  const items = GD.items && GD.items.items || [];
  const s = (spec || "").trim();
  if (!s) return null;
  if (s.startsWith("@")) {
    const l = (BT.lib || []).find(x => x.id === s.slice(1).toLowerCase());
    return l ? {...l.item, name: l.label, extra: `(${l.item.name} ${l.item.detail || ""})`.replace(" )", ")"), code: "@" + l.id} : null;
  }
  if (/^\d+\s*meseta$/i.test(s)) return {name: s.replace(/meseta/i, "Meseta"), kind: "Meseta"};
  const m = s.match(/^(.*?)(\s*\+\d+|\s*x\d+)?$/i), base = m[1].trim(), extra = (m[2] || "").trim();
  let it;
  if (base.startsWith("#")) it = items.find(i => i.code.toUpperCase() === base.slice(1).toUpperCase());
  else it = items.find(i => i.name.toLowerCase() === base.toLowerCase());
  return it ? {...it, extra} : null;
}
function btItemShow(input) {
  const out = $(input.id + "-is");
  if (!out) return;
  const it = btItemFor(input.value);
  out.innerHTML = it ? `${itemIcon(it)} <b>${esc(it.name)}</b> ${esc(it.extra || "")} <span class="sub">${esc(it.kind)}${it.code ? ` · <span class="mono">${it.code}</span>` : ""}</span>` : "";
}

async function btPick(inputId) {
  BT.pickFor = inputId;
  const d = await loadItems().catch(() => null);
  $("bt-picker").hidden = false;
  $("bp-for").textContent = inputId === "bt-item" ? "to drop now" : inputId === "be-sitem" ? "for a script drop line" : "for a chat answer";
  btPickLib();
  if (!d || !d.available) {
    $("bp-grid").innerHTML = `<div class="empty">No item catalogue yet: start the server with <code>-disc path/to/your/pso.cdi</code> so it reads the item tables from your disc. Until then, type item names (Saber, Monomate…) or hex.</div>`;
    return;
  }
  const sel = $("bp-kind");
  if (sel.options.length === 1) [...new Set(d.items.filter(btPickable).map(i => i.kind))].forEach(k => sel.add(new Option(k, k)));
  $("bp-q").value = ""; $("bp-q").focus();
  btPickList();
}
function btPickClose() { $("bt-picker").hidden = true; }

// btPickLib lists the items saved in the Items page's workshop first.
function btPickLib() {
  const q = $("bp-q").value.trim().toLowerCase();
  const lib = (BT.lib || []).filter(l => !q || l.label.toLowerCase().includes(q) || l.id.includes(q) || l.item.name.toLowerCase().includes(q));
  $("bp-lib").innerHTML = lib.length ? `<div class="sub" style="margin:4px 0">Your items (made on the Items page)</div><div class="gd-grid bt-pgrid">${lib.map(l => `
      <div class="gd-cell clickable" onclick="btPickSet('@${esc(l.id)}')" title="@${esc(l.id)}">${l.item.image ? itemImg(l.item.image, "") : `<div class="noimg">${itemIcon(l.item)}</div>`}
        <b>${esc(l.label)}</b><span class="sub">${esc(l.item.name)} ${esc(l.item.detail || "")}</span></div>`).join("")}</div><div class="sub" style="margin:8px 0 4px">Catalogue</div>`
    : `<div class="sub" style="margin:4px 0">Make items with your own grind, special and attributes on the <a class="roomlink" href="?tab=items" onclick="btPickClose()">Items page</a>; they show up here.</div>`;
}

function btPickList() {
  btPickLib();
  const d = GD.items;
  if (!d || !d.available) return;
  const q = $("bp-q").value.trim().toLowerCase(), kind = $("bp-kind").value;
  const list = d.items.filter(i => btPickable(i) && (!kind || i.kind === kind) && (!q || i.name.toLowerCase().includes(q) || i.code.toLowerCase().includes(q)));
  $("bp-grid").innerHTML = list.slice(0, 400).map(i => `<div class="gd-cell clickable" onclick="btPicked('${i.code}')" title="#${i.code}">
      ${i.image ? itemImg(i.image, "") : `<div class="noimg">${itemIcon(i)}</div>`}<b>${esc(i.name)}</b><span class="sub">${esc(i.kind)} · <span class="mono">${i.code}</span></span></div>`).join("")
    || `<div class="empty">nothing matches</div>`;
}
["bp-q", "bp-kind"].forEach(id => $(id).addEventListener("input", btPickList));

function btPickSet(spec) {
  const el = $(BT.pickFor);
  if (!el) return;
  el.value = spec;
  el.dispatchEvent(new Event("input", {bubbles: true}));
  btPickClose();
  el.focus();
}
function btPicked(code) {
  const it = GD.items.items.find(i => i.code === code), n = Math.max(0, +$("bp-amt").value || 0);
  let spec = "#" + code;
  if (it.kind === "Weapon" && n > 0) spec += ` +${Math.min(n, 100)}`;
  if (it.kind === "Tool" && n > 1) spec += ` x${Math.min(n, 10)}`;
  btPickSet(spec);
}
function btPickMeseta() {
  const n = +$("bp-meseta").value;
  if (n >= 1) btPickSet(`${Math.min(n, 999999)} meseta`);
}
document.addEventListener("keydown", e => { if (e.key === "Escape" && !$("bt-picker").hidden) btPickClose(); });

document.addEventListener("tabchange", e => {
  clearInterval(BT.timer); BT.timer = 0;
  if (e.detail === "bots") { btRefresh(); BT.timer = setInterval(btRefresh, 2000); }
});
