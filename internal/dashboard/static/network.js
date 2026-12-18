"use strict";
// Network map: the server as a tree of nodes with live packets flowing along
// the edges.
//
//                 ┌── Login gate ── clients still logging in
//   BoGoma ───────┼── Ship 1 ── Lobby / Game ── clients
//                 └── Ship 2 ── ...
//
// The tree comes from the 2 s world snapshot (players, rooms) plus the live
// config (ships). Packets add nodes immediately when they name a session the
// snapshot hasn't caught up with yet. Each packet is drawn as a dot:
//   RECV (green)   client → room → ship : the ship's listener read it
//   SEND (blue)    ship → room → client : the server composed and sent it
//   relay (orange) sender → room → receiver : the server forwarded one
//                  client's data (chat, 6x movement, guild card) to another
// Edges thicken with traffic and nodes flash when they send or receive.

const NET = (() => {
  const NS = "http://www.w3.org/2000/svg";
  const R = {sat: 150, mid: 285, leaf: 400};   // ring radii by depth
  const nodes = new Map();  // id -> node
  const gone = new Set();   // sessions that disconnected: late packets must not revive them
  let svg, gEdges, gPulses, gNodes, raf = 0, selected = null, sideDirty = true, lastSide = 0;
  let pulses = [];
  let view = {x: -600, y: -600, w: 1200, h: 1200};
  // user is the zoomed or panned view, or null to keep fitting everything.
  let user = null, dragged = false;

  const el = (tag, attrs, parent) => {
    const e = document.createElementNS(NS, tag);
    for (const k in attrs) e.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(e);
    return e;
  };

  function init() {
    svg = $("net-svg");
    const defs = el("defs", {}, svg);
    el("circle", {r: 12.5}, el("clipPath", {id: "net-face-clip"}, defs));
    gEdges = el("g", {}, svg); gPulses = el("g", {}, svg); gNodes = el("g", {}, svg);
    svg.addEventListener("dblclick", e => {
      const g = e.target.closest("[data-id^='r']");
      if (g) openMatch(+g.dataset.id.slice(1));
    });
    // Zoom with the wheel (about the pointer) or the buttons; drag to pan.
    svg.addEventListener("wheel", e => {
      e.preventDefault();
      zoomBy(Math.exp(e.deltaY * (e.deltaMode ? 0.05 : 0.0015)), e.clientX, e.clientY);
    }, {passive: false});
    svg.addEventListener("pointerdown", e => {
      if (e.button !== 0) return;
      const r = svg.getBoundingClientRect(), v0 = {...cur()}, x0 = e.clientX, y0 = e.clientY;
      const k = Math.max(v0.w / r.width, v0.h / r.height); // svg units per pixel (meet)
      dragged = false;
      const move = m => {
        const dx = m.clientX - x0, dy = m.clientY - y0;
        if (!dragged && Math.hypot(dx, dy) < 4) return;
        if (!dragged) { dragged = true; svg.setPointerCapture(e.pointerId); svg.classList.add("panning"); }
        setUser({x: v0.x - dx * k, y: v0.y - dy * k, w: v0.w, h: v0.h});
      };
      const up = () => { svg.removeEventListener("pointermove", move); svg.classList.remove("panning"); };
      svg.addEventListener("pointermove", move);
      svg.addEventListener("pointerup", up, {once: true});
      svg.addEventListener("pointercancel", up, {once: true});
    });
    $("net-zin").onclick = () => zoomBy(1 / 1.4);
    $("net-zout").onclick = () => zoomBy(1.4);
    $("net-zfit").onclick = () => { user = null; layout(); };
    svg.addEventListener("click", e => {
      if (dragged) { dragged = false; return; } // the end of a pan, not a pick
      const g = e.target.closest("[data-id]");
      select(g ? g.dataset.id : null);
    });
    PK.listeners.push(onPackets);
    document.addEventListener("tabchange", e => { if (e.detail === "network") { rebuild(); loop(); } });
  }

  const active = () => TAB === "network";

  // -------------------------------------------------------------------------
  // Nodes

  function node(id, kind, parent) {
    let n = nodes.get(id);
    if (!n) {
      const p = parent && nodes.get(parent);
      n = {id, kind, parent, x: p ? p.x : 0, y: p ? p.y : 0, tx: 0, ty: 0, label: "", sub: "", data: null,
        seen: performance.now(), snap: false, flash: 0, heat: 0, fade: 1, dead: false};
      n.g = el("g", {class: `nn nn-${kind}`, "data-id": id}, gNodes);
      n.halo = el("circle", {class: "halo", r: 0}, n.g);
      switch (kind) {
        case "srv": n.shape = el("circle", {r: 40, class: "shape"}, n.g); break;
        case "gate": n.shape = el("rect", {x: -28, y: -22, width: 56, height: 44, rx: 9, class: "shape"}, n.g); break;
        case "ship": n.shape = el("circle", {r: 30, class: "shape"}, n.g); break;
        case "room": n.shape = el("rect", {x: -46, y: -19, width: 92, height: 38, rx: 8, class: "shape"}, n.g); break;
        default: n.shape = el("circle", {r: 15, class: "shape"}, n.g);
      }
      n.icon = el("g", {class: "icon"}, n.g); n.iconName = "";
      n.t1 = el("text", {class: "lbl", "text-anchor": "middle"}, n.g);
      n.t2 = el("text", {class: "lbl2", "text-anchor": "middle"}, n.g);
      n.edge = parent ? el("line", {class: "edge"}, gEdges) : null;
      nodes.set(id, n);
    }
    if (parent && n.parent !== parent) {
      n.parent = parent;
      if (!n.edge) n.edge = el("line", {class: "edge"}, gEdges);
    }
    n.dead = false;
    return n;
  }

  function setText(n, label, sub, icon) {
    if (n.label !== label) { n.label = label; n.t1.textContent = label; }
    if (n.sub !== sub) { n.sub = sub; n.t2.textContent = sub; }
    if (icon !== undefined && n.iconName !== icon) {
      // An outline icon from the guide's set, centred on the node.
      const size = {srv: 34, gate: 22, ship: 26, room: 20}[n.kind] || 18;
      n.iconName = icon;
      n.icon.setAttribute("transform", `translate(${-size / 2},${-size / 2}) scale(${size / 24})`);
      n.icon.innerHTML = G_ICONS[icon] || "";
    }
    const below = {srv: 60, gate: 40, ship: 49, room: 36, client: 32}[n.kind];
    n.t1.setAttribute("y", below); n.t2.setAttribute("y", below + 16);
  }

  const shipName = i => CFG && CFG.ships[i] ? CFG.ships[i].name : "Ship " + (i + 1);
  const roomId = id => "r" + id, cliId = s => "c" + s, shipId = i => "s" + i;

  function parentOf(stage, ship, room) {
    if (room && nodes.has(roomId(room))) return roomId(room);
    if (stage !== "login" && ship >= 0 && nodes.has(shipId(ship))) return shipId(ship);
    return "gate";
  }

  function roomLabel(r) {
    return r.kind === "lobby" ? [`Lobby ${r.number || ""}`, `block ${r.block}`]
      : [`“${r.name || r.label}”`, [r.difficulty, r.quest].filter(Boolean).join(" · ") || "game"];
  }

  // rebuild brings the node set in line with the latest snapshot and config.
  function rebuild() {
    if (!svg || !CFG) return;
    const now = performance.now();
    nodes.forEach(n => { if (n.kind !== "srv") n.snap = false; });
    const srv = node("srv", "srv", null);
    srv.snap = true;
    setText(srv, CFG.server_name || "BoGoma", `${(SNAP?.players || []).length} sessions`, "server");
    const gate = node("gate", "gate", "srv");
    gate.snap = true;
    setText(gate, "Login gate", "ports " + (CFG.network.login_ports || []).join(","), "gate");
    CFG.ships.forEach((s, i) => {
      const n = node(shipId(i), "ship", "srv");
      const count = (SNAP?.players || []).filter(p => p.ship === i && p.stage !== "login").length;
      n.snap = true; n.data = {ship: i, count, ...s};
      setText(n, s.name, `:${CFG.network.ship_port + i} · ${count} player${count === 1 ? "" : "s"}`, "ship");
    });
    for (const r of SNAP?.rooms || []) {
      const n = node(roomId(r.id), "room", shipId(r.ship));
      n.snap = true; n.data = r;
      n.g.classList.toggle("game", r.kind === "game");
      const [a, b] = roomLabel(r);
      setText(n, a, `${b} · ${(r.members || []).length}/${r.kind === "lobby" ? 12 : 4}`, r.kind === "lobby" ? "rooms" : "game");
    }
    for (const p of SNAP?.players || []) {
      if (gone.has(p.session_id)) continue; // snapshot older than the disconnect
      const n = node(cliId(p.session_id), "client", parentOf(p.stage, p.ship, p.room_id));
      n.snap = true; n.data = p;
      paintClient(n, p.name, p);
    }
    // Drop what the snapshot no longer has, unless a packet named it recently.
    nodes.forEach(n => {
      if (!n.snap && now - n.seen > 4000) n.dead = true;
    });
    layout();
    sideDirty = true;
  }

  function paintClient(n, name, p) {
    const color = p && p.section_id && SEC[p.section_id] ? SEC[p.section_id] : "#6e7681";
    n.shape.style.fill = color;
    // The portrait (avatar.js) inside the node once the character is known;
    // the section colour stays as a ring around it.
    const key = p && p.look ? JSON.stringify([p.class, p.section_id, p.look, AV.failed.has(p.session_id)]) : "";
    if (key !== n.faceKey) {
      n.faceKey = key;
      if (n.face) { n.face.remove(); n.face = null; }
      if (key) {
        n.face = el("g", {"clip-path": "url(#net-face-clip)", class: "face"}, n.g);
        AV.views.set(p.session_id, p);
        const img = avatarImage(p, 26);
        n.face.innerHTML = `<g transform="translate(-13 -13)">${img ? `<circle cx="13" cy="13" r="13" fill="#20262e"/>${img}` : avatarSVG(p, "face", 26)}</g>`;
        n.g.insertBefore(n.face, n.icon);
      }
    }
    n.g.classList.toggle("bot", !!(p && p.bot));
    const where = p ? (p.stage === "game" ? p.floor : p.stage) : "";
    const sid = n.id.slice(1);
    setText(n, name || "s" + sid, `s${sid}${where ? " · " + where : ""}`, "");
  }

  // Packets name their session's location, so a brand-new connection shows
  // up before the next snapshot does.
  function fromPacket(r) {
    const now = performance.now();
    if (r.room_id && !nodes.has(roomId(r.room_id)) && r.ship >= 0 && nodes.has(shipId(r.ship))) {
      const n = node(roomId(r.room_id), "room", shipId(r.ship));
      const lobby = (r.room || "").startsWith("Block");
      n.g.classList.toggle("game", !lobby);
      setText(n, r.room || "room", "", lobby ? "rooms" : "game");
      n.seen = now;
    }
    if (r.room_id && nodes.has(roomId(r.room_id))) nodes.get(roomId(r.room_id)).seen = now;
    if (gone.has(r.session)) return;
    const id = cliId(r.session);
    const known = nodes.get(id), oldParent = known && known.parent;
    const parent = parentOf(r.stage, r.ship, r.room_id);
    const n = node(id, "client", parent);
    n.seen = now;
    if (!known || (!n.snap && r.player && n.label !== r.player)) paintClient(n, r.player, null);
    if (!known) layout();
    else if (oldParent !== parent) layout();
  }

  // -------------------------------------------------------------------------
  // Layout. "tree" (default): top-down rows, server / gate and ships / rooms
  // / clients, each subtree as wide as its leaves; a room's clients wrap
  // into rows of TREE.cols. "radial": each subtree gets an angular sector
  // proportional to its leaves. The choice is kept in localStorage.

  const TREE = {col: 96, row: 165, clientRow: 84, cols: 6};
  let mode = localStorage.getItem("net-layout") === "radial" ? "radial" : "tree";

  function children() {
    const kids = new Map();
    nodes.forEach(n => {
      if (n.dead || !n.parent) return;
      if (!kids.has(n.parent)) kids.set(n.parent, []);
      kids.get(n.parent).push(n);
    });
    kids.forEach(list => list.sort((a, b) => a.id.localeCompare(b.id, undefined, {numeric: true})));
    return kids;
  }

  function layoutRadial(kids, srv) {
    const weight = n => { const k = kids.get(n.id) || []; return k.length ? Math.max(1, k.reduce((s, c) => s + weight(c), 0)) : 1; };
    const place = (n, a0, a1, depth) => {
      const k = kids.get(n.id) || [];
      const total = k.reduce((s, c) => s + weight(c), 0) || 1;
      let a = a0;
      for (const c of k) {
        const span = (a1 - a0) * weight(c) / total, mid = a + span / 2;
        const d = c.kind === "client" ? Math.min(depth + 1, 3) : depth + 1;
        const rad = [0, R.sat, R.mid, R.leaf][d];
        c.tx = Math.cos(mid) * rad; c.ty = Math.sin(mid) * rad;
        place(c, a, a + span, d);
        a += span;
      }
    };
    srv.tx = 0; srv.ty = 0;
    place(srv, -Math.PI / 2 - Math.PI / 4, Math.PI * 1.5 - Math.PI / 4, 0);
  }

  function layoutTree(kids, srv) {
    // A node's width in columns: clients under one parent form a grid.
    const split = n => {
      const k = kids.get(n.id) || [];
      return {clients: k.filter(c => c.kind === "client"), others: k.filter(c => c.kind !== "client")};
    };
    const width = n => {
      const {clients, others} = split(n);
      const w = Math.min(clients.length, TREE.cols) + others.reduce((s, c) => s + width(c), 0);
      return Math.max(1, w);
    };
    const place = (n, x0, y) => {
      const w = width(n);
      n.tx = (x0 + w / 2) * TREE.col; n.ty = y;
      const {clients, others} = split(n);
      let x = x0;
      if (clients.length) {
        const cols = Math.min(clients.length, TREE.cols);
        clients.forEach((c, i) => {
          c.tx = (x + (i % cols) + 0.5) * TREE.col;
          c.ty = y + TREE.row + Math.floor(i / cols) * TREE.clientRow;
        });
        x += cols;
      }
      for (const c of others) { place(c, x, y + TREE.row); x += width(c); }
    };
    place(srv, 0, 0);
    const shift = srv.tx; // centre the server on x = 0
    nodes.forEach(n => { if (!n.dead) n.tx -= shift; });
  }

  function layout() {
    const srv = nodes.get("srv");
    if (!srv) return;
    const kids = children();
    if (mode === "tree") layoutTree(kids, srv); else layoutRadial(kids, srv);
    // Fit the view to what is visible.
    let x0 = -250, y0 = mode === "tree" ? -60 : -250, x1 = 250, y1 = 250;
    nodes.forEach(n => { if (!n.dead) { x0 = Math.min(x0, n.tx); y0 = Math.min(y0, n.ty); x1 = Math.max(x1, n.tx); y1 = Math.max(y1, n.ty); } });
    const pad = mode === "tree" ? 80 : 110, padX = mode === "tree" ? 150 : pad; // wide labels at the sides
    view = {x: x0 - padX, y: y0 - pad, w: x1 - x0 + 2 * padX, h: y1 - y0 + 2 * pad + 20};
    applyView();
  }

  const cur = () => user || view;
  function applyView() {
    const v = cur();
    svg.setAttribute("viewBox", `${v.x} ${v.y} ${v.w} ${v.h}`);
    const z = view.w / v.w;
    $("net-zlvl").textContent = user ? `${Math.round(z * 100)}%` : "fit";
  }
  function setUser(v) { user = v; applyView(); }

  // zoomBy scales the view by f (<1 zooms in) about a screen point, or the
  // centre. Limits: 8x in, 4x out from the fitted view.
  function zoomBy(f, cx, cy) {
    const v = cur(), r = svg.getBoundingClientRect();
    const w = Math.min(Math.max(v.w * f, view.w / 8), view.w * 4), k = w / v.w;
    // The svg letterboxes (xMidYMid meet): map the pixel to svg units.
    const s = Math.max(v.w / r.width, v.h / r.height);
    const px = cx === undefined ? v.x + v.w / 2 : v.x + v.w / 2 + (cx - r.left - r.width / 2) * s;
    const py = cy === undefined ? v.y + v.h / 2 : v.y + v.h / 2 + (cy - r.top - r.height / 2) * s;
    setUser({x: px - (px - v.x) * k, y: py - (py - v.y) * k, w, h: v.h * k});
  }

  function setMode(m) {
    mode = m === "radial" ? "radial" : "tree";
    localStorage.setItem("net-layout", mode);
    layout(); loop();
  }

  // -------------------------------------------------------------------------
  // Packets → pulses

  function pathFor(r) {
    const c = cliId(r.session), hub = r.room_id && nodes.has(roomId(r.room_id)) ? roomId(r.room_id) : null;
    const top = r.stage === "login" || r.ship < 0 ? "gate" : shipId(r.ship);
    if (r.from && nodes.has(cliId(r.from))) return {path: [cliId(r.from), hub, c].filter(Boolean), kind: "relay"};
    const up = [c, hub, top].filter(id => id && nodes.has(id));
    return isRecv(r) ? {path: up, kind: "recv"} : {path: up.reverse(), kind: "send"};
  }

  function onPackets(fresh, backlog) {
    if (!svg) return;
    // Backlog packets may name sessions that ended long ago: only live ones get nodes.
    const live = new Set((SNAP?.players || []).map(p => p.session_id));
    fresh.forEach(r => { if (!backlog || live.has(r.session)) fromPacket(r); });
    sideDirty = true;
    if (backlog || !active() || !$("net-anim").checked) return;
    const t0 = performance.now(), first = Date.parse(fresh[0].time);
    for (const r of fresh) {
      const {path, kind} = pathFor(r);
      if (path.length < 2) continue;
      if (isNoise(r) && ($("net-noise").checked || pulses.length > 260)) continue;
      const delay = Math.min(150, Math.max(0, Date.parse(r.time) - first));
      const p = {path, kind, start: t0 + delay, dur: 500 + 260 * (path.length - 1), r, flashed: false};
      p.dot = el("circle", {class: `pulse ${kind}`, r: isNoise(r) ? 4 : 6.5, cx: -1e5, cy: -1e5}, gPulses);
      // Labels only while traffic is light enough to read them.
      if ($("net-labels").checked && !isNoise(r) && pulses.length < 40) {
        p.txt = el("text", {class: `plabel ${kind}`, x: -1e5, y: -1e5}, gPulses);
        p.txt.textContent = `${hex2(r.command)} ${(r.name || "").split("/").pop()}`;
      }
      pulses.push(p);
    }
    while (pulses.length > 400) { const p = pulses.shift(); p.dot.remove(); p.txt?.remove(); }
    loop();
  }

  // Edges are keyed by their child node; heat one when a pulse crosses it.
  function heat(a, b) {
    const na = nodes.get(a), nb = nodes.get(b);
    if (na && na.parent === b) na.heat = Math.min(8, na.heat + 1);
    else if (nb && nb.parent === a) nb.heat = Math.min(8, nb.heat + 1);
  }

  // -------------------------------------------------------------------------
  // Animation

  function loop() { if (!raf && active()) raf = requestAnimationFrame(frame); }

  function frame(now) {
    raf = 0;
    if (!active()) return;
    let moving = false;
    nodes.forEach(n => {
      const dx = n.tx - n.x, dy = n.ty - n.y;
      if (Math.abs(dx) + Math.abs(dy) > 0.5) { n.x += dx * 0.15; n.y += dy * 0.15; moving = true; } else { n.x = n.tx; n.y = n.ty; }
      if (n.dead) { n.fade -= 0.05; moving = true; } else if (n.fade < 1) { n.fade = Math.min(1, n.fade + 0.08); moving = true; }
      n.flash *= 0.9; n.heat *= 0.97;
      if (n.flash > 0.02 || n.heat > 0.05) moving = true;
    });
    nodes.forEach(n => {
      if (n.dead && n.fade <= 0) {
        n.g.remove(); n.edge?.remove(); nodes.delete(n.id);
        if (selected === n.id) select(null);
        return;
      }
      n.g.setAttribute("transform", `translate(${n.x.toFixed(1)},${n.y.toFixed(1)})`);
      n.g.style.opacity = n.fade;
      n.halo.setAttribute("r", n.flash > 0.02 ? ({srv: 40, gate: 32, ship: 30, room: 46, client: 15}[n.kind] + 16 * n.flash).toFixed(1) : 0);
      n.halo.style.opacity = n.flash.toFixed(2);
      n.g.classList.toggle("selected", selected === n.id);
      const p = n.parent && nodes.get(n.parent);
      if (n.edge && p) {
        n.edge.setAttribute("x1", p.x.toFixed(1)); n.edge.setAttribute("y1", p.y.toFixed(1));
        n.edge.setAttribute("x2", n.x.toFixed(1)); n.edge.setAttribute("y2", n.y.toFixed(1));
        n.edge.style.strokeWidth = (1.5 + n.heat * 0.9).toFixed(2);
        n.edge.style.strokeOpacity = Math.min(1, 0.35 + n.heat * 0.12).toFixed(2) * n.fade;
      }
    });
    pulses = pulses.filter(p => {
      const t = (now - p.start) / p.dur;
      if (t < 0) return true;
      const pts = p.path.map(id => nodes.get(id)).filter(Boolean);
      if (t >= 1 || pts.length < 2) {
        const end = nodes.get(p.path[p.path.length - 1]);
        if (end) end.flash = 1;
        p.dot.remove(); p.txt?.remove();
        return false;
      }
      if (!p.flashed) {
        p.flashed = true;
        const s = nodes.get(p.path[0]); if (s) s.flash = Math.max(s.flash, 0.6);
        for (let i = 0; i + 1 < p.path.length; i++) heat(p.path[i], p.path[i + 1]);
      }
      // Position along the polyline by length.
      const segs = []; let total = 0;
      for (let i = 0; i + 1 < pts.length; i++) { const l = Math.hypot(pts[i + 1].x - pts[i].x, pts[i + 1].y - pts[i].y); segs.push(l); total += l; }
      let d = total * easeInOut(t), i = 0;
      while (i < segs.length - 1 && d > segs[i]) { d -= segs[i]; i++; }
      const f = segs[i] ? d / segs[i] : 0;
      const x = pts[i].x + (pts[i + 1].x - pts[i].x) * f, y = pts[i].y + (pts[i + 1].y - pts[i].y) * f;
      p.dot.setAttribute("cx", x.toFixed(1)); p.dot.setAttribute("cy", y.toFixed(1));
      if (p.txt) { p.txt.setAttribute("x", (x + 7).toFixed(1)); p.txt.setAttribute("y", (y - 6).toFixed(1)); }
      return true;
    });
    if (sideDirty && now - lastSide > 400) { renderSide(); lastSide = now; }
    $("net-stats").textContent = `${pkRate()} packets/s · ${pulses.length} in flight`;
    if (moving || pulses.length || sideDirty) raf = requestAnimationFrame(frame);
  }

  const easeInOut = t => t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2;

  // -------------------------------------------------------------------------
  // Side panel: what the selected node is, and its recent traffic.

  function select(id) {
    selected = id;
    sideDirty = true;
    $("net-side").dataset.open = "";
    renderSide(true);
    loop();
  }

  function matcher(n) {
    if (!n) return () => true;
    switch (n.kind) {
      case "client": { const s = +n.id.slice(1); return r => r.session === s || r.from === s; }
      case "room": { const id = +n.id.slice(1); return r => r.room_id === id; }
      case "ship": { const i = +n.id.slice(1); return r => r.ship === i && r.stage !== "login"; }
      case "gate": return r => r.stage === "login" || r.ship < 0;
      default: return () => true;
    }
  }

  function info(n) {
    const kv = rows => `<table class="kv">${rows.filter(r => r[1] !== undefined && r[1] !== "").map(([k, v]) => `<tr><th>${k}</th><td>${v}</td></tr>`).join("")}</table>`;
    if (!n) return `<h2>Network map</h2><p class="sub">${mode === "tree" ? "The server at the top, then its login gate and ships, the rooms on each ship, and the clients in each room." : "The server in the middle, its login gate and ships around it, the rooms on each ship, and the clients in each room."} Click a node to see what it is and the packets crossing it.</p>
      <div class="legend"><span><i class="lg recv"></i>RECV: client → server</span><span><i class="lg send"></i>SEND: server → client</span><span><i class="lg relay"></i>Relay: the server forwards one client's data to another</span></div>`;
    const s = n.kind === "client" ? PK.sessions.get(+n.id.slice(1)) : null;
    const d = n.data || {};
    switch (n.kind) {
      case "srv": return `<h2>${esc(n.label)}</h2>` + kv([["Sessions", (SNAP?.players || []).length], ["Rooms", (SNAP?.rooms || []).length], ["Uptime", esc(SNAP?.uptime)], ["Heap", SNAP ? SNAP.runtime.heap_alloc_mb + " MB" : ""]]);
      case "gate": return `<h2>Login gate</h2><p class="sub">Every connection starts here: 17 welcome, 9A license check, 9D login, then 19 redirects the client to the ship it picks.</p>` + kv([["Ports", esc((CFG.network.login_ports || []).join(", "))]]);
      case "ship": return `<h2>${esc(n.label)}</h2>` + kv([["Port", CFG.network.ship_port + d.ship], ["Blocks", esc((d.blocks || []).join(", "))], ["Players", d.count]]);
      case "room": return `<h2>${esc(d.label || n.label)}</h2>
        <button class="btn small" style="margin:0 0 8px" onclick="openMatch(${+n.id.slice(1)})">Open match view: map, players, enemies</button>` + kv([["Kind", esc(d.kind)], ["Difficulty", esc(d.difficulty)], ["Quest", esc(d.quest)], ["Leader slot", d.leader], ["Members", (d.members || []).map(esc).join("<br>")], ["Age", esc(d.age)]]);
      default: return `<h2>${esc(n.label)} ${sec(d.section_id)}</h2>` + kv([
        ["Session", "s" + n.id.slice(1)], ["Address", d.addr ? `<span class="mono">${esc(d.addr)}</span>` : ""],
        ["Character", d.level ? `${esc(d.class)} Lv ${d.level}` : ""], ["Guild card", d.guild_card || ""],
        ["Stage", esc(d.stage)], ["Where", esc([d.room, d.stage === "game" ? d.floor : ""].filter(Boolean).join(" · "))],
        ["Received", s ? `${s.rx} packets · ${s.rxBytes} B` : ""], ["Sent to it", s ? `${s.tx} packets · ${s.txBytes} B` : ""]]);
    }
  }

  // An expanded packet freezes the traffic list (so it doesn't scroll away
  // under the pointer) until it is closed or another node is picked.
  function renderSide(force) {
    sideDirty = false;
    const n = selected ? nodes.get(selected) : null;
    $("net-info").innerHTML = info(n);
    if ($("net-side").dataset.open && !force) return;
    const m = matcher(n), quiet = $("net-noise").checked, out = [];
    for (let i = PK.records.length - 1; i >= 0 && out.length < 60; i--) {
      const r = PK.records[i];
      if (m(r) && !(quiet && isNoise(r))) out.push(r);
    }
    const open = $("net-side").dataset.open;
    $("net-traffic").innerHTML = out.map(r => `<div class="nt-row${String(r.seq) === open ? " open" : ""}" data-seq="${r.seq}">
        <span class="t">${tm(r.time)}</span>${dirBadge(r)}<span class="mono cmd">${hex2(r.command)}</span>
        <span class="nm">${esc(r.name)}</span><span class="who">${esc(r.from ? (r.from_name || "s" + r.from) + " → " + (r.player || "") : r.player || "")}</span>
        <div class="sum">${esc(r.summary)}</div><div class="hex">${r.hex.slice(0, 40).replace(/(..)/g, "$1 ")}${r.size > 20 ? "…" : ""}</div></div>
        ${String(r.seq) === open ? renderPacketDetail(r, {stack: true, link: true, cols: 8}) : ""}`).join("")
      || `<div class="empty">No packets yet${n ? " for this node" : ""}.</div>`;
  }

  return {
    init, rebuild, select, selected: () => selected, setMode, mode: () => mode,
    // disconnected is called from the main event stream's "session" events.
    disconnected(session) {
      gone.add(session);
      const n = nodes.get(cliId(session));
      if (n) { n.dead = true; layout(); loop(); }
    },
    snapshot() { if (svg && active()) { rebuild(); loop(); } },
    toggle(seq) {
      const side = $("net-side");
      side.dataset.open = side.dataset.open === String(seq) ? "" : String(seq);
      renderSide(true);
    },
  };
})();

// const doesn't create a window property; the inline page script looks for window.NET.
window.NET = NET;
NET.init();
$("net-noise").addEventListener("change", () => NET.select(NET.selected()));
$("net-mode").value = NET.mode();
$("net-mode").addEventListener("change", e => NET.setMode(e.target.value));
$("net-traffic").addEventListener("click", e => {
  if (e.target.closest(".pd")) return;
  const row = e.target.closest(".nt-row");
  if (row) NET.toggle(+row.dataset.seq);
});
