"use strict";
// "PSO history" tab: the community, the cheaters and how the game's own
// network design let them in, with the packets explained. Static content;
// every claim links to a source in CH_SOURCES. Packet layouts follow
// newserv's CommandFormats.hh and ReceiveSubcommands.cc.

const CH_SOURCES = {
  wiki: ["Wikipedia: Phantasy Star Online", "https://en.wikipedia.org/wiki/Phantasy_Star_Online"],
  newserv: ["newserv README (history, other servers)", "https://github.com/fuzziqersoftware/newserv#history"],
  formats: ["newserv CommandFormats.hh (subcommand formats, protection notes)", "https://github.com/fuzziqersoftware/newserv/blob/master/src/CommandFormats.hh"],
  receive: ["newserv ReceiveSubcommands.cc (server-side checks)", "https://github.com/fuzziqersoftware/newserv/blob/master/src/ReceiveSubcommands.cc"],
  qscript: ["newserv QuestScript.cc (opcode F8B6 check_for_hacking)", "https://github.com/fuzziqersoftware/newserv/blob/master/src/QuestScript.cc"],
  rpgfan: ["RPGFan (2001): Sonic Team begins banning cheaters", "https://classic.rpgfan.com/news/2001/1124.html"],
  ssban: ["Sonic Stadium (May 2001): Sonic Team cracks down on PSO pirates", "https://archive.sonicstadium.org/2001/05/sonic-team-cracks-down-on-pso-pirates"],
  ssbaru: ["Sonic Stadium (June 2002): PSO hacker inadvertently breaks GameCube trial version", "https://www.sonicstadium.org/articles/sega/pso-hacker-accidentally-breaks-gamecube-trial-version-blames-sonic-team-r744/"],
  dcemu: ["DCEmulation forum: PSO Network Trial Edition thread", "https://dcemulation.org/phpBB/viewtopic.php?t=102447&start=20"],
  gh: ["GameHacking.org: Barubary's Dreamcast codes", "https://gamehacking.org/hackers/Barubary/dc"],
  gfaqs: ["GameFAQs: PSO Ver.2 guide by VanilaDragon", "https://gamefaqs.gamespot.com/dreamcast/472540-phantasy-star-online-ver-2/faqs/16666"],
  gfaqs2: ["GameFAQs: PSO Ver.2 miscellaneous information by Thyanura", "https://gamefaqs.gamespot.com/dreamcast/472540-phantasy-star-online-ver-2/faqs/16016"],
  dctalk: ["Dreamcast-Talk forum: PSO v2 cheat codes thread (quoting Barubary)", "https://www.dreamcast-talk.com/forum/viewtopic.php?t=16547&start=10"],
  nwr: ["Nintendo World Report: PSO Episode I & II preview", "https://www.nintendoworldreport.com/preview/3506"],
  gamespot: ["GameSpot (2003): Phantasy Star Offline", "https://www.gamespot.com/articles/phantasy-star-offline/1100-6074200/"],
  sylverant: ["Sylverant", "https://sylverant.net/"],
  kotaku: ["Kotaku (2017): How three kids beat the odds and translated Final Fantasy V", "https://kotaku.com/how-three-kids-beat-the-odds-and-translated-final-fanta-1794628286"],
  slashdot: ["Slashdot (2003): Homebrew GameCube coding tools released (comments)", "https://games.slashdot.org/story/03/06/17/214215/homebrew-gamecube-coding-tools-released"],
  psow: ["PSO-World forum: PSOBB \"He never gives up does he...?\"", "https://www.pso-world.com/forums/printthread.php?t=60827&pp=99"],
  psow2: ["PSO-World forum (2006): A hacker is in universe 1", "https://www.pso-world.com/forums/printthread.php?t=95310&pp=99"],
  palace: ["PSO Palace: PSO PC downloads", "https://psopalace.sylverant.net/downloads_pc.html"],
};
const chSrc = (...keys) => `<sup class="ch-src">${keys.map(k => `<a href="${CH_SOURCES[k][1]}" target="_blank" rel="noopener" title="${esc(CH_SOURCES[k][0])}">[${Object.keys(CH_SOURCES).indexOf(k) + 1}]</a>`).join("")}</sup>`;

const CH_TIMELINE = [
  ["1999", "Sega shows Phantasy Star Online at the Tokyo Game Show: one of the first online RPGs for a console.", ["wiki"]],
  ["Dec 21, 2000", "PSO launches in Japan on Dreamcast; North America follows on Jan 30, 2001 and Europe on Feb 15.", ["wiki"]],
  ["early 2001", "Several weeks after launch, Japanese players start exploiting bugs to duplicate items, raise their stats and kill other players. IGN puts it down to the game's peer-to-peer design.", ["wiki"]],
  ["Mar–Apr 2001", "Famitsu Fan Cup: a special quest event in Japan with over 70,000 players.", ["wiki"]],
  ["Apr 2001", "Sega announces Ver.2: level cap 200, Ultimate difficulty, battle and challenge modes. Imported characters have illegal items deleted, and can't go back to Ver.1.", ["wiki"]],
  ["May 10, 2001", "After \"a series of mishaps, including the hijacking of a live event\", Sonic Team starts banning cheaters (8 PM Japan time) under a three-strikes policy: a stopgap until the upgraded security of Ver.2.", ["rpgfan", "ssban"]],
  ["Jun 7, 2001", "Ver.2 launches in Japan (North America: Sep 25, 2001), with a monthly fee.", ["wiki"]],
  ["May 31, 2002", "GameCube Episode I & II beta trial begins in Japan for pre-order customers.", ["wiki"]],
  ["Jun 2002", "Level 200 characters appear on the trial's servers. Barubary says the trial kept the Dreamcast/PC encryption she had broken and given to a Japanese cheater.", ["ssbaru", "dcemu"]],
  ["2003", "Fuzziqer writes Khyps, a proxy that blocks invalid commands; \"for a while it was essentially necessary to use a proxy to go online at all\".", ["newserv"]],
  ["Sep 30, 2003", "The North American Dreamcast servers close.", ["wiki", "gamespot"]],
  ["early 2000s", "Schthack's Schtserv: the first public-access unofficial PSO server.", ["newserv"]],
  ["Jul 15, 2004", "Blue Burst (PC) launches in Japan, online-only with characters stored on the server, \"reducing cheating\".", ["wiki"]],
  ["Mar 30, 2007", "Sega's remaining Dreamcast servers and the North American GameCube servers shut down after a free month.", ["wiki"]],
  ["2008", "BlueCrab's Sylverant, the second public-access server, brings Dreamcast PSO back online; Sodaboy's Tethealla does the same for Blue Burst.", ["newserv", "sylverant"]],
  ["Dec 27, 2010", "Japanese Blue Burst closes: the last official Sega servers.", ["wiki"]],
  ["2018", "Fuzziqer rewrites his 2000s servers as newserv, now the reference for the protocol this server speaks.", ["newserv"]],
];

const CH_PEOPLE = [
  ["Barubary", `The handle of Myria, who as a high-school student in 1997 did the code hacking behind RPGe's fan translation of Final Fantasy V: she saw that the text couldn't just be swapped, the game's dialogue renderer had to be rewritten too. She also did PlayStation hacks, among them a walk-through-walls code for Final Fantasy VII, and later became an engineer at a large game company. Both names come from Breath of Fire ${chSrc("kotaku")}.
    On PSO she was a prolific code maker, for the US, European and Japanese Ver.1 discs and both regions of Ver.2 ${chSrc("gh")}; a 2003 Slashdot commenter called Barubary the source of "the vast majority of cheats and hacks for the DC version of PSO" ${chSrc("slashdot")}.
    In June 2002 she told Sonic Stadium she had broken the Dreamcast/PC protocol encryption and given the source code to a Japanese cheater, from whom it spread.
    When Level 200 characters showed up on the GameCube trial's servers, she said the cheaters had connected the GameCube modem to a PC that faked a PPP server, blamed Sonic Team for not changing the encryption for GameCube, and denied direct involvement ${chSrc("ssbaru")}.
    A DCEmulation thread confirms the trial used the Dreamcast encryption, unlike the released game ${chSrc("dcemu")}.`],
  ["Broomop", `A name old players bring up for different reasons: forum threads from PSO PC, Blue Burst and Phantasy Star Universe describe a long-running cheater who turned up on each new version and was banned again and again, and say "if you have played PSO DC and every version until now" you know the name ${chSrc("psow", "psow2")}.
    He also released tools: PSO Palace still hosts an "anti-Broomop" copy of the PSO PC online/offline patch, which "performs the same functions as Broomop's online.offlinepatch" for people who didn't want to run his ${chSrc("palace")}.
    Everything else about him (arrests, malware, item selling) is forum rumour that was disputed at the time, so it isn't repeated here.`],
  ["Fuzziqer", `Played on Sega's servers when "vulnerabilities weren't addressed in a timely manner or at all". Wrote the Khyps proxy (2003) to block the invalid commands that crashed clients, then the Khyller (2005) and Aeon (2006) servers, and in 2018 newserv ${chSrc("newserv")}.`],
  ["Schthack", `Wrote Schtserv in Delphi, the first public-access PSO server, early 2000s ${chSrc("newserv")}.`],
  ["BlueCrab", `Wrote Sylverant in C (2008), the second public-access server, a long-running home for Dreamcast players ${chSrc("newserv", "sylverant")}.`],
  ["Sodaboy", `Wrote Tethealla (2008), a Blue Burst server whose continuation runs Ephinea ${chSrc("newserv")}.`],
];

// Subcommands a cheater could aim at another player. f: [size, name, lie?]
const CH_CMDS = {
  "2F": {name: "6x2F change player HP", what: "sets, adds to or refills a player's HP", use: "player killing: set someone's HP to 0",
    f: [[1, "2F"], [1, "size 03"], [2, "client_id", 1], [4, "type: 0 set, 1 add, 2 max"], [2, "amount"], [2, "client_id", 1]],
    gc: "applied", gcNote: "protected only on GC NTE: the released GameCube game still obeys it"},
  "4D": {name: "6x4D player died", what: "tells everyone a player died", use: "player killing: declare someone dead",
    f: [[1, "4D"], [1, "size 02"], [2, "client_id", 1], [4, "death flags"]], gc: "ignored"},
  "4B": {name: "6x4B/4C hit by enemy", what: "a player was hit, with their new HP and knockback", use: "fake hits that knock a player around and set their HP",
    f: [[1, "4B"], [1, "size 04"], [2, "client_id", 1], [2, "angle"], [2, "current HP"], [4, "velocity x"], [4, "velocity z"]], gc: "ignored"},
  "29": {name: "6x29 delete inventory item", what: "removes an item (or part of a stack, or meseta) from a player's inventory", use: "wiping someone's inventory",
    f: [[1, "29"], [1, "size 03"], [2, "client_id", 1], [4, "item ID"], [4, "amount"]], gc: "ignored"},
  "2B": {name: "6x2B create inventory item", what: "puts an item straight into a player's inventory (Tekker, bank)", use: "giving anyone any item: duplicates and 'hacked' items",
    f: [[1, "2B"], [1, "size 06"], [2, "client_id", 1], [12, "data1 (what the item is)"], [4, "item ID"], [4, "data2"]], gc: "ignored"},
  "2C": {name: "6x2C impose hold", what: "pins a player within a radius of a point", use: "freezing someone in place",
    f: [[1, "2C"], [1, "size 05"], [2, "client_id", 1], [2, "frames"], [2, "particle"], [4, "x"], [4, "z"], [4, "radius²"]], gc: "ignored"},
};
const CH_TARGETS = [
  ["v1", "Dreamcast Ver.1 on Sega's servers"],
  ["v2", "Dreamcast Ver.2 on Sega's servers"],
  ["bogoma", "Dreamcast Ver.2 on BoGoma (this server)"],
  ["gc", "GameCube Episode I & II (released)"],
  ["newserv", "any version on newserv, Sylverant-style checking servers"],
];
const CH = {cmd: "2F", target: "v1", lie: true, built: false};

function chOutcome() {
  const c = CH_CMDS[CH.cmd];
  if (!CH.lie) return ["ok", "Normal play", `The sender's own client ID: this is just the game telling everyone what happened to the sender. Everyone applies it.`];
  switch (CH.target) {
    case "v1":
    case "v2":
      return ["bad", "Applied to the victim", `The server forwards 60/62 commands without reading them, and the receiving Dreamcast client trusts the client_id field. ${CH.target === "v2" ? "Ver.2's area masks only help in the lobby and city; in a game on Ragol this goes through." : ""} ${chSrc("formats", "newserv")}`];
    case "bogoma":
      return ["bad", "Applied to the victim", `BoGoma relays 60/62/6C/6D to the room after only reading them for the dashboard (internal/server/rooms.go, onBroadcast). Like Sega's servers in 2001, it doesn't compare client_id with the sender. In a game, only the client's own Ver.2 area mask stands in the way, and it doesn't cover Ragol.`];
    case "gc":
      return c.gc === "applied" ? ["warn", "Still applied", `${esc(c.gcNote)} ${chSrc("formats")}`]
        : ["ok", "Ignored by the victim's client", `"Protected" on GameCube: a client drops a protected subcommand that would affect its own player when it comes from someone else ${chSrc("formats")}.`];
    case "newserv":
      return ["ok", "Dropped at the server", `The server compares client_id with the sender's own slot and never forwards a mismatch (for example on_change_hp, on_player_died, on_forward_check_client, on_destroy_inventory_item) ${chSrc("receive")}.`];
  }
}

function chDemo() {
  const c = CH_CMDS[CH.cmd];
  const [kind, head, text] = chOutcome();
  const total = c.f.reduce((a, x) => a + x[0], 0);
  $("ch-demo-out").innerHTML = `
    <div class="ch-pkt">${c.f.map(([n, label, lie]) => `<div class="ch-fld${lie ? (CH.lie ? " lie" : " own") : ""}" style="flex:${n}" title="${n} byte${n > 1 ? "s" : ""}">
      <span>${esc(label)}</span><small>${lie ? (CH.lie ? "victim's slot" : "sender's slot") : `${n} B`}</small></div>`).join("")}</div>
    <div class="sub">${esc(c.name)}: ${esc(c.what)}. ${total} bytes inside a 60 (broadcast) or 62 (to one player) command. Cheaters used it for ${esc(c.use)}.</div>
    <div class="ch-verdict ${kind}"><b>${esc(head)}</b> ${text}</div>`;
}

function chBuild() {
  const t = $("tab-chronicle");
  t.innerHTML = `
  <div class="card ch-hero">
    <h2>PSO history <span class="sub">the community, the cheaters, and why a 2000 console game was so easy to break</span></h2>
    <p>Phantasy Star Online put four strangers in a room over a 33.6k modem in 2000. To make that work on a Dreamcast, Sega's servers did very little: they matched players up and passed messages between them. The game itself, running on each player's console, decided what happened, and believed what the other consoles told it. This page is about what people did with that, and how Sega and the community closed the holes.</p>
    <div class="ch-jump">${[["ch-time", "Timeline"], ["ch-people", "People"], ["ch-v1v2", "Ver.1 vs Ver.2"], ["ch-trust", "The trust problem"], ["ch-demo", "Try it: who obeys a forged packet?"], ["ch-hacks", "The hacks"], ["ch-fixes", "How it was fixed"], ["ch-here", "And on this server"], ["ch-sources", "Sources"]]
      .map(([id, l]) => `<a class="pill" onclick="$('${id}').scrollIntoView({behavior:'smooth'})">${l}</a>`).join(" ")}</div>
  </div>

  <div class="ch-cols">
    <div class="card" id="ch-time"><h2>Timeline</h2>
      <ol class="ch-tl">${CH_TIMELINE.map(([d, text, s]) => `<li><span class="ch-date">${esc(d)}</span><div>${esc(text)} ${chSrc(...s)}</div></li>`).join("")}</ol>
    </div>
    <div class="card" id="ch-people"><h2>People</h2>
      ${CH_PEOPLE.map(([n, text]) => `<div class="ch-person"><b>${esc(n)}</b><p>${text}</p></div>`).join("")}
      <p class="sub">Handles only, as these people are known in the community; Myria is the name Barubary goes by publicly, as Kotaku reports.</p>
    </div>
  </div>

  <div class="card" id="ch-v1v2"><h2>Ver.1 vs Ver.2 <span class="sub">what changed for players, and what changed on the wire</span></h2>
    <p>Ver.2 wasn't a patch: it was a new disc, sold six months after Ver.1 in Japan, with a monthly fee. Both versions shared Sega's servers and lobbies, so a Ver.2 server has to tell them apart, and much of the protocol difference is about exactly that ${chSrc("wiki", "formats")}.</p>
    <div class="ch-cols">
      <div><h3>What players saw</h3>
        <table class="ch-fix"><tr><th></th><th>Ver.1</th><th>Ver.2</th></tr>
          <tr><td>Released</td><td>Dec 21, 2000 (JP), Jan 30, 2001 (NA), Feb 15, 2001 (EU)</td><td>Jun 7, 2001 (JP), Sep 25, 2001 (NA) ${chSrc("wiki")}</td></tr>
          <tr><td>Price online</td><td>Included with the game</td><td>Monthly subscription, checked at login as a "Hunter's License" ${chSrc("wiki", "formats")}</td></tr>
          <tr><td>Level cap</td><td>Lower</td><td>Raised to 200 ${chSrc("wiki")}</td></tr>
          <tr><td>Difficulty</td><td>Normal, Hard, Very Hard</td><td>Adds Ultimate, for players over level 80 ${chSrc("wiki")}</td></tr>
          <tr><td>Modes</td><td>Story and online quests</td><td>Adds battle mode, challenge mode and a soccer minigame played with ChuChu Rocket balls ${chSrc("wiki")}</td></tr>
          <tr><td>World</td><td>The original areas</td><td>Two new areas for online quests only, new weapons and monsters, balance changes, day and night, a cleaned-up interface ${chSrc("wiki")}</td></tr>
          <tr><td>Characters</td><td>Saved on the VMU (as on Ver.2)</td><td>Ver.1 characters can be imported. Illegal items are deleted on the way in, and a character registered on Ver.2 can't go back ${chSrc("wiki")}</td></tr>
        </table>
      </div>
      <div><h3>On the wire</h3>
        <table class="ch-fix"><tr><th></th><th>Ver.1</th><th>Ver.2</th></tr>
          <tr><td>Login</td><td><code>17</code> (or <code>91</code>) from the server, then <code>90</code> with the serial number and access key, then <code>93</code> with the guild card number, the console's hardware ID, language and character name</td><td><code>17</code>, then <code>9A</code>, which carries <i>both</i> the Ver.1 and Ver.2 serial/key pairs plus an email address, then <code>9D</code>. newserv: <code>9A</code> is "not used on DCv1 - that version uses 90 instead" ${chSrc("formats")}</td></tr>
          <tr><td>Login answers</td><td>Accepted or refused</td><td><code>9A</code> replies add codes for "invalid Hunter's License" (07) and "Hunter's License expired" (08): the subscription, enforced in the protocol ${chSrc("formats")}</td></tr>
          <tr><td>Hardware ID</td><td colspan="2">Both read it from the Dreamcast's FUNC_SYSINFO_ID system call (low 48 bits), so a server can recognise the console itself, not just the serial ${chSrc("formats")}</td></tr>
          <tr><td>Player data</td><td><code>61</code> "SndCharaData", format version 01</td><td><code>61</code> "SndCharaDataV2". The inventory it reports is the saved one, the items that would survive a crash ${chSrc("formats")}</td></tr>
          <tr><td>Save check</td><td>Server sends <code>97</code> to allow a save</td><td>newserv documents the <code>96</code> save counter from DCv2 on. It counts sends and saves per character, so Sega "could tell if a character had connected to an unofficial server between connections". A <code>97</code> with flag 0 deletes the character's items ${chSrc("formats")}</td></tr>
          <tr><td>Game list</td><td>All games</td><td>Menu flag <code>0x40</code> marks a v2-only game, drawn in orange; the create-game command has a field for "v1 and v2" or "v2 only" ${chSrc("formats")}</td></tr>
          <tr><td>Quest flags</td><td>0x200 bytes of switch flags (16 floors)</td><td>0x240 bytes (18 floors), for the two new areas ${chSrc("formats")}</td></tr>
          <tr><td>Techniques</td><td>Levels up to 15</td><td>Above 15, the client sends <code>6x8D</code> (level override) before casting with <code>6x47</code>, "presumably for compatibility between v1 and v2" ${chSrc("formats")}</td></tr>
          <tr><td>Subcommands</td><td>Accepted anywhere</td><td>Area masks: lobby, city, Ragol (see "How it was fixed"). Some v1 commands, like <code>6x54</code>, are ignored completely ${chSrc("formats")}</td></tr>
          <tr><td>Quest scripts</td><td>No anti-cheat opcode</td><td>Opcode <code>F8B6</code> check_for_hacking, DCv2 only ${chSrc("qscript")}</td></tr>
        </table>
      </div>
    </div>
    <h3>Playing together</h3>
    <p>Ver.1 and Ver.2 players shared lobbies. Whoever made a game chose whether Ver.1 players could join (the create-game command's episode field: 0 for both, 1 for v2 only), and the game list told a Ver.2 player which was which by colour. Commands Ver.1 doesn't know, like the technique override, are sent alongside ones it does, so mixed games kept working. The flip side: area masks and F8B6 only protect Ver.2 consoles, and a Ver.1 console in the same lobby still obeys everything ${chSrc("formats")}.</p>
    <p class="ch-note">On this server: BoGoma speaks the Ver.2 login (<code>9A</code>, <code>9D</code>) and accepts a <code>93</code>, but has no <code>90</code> handler, so a Ver.1 disc can't finish logging in. Every game it lists carries flag <code>0x40</code>, v2-only (<code>sendGameList</code> in <code>internal/server/rooms.go</code>).</p>
  </div>

  <div class="card" id="ch-trust"><h2>The trust problem <span class="sub">why one player's console could change another's</span></h2>
    <div class="ch-cols">
      <div>${chTrustSVG()}</div>
      <div>
        <p>Almost everything that happens in a game travels as a <b>subcommand</b> inside a <code>60</code> (to everyone in the room) or <code>62</code> (to one player) command. Each starts with the same four bytes ${chSrc("formats")}:</p>
        <div class="ch-pkt"><div class="ch-fld" style="flex:1"><span>number</span><small>1 B</small></div><div class="ch-fld" style="flex:1"><span>size ÷ 4</span><small>1 B</small></div><div class="ch-fld lie" style="flex:2"><span>client_id</span><small>who it's about</small></div><div class="ch-fld" style="flex:6"><span>the rest</span><small>HP, item, position…</small></div></div>
        <p><code>client_id</code> is a slot number (0–3 in a game), written by the <i>sender</i>. When your console takes a hit, it sends <code>6x4B</code> with <i>your</i> slot, and the others play the animation. Nothing stops a modified console from putting <i>someone else's</i> slot there.</p>
        <p>On Dreamcast the receiving client simply applied it. Sega's servers didn't check either: they forwarded <code>60</code>/<code>62</code> commands without reading them. That's what Wikipedia means by the game's "peer-to-peer" design: in effect the server was a switchboard, and the consoles judged each other ${chSrc("wiki")}.</p>
        <p>Players changed what their console sent with cheat devices that patched memory (Barubary named Xploder DC, Code Breaker DC and X-Terminator DC ${chSrc("dctalk")}), or with a PC proxy sitting between the console and the server once the encryption was broken ${chSrc("ssbaru", "newserv")}.</p>
      </div>
    </div>
  </div>

  <div class="card" id="ch-demo"><h2>Try it: who obeys a forged packet? <span class="sub">in a game on Ragol</span></h2>
    <div class="ch-ctl">
      <label>Subcommand <select id="ch-cmd">${Object.entries(CH_CMDS).map(([k, c]) => `<option value="${k}">${esc(c.name)}</option>`).join("")}</select></label>
      <label>Received by <select id="ch-target">${CH_TARGETS.map(([k, l]) => `<option value="${k}">${esc(l)}</option>`).join("")}</select></label>
      <label class="ch-chk"><input type="checkbox" id="ch-lie" checked> client_id is the victim's, not the sender's</label>
    </div>
    <div id="ch-demo-out"></div>
    <p class="sub">The layouts and the protection rules are from newserv's protocol notes. Which exact commands the 2001 cheat codes used isn't recorded in the sources we found; these are the commands that could do what players describe.</p>
  </div>

  <div class="card" id="ch-hacks"><h2>The hacks</h2>
    <div class="ch-hack"><h3>Player killing (PK)</h3>
      <p>Wikipedia records Japanese players "kill[ing] other players" weeks after launch ${chSrc("wiki")}, and a GameFAQs guide notes that most Ver.1 characters "have a PK code" ${chSrc("gfaqs", "gfaqs2")}. Outside battle mode, players' attacks don't hurt each other, so a PK can't be a lucky hit: it's a console announcing a death or an HP change for someone else's slot.</p>
      <p>Two subcommands do it directly. <code>6x2F</code> (change HP) has a <i>type</i> field: 0 sets HP, 1 adds to it, 2 refills it, so type 0 and amount 0 with the victim's slot would do it. <code>6x4D</code> (player died) skips the arithmetic. The fake-hit <code>6x4B</code>/<code>6x4C</code> carries a new <i>current HP</i> and a knockback velocity, so it can throw a player across the room as well ${chSrc("formats")}.</p>
    </div>
    <div class="ch-hack"><h3>Inventory wipes, duplicates and "hacked" items</h3>
      <p><code>6x29</code> removes an item by ID from a player's inventory (or meseta, with ID FFFFFFFF), and <code>6x2B</code> creates one, with all 20 item bytes chosen by the sender ${chSrc("formats")}. Aimed at another player, the first deletes their gear and the second hands out anything, including items no drop table can roll. That's the "duplicate items" and "illegal items" of 2001 ${chSrc("wiki")}.</p>
      <p>Drops are a second door: monsters' items are rolled by the <i>game leader's</i> console and announced with <code>6x5F</code>, so a cheating leader can drop anything (see Game data → Dropped items).</p>
    </div>
    <div class="ch-hack"><h3>Freezing people in place</h3>
      <p><code>6x2C</code> (impose hold) pins a player within a radius of a point for a number of frames, and <code>6x2E</code> sets or clears player flags with AND/OR masks ${chSrc("formats")}. Sent with a victim's slot, they leave a player stuck while the room watches.</p>
    </div>
    <div class="ch-hack"><h3>Crashes and lost saves</h3>
      <p>Some subcommands crash the receiving console when their fields are out of range, because the client never checked them:</p>
      <ul>
        <li><code>6x09</code> (kill enemy) writes into a 128-entry array at an index taken from the packet, with no bounds check. It appears never to be used and likely predates even the network trial ${chSrc("formats")}.</li>
        <li><code>6x46</code> (attack targets) has a target count the GameCube client doesn't check while byte-swapping. A large count overwrites the function's return address on the stack, and the game crashes ${chSrc("formats")}.</li>
      </ul>
      <p>On Sega's servers "it was common for malicious players using their own proxies or Action Replay codes to send invalid commands that the servers would blindly forward, and cause the receiving clients to crash. These crashes were more than simply inconvenient; they could also corrupt your save data" ${chSrc("newserv")}. A GameFAQs guide warns that Ver.1 lets other users "destroy your character data, or cause your game to freeze up" ${chSrc("gfaqs", "gfaqs2")}. A retrospective recalls "horrible bugs that could corrupt one's character or delete items" ${chSrc("nwr")}.</p>
      <p class="ch-note">Why a crash could take a VMU save with it isn't spelled out in the sources we found. A crash in the middle of writing the VMU is the usual explanation; treat that as an assumption, not a fact.</p>
    </div>
    <div class="ch-hack"><h3>Breaking the encryption</h3>
      <p>Every PSO Ver.2 packet is encrypted with a stream cipher keyed by two 32-bit seeds the server sends in the first packet (the Packets tab and "How BoGoma works" show it live). Once a cheater has the algorithm, a PC between the console and the server can decrypt, edit and re-encrypt anything, no cheat device needed. Barubary said she broke it for Dreamcast/PC and gave the source code away. The GameCube trial reused it, which she blamed for Level 200 characters appearing on the trial servers ${chSrc("ssbaru", "dcemu")}. The cipher is a lagged-subtract generator seeded from the packet: it hides traffic from casual sniffing, but it isn't authentication.</p>
    </div>
  </div>

  <div class="card" id="ch-fixes"><h2>How it was fixed <span class="sub">by Sega, and by the community once Sega left</span></h2>
    <table class="ch-fix"><tr><th>When</th><th>Fix</th><th>What it stopped</th></tr>
      <tr><td>Ver.1, May 2001</td><td>Bans from May 10, with three strikes ${chSrc("rpgfan", "ssban")}</td><td>Repeat offenders; a stopgap until Ver.2.</td></tr>
      <tr><td>Ver.2, 2001</td><td>Illegal items deleted when a character is imported, and no way back to Ver.1 ${chSrc("wiki")}</td><td>Carrying cheated gear into the new version.</td></tr>
      <tr><td>Ver.2</td><td>Area masks: each subcommand lists where it may be received (lobby, city or Ragol), and is ignored elsewhere. Item commands are forbidden in the lobby, combat commands in the lobby and city ${chSrc("formats")}</td><td>Killing and inventory griefing in lobbies. In a game on Ragol, nothing changed.</td></tr>
      <tr><td>Ver.2</td><td>Quest opcode <code>F8B6</code> (check_for_hacking). It returns a bitmask: memory that should be empty isn't; the VMU holds cheat-device saves named CDX_CODES_00, CDX_SETTINGS, XT-CHEATS or FCDCHEATS; a memory-card-like device on a controller port reports unusually high power use; the hacked-item flag is set; the character's validation flags are set ${chSrc("qscript")}</td><td>Lets a quest detect a cheat device plugged in or used. Detection only: the quest decides what to do.</td></tr>
      <tr><td>Still open</td><td>GameFAQs guides call Ver.2's anti-cheating features "weak" and say it has "many of the same exploits" as Ver.1 ${chSrc("gfaqs", "gfaqs2")}</td><td>Forged subcommands inside games.</td></tr>
      <tr><td>GameCube, 2002</td><td>"Protected" subcommands: the client ignores one that would change its own player if someone else sent it. Covers death, hits, items and holds, though not 6x2F (HP) on the released game. New encryption after the trial ${chSrc("formats", "dcemu")}</td><td>Most forged-slot attacks, at the client.</td></tr>
      <tr><td>2003 on</td><td>Proxies such as Khyps that block invalid commands before they reach your console ${chSrc("newserv")}</td><td>Crashes and forged commands, for whoever ran one.</td></tr>
      <tr><td>Blue Burst, 2004</td><td>Characters stored on the server, game online-only ${chSrc("wiki")}</td><td>Editing your own character and items.</td></tr>
      <tr><td>Community servers</td><td>Check every subcommand: size, area, and client_id against the sender's slot, before forwarding ${chSrc("receive")}</td><td>Forged-slot attacks for every version, including Dreamcast, at the server.</td></tr>
    </table>
  </div>

  <div class="card" id="ch-here"><h2>And on this server</h2>
    <p>BoGoma is an educational server and, today, it behaves like Sega's servers in 2001. <code>onBroadcast</code> and <code>onTarget</code> in <code>internal/server/rooms.go</code> read each <code>60</code>/<code>62</code>/<code>6C</code>/<code>6D</code> only for the dashboard (positions, HP, drops, pickups), then forward it unchanged. Nothing checks client_id against the sender, the subcommand's size, or where it was sent from.</p>
    <p>That's fine for a LAN with your own consoles. To make it safe with strangers, it would do what newserv does: drop any subcommand whose client_id isn't the sender's (except the few that legitimately name others), check sizes and counts, and refuse item and combat commands outside games.</p>
    <p>It does now <b>watch</b> items. Every drop the leader announces, and every item in a player's inventory, is checked against what the game and your disc's item table allow: a weapon ground past its maximum, an attribute over 100%, armor bonuses beyond their roll, an item code that isn't on the disc, or an item ID announced twice in one game (a duplicate). Flagged items show on <a onclick="showTab('drops')">Dropped items</a> and in each player's inventory, and go to the server log. It only reports: nothing is blocked yet.</p>
  </div>

  <div class="card" id="ch-sources"><h2>Sources</h2>
    <ol class="ch-srcs">${Object.values(CH_SOURCES).map(([n, u]) => `<li><a href="${u}" target="_blank" rel="noopener">${esc(n)}</a></li>`).join("")}</ol>
    <p class="sub">Forum and fan-site accounts from 2001–2003 are first-hand but unverified; the protocol details come from newserv, which was written against real clients.</p>
  </div>`;
  $("ch-cmd").value = CH.cmd; // numeric-looking keys sort first in the object; show the default
  ["ch-cmd", "ch-target", "ch-lie"].forEach(id => $(id).addEventListener("input", () => {
    CH.cmd = $("ch-cmd").value; CH.target = $("ch-target").value; CH.lie = $("ch-lie").checked; chDemo();
  }));
  chDemo();
  CH.built = true;
}

// chTrustSVG: player A forges a subcommand about player B; the server only relays it.
function chTrustSVG() {
  const box = (x, y, w, h, title, sub, cls) => `<g class="${cls || ""}"><rect x="${x}" y="${y}" width="${w}" height="${h}" rx="8"/><text x="${x + w / 2}" y="${y + 24}" class="t">${title}</text><text x="${x + w / 2}" y="${y + 42}" class="s">${sub}</text></g>`;
  return `<svg class="ch-svg" viewBox="0 0 420 300" role="img" aria-label="A cheater's console sends a subcommand naming the victim's slot; the server relays it; the victim's console applies it">
    <defs><marker id="ch-ar" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto"><path d="M0,0 L8,4 L0,8 z"/></marker></defs>
    ${box(10, 20, 150, 56, "Cheater (slot 1)", "cheat device / proxy", "bad")}
    ${box(135, 122, 150, 56, "Server", "relays 60/62 unread", "srv")}
    ${box(260, 224, 150, 56, "Victim (slot 2)", "applies it to itself", "vic")}
    ${box(10, 224, 150, 56, "Others (0, 3)", "see the victim die", "")}
    <path d="M100,76 L180,122" marker-end="url(#ch-ar)"/>
    <path d="M250,178 L320,224" marker-end="url(#ch-ar)"/>
    <path d="M170,178 L100,224" marker-end="url(#ch-ar)"/>
    <text x="196" y="96" class="pk">6x4D client_id = 2</text>
    <text x="296" y="200" class="pk">"I died"</text>
  </svg>`;
}

document.addEventListener("tabchange", e => { if (e.detail === "chronicle" && !CH.built) chBuild(); });
