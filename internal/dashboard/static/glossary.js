"use strict";
// "Glossary" tab: the PSO and BoGoma words the rest of the page uses, each
// with a link to where you can see it. Static. Packet names and numbers
// follow newserv's CommandFormats.hh.

// [term, group, definition (HTML), [tab, link text] or null]
const GLOSSARY = [
  // The game
  ["Section ID", "Game", "One of ten colours (Viridia, Greenill, Skyly, Bluefull, Purplenum, Pinkal, Redria, Oran, Yellowboze, Whitill), worked out from the character's name. With the difficulty, it chooses the drop tables the room uses.", ["players", "All characters"]],
  ["Leader", "Game", "The player who owns a room, normally its first member. If the leader leaves, another member takes over. The leader's console rolls every enemy and box drop, using the leader's Section ID.", ["sessions", "Players & rooms"]],
  ["Room / game", "Game", "Up to four players on one ship playing Forest, Caves and the rest. Lobbies hold up to twelve but have no enemies.", ["sessions", "Players & rooms"]],
  ["Difficulty", "Game", "Normal, Hard, Very Hard or Ultimate. Raises enemy stats and picks a different set of drop tables.", null],
  ["Rare", "Game", "An item from the drop tables' rare slots: each enemy has a small chance (often 1 in hundreds or thousands) of dropping one specific item.", ["items", "Items & drop tables"]],
  ["Grind", "Game", "A weapon's +N. Each grinder used from the inventory adds +1 (Monogrinder), +2 (Digrinder) or +3 (Trigrinder), up to that weapon's own maximum from the item table.", ["drops", "Dropped items"]],
  ["Tekker", "Game", "The shop on Pioneer 2 that identifies weapons found with unknown special attacks.", null],
  ["Meseta", "Game", "Money. On the floor it is an item with an amount in place of item data.", null],
  ["Mag", "Game", "The pet that floats behind a character, fed items to grow stats. Stored in the same 20 bytes as any item, and the only kind (with meseta) that uses data2.", ["mags", "Mags"]],
  ["Photon blast", "Game", "A mag's special attack, fired when its gauge fills. A mag holds up to three, in centre, right and left slots, packed into one byte.", ["mags", "Mags"]],
  ["Pioneer 2", "Game", "The town: shops, the Hunter's Guild and the teleporter to Ragol. Its NPCs take the first enemy-slot numbers.", null],
  // The network
  ["Ship / block", "Network", "Servers a player picks after logging in. Each ship has its own lobbies and rooms. BoGoma runs ships on their own ports.", ["network", "Network map"]],
  ["Login gate", "Network", "The first server a console talks to: it checks the serial and access key, then sends the ship list.", ["network", "Network map"]],
  ["Command", "Network", "One message between console and server: a header with a number (like 61 or 60) and a size, then its data. Encrypted on the wire.", ["packets", "Packets"]],
  ["Subcommand (6x)", "Network", "A message from one console to the others, wrapped in command 60, 62, 6C or 6D. The server relays it, so a hit, a drop or a step is something one console says and the rest believe. Written 6xNN, like 6x0A (enemy hit) or 6x5F (item dropped).", ["packets", "Packets"]],
  ["Relay", "Network", "The server copying one client's subcommand to the others in the room. It is how everyone sees the same game without the server simulating it.", ["network", "Network map"]],
  ["Client ID / slot", "Network", "A player's number in a lobby or room, 0 to 3 in games. Subcommands name players by slot, which is how a forged one can name somebody else.", null],
  ["Guild card", "Network", "A player's account number, shown on the card players trade. BoGoma uses it to tie characters and recordings to one person.", ["characters", "Online now & guild cards"]],
  ["Ping", "Network", "Small commands sent to check the connection is still up. The network map can hide them.", ["network", "Network map"]],
  // Items and enemies
  ["Item data (20 bytes)", "Items", "Every item is 12 bytes of data1, a 4-byte item ID and 4 bytes of data2. data1[0] is the kind (weapon, armour, mag, tool), and the rest depends on the kind: grind, specials, attributes, stack size.", ["drops", "Dropped items"]],
  ["Item ID", "Items", "The number that names one item in a room, so a pickup can say which. Two drops with the same ID mean somebody forged one.", ["drops", "Dropped items"]],
  ["Drop table (ITEMPT / ITEMRT)", "Items", "Files on the disc giving each enemy's chance to drop anything and its rare item, per difficulty and Section ID. The leader's console reads them; BoGoma reads them from your disc to compare.", ["items", "Items & drop tables"]],
  ["Item table (ITEMPMT)", "Items", "The disc's file of item stats: names, the highest grind, attack and defence ranges. BoGoma uses it to spot items no game could make.", ["items", "Items & drop tables"]],
  ["Legality check", "Items", "BoGoma's test of a drop or inventory item against the game's limits: illegal (no game could make it) or suspicious (possible but unusual).", ["drops", "Dropped items"]],
  ["6x60 / 6x5F", "Items", "An enemy or box drop. A console asks with 6x60 when an enemy dies or a box breaks; the leader's console rolls the drop and announces it with 6x5F, carrying the 20 item bytes.", ["drops", "Dropped items"]],
  ["Enemy index", "Items", "The slot number of one enemy in a room, counted through every floor's enemy lists. Hits and kills name enemies by index; the disc's map files say which enemy that is.", ["enemies", "Enemies"]],
  // BoGoma
  ["Disc data", "BoGoma", "Files BoGoma extracts from your own PSO disc image (with -disc): item and enemy names, drop tables, maps and character renders. Never downloaded.", ["items", "Items & drop tables"]],
  ["Bot", "BoGoma", "A player the server itself runs, so a room can be tested with nobody online.", ["bots", "Bots"]],
  ["Mock client", "BoGoma", "A test program that logs in over the network like a console. Drawn with a dashed ring on the network map.", ["network", "Network map"]],
  ["Recording", "BoGoma", "Every packet of a game saved to disk, so it can be replayed in Recorded games.", ["history", "Recorded games"]],
  ["Match view", "BoGoma", "One room's map, players, enemies and timeline, live or after the game ends.", ["sessions", "Players & rooms"]],
];

const GL = {q: "", group: "all"};
function renderGlossary() {
  const root = $("tab-glossary");
  if (!root.dataset.built) {
    root.dataset.built = 1;
    const groups = ["all", ...new Set(GLOSSARY.map(g => g[1]))];
    root.innerHTML = `<div class="card"><h2>Glossary <span class="sub">the words this page uses, and where to see each</span></h2>
      <div class="gl-tools"><input id="gl-q" type="search" placeholder="Find a word…" aria-label="Find a word">
      ${groups.map(g => `<button class="btn sec2 small" data-g="${g}">${g === "all" ? "All" : g}</button>`).join("")}</div>
      <dl id="gl-list" class="gl-list"></dl></div>`;
    $("gl-q").addEventListener("input", e => { GL.q = e.target.value.trim().toLowerCase(); renderGlossary(); });
    root.querySelectorAll("[data-g]").forEach(b => b.onclick = () => { GL.group = b.dataset.g; renderGlossary(); });
  }
  root.querySelectorAll("[data-g]").forEach(b => b.classList.toggle("on", b.dataset.g === GL.group));
  const rows = GLOSSARY.filter(([t, g, d]) => (GL.group === "all" || g === GL.group) &&
    (!GL.q || (t + " " + d.replace(/<[^>]+>/g, "")).toLowerCase().includes(GL.q)));
  $("gl-list").innerHTML = rows.length ? rows.map(([t, g, d, see]) => `<div class="gl-row" id="gl-${t.toLowerCase().replace(/[^a-z0-9]+/g, "-")}">
      <dt>${esc(t)} <span class="pill">${g}</span></dt><dd>${d}${see ? ` <a href="#" class="gl-see" onclick="showTab('${see[0]}');return false">See: ${esc(see[1])} →</a>` : ""}</dd></div>`).join("")
    : `<div class="empty">No word matches “${esc(GL.q)}”.</div>`;
}
document.addEventListener("tabchange", e => { if (e.detail === "glossary") renderGlossary(); });
