"use strict";
// "How it works" tab: one guided tour of the server for someone new to it.
// Every diagram is tied to live data:
//   - the world snapshot (players, rooms, runtime) that index.html receives
//     every 2 s ("snapshot" DOM event),
//   - broker events (dns, combat, room, session) forwarded as "live:<type>",
//   - the packet stream /api/packets/stream, opened only while this tab shows
//     (the server publishes packets only while someone watches),
//   - /api/overview for what is stored on disk.
//
// Deep links: ?tab=guide&g=<section>&step=<journey step>&node=<diagram node>
// open the tab scrolled to a section with that step/node selected.

const G = {
  on: false, es: null, built: false,
  packets: [],          // recent packet records, newest last (max 400)
  notable: [],          // the same without pings and movement (max 100)
  byStep: {},           // journey step -> its last 8 packets
  hideMove: true,
  subLog: [],           // [time ms, subcommand number] for game subcommands of the last 60 s
  mixLog: [],           // [time ms, kind, "CMD name"] for every packet of the last 60 s
  pick: null,           // packet shown in "Anatomy" (null: follow the newest)
  node: "gate", step: "gate",
  rate: [],             // packets/s samples from snapshots, for the sparkline
  dns: [],              // recent DNS queries
  lastSeen: {},         // step -> {time, rec}
  pulses: [], raf: 0, ovTimer: 0, playTimer: 0,
  seed: 0x1234ABCD >>> 0, wire: false,
};

// ---------------------------------------------------------------- cipher ---
// The PSO Ver.2 stream cipher (internal/crypto/cipher.go), in JavaScript, so
// the Anatomy section can show what a packet looks like on the wire.
function gCipher(seed) {
  const s = new Uint32Array(57);
  let a = 1, b = seed >>> 0;
  s[55] = b; s[56] = b;
  for (let idx = 0x15; idx <= 0x36 * 0x15; idx += 0x15) {
    s[idx % 55] = a;
    const next = (b - a) >>> 0;
    b = a; a = next;
  }
  let off = 56;
  const mix = () => {
    for (let z = 1; z < 0x19; z++) s[z] = (s[z] - s[z + 0x1F]) >>> 0;
    for (let z = 0x19; z < 0x38; z++) s[z] = (s[z] - s[z - 0x18]) >>> 0;
    off = 1;
  };
  for (let i = 0; i < 4; i++) mix();
  off = 56;
  return () => { if (off === 56) mix(); return s[off++]; };
}
// Closed form of the first keystream word (crypto.FirstWord): a self-test.
const gFirstWord = seed => (Math.imul(0xC6DCAB76, seed) - 0x9E1977BA) >>> 0;
function gEncrypt(bytes, seed) {
  const next = gCipher(seed), out = bytes.slice(), keys = [];
  for (let i = 0; i + 3 < out.length; i += 4) {
    const k = next(); keys.push(k);
    const w = (out[i] | out[i+1] << 8 | out[i+2] << 16 | out[i+3] << 24) ^ k;
    out[i] = w & 255; out[i+1] = w >>> 8 & 255; out[i+2] = w >>> 16 & 255; out[i+3] = w >>> 24 & 255;
  }
  return {out, keys};
}

const G_QS = new URLSearchParams(location.search);

// Small line icons (24×24, stroked): emoji are not available on every system.
const G_ICONS = {
  pad: '<rect x="2" y="7" width="20" height="11" rx="5"/><path d="M7 10.5v5M4.5 13h5"/><circle cx="16" cy="11.5" r="1"/><circle cx="18.5" cy="14.5" r="1"/>',
  dns: '<circle cx="12" cy="12" r="9"/><path d="M15.5 8.5l-2 5-5 2 2-5z"/>',
  gate: '<rect x="6" y="3" width="12" height="18" rx="1"/><circle cx="14.5" cy="12" r="1"/>',
  ship: '<path d="M12 2c4 3 5 8 3 13H9C7 10 8 5 12 2z"/><path d="M9 15l-3 4h4M15 15l3 4h-4"/><circle cx="12" cy="9" r="1.5"/>',
  rooms: '<path d="M3 11l9-7 9 7"/><path d="M5 10v10h14V10"/><path d="M10 20v-5h4v5"/>',
  world: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18"/>',
  broker: '<circle cx="12" cy="12" r="2"/><path d="M7.8 7.8a6 6 0 000 8.4M16.2 7.8a6 6 0 010 8.4M4.9 4.9a10 10 0 000 14.2M19.1 4.9a10 10 0 010 14.2"/>',
  dash: '<path d="M5 20V11M10 20V5M15 20v-7M20 20V9M2 20h20"/>',
  disk: '<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
  lock: '<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 018 0v4"/>',
  game: '<path d="M5 19L19 5M15 5h4v4M3 21l3-3M7 13l4 4"/>',
  block: '<path d="M12 3l8 4.5v9L12 21l-8-4.5v-9z"/><path d="M4 7.5l8 4.5 8-4.5M12 12v9"/>',
  folder: '<path d="M3 6h6l2 2h10v11H3z"/>',
  file: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/>',
  dice: '<rect x="4" y="4" width="16" height="16" rx="3"/><circle cx="9" cy="9" r="1"/><circle cx="15" cy="15" r="1"/><circle cx="15" cy="9" r="1"/><circle cx="9" cy="15" r="1"/>',
};
// gIcon returns an inline <svg> for HTML; gIconAt a positioned <g> for diagrams.
const gIcon = (n, size = 16) => `<svg class="g-ic" width="${size}" height="${size}" viewBox="0 0 24 24" aria-hidden="true">${G_ICONS[n]}</svg>`;
const gIconAt = (n, x, y, size = 24) => `<g class="g-ic" transform="translate(${x},${y}) scale(${size / 24})">${G_ICONS[n]}</g>`;

// ------------------------------------------------------------ static text ---
const hx = n => n.toString(16).toUpperCase().padStart(2, "0");
const hx8 = n => (n >>> 0).toString(16).toUpperCase().padStart(8, "0");

// The diagram in "The big picture". x/y are box centres in a 1000×470 view.
const G_NODES = {
  dc:    {x: 95,  y: 235, icon: "pad", title: "Dreamcasts", sub: "PSO Ver.2 clients", tab: "sessions",
          what: "Each player is a Dreamcast (or an emulator) running Phantasy Star Online Ver.2. The game was built to talk to Sega's servers; BoGoma pretends to be them. Bots from <code>cmd/mockclient</code> speak the same encrypted protocol, so the server can be tested without a console.",
          code: "cmd/mockclient · internal/mockclient"},
  dns:   {x: 330, y: 60,  icon: "dns", title: "DNS", sub: "UDP 53", tab: "network",
          what: "PSO has Sega's host names compiled in (<code>pso-us01.sonic.sega.jp</code> and friends). The Dreamcast's DNS server is set to BoGoma, which answers those names with its own IP address. Every other name gets “no such host”.",
          code: "internal/dns/dns.go"},
  gate:  {x: 330, y: 200, icon: "gate", title: "Login gate", sub: "TCP 9100", tab: "packets",
          what: "The first TCP server the game connects to. It sends two random seeds that switch on encryption, checks the serial/access key, gives the player a guild card number and shows the ship menu. Picking a ship sends a redirect (<code>19</code>) to that ship's port; the Dreamcast hangs up and reconnects there.",
          code: "internal/server/session.go: onLoginCheck, onLogin, selectShip"},
  ship:  {x: 330, y: 360, icon: "ship", title: "Ships", sub: "TCP 5110+", tab: "sessions",
          what: "Each ship is its own TCP port (5110, 5111, …). The player logs in again, sends their whole character (<code>61</code>: inventory, stats, level, name) and picks a block. Ships and blocks come from the configuration and can be changed live.",
          code: "internal/server/session.go: onPlayerData, selectBlock"},
  rooms: {x: 580, y: 360, icon: "rooms", title: "Lobbies & games", sub: "12 / 4 slots", tab: "sessions",
          what: "Inside a block, players stand in lobbies (up to 12 each, made on demand) and play in games (up to 4). The server keeps the membership and forwards what players send each other: chat, movement, combat. It does not simulate monsters or physics; the clients do.",
          code: "internal/server/rooms.go · internal/world/world.go"},
  world: {x: 580, y: 200, icon: "world", title: "World", sub: "shared state", tab: "runtime",
          what: "One in-memory model of everything: connected players and where they are, rooms, chat, guild cards and combat. Sessions update it; the dashboard reads consistent snapshots of it. It also watches game traffic to work out damage, kills, pickups and floors.",
          code: "internal/world (world.go, telemetry.go, items.go)"},
  broker:{x: 830, y: 200, icon: "broker", title: "Event broker", sub: "publish / subscribe", tab: "runtime",
          what: "Everything that happens is published as an event (session, chat, combat, room, dns, log, packet). Subscribers get a channel; a slow subscriber drops events instead of slowing the game down.",
          code: "internal/world/broker.go"},
  dash:  {x: 830, y: 60,  icon: "dash", title: "This dashboard", sub: "HTTP 8080", tab: "overview",
          what: "One embedded HTML page with no build step. <code>/api/events</code> streams a snapshot every 2 s plus each event as it happens (Server-Sent Events); packets have their own stream that only runs while a protocol view (or this guide) is open.",
          code: "internal/dashboard"},
  disk:  {x: 830, y: 360, icon: "disk", title: "data/ on disk", sub: "config · stats · recordings", tab: "history",
          what: "The configuration, guild card numbers, every character's lifetime statistics and a recording of every game's packets (replayed on the History tab) are written under <code>data/</code>.",
          code: "internal/config · internal/stats · internal/recording"},
};
const G_EDGES = [
  ["dc", "dns"], ["dc", "gate"], ["dc", "ship"], ["gate", "ship", "redirect"], ["ship", "rooms"],
  ["gate", "world"], ["rooms", "world"], ["world", "broker"], ["broker", "dash"], ["world", "disk"],
];

// The journey: one step per stage. seq rows: [dir, cmd, label]; dir c = client→server,
// s = server→client, o = server→other players, n = a note across the diagram.
const G_STEPS = [
  {id: "dns", n: 1, title: "Find the server", where: "DNS · UDP 53", stage: null, tab: "network",
   text: "The Dreamcast asks its DNS server where Sega's PSO server is. BoGoma's DNS answers with its own address, so the game connects to BoGoma believing it is Sega.",
   seq: [["c", "", "A? pso-us01.sonic.sega.jp"], ["s", "", "A = BoGoma's IP"]]},
  {id: "hello", n: 2, title: "Handshake", where: "first packet on every connection", stage: null, tab: "packets",
   text: "The server speaks first, in plain text: a copyright string the client checks letter for letter, and two random 32-bit seeds. Both sides build two stream ciphers from them (one per direction). From the next byte on, everything is encrypted, headers included.",
   seq: [["c", "", "TCP connect"], ["s", 0x17, "17 Welcome: copyright + server key + client key"], ["n", "", "everything below is encrypted"]]},
  {id: "gate", n: 3, title: "Login gate", where: "stage: login", stage: "login", tab: "packets",
   text: "The client proves it has a licence (serial and access key; the game already checked them locally), logs in with its character name, and gets a guild card number, the clock, a welcome banner and the ship menu. Picking a ship returns a redirect to that ship's port.",
   seq: [["c", 0x9A, "9A licence check"], ["s", 0x9A, "9A OK"], ["c", 0x9D, "9D login + name"], ["s", 0x04, "04 guild card number"],
         ["s", 0xB1, "B1 server time"], ["s", 0x1A, "1A banner"], ["s", 0x07, "07 ship menu"], ["c", 0x10, "10 pick a ship"], ["s", 0x19, "19 redirect → ship ip:port"]]},
  {id: "ship", n: 4, title: "Ship & block", where: "stage: ship → block", stage: ["ship", "block"], tab: "characters",
   text: "The client reconnects to the ship (new handshake, new seeds), logs in again and, when asked, uploads its whole character: inventory, stats, level, meseta, name, class and Section ID. Then it picks a block.",
   seq: [["s", 0x02, "02 Welcome (new seeds)"], ["c", 0x9D, "9D login"], ["s", 0x95, "95 send me your character"],
         ["c", 0x61, "61 character data (0x41C bytes)"], ["s", 0x07, "07 block menu"], ["c", 0x10, "10 pick a block"]]},
  {id: "lobby", n: 5, title: "Lobby", where: "stage: lobby", stage: "lobby", tab: "sessions",
   text: "The server finds a lobby with a free slot (12 per lobby) and sends the newcomer everyone's character so it can draw them; everyone else gets the newcomer. Chat is broadcast to the room. Movement travels as subcommands inside 60/62 that the server forwards untouched.",
   seq: [["s", 0x83, "83 lobby list"], ["s", 0x67, "67 join lobby + every player"], ["o", 0x68, "68 → others: a newcomer"],
         ["s", 0x01, "01 greeting"], ["c", 0x06, "06 chat"], ["o", 0x06, "06 → whole room"], ["c", 0x60, "60 movement subcommand"], ["o", 0x60, "60 → others (relayed)"]]},
  {id: "game", n: 6, title: "Game & quest", where: "stage: game", stage: "game", tab: "combat",
   text: "A player creates a game (4 slots, a difficulty, a Section ID); others join it. At the Hunter's Guild counter the server lists quests and, when one is picked, sends each player the quest's two files in 1 KB chunks. During play, clients tell each other about hits and deaths; the server relays them and keeps score.",
   seq: [["c", 0xC1, "C1 create game"], ["s", 0x64, "64 join game"], ["o", 0x65, "65 → others: a player joined"],
         ["c", 0xA2, "A2 quest counter"], ["c", 0x10, "10 pick a quest"], ["s", 0x44, "44 open file ×2"], ["s", 0x13, "13 file chunks"],
         ["c", 0x60, "60 6x0A enemy hit"], ["o", 0x60, "60 → others + scored"]]},
];
const G_SECTIONS = [
  ["big", "The big picture"], ["journey", "A player's journey"], ["packet", "Anatomy of a packet"],
  ["rooms", "Lobbies & games"], ["relay", "The switchboard"], ["telemetry", "Keeping score"],
  ["inside", "Inside the process"], ["disk", "What it remembers"], ["next", "Where to go next"],
];

// ------------------------------------------------------------ live helpers ---
const gDir = r => r.from ? "relay" : r.dir === "C->S" ? "recv" : "send";
const gDirLabel = {recv: "client → server", send: "server → client", relay: "relayed"};
function gStepOf(r) {
  if (r.command === 0x17 || r.command === 0x02) return "hello";
  switch (r.stage) {
    case "login": return "gate";
    case "ship": case "block": return "ship";
    case "lobby": return "lobby";
    case "game": return "game";
  }
  return null;
}
const G_GAMECMDS = new Set([0x60, 0x62, 0x6C, 0x6D]);
// Pings and movement are most of the traffic; the guide hides them by default.
const gChatty = r => r.command === 0x1D || /SetPosition|Walk|Run|StopMoving|Turn/.test(r.name || "");
function gKeep(r) {
  G.packets.push(r);
  G.mixLog.push([new Date(r.time).getTime(), gDir(r), hx(r.command) + " " + r.name]);
  // Relayed copies would count each subcommand once per receiver: count what clients sent.
  if (G_GAMECMDS.has(r.command) && gDir(r) === "recv") for (const f of r.fields || []) {
    const m = f.n === "subcommand" && /^6x([0-9A-F]{2})/.exec(f.v);
    if (m) G.subLog.push([new Date(r.time).getTime(), parseInt(m[1], 16)]);
  }
  if (!gChatty(r)) G.notable.push(r);
  const st = gStepOf(r);
  if (st) {
    G.lastSeen[st] = {time: r.time, rec: r};
    if (!gChatty(r)) {
      (G.byStep[st] ||= []).push(r);
      if (G.byStep[st].length > 8) G.byStep[st].shift();
    }
  }
  return st;
}
const gPlayers = () => (SNAP && SNAP.players) || [];
const gRooms = () => (SNAP && SNAP.rooms) || [];
const gAgo = t => { const s = Math.max(0, Math.round((Date.now() - new Date(t)) / 1000)); return s < 60 ? `${s}s ago` : s < 3600 ? `${Math.floor(s / 60)}m ago` : `${Math.floor(s / 3600)}h ago`; };
function gCountStage(st) {
  const want = Array.isArray(st) ? st : [st];
  return gPlayers().filter(p => want.includes(p.stage)).length;
}

// ------------------------------------------------------------------ build ---
function gSection(id, n, title, lede, body) {
  return `<section class="g-sec card" id="gs-${id}"><div class="g-sh"><span class="g-num">${n}</span><h2>${title}</h2></div>
    <p class="g-lede">${lede}</p>${body}</section>`;
}
function gBuild() {
  const steps = G_STEPS.map(s => `<button class="g-step" data-step="${s.id}">
      <span class="g-sn">${s.n}</span><b>${s.title}</b><span class="sub">${s.where}</span>
      <span class="g-here" id="gs-here-${s.id}"></span>
      <span class="g-chips">${s.seq.filter(r => r[1] !== "").map(r => r[1]).filter((c, i, a) => a.indexOf(c) === i)
        .map(c => `<i class="g-chip" data-cmd="${c}">${hx(c)}</i>`).join("")}</span></button>`).join("");
  $("tab-guide").innerHTML = `<div class="g-wrap">
  <div class="g-hero">
    <div><h1>How BoGoma works</h1>
      <p>BoGoma is a private server for <b>Phantasy Star Online Ver.2</b> on the Sega Dreamcast. This page walks through what it does, from
      the moment a Dreamcast looks up Sega's address to a party fighting through a quest, using what is happening on <b>this server right now</b>.
      Click the diagrams: every box and step explains itself.</p></div>
    <div class="g-strip" id="g-strip"></div>
  </div>
  <nav class="g-toc">${G_SECTIONS.map(([id, t], i) => `<a href="#gs-${id}" data-g="${id}">${i + 1}. ${t}</a>`).join("")}</nav>

  ${gSection("big", 1, "The big picture",
    "A Dreamcast finds BoGoma through DNS, logs in at the <b>login gate</b>, is redirected to a <b>ship</b>, and plays in <b>lobbies and games</b>. All of it updates one shared <b>World</b>, which publishes events to this dashboard and writes records to disk. Dots are real packets, moving as they happen: <span class=\"g-k recv\">client → server</span> <span class=\"g-k send\">server → client</span> <span class=\"g-k relay\">relayed to other players</span>.",
    `<div class="g-two"><div class="g-dia"><svg id="g-arch" viewBox="0 0 1000 440" role="img" aria-label="Architecture diagram"></svg></div>
     <div class="g-info" id="g-node"></div></div>`)}

  ${gSection("journey", 2, "A player's journey",
    "Six steps take a player from the title screen to a quest. The number under each step is how many players are at that stage now; a packet code lights up whenever that packet crosses the server.",
    `<div class="g-steps">${steps}</div>
     <div class="g-toolbar"><button class="btn sec2 small" id="g-play">▶ Play the journey</button><span class="sub" id="g-playnote"></span></div>
     <div class="g-two g-two-even" id="g-stepbody"></div>`)}

  ${gSection("packet", 3, "Anatomy of a packet",
    "Every message is a <b>packet</b>: a 4-byte header (command, flag, size) and a body, padded to a multiple of 4 bytes. Below is a real packet from this server, decoded field by field. Point at a byte to see which field it belongs to. Passwords and keys are blanked before the server stores anything.",
    `<div class="g-two"><div>
       <div class="g-toolbar"><label><input type="checkbox" id="g-follow" checked> follow the newest packet</label>
         <label><input type="checkbox" id="g-hidemove" checked> skip pings and movement</label>
         <label><input type="checkbox" id="g-wire"> show it as it travels on the wire (encrypted)</label></div>
       <div id="g-pkt"></div></div>
       <div><div class="g-info"><h3>Recent packets</h3><div class="sub">click one to dissect it</div><div id="g-pktlist"></div></div>
       <div class="g-info" style="margin-top:12px"><h3>The cipher</h3><div id="g-cipher"></div></div></div></div>`)}

  ${gSection("rooms", 4, "Lobbies & games",
    "Ships hold blocks, blocks hold rooms. A <b>lobby</b> has 12 slots; a <b>game</b> has 4, a difficulty and maybe a quest. The slot number is the player's <i>client id</i>: packets to one player (62, 6D) put it in the header's flag byte. ★ marks the leader, who decides things like item drops.",
    `<div id="g-rooms"></div>`)}

  ${gSection("relay", 5, "The server is a switchboard",
    "PSO Ver.2 runs the game on the Dreamcasts. Monsters, hits and physics are computed by the clients, which tell each other what happened through <b>subcommands</b> packed inside packets 60, 62, 6C and 6D. The server forwards them to the right players, and reads them on the way through to keep score.",
    `<div class="g-two g-two-even"><div class="g-dia"><svg id="g-sw" viewBox="0 0 420 260" role="img" aria-label="Relay diagram"></svg></div>
     <div><h3 class="g-h3">Traffic in the last 60 seconds</h3><div id="g-mix"></div>
     <h3 class="g-h3" style="margin-top:14px">Busiest packet types</h3><div id="g-topcmd"></div></div></div>`)}

  ${gSection("telemetry", 6, "Keeping score",
    "Because the clients do the fighting, the server learns about combat by listening. Subcommand <code>6x0A</code> says “enemy #34 has now taken <i>N</i> damage in total”; the server subtracts the last total to get each hit and counts a kill when the dead flag (0x800) appears. Player hits (6x4B/4C) carry the new HP, deaths are 6x4D, pickups 6x59.",
    `<div class="g-two g-two-even"><div id="g-worked"></div><div><h3 class="g-h3">Live from games on this server</h3><div class="feed" id="g-combat" style="max-height:260px"></div></div></div>
     <h3 class="g-h3" style="margin-top:18px">How do monsters stay in sync?</h3>
     <p class="g-lede" style="margin-top:0">They mostly don't, and don't need to. There is no packet for “this Booma walked here” or “this Booma is chasing player 2”.
       Each Dreamcast runs every monster's AI itself. The four copies agree closely because they start from the same things, see the same players,
       and share every outcome that matters. Bosses are the exception: they announce each move. <span class="sub">(Read from newserv's protocol notes; the next step is to confirm on a real Dreamcast.)</span></p>
     <div class="g-sync" id="g-sync"></div>`)}

  ${gSection("inside", 7, "Inside the process",
    "One Go program, no database. Each connection gets its own goroutine that reads, decrypts and handles packets. Every packet in either direction also passes one hook that records it for the packet log, the recordings and this page.",
    `<div class="g-dia"><svg id="g-pipe" viewBox="0 0 1000 230" role="img" aria-label="Packet pipeline"></svg></div>
     <div class="g-two g-two-even" style="margin-top:12px"><div><h3 class="g-h3">Packets per second <span class="sub">last 3 minutes, sampled every 2 s</span></h3><div id="g-spark"></div></div>
     <div class="ov-tiles" id="g-rt"></div></div>`)}

  ${gSection("disk", 8, "What it remembers",
    "Everything worth keeping lives under the <code>data/</code> directory. Nothing else is needed to move the server to another machine.",
    `<div id="g-disk"></div>`)}

  ${gSection("next", 9, "Where to go next",
    "Each part of this tour has a full view elsewhere on the dashboard.",
    `<div class="g-next">${[
      ["sessions", "Players & rooms", "who is online, where, and the live chat"],
      ["watch", "Watch", "the emulator's screen, narrated"],
      ["network", "Network map", "every connection as a tree, packets as dots"],
      ["packets", "Packets", "every packet with its hex and fields"],
      ["combat", "Combat", "damage, kills and the leaderboard"],
      ["history", "Recorded games", "replay any past game"],
      ["players", "All characters", "lifetime stats per character"],
      ["controls", "Settings", "banner, ships, rates, quests — applied live"],
    ].map(([t, l, d]) => `<a class="g-go" onclick="showTab('${t}')"><b>${l} →</b><span class="sub">${d}</span></a>`).join("")}</div>
     <p class="sub" style="margin-top:12px">For the byte-level details, read <code>docs/PROTOCOL_WALKTHROUGH.md</code> in the repository.</p>`)}
  </div>`;

  $("tab-guide").querySelectorAll(".g-step").forEach(b => b.onclick = () => { gStopPlay(); gSelectStep(b.dataset.step); });
  $("tab-guide").querySelectorAll(".g-toc a").forEach(a => a.onclick = e => { e.preventDefault(); $("gs-" + a.dataset.g).scrollIntoView({behavior: "smooth"}); });
  $("g-play").onclick = () => G.playTimer ? gStopPlay() : gStartPlay();
  $("g-follow").onchange = e => { if (e.target.checked) { G.pick = null; G.pickRec = null; gRenderPacket(); } };
  $("g-wire").onchange = e => { G.wire = e.target.checked; gRenderPacket(); };
  $("g-hidemove").onchange = e => { G.hideMove = e.target.checked; gPktT = 0; gRenderPacket(); };
  gBuildArch(); gBuildSwitch(); gBuildPipe();
  gSelectNode(G.node); gSelectStep(G.step);
  gRenderCipher(); gRenderWorked();
  G.built = true;
}

// ------------------------------------------------------------ 1. diagram ---
const G_W = 168, G_H = 78;
function gEdgePts(a, b) {
  // From the edge of box a to the edge of box b, along the centre line.
  const A = G_NODES[a], B = G_NODES[b];
  const clip = (P, Q) => {
    const dx = Q.x - P.x, dy = Q.y - P.y;
    const t = Math.min(dx ? (G_W / 2 + 4) / Math.abs(dx) : Infinity, dy ? (G_H / 2 + 4) / Math.abs(dy) : Infinity);
    return {x: P.x + dx * t, y: P.y + dy * t};
  };
  return [clip(A, B), clip(B, A)];
}
function gBuildArch() {
  const svg = $("g-arch");
  let h = `<defs><marker id="g-ar" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0L10,5L0,10z" fill="#4b5869"/></marker></defs>`;
  for (const [a, b, lbl] of G_EDGES) {
    const [p, q] = gEdgePts(a, b);
    h += `<line class="g-edge${lbl ? " dashed" : ""}" x1="${p.x}" y1="${p.y}" x2="${q.x}" y2="${q.y}" marker-end="url(#g-ar)"${a === "dc" ? ' marker-start="url(#g-ar)"' : ""}/>`;
    if (lbl) h += `<text class="g-elbl" x="${(p.x + q.x) / 2 + 8}" y="${(p.y + q.y) / 2}">19 ${lbl}</text>`;
  }
  h += `<g id="g-pulses"></g>`;
  for (const [id, n] of Object.entries(G_NODES)) {
    h += `<g class="g-node" data-node="${id}" transform="translate(${n.x - G_W / 2},${n.y - G_H / 2})" tabindex="0">
      <rect width="${G_W}" height="${G_H}" rx="10"/>
      ${gIconAt(n.icon, 12, 12, 24)}
      <text class="g-nt" x="44" y="25">${n.title}</text>
      <text class="g-ns" x="44" y="42" id="g-ns-${id}">${n.sub}</text>
      <text class="g-nl" x="14" y="64" id="g-nl-${id}"></text></g>`;
  }
  svg.innerHTML = h;
  svg.querySelectorAll(".g-node").forEach(g => {
    g.onclick = () => gSelectNode(g.dataset.node);
    g.onkeydown = e => { if (e.key === "Enter" || e.key === " ") gSelectNode(g.dataset.node); };
  });
}
function gNodeLive(id) {
  const P = gPlayers(), R = gRooms(), rt = SNAP ? SNAP.runtime : {};
  const real = P.filter(p => !p.bot).length, bots = P.length - real;
  const lobbies = R.filter(r => r.kind !== "game").length, games = R.length - lobbies;
  switch (id) {
    case "dc": return [`${real} online${bots ? ` + ${bots} bot${bots > 1 ? "s" : ""}` : ""}`,
      P.length ? P.slice(0, 8).map(p => `<li><b>${esc(p.name || "(logging in)")}</b> <span class="sub">${esc(p.addr)} · ${esc(p.stage)}</span></li>`).join("") : ""];
    case "dns": return [G.dns.length ? `${G.dns.length} lookup${G.dns.length > 1 ? "s" : ""} seen` : "no lookups yet",
      G.dns.slice(-6).reverse().map(q => `<li><span class="mono">${esc(q.Name)}</span> <span class="sub">from ${esc(q.From)} → ${q.Answered ? esc(q.IP) : "no such host"}</span></li>`).join("")];
    case "gate": return [`${gCountStage("login")} at the gate`, CFG ? `<li>listening on TCP ${CFG.network.login_ports.join(", ")}</li>` : ""];
    case "ship": {
      const n = gCountStage(["ship", "block", "lobby", "game"]);
      return [`${n} on ship${CFG && CFG.ships.length > 1 ? "s" : ""}`,
        CFG ? CFG.ships.map((s, i) => `<li><b>${esc(s.name)}</b> <span class="sub">TCP ${CFG.network.ship_port + i} · ${s.blocks.length} block${s.blocks.length > 1 ? "s" : ""} · ${P.filter(p => p.ship === i).length} players</span></li>`).join("") : ""];
    }
    case "rooms": return [`${lobbies} lobb${lobbies === 1 ? "y" : "ies"} · ${games} game${games === 1 ? "" : "s"}`,
      R.map(r => `<li><b>${esc(r.label)}</b> <span class="sub">${r.kind} · ${(r.members || []).length} player${(r.members || []).length === 1 ? "" : "s"}${r.quest ? " · quest " + esc(r.quest) : ""}</span></li>`).join("")];
    case "world": return [`${P.length} players · ${R.length} rooms`,
      SNAP ? `<li>${(SNAP.chat || []).length} recent chat lines, ${(SNAP.combat || []).length} combat events, ${(SNAP.guild_cards || []).length} guild cards known</li>` : ""];
    case "broker": return [`${rt.sse_clients ?? 0} subscribers`, `<li>${rt.packet_stream ? "packet events on (someone is watching)" : "packet events off"}</li>`];
    case "dash": return [`${rt.sse_clients ?? 0} live connections`, `<li>snapshot every 2 s, events as they happen</li>`];
    case "disk": {
      const o = G.ov;
      return [o ? `${o.recorded.games} recordings` : "…",
        o ? `<li>${o.lifetime.characters} character records</li><li>${ovBytes(o.recorded.bytes)} of game recordings</li>` : ""];
    }
  }
  return ["", ""];
}
function gRenderArch() {
  for (const id of Object.keys(G_NODES)) {
    const el = $("g-nl-" + id);
    if (el) el.textContent = gNodeLive(id)[0];
  }
  if (CFG) {
    $("g-ns-gate").textContent = "TCP " + CFG.network.login_ports.slice(0, 3).join(", ") + (CFG.network.login_ports.length > 3 ? "…" : "");
    $("g-ns-ship").textContent = `${CFG.ships.length} ship${CFG.ships.length > 1 ? "s" : ""} · TCP ${CFG.network.ship_port}+`;
    $("g-ns-dash").textContent = "HTTP " + CFG.network.dashboard_addr;
    $("g-ns-dns").textContent = CFG.network.dns_enabled ? "UDP " + CFG.network.dns_addr : "disabled";
  }
  gRenderNodeInfo();
}
function gSelectNode(id) {
  G.node = id;
  document.querySelectorAll("#g-arch .g-node").forEach(g => g.classList.toggle("sel", g.dataset.node === id));
  gRenderNodeInfo();
}
function gRenderNodeInfo() {
  const n = G_NODES[G.node], [live, list] = gNodeLive(G.node);
  $("g-node").innerHTML = `<h3>${gIcon(n.icon, 18)} ${n.title}</h3><p>${n.what}</p>
    <div class="g-live"><span class="g-dot"></span><b>Now:</b> ${esc(live)}</div>${list ? `<ul class="g-ul">${list}</ul>` : ""}
    <div class="sub" style="margin-top:8px">Code: <code>${n.code}</code></div>
    <a class="ov-go g-open" onclick="showTab('${n.tab}')">Open the full view →</a>`;
}
// Packets move along the diagram's edges as dots.
function gPulse(path, kind) {
  if (G.pulses.length > 40 || document.hidden) return;
  G.pulses.push({path, kind, t0: performance.now()});
  if (!G.raf) G.raf = requestAnimationFrame(gAnimate);
}
function gAnimate(now) {
  const layer = $("g-pulses");
  G.raf = 0;
  if (!layer || !G.on) { G.pulses = []; return; }
  const segT = 380;
  let h = "";
  G.pulses = G.pulses.filter(p => now - p.t0 < segT * (p.path.length - 1));
  for (const p of G.pulses) {
    const t = (now - p.t0) / segT, i = Math.floor(t), f = t - i;
    const [a, b] = gEdgeBetween(p.path[i], p.path[i + 1]);
    h += `<circle class="g-pulse ${p.kind}" r="6" cx="${a.x + (b.x - a.x) * f}" cy="${a.y + (b.y - a.y) * f}"/>`;
  }
  layer.innerHTML = h;
  if (G.pulses.length) G.raf = requestAnimationFrame(gAnimate);
}
function gEdgeBetween(a, b) {
  const fwd = G_EDGES.find(e => e[0] === a && e[1] === b);
  if (fwd) return gEdgePts(a, b);
  const [p, q] = gEdgePts(b, a);
  return [q, p];
}
function gPulseFor(r) {
  const hub = r.stage === "login" || r.ship < 0 ? "gate" : "ship";
  const k = gDir(r);
  if (k === "recv") gPulse(r.stage === "lobby" || r.stage === "game" ? ["dc", "ship", "rooms"] : ["dc", hub], k);
  else if (k === "send") gPulse([hub, "dc"], k);
  else gPulse(["dc", "ship", "rooms", "ship", "dc"], k);
}

// ------------------------------------------------------------ 2. journey ---
function gSelectStep(id) {
  G.step = id;
  const s = G_STEPS.find(x => x.id === id);
  document.querySelectorAll(".g-step").forEach(b => b.classList.toggle("sel", b.dataset.step === id));
  const rows = s.seq, rh = 30, top = 46, H = top + rows.length * rh + 10;
  const W = 560, L = 80, R = 480, M = W / 2;
  let svg = `<svg viewBox="0 0 ${W} ${H}" class="g-seq" role="img" aria-label="Packet sequence for ${s.title}">
    <defs><marker id="g-sa" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M0,0L10,5L0,10z" fill="context-stroke"/></marker></defs>
    ${gIconAt("pad", L - 58, 4, 20)}<text class="g-lifeh" x="${L - 32}" y="19">Dreamcast</text>${gIconAt("world", R - 40, 4, 20)}<text class="g-lifeh" x="${R - 14}" y="19">BoGoma</text>
    <line class="g-life" x1="${L}" y1="28" x2="${L}" y2="${H - 4}"/><line class="g-life" x1="${R}" y1="28" x2="${R}" y2="${H - 4}"/>`;
  rows.forEach(([d, cmd, label], i) => {
    const y = top + i * rh + 8, delay = (i * 0.18).toFixed(2);
    if (d === "n") {
      svg += `<g class="g-seqnote" style="animation-delay:${delay}s"><line x1="${L}" x2="${R}" y1="${y + 8}" y2="${y + 8}"/>${gIconAt("lock", M - 92, y - 9, 14)}<text x="${M + 8}" y="${y + 3}" text-anchor="middle">${esc(label)}</text></g>`;
      return;
    }
    const cls = d === "c" ? "recv" : d === "s" ? "send" : "relay";
    const [x1, x2] = d === "c" ? [L + 2, R - 2] : [R - 2, L + 2];
    svg += `<g class="g-msg ${cls}" style="animation-delay:${delay}s" data-cmd="${cmd}"><line x1="${x1}" y1="${y}" x2="${x2}" y2="${y}" marker-end="url(#g-sa)"/>
      <text x="${M}" y="${y - 6}" text-anchor="middle">${esc(label)}</text></g>`;
  });
  svg += `</svg>`;
  $("g-stepbody").innerHTML = `<div class="g-dia g-seqbox">${svg}<div class="sub g-legend"><span class="g-k recv">client → server</span> <span class="g-k send">server → client</span> <span class="g-k relay">server → other players</span></div></div>
    <div class="g-info" id="g-stepinfo"></div>`;
  gRenderStepInfo();
}
// The explanation and live part of the selected step; refreshed on its own so
// the sequence diagram's animation is not restarted.
function gRenderStepInfo() {
  const box = $("g-stepinfo");
  if (!box) return;
  const id = G.step, s = G_STEPS.find(x => x.id === id), ls = G.lastSeen[id];
  const live = (G.byStep[id] || []).slice(-6).reverse();
  const here = s.stage ? gPlayers().filter(p => (Array.isArray(s.stage) ? s.stage : [s.stage]).includes(p.stage)) : [];
  box.innerHTML = `<h3>${s.n}. ${s.title} <span class="sub">${esc(s.where)}</span></h3><p>${s.text}</p>
    <div class="g-live"><span class="g-dot"></span><b>Now:</b> ${s.stage ? `${here.length} player${here.length === 1 ? "" : "s"} at this stage${here.length ? ": " + here.slice(0, 6).map(p => esc(p.name || "#" + p.session_id)).join(", ") : ""}`
      : id === "dns" ? (G.dns.length ? `last lookup ${esc(G.dns[G.dns.length - 1].Name)}` : (CFG && !CFG.network.dns_enabled ? "the DNS server is disabled in the settings" : "no DNS lookups since this page opened")) : ls ? `last handshake ${gAgo(ls.time)}` : "no new connections since this page opened"}</div>
    ${live.length ? `<h4 class="g-h4">Seen on this server <span class="sub">(pings and movement left out)</span></h4>${live.map(gPktRow).join("")}` : id === "dns" ? "" : `<div class="empty">No packets from this step since the page opened. Connect a Dreamcast or run <code>go run ./cmd/mockclient -scenario combat -n 3</code>.</div>`}
    <a class="ov-go g-open" onclick="showTab('${s.tab}')">Open the full view →</a>`;
  box.querySelectorAll(".g-prow").forEach(el => el.onclick = () => gPick(+el.dataset.seq));
}
function gRenderStepCounts() {
  for (const s of G_STEPS) {
    const el = $("gs-here-" + s.id);
    if (!el) continue;
    if (s.stage) { const n = gCountStage(s.stage); el.textContent = `${n} here now`; el.classList.toggle("on", n > 0); }
    else if (s.id === "dns") { el.textContent = `${G.dns.length} lookups`; el.classList.toggle("on", G.dns.length > 0); }
    else { const l = G.lastSeen.hello; el.textContent = l ? `last ${gAgo(l.time)}` : "waiting"; el.classList.toggle("on", !!l); }
  }
}
function gFlash(stepId, cmd) {
  const b = document.querySelector(`.g-step[data-step="${stepId}"]`);
  if (!b) return;
  b.classList.remove("blink"); void b.offsetWidth; b.classList.add("blink");
  const chip = b.querySelector(`.g-chip[data-cmd="${cmd}"]`);
  if (chip) { chip.classList.remove("hot"); void chip.offsetWidth; chip.classList.add("hot"); }
  if (G.step === stepId) {
    const m = document.querySelectorAll(`#g-stepbody .g-msg[data-cmd="${cmd}"]`);
    m.forEach(x => { x.classList.remove("hot"); void x.getBBox; x.classList.add("hot"); setTimeout(() => x.classList.remove("hot"), 700); });
  }
}
function gStartPlay() {
  let i = G_STEPS.findIndex(s => s.id === G.step);
  const tick = () => { gSelectStep(G_STEPS[i].id); $("g-playnote").textContent = `step ${i + 1} of ${G_STEPS.length}`; i = (i + 1) % G_STEPS.length; };
  i = 0; tick();
  G.playTimer = setInterval(tick, 4500);
  $("g-play").textContent = "■ Stop";
}
function gStopPlay() {
  clearInterval(G.playTimer); G.playTimer = 0;
  if ($("g-play")) { $("g-play").textContent = "▶ Play the journey"; $("g-playnote").textContent = ""; }
}

// ------------------------------------------------------------- 3. packet ---
function gPktRow(r) {
  const k = gDir(r);
  return `<div class="g-prow${G.pick === r.seq ? " sel" : ""}" data-seq="${r.seq}"><span class="dir ${k}">${k.toUpperCase()}</span>
    <span class="cmd">${hx(r.command)}</span> <span class="nm">${esc(r.name)}</span> <span class="who">${esc(r.player || "s" + r.session)}${r.from_name ? " ← " + esc(r.from_name) : ""}</span>
    <span class="t" style="margin-left:auto">${tm(r.time)}</span><div class="sum">${esc(r.summary || "")}</div></div>`;
}
function gPick(seq) {
  const all = G.packets.concat(G.notable, ...Object.values(G.byStep));
  G.pick = seq; G.pickRec = all.find(r => r.seq === seq) || null; $("g-follow").checked = false;
  gRenderPacket(); $("gs-packet").scrollIntoView({behavior: "smooth", block: "start"});
}
const gList = () => G.hideMove && G.notable.length ? G.notable : G.packets;
function gCurrentPacket() {
  if (G.pick != null && G.pickRec) return G.pickRec;
  const list = gList();
  for (let i = list.length - 1; i >= 0; i--) {
    const r = list[i];
    if (r.fields && r.fields.length > 2 && r.size <= 512) return r;
  }
  return list[list.length - 1];
}
const G_FIELD_COLORS = ["#2f4b7c", "#5b3a6e", "#2a5d4f", "#6b4a1f", "#20506b", "#6b2f3f", "#4b5a1f", "#3b3f7a"];
function gRenderPacket() {
  const box = $("g-pkt");
  if (!box) return;
  const r = gCurrentPacket();
  $("g-pktlist").innerHTML = gList().slice(-9).reverse().map(gPktRow).join("") || `<div class="empty">waiting for packets…</div>`;
  $("g-pktlist").querySelectorAll(".g-prow").forEach(el => el.onclick = () => gPick(+el.dataset.seq));
  if (!r) { box.innerHTML = `<div class="empty">No packets yet. As soon as a client talks to the server, one appears here.</div>`; return; }
  const raw = (r.hex.match(/../g) || []).map(b => parseInt(b, 16));
  const bytes = G.wire ? gEncrypt(raw.slice(0, raw.length & ~3), G.seed).out.concat(raw.slice(raw.length & ~3)) : raw;
  // Which field each byte belongs to (first match wins; nested groups exist).
  const owner = new Array(raw.length).fill(-1);
  const fields = (r.fields || []).filter(f => f.l > 0);
  fields.forEach((f, i) => { for (let j = f.o; j < f.o + f.l && j < owner.length; j++) if (owner[j] < 0) owner[j] = i; });
  const k = gDir(r);
  const size = raw.length >= 4 ? raw[2] | raw[3] << 8 : r.size;
  const head = `<div class="g-hdr">
    ${[["command", hx(raw[0] ?? r.command), `${esc(r.name)} — says what the packet is`],
       ["flag", hx(raw[1] ?? r.flag), "a small extra number: a count, a target client, a result"],
       ["size", `${hx(raw[2] ?? 0)} ${hx(raw[3] ?? 0)}`, `${size} bytes, little-endian, header included`]]
      .map(([n, v, d], i) => `<div class="g-hb${i === 2 ? " w2" : ""}"><span class="g-hv${G.wire ? " enc" : ""}">${G.wire ? bytes.slice(i, i === 2 ? 4 : i + 1).map(hx).join(" ") : v}</span><b>${n}</b><span class="sub">${d}</span></div>`).join("")}
    <div class="g-hb body"><span class="g-hv">…</span><b>body</b><span class="sub">${Math.max(0, size - 4)} bytes of fields</span></div></div>`;
  let grid = "";
  for (let i = 0; i < bytes.length; i += 16) {
    grid += `<div class="g-hxr"><span class="hx-off">${i.toString(16).padStart(4, "0")}</span>`;
    for (let j = i; j < Math.min(i + 16, bytes.length); j++) {
      const o = owner[j], c = o >= 0 ? G_FIELD_COLORS[o % G_FIELD_COLORS.length] : "transparent";
      grid += `<span class="g-b${o < 0 ? " nf" : ""}" data-f="${o}" style="background:${c}" title="${o >= 0 ? esc(fields[o].n + " = " + fields[o].v) : "padding / undecoded"}">${hx(bytes[j])}</span>`;
    }
    grid += `</div>`;
  }
  const ftab = fields.slice(0, 40).map((f, i) => `<tr data-f="${i}"><td><span class="sw" style="background:${G_FIELD_COLORS[i % G_FIELD_COLORS.length]}"></span><span class="mono sub">${f.o.toString(16).padStart(3, "0")}</span></td><td>${esc(f.n)}</td><td class="val">${esc(f.v)}</td></tr>`).join("");
  box.innerHTML = `<div class="g-ptitle"><span class="dir ${k}">${k.toUpperCase()}</span> <span class="cmd">${hx(r.command)}</span> <b>${esc(r.name)}</b>
      <span class="sub">${esc(gDirLabel[k])} · ${esc(r.player || "session " + r.session)}${r.from_name ? " (from " + esc(r.from_name) + ")" : ""} · ${esc(r.stage || "")}${r.room ? " · " + esc(r.room) : ""} · ${tm(r.time)}</span></div>
    <div class="g-psum">${esc(r.summary || "")}</div>${head}
    ${G.wire ? `<div class="g-wirenote">${gIcon("lock", 14)} Encrypted with seed <span class="mono">${hx8(G.seed)}</span>: this is what a network sniffer would see. Without the seed from the welcome packet it is noise.</div>` : ""}
    <div class="g-pbody"><div class="g-hx">${grid}${r.truncated ? `<div class="sub">(long packet: the rest is cut off in the log)</div>` : ""}</div>
    <div class="pd-fields"><table>${ftab || `<tr><td class="empty">no decoded fields</td></tr>`}</table>${fields.length > 40 ? `<div class="sub">${fields.length - 40} more fields on the Packets tab</div>` : ""}</div></div>`;
  const hl = (f, on) => box.querySelectorAll(`[data-f="${f}"]`).forEach(x => x.classList.toggle("hl", on));
  box.querySelectorAll("[data-f]").forEach(el => {
    if (el.dataset.f === "-1") return;
    el.onmouseenter = () => hl(el.dataset.f, true); el.onmouseleave = () => hl(el.dataset.f, false);
  });
}
function gRenderCipher() {
  const keys = []; const next = gCipher(G.seed);
  for (let i = 0; i < 4; i++) keys.push(next());
  const ok = gFirstWord(G.seed) === keys[0] && gCipher(0)() === 0x61E68846;
  $("g-cipher").innerHTML = `<p class="sub" style="margin-top:0">Each connection starts with two random 32-bit seeds in the plain-text welcome packet, one per direction. Each seed drives a
    lagged-Fibonacci number generator (lags 24 and 55); every 4 bytes are XORed with its next 32-bit output. Encrypting and decrypting are the same step.</p>
    <div class="row" style="align-items:center"><div><label>Seed (hex)</label><input id="g-seed" class="mono" value="${hx8(G.seed)}" maxlength="8"></div>
      <div style="flex:0"><button class="btn sec2 small" id="g-rnd" style="margin-top:22px">${gIcon("dice", 14)} random</button></div></div>
    <table class="g-keys"><tr><th>word</th><th>keystream</th></tr>${keys.map((k, i) => `<tr><td>${i + 1}</td><td class="mono">${hx8(k)}</td></tr>`).join("")}</table>
    <div class="sub">${ok ? "✓ matches the server's own test vectors (seed 0 → 61E68846)" : "✗ self-test failed"}. Real seeds are never stored, so the demo uses yours; tick “on the wire” to apply it to the packet.</div>`;
  $("g-seed").onchange = e => { const v = parseInt(e.target.value, 16); if (!isNaN(v)) { G.seed = v >>> 0; gRenderCipher(); if (G.wire) gRenderPacket(); } };
  $("g-rnd").onclick = () => { G.seed = (Math.random() * 2 ** 32) >>> 0; gRenderCipher(); if (G.wire) gRenderPacket(); };
}

// -------------------------------------------------------------- 4. rooms ---
function gSlots(n, members, leader, sessions) {
  const by = {};
  (members || []).forEach((m, i) => { const c = m.indexOf(":"); by[+m.slice(0, c)] = {name: m.slice(c + 1), session: (sessions || [])[i]}; });
  let h = "";
  for (let i = 0; i < n; i++) {
    const m = by[i];
    h += `<div class="g-slot${m ? " full" : ""}" title="client id ${i}${m ? ": " + esc(m.name) : " (free)"}"><span class="g-cid">${i}</span>${m ? `<b>${esc(m.name)}</b>${i === leader ? '<span class="g-lead">★</span>' : ""}` : ""}</div>`;
  }
  return h;
}
function gRenderRooms() {
  const R = gRooms();
  if (!R.length) {
    $("g-rooms").innerHTML = `<div class="sub" style="margin-bottom:8px">No one is in a lobby or game right now. This is what one of each looks like:</div>
      <div class="g-roomgrid g-ghost"><div class="g-room"><h4>${gIcon("rooms")} Lobby 1 <span class="sub">example</span></h4><div class="g-slots s12">${gSlots(12, ["0:Bogo", "3:Rico"], 0)}</div></div>
      <div class="g-room game"><h4>${gIcon("game")} Game “Forest run” <span class="sub">example · Normal</span></h4><div class="g-slots s4">${gSlots(4, ["0:Bogo", "1:Rico"], 0)}</div></div></div>`;
    return;
  }
  const ship = i => CFG && CFG.ships[i] ? CFG.ships[i].name : "Ship " + (i + 1);
  const groups = {};
  R.forEach(r => (groups[`${r.ship}/${r.block}`] ||= []).push(r));
  $("g-rooms").innerHTML = Object.entries(groups).map(([k, rs]) => {
    const [s, b] = k.split("/").map(Number);
    return `<div class="g-tree"><div class="g-branch">${gIcon("ship")} <b>${esc(ship(s))}</b> <span class="sub">→</span> ${gIcon("block")} <b>Block ${b}</b></div><div class="g-roomgrid">${rs.map(r => {
      const game = r.kind === "game";
      return `<div class="g-room${game ? " game" : ""}"><h4>${gIcon(game ? "game" : "rooms")} ${esc(r.label)} <span class="sub">${game ? esc(r.difficulty || "") + (r.quest ? " · quest " + esc(r.quest) : " · free play") : `${(r.members || []).length}/12`} · open ${esc(r.age)}</span>
        <a class="ov-go" onclick="openMatch(${r.id})">match view →</a></h4><div class="g-slots ${game ? "s4" : "s12"}">${gSlots(game ? 4 : 12, r.members, r.leader, r.sessions)}</div></div>`;
    }).join("")}</div></div>`;
  }).join("");
}

// -------------------------------------------------------------- 5. relay ---
function gBuildSwitch() {
  const C = [{x: 70, y: 60, n: "A"}, {x: 70, y: 200, n: "B"}, {x: 350, y: 130, n: "C"}], S = {x: 210, y: 130};
  let h = "";
  C.forEach(c => h += `<line class="g-edge" x1="${c.x}" y1="${c.y}" x2="${S.x}" y2="${S.y}"/>`);
  h += `<g class="g-swsrv"><rect x="${S.x - 52}" y="${S.y - 30}" width="104" height="60" rx="10"/><text x="${S.x}" y="${S.y - 4}" text-anchor="middle">BoGoma</text><text class="sub" x="${S.x}" y="${S.y + 14}" text-anchor="middle">forwards + reads</text></g>`;
  C.forEach(c => h += `<g class="g-swc"><circle cx="${c.x}" cy="${c.y}" r="26"/>${gIconAt("pad", c.x - 15, c.y - 14, 20)}<text x="${c.x + 11}" y="${c.y + 5}" text-anchor="middle">${c.n}</text></g>`);
  h += `<g id="g-swp"></g><text class="g-swcap" x="210" y="250" text-anchor="middle" id="g-swcap"></text>`;
  $("g-sw").innerHTML = h;
  G.sw = {C, S, phase: 0};
}
function gAnimSwitch() {
  // A loop: A sends 60 6x0A (an enemy hit) to the server, which relays it to B and C.
  if (!G.on || !$("g-swp")) return;
  const {C, S} = G.sw, t = (performance.now() % 3000) / 3000;
  let h = "", cap;
  if (t < 0.4) { const f = t / 0.4; h = `<circle class="g-pulse recv" r="8" cx="${C[0].x + (S.x - C[0].x) * f}" cy="${C[0].y + (S.y - C[0].y) * f}"/>`; cap = "A: “I hit enemy #34 — 55 damage total” (60 · 6x0A)"; }
  else if (t < 0.5) { cap = "server: forward to the room, and score it: +25 damage for A"; h = `<circle class="g-pulse recv" r="10" cx="${S.x}" cy="${S.y}"/>`; }
  else { const f = Math.min(1, (t - 0.5) / 0.4); [C[1], C[2]].forEach(c => h += `<circle class="g-pulse relay" r="8" cx="${S.x + (c.x - S.x) * f}" cy="${S.y + (c.y - S.y) * f}"/>`); cap = "B and C receive it and update enemy #34 on their screens"; }
  $("g-swp").innerHTML = h; $("g-swcap").textContent = cap;
  requestAnimationFrame(gAnimSwitch);
}
function gRenderMix() {
  const since = Date.now() - 60000;
  let cut = 0;
  while (cut < G.mixLog.length && G.mixLog[cut][0] < since) cut++;
  if (cut) G.mixLog.splice(0, cut);
  const recent = G.mixLog;
  const c = {recv: 0, send: 0, relay: 0};
  recent.forEach(r => c[r[1]]++);
  const tot = recent.length || 1;
  $("g-mix").innerHTML = recent.length ? `<div class="g-stack">${["recv", "send", "relay"].filter(k => c[k]).map(k =>
      `<i class="${k}" style="flex:${c[k]}" title="${gDirLabel[k]}: ${c[k]} packets (${Math.round(c[k] / tot * 100)}%)"></i>`).join("")}</div>
    <div class="g-stackl">${["recv", "send", "relay"].map(k => `<span><span class="g-k ${k}">${gDirLabel[k]}</span> <b>${c[k]}</b> <span class="sub">${Math.round(c[k] / tot * 100)}%</span></span>`).join("")}</div>
    <div class="sub" style="margin-top:6px">${ovNum(recent.length)} packets in the last minute${c.relay ? ` — ${Math.round(c.relay / tot * 100)}% were one player's data forwarded to another` : ""}.</div>`
    : `<div class="empty">No traffic in the last minute.</div>`;
  const by = {};
  recent.forEach(r => { by[r[2]] = (by[r[2]] || 0) + 1; });
  const rows = Object.entries(by).map(([name, v]) => ({name, v})).sort((a, b) => b.v - a.v).slice(0, 6);
  $("g-topcmd").innerHTML = ovBars(rows, recent.length, `${recent.length} packets in the last minute`);
}

// ---------------------------------------------------------- 6. telemetry ---
function gRenderWorked() {
  $("g-worked").innerHTML = `<h3 class="g-h3">Worked example: three hits on a Booma</h3>
  <table class="g-wtab"><tr><th>Packet A sends</th><th class="num">total so far</th><th class="num">server works out</th><th>result</th></tr>
    <tr><td><span class="mono">60 · 6x0A</span> enemy 34</td><td class="num">12</td><td class="num">12 − 0 = <b>12</b></td><td class="dmg">hit for 12</td></tr>
    <tr><td><span class="mono">60 · 6x0A</span> enemy 34</td><td class="num">30</td><td class="num">30 − 12 = <b>18</b></td><td class="dmg">hit for 18</td></tr>
    <tr><td><span class="mono">60 · 6x0A</span> enemy 34, flag 0x800</td><td class="num">55</td><td class="num">55 − 30 = <b>25</b></td><td class="kill">hit for 25, defeated</td></tr></table>
  <p class="sub">Which monster is “enemy 34”? Every client builds the same numbered list from the floor's map files when the game starts. With your disc's data,
  the server builds that list too and can put a name on it. The totals feed the Combat tab, each character's lifetime stats and the match view.</p>`;
}
function gRenderCombat() {
  const ev = ((SNAP && SNAP.combat) || []).slice(-8).reverse();
  $("g-combat").innerHTML = ev.length ? ev.map(e => {
    const txt = {damage: `hit ${esc(e.enemy_name || "enemy #" + e.enemy)} for <b>${e.amount}</b>`, kill: `defeated ${esc(e.enemy_name || "enemy #" + e.enemy)}`,
      hit: e.amount ? `took <b>${e.amount}</b> damage` : "was hit", death: "<b>died</b>", revive: "was revived", pickup: `picked up <b>${esc(e.item || "an item")}</b>`}[e.kind] || esc(e.kind);
    const cls = {damage: "dmg", kill: "kill", hit: "hit", death: "death", pickup: "pick"}[e.kind] || "";
    return `<div><span class="t">${tm(e.time)}</span><span class="${cls}">${esc(e.player)} ${txt}</span> <span class="sub">${esc(e.floor || "")}</span></div>`;
  }).join("") : `<div class="empty">No fighting yet. Start a quest (or <code>go run ./cmd/mockclient -scenario combat -n 3</code>) and hits appear here.</div>`;
}

// The monster-sync cards: what is shared, with live counts of each kind of
// subcommand clients sent in the last minute.
const G_SYNC = [
  {t: "Same start", ic: "dns", subs: [], d: "The join-game packet (64) gives every player the same map layouts and the same random seed. Each Dreamcast loads the same enemy files in the same order, so “enemy #34” is the same monster on every screen, and rare monsters come out the same."},
  {t: "Same view of the players", ic: "pad", subs: [0x3E, 0x3F, 0x40, 0x42, 0x20], d: "Every player reports where they are several times a second. Each copy of a monster sees the same players in the same places, so it chases and attacks in nearly the same way everywhere."},
  {t: "Shared outcomes", ic: "game", subs: [0x0A, 0x46, 0x4B, 0x4C, 0x9C, 0x76], d: "The attacker's Dreamcast decides the damage and sends the monster's total damage and state (6x0A: hit, flinched, frozen, dead…), plus what each strike hit (6x46). A player who is hit sends their new HP (6x4B/4C)."},
  {t: "Bosses announce their moves", ic: "broker", subs: [0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19], d: "The Dragon, De Rol Le, Vol Opt and Dark Falz are scripted and long-lived, so they send their phase, attack and target (6x10–6x19). newserv found that marking a boss dead with 6x0A alone breaks its cutscenes."},
  {t: "Snapshot for latecomers", ic: "disk", subs: [0x6B], d: "Someone joining a game in progress gets every enemy's state from the leader (6x6B: flags, damage, drops; no positions), then their Dreamcast runs the monsters from there."},
];
function gRenderSync() {
  const box = $("g-sync");
  if (!box) return;
  const since = Date.now() - 60000;
  let cut = 0;
  while (cut < G.subLog.length && G.subLog[cut][0] < since) cut++;
  if (cut) G.subLog.splice(0, cut);
  const n = {};
  G.subLog.forEach(([, s]) => n[s] = (n[s] || 0) + 1);
  const count = subs => subs.reduce((a, s) => a + (n[s] || 0), 0);
  box.innerHTML = G_SYNC.map(c => `<div class="g-scard">${gIcon(c.ic, 18)} <b>${c.t}</b><p>${c.d}</p>
      ${c.subs.length ? `<div class="g-scount"><b>${ovNum(count(c.subs))}</b> <span class="sub">sent in the last minute · ${c.subs.map(s => "6x" + hx(s)).slice(0, 6).join(" ")}${c.subs.length > 6 ? " …" : ""}</span></div>`
        : `<div class="g-scount"><span class="sub">once per game, in packet 64</span></div>`}</div>`).join("") +
    `<div class="g-scard g-none">${gIcon("rooms", 18)} <b>Monster movement</b><p>No such message exists. Watch the counts on the other cards: positions, damage and boss moves go past, but nothing ever says where an ordinary monster walked.</p>
      <div class="g-scount"><b>0</b> <span class="sub">by design</span></div></div>`;
}

// ------------------------------------------------------------- 7. inside ---
const G_PIPE = [
  {id: "tcp", t: "TCP connection", s: "one goroutine each", x: 20},
  {id: "conn", t: "protocol.Conn", s: "frame + decrypt", x: 185},
  {id: "sess", t: "Session", s: "answers each command", x: 350},
  {id: "world", t: "World", s: "state + telemetry", x: 515},
  {id: "broker", t: "Broker", s: "events, never blocks", x: 680},
  {id: "sse", t: "Browser", s: "SSE /api/events", x: 845},
];
function gBuildPipe() {
  let h = `<defs><marker id="g-pa" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0L10,5L0,10z" fill="#4b5869"/></marker></defs>`;
  G_PIPE.forEach((b, i) => {
    h += `<g class="g-pb"><rect x="${b.x}" y="20" width="140" height="70" rx="9"/><text class="g-nt" x="${b.x + 70}" y="44" text-anchor="middle">${b.t}</text>
      <text class="g-ns" x="${b.x + 70}" y="61" text-anchor="middle">${b.s}</text><text class="g-nl" x="${b.x + 70}" y="80" text-anchor="middle" id="g-pl-${b.id}"></text></g>`;
    if (i < G_PIPE.length - 1) h += `<line class="g-edge" x1="${b.x + 142}" y1="55" x2="${G_PIPE[i + 1].x - 3}" y2="55" marker-end="url(#g-pa)"/>`;
  });
  // The packet hook branch under Conn.
  h += `<line class="g-edge dashed" x1="255" y1="92" x2="255" y2="150" marker-end="url(#g-pa)"/>
    <g class="g-pb hook"><rect x="185" y="152" width="140" height="62" rx="9"/><text class="g-nt" x="255" y="176" text-anchor="middle">Conn.Hook</text><text class="g-ns" x="255" y="193" text-anchor="middle">sees every packet</text></g>
    <line class="g-edge" x1="327" y1="183" x2="512" y2="183" marker-end="url(#g-pa)"/>
    <g class="g-pb hook"><rect x="515" y="152" width="140" height="62" rx="9"/><text class="g-nt" x="585" y="176" text-anchor="middle">PacketLog</text><text class="g-nl" x="585" y="200" text-anchor="middle" id="g-pl-log"></text></g>
    <line class="g-edge" x1="657" y1="183" x2="842" y2="183" marker-end="url(#g-pa)"/>
    <g class="g-pb hook"><rect x="845" y="152" width="140" height="62" rx="9"/><text class="g-nt" x="915" y="176" text-anchor="middle">recordings</text><text class="g-ns" x="915" y="193" text-anchor="middle">data/sessions</text></g>
    <text class="g-elbl" x="420" y="175" text-anchor="middle">describe + mask secrets</text>
    <text class="g-elbl" x="750" y="175" text-anchor="middle">ring · stream · disk</text>`;
  $("g-pipe").innerHTML = h;
}
function gRenderInside() {
  if (!SNAP) return;
  const rt = SNAP.runtime, P = gPlayers();
  const set = (id, v) => { const el = $("g-pl-" + id); if (el) el.textContent = v; };
  set("tcp", `${P.length} connected`); set("conn", `${rt.packets_per_sec} pkt/s`); set("sess", `${P.filter(p => p.stage === "game").length} in games`);
  set("world", `${gRooms().length} rooms`); set("broker", `${rt.sse_clients} subscribers`); set("sse", "you are here");
  set("log", `${ovNum(rt.packets_total)} packets so far`);
  $("g-rt").innerHTML = [
    ovTile("Goroutines", ovNum(rt.goroutines), "lightweight threads, ~2 per connection"),
    ovTile("Memory in use", `${rt.heap_alloc_mb}<small> MB</small>`, `${rt.sys_mb} MB from the OS`),
    ovTile("Packets", ovNum(rt.packets_total), `${ovBytes(rt.bytes_total)} since start`),
    ovTile("Uptime", esc(SNAP.uptime)),
  ].join("");
  gRenderSpark();
}
function gRenderSpark() {
  const d = G.rate, W = 520, H = 120, pad = 22;
  if (d.length < 2) { $("g-spark").innerHTML = `<div class="empty">collecting samples…</div>`; return; }
  const max = Math.max(5, ...d.map(p => p.v)), n = 90;
  const x = i => pad + (W - pad - 6) * (i + n - d.length) / (n - 1), y = v => H - 18 - (H - 30) * v / max;
  const pts = d.map((p, i) => `${x(i).toFixed(1)},${y(p.v).toFixed(1)}`).join(" ");
  $("g-spark").innerHTML = `<svg class="g-sparksvg" viewBox="0 0 ${W} ${H}">
    <line class="g-grid" x1="${pad}" x2="${W}" y1="${y(max)}" y2="${y(max)}"/><line class="g-grid" x1="${pad}" x2="${W}" y1="${y(0)}" y2="${y(0)}"/>
    <text class="g-ax" x="${pad - 4}" y="${y(max) + 4}" text-anchor="end">${max}</text><text class="g-ax" x="${pad - 4}" y="${y(0) + 4}" text-anchor="end">0</text>
    <text class="g-ax" x="${pad}" y="${H - 2}">3 min ago</text><text class="g-ax" x="${W - 4}" y="${H - 2}" text-anchor="end">now</text>
    <polyline class="g-sparkl" points="${pts}"/><g id="g-sparkh"></g><rect x="${pad}" y="0" width="${W - pad}" height="${H}" fill="transparent" id="g-sparkhit"/></svg>`;
  const hit = $("g-sparkhit"), layer = $("g-sparkh");
  hit.onmousemove = e => {
    const r = hit.getBoundingClientRect(), px = (e.clientX - r.left) / r.width * (W - pad) + pad;
    let best = 0;
    d.forEach((p, i) => { if (Math.abs(x(i) - px) < Math.abs(x(best) - px)) best = i; });
    const p = d[best], X = x(best), Y = y(p.v), tx = Math.min(X + 8, W - 120);
    layer.innerHTML = `<line class="g-cross" x1="${X}" x2="${X}" y1="6" y2="${H - 18}"/><circle class="g-sparkdot" cx="${X}" cy="${Y}" r="4"/>
      <rect class="g-tip" x="${tx}" y="4" width="112" height="22" rx="4"/><text class="g-tipt" x="${tx + 6}" y="19">${p.v} pkt/s · ${new Date(p.t).toLocaleTimeString()}</text>`;
  };
  hit.onmouseleave = () => layer.innerHTML = "";
}

// --------------------------------------------------------------- 8. disk ---
async function gLoadOverview() {
  try { G.ov = await (await fetch("/api/overview")).json(); } catch { return; }
  gRenderDisk();
}
function gRenderDisk() {
  const o = G.ov;
  if (!o) return;
  const rows = [
    ["server_config.json", "file", "Everything on the Settings tab: server name, banner, ships and blocks, rates, which quests are offered. Saved atomically; edits from the dashboard or by hand apply live.", CFG ? `server name “${esc(CFG.server_name)}”, ${CFG.ships.length} ship${CFG.ships.length > 1 ? "s" : ""}` : ""],
    ["guild_cards.json", "file", "The secret that turns a player's serial, hardware and name into a stable 8-digit guild card number. Keep it private and back it up: losing it renumbers everyone.", `${(SNAP && SNAP.guild_cards || []).length} cards known this run`],
    ["players/", "folder", "One profile per character (<code>&lt;guild card&gt;.json</code>) plus an event log (<code>.jsonl</code>): time online, floors, kills, damage, items gained and lost.", `${ovNum(o.lifetime.characters)} characters · ${ovNum(o.lifetime.sessions)} logins`],
    ["sessions/", "folder", "Every packet of every game, one file per game, replayable on the History tab. Old ones are pruned by the retention settings.", `${ovNum(o.recorded.games)} games · ${ovBytes(o.recorded.bytes)}`],
    ["quests/", "folder", "Quest files (.bin script + .dat map entities, or a .qst pack). Two quests are built in.", `${ovNum(o.data.quests)} quests offered`],
    ["items/ enemies/ maps/ models/", "disk", "Pictures, names, drop tables, floor plans and character models extracted from your own PSO disc image. Optional: without them the server works, the dashboard just shows fewer pictures.", o.data.items ? `${ovNum(o.data.items)} items · ${ovNum(o.data.enemies)} enemy kinds · ${ovNum(o.data.drop_tables)} drop tables` : "no disc data loaded"],
  ];
  $("g-disk").innerHTML = `<div class="g-files"><div class="g-froot">${gIcon("folder")} data/</div>${rows.map(([f, i, d, live]) =>
    `<div class="g-file"><div class="g-fn">${gIcon(i)} <span class="mono">${f}</span></div><div class="g-fd">${d}</div><div class="g-fl"><span class="g-dot"></span>${live}</div></div>`).join("")}</div>`;
}

// --------------------------------------------------------------- refresh ---
function gStrip() {
  const P = gPlayers(), R = gRooms(), rt = SNAP ? SNAP.runtime : {};
  $("g-strip").innerHTML = [
    ["Players online", P.length], ["Lobbies", R.filter(r => r.kind !== "game").length], ["Games", R.filter(r => r.kind === "game").length],
    ["Packets / s", rt.packets_per_sec ?? 0], ["Uptime", esc(SNAP ? SNAP.uptime : "-")],
  ].map(([l, v]) => `<div class="g-stat"><span class="sub">${l}</span><b>${v}</b></div>`).join("") +
    `<div class="g-stat live"><span class="g-dot"></span><span class="sub">${G.es ? "live from this server" : "connecting…"}</span></div>`;
}
function gOnSnapshot(s) {
  if (s && s.runtime) {
    G.rate.push({t: Date.now(), v: s.runtime.packets_per_sec});
    if (G.rate.length > 90) G.rate.shift();
  }
  if (!G.on || !G.built) return;
  gStrip(); gRenderArch(); gRenderStepCounts(); gRenderRooms(); gRenderCombat(); gRenderSync(); gRenderInside(); gRenderMix();
  gRenderStepInfo();
}
function gOnPackets(list) {
  for (const r of list) {
    const st = gKeep(r);
    if (st) gFlash(st, r.command);
    gPulseFor(r);
  }
  if (G.packets.length > 400) G.packets.splice(0, G.packets.length - 400);
  if (G.notable.length > 100) G.notable.splice(0, G.notable.length - 100);
  if (G.pick == null) gRenderPacketThrottled();
  else $("g-pktlist").innerHTML = gList().slice(-9).reverse().map(gPktRow).join(""), $("g-pktlist").querySelectorAll(".g-prow").forEach(el => el.onclick = () => gPick(+el.dataset.seq));
}
let gPktT = 0;
function gRenderPacketThrottled() {
  // Re-rendering the dissection on every batch would make it impossible to read: at most once every 3 s.
  const now = Date.now();
  if (now - gPktT < 3000) return;
  gPktT = now; gRenderPacket();
}

function gStart() {
  if (!G.built) gBuild();
  G.on = true;
  if (!G.es) {
    G.es = new EventSource("/api/packets/stream?n=300");
    G.es.addEventListener("backlog", e => {
      G.packets = []; G.notable = []; G.byStep = {}; G.mixLog = []; G.subLog = [];
      (JSON.parse(e.data) || []).forEach(gKeep);
      G.packets = G.packets.slice(-400); G.notable = G.notable.slice(-100);
      gPktT = 0; gRenderPacket(); gRenderMix(); gRenderStepInfo(); gRenderStepCounts();
    });
    G.es.addEventListener("packets", e => gOnPackets(JSON.parse(e.data) || []));
  }
  gLoadOverview(); G.ovTimer = setInterval(gLoadOverview, 15000);
  requestAnimationFrame(gAnimSwitch);
  gOnSnapshot(SNAP);
}
function gStop() {
  G.on = false; gStopPlay();
  if (G.es) { G.es.close(); G.es = null; }
  clearInterval(G.ovTimer);
}

document.addEventListener("snapshot", e => gOnSnapshot(e.detail));
document.addEventListener("live:dns", e => { G.dns.push(e.detail.data); if (G.dns.length > 50) G.dns.shift(); if (G.on) { gFlash("dns"); gPulse(["dc", "dns", "dc"], "recv"); gRenderStepCounts(); } });
document.addEventListener("tabchange", e => {
  if (e.detail === "guide") {
    const first = !G.built;
    const qs = G_QS; // the URL as loaded: showTab has already rewritten location
    if (first) {
      if (G_NODES[qs.get("node")]) G.node = qs.get("node");
      if (G_STEPS.some(s => s.id === qs.get("step"))) G.step = qs.get("step");
    }
    gStart();
    const sec = qs.get("g");
    if (first && sec && $("gs-" + sec)) setTimeout(() => $("gs-" + sec).scrollIntoView(), 50);
  } else if (G.on) gStop();
});
