# PSO Ver.2 (Dreamcast) protocol walkthrough

This document follows one Dreamcast from "ONLINE GAME" to fighting in a
quest, and at each step points to the Go code that handles it. Packet
numbers are hex; `S` = server → client, `C` = client → server.

The structures were cross-checked against
[newserv](https://github.com/fuzziqersoftware/newserv) (`CommandFormats.hh`,
`PSOEncryption.cc`, `Compression.cc`, `QuestScript.cc`) and the Sylverant
documentation. Where PROMPT.md and the real protocol disagree, the code
follows the real protocol; see [Corrections to the prompt](#corrections-to-the-prompt).

```
Dreamcast                      BoGoma
   │  DNS A? pso-us01.sonic.sega.jp ─────▶ internal/dns           (UDP 53/5353)
   │◀──────────── A = server IP
   │  TCP :9100 (login gate) ───────────▶ server.listen KindLogin
   │◀── S17 welcome + 2 seeds (plain)      Session.run
   │═══ everything below is encrypted ═══  protocol.Conn.EnableEncryption
   │  C9A serial/access key ────────────▶ Session.onLoginCheck
   │◀── S9A flag 02 "OK"
   │  C9D login (+ character name) ─────▶ Session.onLogin
   │◀── S04 guild card, SB1 time, S1A banner, S07 ship menu
   │  C10 pick ship ────────────────────▶ Session.onMenuSelect → selectShip
   │◀── S19 redirect ip:port
   │  TCP :5110 (ship 1) ───────────────▶ server.listen KindShip
   │◀── S02 welcome + seeds
   │  C9D login ─────────────────────────▶ Session.onLogin
   │◀── S04, SB1, S95 "send character"
   │  C61 character data ───────────────▶ Session.onPlayerData
   │◀── S07 block menu
   │  C10 pick block ───────────────────▶ selectBlock → joinLobbyInBlock
   │◀── S83 lobby list, S67 join lobby, S01 greeting, SB0 ticker
   │  C06 chat, C60/62 movement ────────▶ onChat, onBroadcast/onTarget
   │  CC1 create game ──────────────────▶ onCreateGame
   │◀── S64 join game (others get S65)
   │  CA2 quest counter ────────────────▶ sendQuestCategories / sendQuestList
   │  C10 pick quest ───────────────────▶ startQuest
   │◀── S44 open file ×2, S13 chunks     SendQuestFiles
   │  C60 6x0A enemy hits, 6x4B/4C/4D ──▶ World.ObserveSubcommands (telemetry)
```

## 0. Packet framing — `internal/protocol/conn.go`

Every Dreamcast packet starts with a 4-byte header:

| Offset | Size | Field |
|--------|------|-------|
| 0 | 1 | command |
| 1 | 1 | flag (meaning depends on the command: a count, a target, a result code) |
| 2 | 2 | size, little-endian, **including** the header |

Sizes are always a multiple of 4: `Conn.WritePacket` pads payloads with zeros.
`Conn.ReadPacket` decrypts the 4 header bytes first, reads `size-4` more
bytes, decrypts them, and returns a `Packet`. Both directions pass through
`Conn.Hook`, which records them in the packet log (`World.RecordPacket`):
that is what the dashboard's Packets and Network tabs and `bogoma -verbose`
show (section 11).

## 1. DNS — `internal/dns/dns.go`

PSO has Sega's server names compiled in. `dns.Server.Respond` parses the
query (`parseName` follows RFC 1035 labels and compression pointers) and, if
the name is in `DefaultHostnames` (or `dns_catch_all` is on), answers with
one A record pointing at BoGoma. Other names get NXDOMAIN. Every query is
published as a `dns` event (`cmd/bogoma/main.go` wires `OnQuery`).

## 2. Welcome and the stream cipher — `internal/crypto/cipher.go`

`Session.run` (`internal/server/session.go`) picks two random 32-bit seeds
and sends them in the **unencrypted** welcome (`protocol.Welcome`):

| Offset | Size | Field |
|--------|------|-------|
| 0x00 | 0x40 | copyright text (`"DreamCast Port Map. Copyright SEGA Enterprises. 1999"` at the login gate, `"DreamCast Lobby Server. Copyright SEGA Enterprises. 1999"` on ships) |
| 0x40 | 4 | server key (seeds server → client cipher) |
| 0x44 | 4 | client key (seeds client → server cipher) |

The client checks the copyright string, so it must be exact.

From then on, `Conn.EnableEncryption(serverKey, clientKey)` gives the
connection two `crypto.Cipher`s. The cipher is a subtractive lagged-Fibonacci
generator (lags 24 and 55, like Knuth's `ran_array`):

1. `NewCipher` fills 55 words with `a(n) = a(n-2) - a(n-1)`, writing them at
   positions stepping by 21 modulo 55.
2. `updateStream` replaces each word with itself minus a word 31 ahead (first
   24 words) or 24 behind (remaining 31). All arithmetic wraps at 2^32.
3. The table is mixed 4 times up front and once more lazily, so the first key
   word comes from the fifth mix.
4. `Next` hands out words 1..55, refilling with `updateStream` at the end.

Encryption XORs each little-endian 32-bit word with `Next()`, so encrypt and
decrypt are the same function. `cipher_test.go` checks the generator against
an independent closed form of the first word (`FirstWord`:
`0xC6DCAB76*seed - 0x9E1977BA`) for thousands of seeds, plus fixed vectors
(seed 0 → `0x61E68846`, seed 1 → `0x28C333BC`).

## 3. Login gate — `Session.onLoginCheck`, `Session.onLogin`

| Step | Packet | Go |
|------|--------|-----|
| License check | C `9A` (serial, access key, sub-version, guild card) → S `9A` flag `02` = OK | `protocol.ParseLoginCheck`, `onLoginCheck` |
| Login | C `9D` (adds the character name; DCv1 sends `93`) | `protocol.ParseLogin`, `onLogin` |
| Guild card | S `04` client config: guild card number + "player tag" | `protocol.ClientConfig`; numbers from `World.AssignGuildCard` (42000001+) |
| Clock | S `B1` server time `"YYYY:MM:DD: HH:MM:SS.000"` | `protocol.ServerTime` |
| Banner | S `1A` large message box (config `welcome.banner`) | `protocol.BareText` + `protocol.AddColor` |
| Ship menu | S `07`: title entry + one 0x1C-byte entry per ship (menu id, item id, flags, name) | `sendShipMenu`, `protocol.Menu` |
| Ship info | C `09` (cursor moved) → S `11` text box | `onMenuInfo` |
| Choose | C `10` (menu id, item id) → S `19` redirect (IPv4 big-endian, port little-endian) | `onMenuSelect` → `selectShip`, `protocol.Redirect` |

PSO colour codes: in config files you write `$C6`; on the wire it is a tab
followed by `C6`. `protocol.AddColor` converts (`$$` gives a literal `$`) and
the dashboard's preview uses the palette from `protocol.PSOColors`.

## 4. Ship, character data and blocks — `Session.onPlayerData`, `selectBlock`

Each configured ship listens on `ship_port + index` (5110, 5111, ...; three
spare ports let ships be added live). On connect the session sends welcome `02`
with the *lobby server* copyright, receives `9D`, sends `04`, `B1`, and `95`
("send me your character").

The client answers with `61`: 0x41C bytes of inventory and the player's
display data, which includes:

| Offset | Field |
|--------|-------|
| 0x000 | inventory (item count, then 30 × 0x1C item slots) |
| 0x34C | stats: ATP, MST, EVP, HP, DFP, ATA, LCK (u16 each) |
| 0x364 | level (zero-based: 0 means level 1) |
| 0x368 | EXP |
| 0x36C | meseta |
| 0x370 | name (16 bytes) |
| 0x3A0 | section ID |
| 0x3A1 | class |

`protocol.ParseCharacter` decodes it; `World.SetCharacter` stores it and the
Characters tab shows it. The server then sends the block menu (`07`, whose
title is the ship name: that is what the HUD shows) and on `10` puts the
player in a lobby.

## 5. Lobbies — `internal/server/rooms.go`, `internal/world/world.go`

`joinLobbyInBlock` asks `World.JoinLobby` for a slot (12 per lobby, lobbies
created on demand) and sends:

- `83` lobby list (the teleporter menu, 15 lobbies);
- `67` join lobby to the newcomer: header (client id, leader id, lobby
  number, block number), then for each player a 0x20-byte `LobbyPlayer` entry
  (tag, guild card, client id, name) and the 0x41C character data, which the
  client uses to draw everyone;
- `68` add-to-lobby with the newcomer's entry to everyone else;
- `01` lobby greeting and `B0` ticker text (from config).

Leaving sends `69` (lobby) or `66` (game) to the others with the new leader
(`notifyLeave`).

Chat `06` is rebroadcast to the whole room including the sender, prefixed
with `name\t` (`onChat`). Movement and actions travel as subcommands inside
`60`/`6C` (broadcast) and `62`/`6D` (to one client id given in the header
flag): `onBroadcast` relays them and passes them to
`World.ObserveSubcommands`, which tracks floor and position (`6x1F`, `6x21`,
`6x3E/3F/40/42`).

Guild cards are subcommand `6x06` sent with `62` to the target
(`protocol.ParseGuildCard`, 0x84 bytes on DC). The server records the
exchange (`World.RecordGuildCard`) for the Guild Card tab.

## 6. Games — `onCreateGame`, `joinGame`, `sendJoinGame`

C `C1` carries name, password, difficulty, battle/challenge flags.
`World.CreateGame` makes a 4-slot room; S `64` tells the creator about the
game (variations, player entries, client id, leader, difficulty, section ID)
and others receive `65`. `08` lists games in the block and `10` with the game
menu id joins one. Games running a quest refuse new players. `98` leaves the
game; the client follows with `84` to choose a lobby.

## 7. Quests — `internal/quest`, `sendQuestCategories`, `startQuest`, `SendQuestFiles`

`A2` opens the Hunter's Guild counter: the server sends categories (each a
0x98-byte entry: menu id, item id, name 0x20, short description 0x70), then
the quests in the chosen one. Which quests are offered and in which category
comes from `config.quests`; `offeredQuests` filters the catalog.

When a quest is picked, every player in the game receives, per file:

- `44` open file (0x38 bytes: quest name, file name `questNNN.bin`/`.dat`, size);
- `13` chunks of 0x400 bytes (file name, data, length).

The files are PRS-compressed. PSO Ver.2 starts the quest by itself once both
files have arrived.

### `.qst` — sharing quests (`internal/quest/qst.go`)

Quest packs come as `.qst` files, and a `.qst` is exactly the download
above written to disk: the `44` open-file packets, then the `13` chunks,
unencrypted, headers included (the chunk index stays in the flag byte).
`EncodeQST` writes them the way `SendQuestFiles` sends them, so every saved
quest is also exported as `data/quests/export/<id>.qst`, and
`GET /api/quests/{id}/qst` downloads one.

`DecodeQST` reads what other tools write. The first four bytes tell the
framing apart (`44 ?? 3C 00` is DC/GC, `3C 00 44 ??` is PC, `58 00 44 00` is
Blue Burst, which is refused). DC and GC share the header but not the
open-file body: DC has a 1-byte type and the file name at 0x23, GC a 2-byte
type and the name at 0x24, so a DC file read as GC shows an impossible type
(newserv tells them apart the same way). Download quests use `A6`/`A7`
instead, and each file is encrypted with the same V2 cipher as the network
traffic (`internal/crypto`), keyed by the second u32 of the file. A `.qst`
dropped into `data/quests` is loaded at startup, and the import form takes
one too.

### `.bin` — script (`internal/quest/bin.go`)

| Offset | Field |
|--------|-------|
| 0x000 | code offset (0x1D4) |
| 0x004 | label (function) table offset |
| 0x008 | total size |
| 0x00C | 0xFFFFFFFF |
| 0x010 | language, unknown, quest number (u16) |
| 0x014 | name (0x20) |
| 0x034 | short description (0x80) |
| 0x0B4 | long description (0x120) |
| 0x1D4 | bytecode, then the label table (u32 offsets into the code) |

The script is bytecode for PSO's quest VM. `generateScript` writes the two
built-in quests' scripts with a tiny assembler (`leti`, `set_floor_handler`,
`window_msg`/`add_msg`/`winend`, `set_mainwarp`, `ret`, ...). `FindStrings` /
`ReplaceStrings` let the editor change dialogue in *imported* scripts and fix
up the label table when a string changes length.

### `.dat` — map entities (`internal/quest/dat.go`)

A sequence of sections `(type u32, total size u32, floor u32, data size u32)`:

- type 1 objects (0x44 bytes each: type, room, position, angle, params), e.g.
  `0x0000` player spawn, `0x0008` event collision trigger;
- type 2 enemies (0x48 bytes: type, room, wave, position, params; `param6`
  picks variants, e.g. Booma 0 / Gobooma 1 / Gigobooma 2);
- type 3 events (waves): header + 0x14-byte entries (event id, room, wave,
  delay, action offset) and an action stream (`0x0C` trigger another event,
  `0x0A` unlock a door, `0x01` stop).

Walking into a collision object with `iparam` = event id spawns that wave;
the wave's actions can chain the next wave. The built-in Forest 1 layouts
(`builtin.go`) use positions taken from a real Forest 1 quest so enemies
stand on the floor.

### PRS (`internal/prs/prs.go`)

An LZ77 variant. Control bits are read LSB-first from control bytes that
appear in the stream when needed:

- `1` + byte: literal;
- `0 0` + 2 bits + byte: short copy, length 2–5, offset −256..−1;
- `0 1` + u16 (+ byte): long copy, offset `(v >> 3) - 0x2000`, length
  `(v & 7) + 2`, or if that is zero the next byte + 1; `v>>3 == 0` ends the
  stream.

`Compress` is a greedy hash-chain encoder. The quest tests compress, decompress
and re-parse both built-in quests; the PRS tests include a fuzz target.

## 8. Combat telemetry — `internal/world/telemetry.go`

The server never computes damage on v2; it watches what clients tell each other:

| Subcommand | Meaning | Handler |
|------------|---------|---------|
| `6x0A` | enemy hit: enemy id, **total** damage so far, flags (`0x800` = dead) | `enemyHit` turns totals into per-hit damage and counts kills once |
| `6x4B` / `6x4C` | player hit (small / big): new HP | `playerHit` (damage = old HP − new HP) |
| `6x4D` | player died | `playerDied` |
| `6x1F` / `6x21` | floor change / warp | `setFloor` |
| `6x70` | a player already in the game describes itself to a newcomer, current HP included | `playerSynced` (HP becomes known, so the next hit has a damage figure) |
| `6x5F` / `6x5D` / `6x2A` | an item appears on the floor: leader's drop from an enemy or box / part of a stack / a player putting something down | `itemDropped`, `playerDropped` (`items.go`) |
| `6x59` | the leader announces who picked an item up | `pickedUp` |

Each event becomes a `CombatEvent` on the dashboard and updates the per-player
`Combat` totals. Totals of players who disconnect are kept by name for the
leaderboard.

**Which enemy was hit.** `6x0A` carries only an index. Every client builds
the same enemy list when a game starts: each floor's enemy set file
(`SET/MAP_<AREA>[_LL][_EE]E.DAT`, picked by the layouts in the 64 command),
floors back to back in floor order. Each 0x48-byte entry becomes one or
more indexes. A Monest brings 30 Mothmants, a Canane 8 Canadines, a
Bulclaw 4 Claws, a Pan Arms its Hidoom and Migium, a Chaos Sorcerer two
Bees, a slime 4 more (counts and variant fields as in newserv's map code).
Pioneer 2's 20 NPC entries take indexes too. A real client showed this:
its first Forest 1 hit (entity set 4) was index 34, which is set entry 14
after the NPCs, a Booma from the first wave where the player stood, and
the game's own target label said Booma. Without the NPCs, index 34 would
be a Mothmant on the far side of the map. `gamedata.Bestiary.Locate` does
this lookup. The Sinow Beat's 4 clones are newserv's default and haven't
been checked against a client.

**Lifetime player stats** (`internal/stats`). The world reports to a
`stats.Store` at each event point (character data, join/leave, floor
change, position, enemy hit, damage, death, disconnect). The store keeps
one profile per guild card in `data/players/<gc>.json` and appends events
to `data/players/<gc>.jsonl`. It tracks:

- time online and in games, and time per floor;
- distance moved per floor: steps between position reports, ignoring jumps
  over 150 units (warps);
- enemies fought (each enemy once per game) and defeated, by name;
- damage dealt and taken, deaths, levels gained;
- the last inventory, with items gained and lost.

Gains and losses come from comparing the inventory in each 61/98 against
the last one as a multiset, because clients renumber item ids between
games. Open sessions are credited on disconnect and on shutdown. Mock-client
bots aren't recorded.

**Pickups.** Each game keeps the items lying on its floors, keyed by item
id, from 6x5F (with the enemy's name when the drop came from one), 6x5D and
6x2A (looked up in the player's inventory, since only the id is sent).
When 6x59 says who picked an id up, the world knows what it was and where
it came from. It shows on the combat feed, as a square on the match map and
in the player view's *Picked up* list. The stats store logs the pickup and
holds it until the next character data. The inventory diff then explains
the gain: "gained Monomate (picked up from Booma on Forest 1)". A stack
that grew matches by item kind, because its count changed.

## 9. Live configuration — `internal/config`, `internal/dashboard`

`config.Store` holds the configuration behind a mutex. `Update` validates,
writes `data/server_config.json` atomically (temp file + rename) and notifies
subscribers; `Watch` polls the file's mtime so hand edits are picked up too.
Every login reads `Config.Get()`, so a banner or ship name changed on the
dashboard is used by the next menu the Dreamcast asks for.

The dashboard (`dashboard.go`, `static/index.html`) is one embedded HTML
page. `/api/events` is a Server-Sent Events stream: a full `world.Snapshot`
every 2 s plus individual broker events (chat, combat, log, packets, ...).
`world.Broker.Publish` never blocks; slow subscribers drop events.

## 10. Memory

Measured with 3 mock clients in a quest and after a 30-client stress run:
about 16 MB RSS, 1–2 MB Go heap (`/api/snapshot` → `runtime`). The packet
log is a fixed ring (`packet_log_size`, default 500 entries); capture is on,
live streaming of every packet to the browser is off until you tick it.

## 11. Watching the protocol — Packets and Network tabs

Every packet, in both directions, goes through one hook:

```
Conn.ReadPacket / Conn.WritePacketFrom
  -> Conn.Hook(dir, packet, relayedFrom)          internal/protocol/conn.go
  -> World.RecordPacket                           internal/world/telemetry.go
       adds where it happened: player, ship, block, room, and for forwarded
       data the session it came from
  -> PacketLog.RecordContext
       protocol.Describe annotates the bytes       internal/protocol/describe.go
       credentials are overwritten in the stored hex
  -> ring buffer (/api/packets) and, while a viewer is open,
     an EvPacket event -> /api/packets/stream (batched every 100 ms)
```

`protocol.Describe` turns a packet into a summary ("Chat from Bogo (GC
4213...): hi") and a list of fields, each an offset and length from the
first header byte with a name, value and note. It uses the same layouts as
the parsers in `structs.go` and `subcommands.go`, and `FuzzDescribe` checks
that no field ever points outside the packet.

**Where data comes from.** When the server forwards one client's data to
another (chat, 6x movement and combat, guild cards, 65/68 join notices), it
calls `Player.Relay(from, ...)` instead of `Send`; the session implements
`world.RelaySender` and passes the origin to `Conn.WritePacketFrom`, which
only hands it to the hook. That is how the inspector can say "forwarded from
s2 Alice to s4 Bob" although the bytes on the wire carry no such field.

**Packets tab** (`static/packets.js`): the live list on the left (filters for
direction, session, text, and hiding pings/movement), and for the selected
packet its hex dump next to the field list. Pointing at a byte highlights its
field and the reverse. RECV = the server read it (shown after decryption),
SEND = the server wrote it (shown before encryption).

**Network map** (`static/network.js`): a top-down tree by default, with
the server at the top, then the login gate and each ship, the lobbies and
games on each ship, and the clients in each room (wrapped into rows of six);
the layout menu switches to a radial view with the server in the middle,
and the choice is remembered. Packets travel as dots: green client → room → ship
(RECV), blue ship → room → client (SEND), orange client → room → client
(relayed). Clicking a node lists its traffic, each packet expandable to the
same annotated hex.

**Match view** (`static/match.js`, `GET /api/rooms/{id}?since=n`, data kept in
`world/roommap.go`): opened from a room. Each room remembers, per floor, the
positions its players reported (6x20/3E/3F/40/42, thinned to one sample per
4 world units or 2 s) and every combat event placed where it happened. The
plot is top-down, x right and z down in world units. BoGoma has no map
geometry, so the trails sketch the areas as players walk them. Quest spawn
points in the .dat are relative to map sections and can't be placed without
the game's map files, so a quest's enemies are listed per floor, not drawn.
The page polls once a second; `since` is the room's sample counter, so only
new samples are sent.

**Map layouts.** Each game picks a layout per floor, and the 64 command
carries the choice: 16 × {layout, entities}. Layout picks the geometry
(`MAP_CAVE01_02`) and entities the enemy/object set (`MAP_CAVE01_02_01E.DAT`).
BoGoma picks them like retail servers (newserv `generate_variations`), from
the game's seed: Forest 1 and 2 have one geometry with 5 entity sets, Caves,
Mines and Ruins have 3 geometries × 2 entity sets each, the rest is fixed
(`world/layouts.go`). Retail DC v2 uses the same Episode 1 set as GameCube
and Blue Burst; the disc's `SetDataTableOn.rel` lists them. A quest picks its
own layouts in its script (`map_designate`), so in a quest the match view
assumes layout 0, which is what BoGoma's built-in quests use.

**Game data from your disc.** BoGoma ships no game art. Give the server
your own disc image (`.cdi`, `.gdi` or `.iso`; convert CHD with
`chdman extractcd`) and it builds floor plans and character models into the
git-ignored `data/` directory:

    go run ./cmd/bogoma -disc roms/pso.cdi

On a fresh checkout that's the only step: the first start extracts in the
background (a few seconds once the image is in the page cache; reading a
cold 800 MB image can take a minute) while the servers come up, and
`data/disc.json` records which disc and extractor version produced the
data, so later starts skip it. Without `-disc`, the server uses the only
image in `roms/` when `data/` has no game data yet. `go run ./cmd/extract
-disc roms/pso.cdi` does the same by hand (`-force` also replaces hand-made
map fits). Both call `internal/gamedata`, the one entry point to the
parsers (`disc`, `mapgeo`, `ninja`, `pvr`, `avatar`).

Floor plans are rendered from the game's collision mesh.
It writes `data/maps/AA-LL.svg` (area, layout: `03-02` is Cave 1 layout 2),
exact fits in `data/maps/maps.json`, the map sections in
`data/maps/sections.json` and a walkability grid per floor in
`data/maps/AA-LL.nav.json` (for routing bots round walls), all under the git-ignored `data/`. Where things
are on the disc: geometry in `PSO/SCENE/MAP_*C.REL` (collision) and
`MAP_*N.REL` (render data and the section table), enemy and object sets in
`PSO/SET/`. Collision faces are 0x44 bytes (three vertices, normal, bounding
sphere, flags); walkable floor carries flag 0x1 or 0x40, walls 0x20, and
invisible barriers 0x40000000 (`internal/mapgeo`). The coordinates are world
coordinates, the same ones the movement subcommands report, so the plan
lines up with player positions with no calibration.

Any other image can still be used: put it in `data/maps/`, open a match on
that floor, press **Add map**, then drag, scale, rotate or mirror it until
the trails follow its paths, and **Save**. Hand fits are saved under the
room's area layout, and extraction won't overwrite them unless you pass
`-force` to `cmd/extract`.

Checked with two real clients (Flycast, December 2026): their positions on
Pioneer 2 and Forest 1 fall on the walkable areas of the extracted plans.

**Players on the Network map.** Client nodes show the player's character.
Extraction also copies the character models from your disc to the
git-ignored `data/models/`: per class (letters A–I in class order) a body
`PL?BDY00.NJ`, heads `PL?HED*.NJ`, hair `PL?HAI*.NJ`, caps `PL?CAP*.NJ` and
the textures `PL?TEX.AFS`. When that directory exists the server renders
portraits itself, `GET /api/avatar/{session}?kind=face|body&size=N` (PNG,
cached per look), and `/api/meta` reports `avatars: true`; without it the page
draws a sketch from the appearance data instead (`static/avatar.js`).

- Models are Ninja chunk models (`internal/ninja`): an `NJCM` tree of bones
  (`flags, model, pos, angle (0x10000 = full turn), scale, child, sibling`)
  whose models hold vertex chunks (a shared vertex cache, with weighted
  vertices for skinning) and polygon chunks (texture, material, triangle
  strips with UVs). Rendered in bind pose; head, hair and cap hang from body
  bone 59.
- Textures are PVR (`internal/pvr`) in an AFS archive: twiddled, VQ and small
  VQ (with mipmaps) and rectangle, in ARGB1555, RGB565 or ARGB4444. The last
  11 textures of each archive are the ten section ID emblems and a blank;
  body texture slot 0 is the emblem.
- From the appearance (61/98): android head number, hair style (cap with the
  same number where the class has caps), hair colour as a tint over the
  grey hair texture and the section ID emblem for every class. Costume,
  skin and face are mapped for the classes checked against the real client:
  each texture slot is `base + costume*a + skin*b + face*c` in
  `internal/avatar/classes.go`. FOnewearl: 26 textures per costume (4 skins x
  torso, skirt, limbs; gloves; cap), faces `238 + 4*face + skin`. HUmar: 3
  per costume plus a panel at `77 + costume`. The other classes still show
  their default costume until someone checks them the same way.
- Translucency comes from texture alpha (every material uses source-alpha
  blending): opaque texels first, soft ones (fur, glows) blended over them.
- Caps with their own bones (FOnewearl's hat) are posed by animation data
  in the game; in bind pose they sit askew.
- The default texture slots per class follow the layout documented by the
  dashgl/psov2 viewer (GPLv3, read as a format reference only; no code
  copied). Its indices come from the PC archives; the Dreamcast archives
  differ for FOnewearl.

**Items and enemies from your disc.** Extraction also reads:

- `TEXTENGLISH.PR2`: the game's string table. It holds the cipher seed and
  then PRS data encrypted with the same stream cipher as the network. It
  supplies item, enemy (normal and Ultimate) and technique names.
- `ITEMPMT.PRS`: the item tables (weapon classes, armor, shields, units,
  mags, tools). Each entry starts with its name's index.
- `ITEMMODEL.AFS` and `ITEMTEXTURE.AFS`: weapon class *c*'s model is entry
  *c*−1 and mag *m*'s is entry 151+*m*. Textures are matched by name across
  the PVM sets.
- `ITEM.BML`: the four boxes dropped items appear as (weapon; armor,
  shield, unit or mag; tool; meseta).
- Enemy models from the per-area `GSL_*.GSL` bundles (BML archives inside)
  and the bosses' own BMLs, drawn in bind pose.

The results go to `data/items/` (`items.json`, `w<class>.png`, `m<mag>.png`,
`box1-4.png`) and `data/enemies/` (`enemies.json`, with the per-layout enemy
lists, and `e<kind>.png`). Archive formats are in `internal/arc` (GSL, BML)
and `internal/pvr` (AFS, PVM). The dashboard's **Items** and **Enemies** tabs
show them with how many characters have held each item and how many of
each enemy have been defeated. Inventories in the player window and the
**Players** section are named and drawn from the same data
(`gamedata.Catalog.Describe`: grind, special, percentages, stack size,
technique disks).

Hovering a client shows who and where it is, with a live window of the
packets to, from and relayed for it. Clicking opens everything captured
(`GET /api/players/{session}`): character, look, stats, decoded inventory
slots, location, combat and the full live traffic with annotated hex.

Nothing is decoded for the stream unless a Packets or Network tab is open
(`PacketLog.Watch`). Capture into the ring buffer can be turned off in the
Packets tab; 30 mock clients stay under 18 MB RSS with it on.

## 12. Recordings and session history — `internal/recording`, `internal/history`

`World.RecordPacket` hands every packet to a `recording.Recorder` as well as
to the live log. Games get one JSON-lines file each,
`data/sessions/<date>/<time>-<room id>-<name>.jsonl`, from creation until the
last player leaves. Everything else (login, menus, lobbies) goes to that
day's `connections.jsonl`. A game file starts with an `open` line holding the
room's settings and map variations. Then come `join`, `leave` and `quest`
lines and one line per packet:

```json
{"t":1797026879051,"s":2,"d":"C","p":"62001c006006000001307a00..."}
```

Every packet a client sends is kept. Of what the server sends, only its own
packets are kept: the copies it forwards between clients are already there
as the sender's lines. Login packets go through `protocol.Redact`, which
blanks access keys, serial numbers, hardware IDs and e-mail addresses
before they reach the disk. Lines are buffered and written every two
seconds, and on shutdown open games get a `close` line saying so. Recording
is on by default; `-record=false` turns it off.

Recordings are pruned at startup and then hourly, using the config's
`recording` section (`keep_days`, default 30; `max_mb`, default 1024; 0
turns either limit off). Files past the age limit are deleted first, then
the oldest ones while the total is over the size limit. Files still being
written are never deleted (`Recorder.Prune`).

`history.Load` replays a file and builds the game: players with their time
per floor, distance, swings, hits, damage, deaths and boxes broken; a
timeline; position paths (four samples a second, split at warps); drops and
who picked them up; enemies hit, named from the disc's enemy lists; and a
count of every command and subcommand, marked by whether it is decoded. The
dashboard's **History** section lists the recordings and plays them back
on the floor map (`GET /api/sessions`, `/api/sessions/view?file=`,
`/api/sessions/raw?file=`). A live game's match view links to its recording.

What a real client showed (Bogo, solo, Forest 1, 12 minutes, 879 packets):

- **Drops are made by the game leader's client.** Breaking a box sends
  6x0B (object destroyed: entity 0x4000 + object) to everyone and 6x60
  (drop request: floor, rare table, entity, x, z) as a 62 to the leader.
  This happens even when the sender is the leader, so the server must
  deliver 62s addressed to the sender back to it, which BoGoma does. The
  leader answers with 6x5F to everyone. On Ver.2, 6x5F is 0x2C bytes: floor,
  source (2 = box, 1 = enemy), entity, x, z, two u16s, the 20-byte item
  (data1, id, data2; Meseta's amount is in data2), then a u32. Boxes often
  drop nothing.
- **Picking up** is 6x5A (item id, floor) to the leader, then the leader's
  6x59 (client, floor, item id) to everyone.
- **Dying** sends 6x89 (the killer: 0x1000 + enemy index), then 6x4D, then
  6x5D (the Meseta dropped on death, same item layout at +0x10), then 6x29
  (item 0xFFFFFFFF, the amount removed). 6x4E follows when the player can be
  revived. The history uses 6x89 to say what killed the player.
- **Enemy waves** start with 6x67 (an event number).
- 6x4B/4C carry only the HP left. The character data's HP field (20 for a
  level 1 HUmar) is a stat, not maximum HP (40), so the first hit after
  creating a game or respawning can't be given a damage figure, and the
  timeline says so. Players who were already in a game when someone joined
  have sent 6x70 with their current HP, so their first hit is counted
  (6x70's layout is newserv's and still to be checked on a real client).
  No published formula gives maximum HP from level and class, and newserv
  doesn't compute one, so BoGoma doesn't guess.
- Still undecoded, from that game: 6x22/23 (visibility around warps),
  6x2C (talking to an NPC), 6x2D, 6x31/32 (medical centre), 6x3A, 6x3B,
  6x46 (what an attack touched), 6x4A, 6x52 and 6x75 (quest flags).

## Corrections to the prompt

PROMPT.md was written from memory of several PSO versions. The code follows
the Dreamcast v2 protocol instead:

| Prompt says | Dreamcast v2 actually | Where |
|-------------|-----------------------|-------|
| header is size, command, flag | **command, flag, size** (size-first is the PC/BB format) | `protocol.Header` |
| `0x93` login | `93` is DCv1; v2 sends `9A` then `9D` (both accepted) | `onLoginCheck`, `onLogin` |
| `0xA0` ship list | ships are a `07` menu; `A0` is the client's "back to ship list" request | `sendShipMenu` |
| `0xE2`/`0xE5` character data | Blue Burst only; DC sends `61` after `95` | `onPlayerData` |
| `0xEE` welcome menu | GameCube/BB; DC uses `1A` large message and `11` info text | `onLogin`, `onMenuInfo` |
| guild cards `09`/`0A` | subcommand `6x06` inside `62`; `09` is menu info | `onTarget`, `RecordGuildCard` |
| quest download `A3` | `A3` is quest info text; files go via `44` + `13` | `SendQuestFiles` |
| DNS default 5353 *or* 53 | both supported: `-dns :53` or the config | `cmd/bogoma` |
| EXP / Meseta / rare multipliers | v2 clients compute EXP, meseta and drops themselves; the server can't change them without client patches. The values are stored, editable live and shown in the UI | `config.Gameplay` |
| `modernc.org/sqlite` | not needed: JSON files, standard library only | `internal/config`, `internal/quest` |
