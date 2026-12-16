"use strict";
// Bots tab: make server-side bots, script them, write their chat answers,
// and drive them by hand (GET/POST /api/bots, see dashboard/bots.go).

// ?tab=bots&bot=<id> opens with that bot selected.
const BT = {timer: 0, view: null, sel: new URLSearchParams(location.search).get("bot"), edit: null, dirty: false, meta: null};

async function btApi(path, method = "GET", body) {
  const r = await fetch(path, {method, headers: {"Content-Type": "application/json"}, body: body ? JSON.stringify(body) : undefined});
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || r.statusText);
  return j;
}

async function btRefresh() {
  try { BT.view = await btApi("/api/bots"); }
  catch (e) { $("bt-list").innerHTML = `<div class="empty">${esc(e.message)}</div>`; return; }
  if (!BT.meta) BT.meta = await btApi("/api/bots/example");
  btRender();
}

function btRender() {
  const v = BT.view;
  const list = v.bots || [];
  $("bt-list").innerHTML = list.length ? list.map(b => `
    <div class="bt-bot ${b.id === BT.sel ? "sel" : ""}" onclick="btSelect('${esc(b.id)}')">
      <div class="grow"><b>${esc(b.name)}</b> ${sec(BT.meta.section_ids[b.section_id])}
        <div class="sub">${esc(BT.meta.classes[b.class])} Lv ${b.level} · tag ${b.tag || "off"}${b.autostart ? " · autostart" : ""}</div>
        <div class="sub">${b.running ? `<span class="bt-on">●</span> ${esc(b.room)}${b.room.startsWith("Game") ? " · " + esc(b.floor) : ""}${b.line ? ` · line ${b.line}` : ""}` : `<span class="bt-off">○ offline</span>`}</div></div>
      ${b.running ? `<button class="btn small sec2" onclick="event.stopPropagation(); btStartStop('${esc(b.id)}', 'stop')">Stop</button>`
                  : `<button class="btn small" onclick="event.stopPropagation(); btStartStop('${esc(b.id)}', 'start')">Start</button>`}
    </div>`).join("") : `<div class="empty">No bots yet. "+ New bot" starts from an example.</div>`;

  const cur = list.find(b => b.id === BT.sel);
  $("bt-control").hidden = !(cur && cur.running);
  if (cur && cur.running) {
    $("bt-cname").textContent = cur.name;
    const players = (SNAP && SNAP.players || []).filter(p => !p.npc && p.level).map(p => p.name);
    const keep = (id, opts) => { const el = $(id), was = el.value; el.innerHTML = opts.map(o => `<option>${esc(o)}</option>`).join(""); if (opts.includes(was)) el.value = was; };
    keep("bt-target", ["nearest", "everyone", ...players].map(String));
    keep("bt-who", ["nearest", ...players]);
  }
  if (cur && !BT.dirty && (!BT.edit || BT.edit.id !== cur.id)) btEditor(cur);
  if (cur && BT.edit && BT.edit.id === cur.id) {
    const ln = $("bt-runline");
    if (ln) ln.textContent = cur.running ? (cur.line ? `· running line ${cur.line}` : "· script idle") : "";
  }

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
  btRender();
}

function btNew() {
  if (BT.dirty && !confirm("Discard your unsaved changes?")) return;
  BT.sel = null; BT.dirty = true;
  btEditor(JSON.parse(JSON.stringify(BT.meta.bot)));
  btRender();
}

async function btStartStop(id, what) {
  try { await btApi(`/api/bots/${encodeURIComponent(id)}/${what}`, "POST"); }
  catch (e) { alert(e.message); }
  btRefresh();
}

const btOpts = (names, sel) => names.map((n, i) => `<option value="${i}"${i === sel ? " selected" : ""}>${esc(n)}</option>`).join("");

function btEditor(b) {
  BT.edit = JSON.parse(JSON.stringify(b));
  const ships = (CFG && CFG.ships) || [];
  const e = BT.edit;
  $("bt-editor").innerHTML = `
    <h2>${e.id ? "Edit " + esc(e.name) : "New bot"} <span class="sub bt-line" id="bt-runline" style="text-transform:none;letter-spacing:0"></span></h2>
    <div class="row">
      <div><label>Name (up to 12)</label><input id="be-name" maxlength="12" value="${esc(e.name)}"></div>
      <div><label>Class</label><select id="be-class">${btOpts(BT.meta.classes, e.class)}</select></div>
      <div><label>Section ID</label><select id="be-sec">${btOpts(BT.meta.section_ids, e.section_id)}</select></div>
      <div><label>Level</label><input id="be-level" type="number" min="1" max="200" value="${e.level}"></div>
    </div>
    <div class="row">
      <div><label>Ship</label><select id="be-ship">${btOpts(ships.map(s => s.name), e.ship)}</select></div>
      <div><label>Block</label><input id="be-block" type="number" min="1" value="${e.block}"></div>
      <div><label>Lobby</label><input id="be-lobby" type="number" min="1" max="15" value="${e.lobby}"></div>
      <div><label title="written into byte 11 of every weapon it drops">Weapon tag (1-255, 0 off)</label><input id="be-tag" type="number" min="0" max="255" value="${e.tag}"></div>
    </div>
    <label><input type="checkbox" id="be-auto" ${e.autostart ? "checked" : ""}> Start when the server starts</label>
    <label>Greeting, said when a player enters the bot's room ({name} = them; empty: none)</label>
    <input id="be-greet" value="${esc(e.greeting)}">
    <label>Behaviour script: runs top to bottom, then again. <span class="mono">${esc(BT.view.help)}</span></label>
    <textarea id="be-script" class="bt-script" spellcheck="false">${esc(e.script)}</textarea>
    <label>Chat answers: the first rule whose words appear in a line answers it. Words separated by |, * = any line. Reply may use {name}, {bot}, {item}.</label>
    <table class="bt-rules"><tr><th>When they say</th><th>Reply</th><th>Drop for them</th><th title="seconds before the same player can trigger it again">Cooldown s</th><th></th></tr>
      ${(e.rules || []).map((r, i) => `<tr>
        <td><input data-r="${i}" data-k="match" value="${esc(r.match)}"></td>
        <td><input data-r="${i}" data-k="reply" value="${esc(r.reply)}"></td>
        <td><input data-r="${i}" data-k="drop" value="${esc(r.drop)}" placeholder="(nothing)"></td>
        <td style="width:80px"><input data-r="${i}" data-k="cooldown" type="number" min="0" value="${r.cooldown || 0}"></td>
        <td><button class="btn small sec2" onclick="btRule(${i})" title="remove">✕</button></td></tr>`).join("")}
    </table>
    <button class="btn small sec2" style="margin-top:6px" onclick="btRule(-1)">+ Add answer</button>
    <div><button class="btn" onclick="btSave()">${e.id ? "Save" : "Create"}</button>
      ${e.id ? `<button class="btn sec2" onclick="btDelete()">Delete</button>` : ""}
      <span class="msg" id="bt-msg"></span></div>
    <p class="sub">Saving a running bot restarts it with the new definition. Items exist only in games: a drop for someone in a lobby waits until they're in one.
      Weapons it drops carry its tag in data1 byte 11 (the amount of an empty third attribute), the one spare byte a real PSO Ver.2 client keeps through pickup and saving. Armor, tools and data2 have no byte that survives.</p>`;
  $("bt-editor").querySelectorAll("input,select,textarea").forEach(el => el.addEventListener("input", () => { BT.dirty = true; }));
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
  return e;
}

function btRule(i) {
  const e = btRead();
  e.rules = e.rules || [];
  if (i < 0) e.rules.push({match: "", reply: "", drop: "", cooldown: 0}); else e.rules.splice(i, 1);
  btEditor(e); BT.dirty = true;
}

async function btSave() {
  const e = btRead();
  try {
    const saved = await btApi("/api/bots", "POST", e);
    BT.sel = saved.id; BT.dirty = false;
    $("bt-msg").className = "msg ok"; $("bt-msg").textContent = "saved";
    await btRefresh();
  } catch (err) { $("bt-msg").className = "msg err"; $("bt-msg").textContent = err.message; }
}

async function btDelete() {
  if (!confirm(`Delete ${BT.edit.name}?`)) return;
  try { await btApi(`/api/bots/${encodeURIComponent(BT.edit.id)}`, "DELETE"); } catch (e) { alert(e.message); }
  BT.sel = null; BT.dirty = false; BT.edit = null;
  $("bt-editor").innerHTML = `<div class="empty">Pick a bot, or make a new one.</div>`;
  btRefresh();
}

// btAct runs a control-card action for the selected bot.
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

document.addEventListener("tabchange", e => {
  clearInterval(BT.timer); BT.timer = 0;
  if (e.detail === "bots") { btRefresh(); BT.timer = setInterval(btRefresh, 2000); }
});
