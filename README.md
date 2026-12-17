# GoBooma 

> An educational Phantasy Star Online Ver. 2 (Sega Dreamcast) server & live introspection dashboard written in Go.

<p align="center">
  <img src="Gemini_Generated_Image_w85ey8w85ey8w85e.jpg" alt="GoBooma Mascot" width="400" />
</p>

---

**GoBooma** is a lightweight, modular, and easy-to-read implementation of a PSO v2 Dreamcast server. Designed from the ground up for learning and prototyping on resource-constrained setups (like a Pixelbook Go), it breaks down PSO's custom cryptography, packet framing, lobby state, and combat mechanics into clean, idiomatic Go.

---

## 🚀 Project Overview

- **Go-Powered Concurrency:** Handles DNS interception, login/patch, ship/block, and lobby instances using standard library goroutines and zero bloated dependencies.
- **Live Introspection Dashboard:** Built-in web UI (`:8080`) showing real-time active sessions, character VMU stats, live lobby chat, and combat metrics (damage, kills, deaths).
- **Quest & Event Editing:** Live web controls for custom welcome banners, server rates, and interactive PSO quest parsing (`.bin`/`.dat` file management).
- **Automated Verification:** Programmatic RetroArch/Flycast test integration using UDP command scripting and automated state/screenshot capture.

## ⚡ Quick start

Needs Go 1.24+. No other dependencies.

```sh
go run ./cmd/bogoma                 # login gate 9000/9001/9100/9200/9201, ships 5110+, DNS :5353
go run ./cmd/bogoma -disc roms/pso.cdi   # same, plus floor plans and character portraits from your disc
open http://localhost:8080          # dashboard
go run ./cmd/mockclient             # a headless Dreamcast logs in, chats, takes a quest, fights
go run ./cmd/mockclient -scenario stress -n 30
go test -race ./...
```

To play from RetroArch/Flycast, follow [docs/RETROARCH_SETUP.md](docs/RETROARCH_SETUP.md)
(BBA options, DNS, US/EU discs and the Hunter's License). To learn how the
protocol works, read [docs/PROTOCOL_WALKTHROUGH.md](docs/PROTOCOL_WALKTHROUGH.md).

The dashboard opens on an **Overview**: who is online and how many games are
running, all-time totals across every character (time played, games, kills,
deaths, items, distance), the last 14 days of activity, the most active and
most recent characters, enemies defeated, time per floor, and the spread of
classes, Section IDs and levels. The other views are grouped into sections:

| Section | Views |
|---------|-------|
| **Live** | players and rooms with lobby chat and the server log; combat telemetry; **Watch** (the emulator's screen, live) |
| **Players** | every character's lifetime record; who is online now, with guild cards |
| **History** | recorded games, replayed from their packets |
| **Game data** | items and drop tables; enemies (from your disc) |
| **Protocol** | **Network map** (ships, rooms and clients as nodes with packets flowing between them: RECV, SEND and client-to-client relays); **Packets** (every packet as it arrives, its raw hex next to a decoded field list) |
| **Server** | settings (welcome text, ships, rates, offered quests); **Runtime** (heap, goroutines, packet rates) |

`?tab=<name>` opens a view directly, and the address bar follows the open
view. Clicking a room (in Live, or double-clicking it on the map) opens its
**match view**: the game's settings, players, enemies hit and killed, and a top-down plot per
floor of where everyone has walked and where kills, hits and deaths
happened. Start the server with `-disc` pointing at your own disc image
(or put the image in `roms/`) and it extracts, once, the floor plans for
every area and layout and the character models into the git-ignored
`data/`. The plans line up with player positions with no calibration, and
the Network map shows each player's actual character, rendered by the
server; without the disc it draws a sketch from the appearance data. The
same extraction names every item and enemy from the game's own text and
tables and draws weapons, mags and enemies from their models (**Game data**
section). It also reads the drop tables (`ITEMPT.AFS` and
`ITEMRT.AFS`): the Items view shows, for every difficulty and Section ID,
what each enemy and box drops, its meseta, its rare item and the odds, and
clicking an item lists everywhere it drops as a rare. Hits name the enemy, inventories show item names and
pictures, and every character gets a lifetime record in `data/players`
(**Players** section): time online and in games, time and distance per
floor, enemies fought and defeated by kind, damage, deaths, levels,
inventory, and a log of what happened. Hovering a client shows a live window
of its traffic, and clicking opens everything captured for that player.

Pickups are tracked live: each game remembers what dropped where (and from
which enemy or box), so when a player picks something up, the combat feed,
the match map and the player view say what it was and where it came from.
The player's lifetime log ties it to the inventory: "gained Monomate
(picked up from Booma on Forest 1)".

**Bots** (the Bots section) are characters the server itself puts in a
lobby. Name one and press *Spin up* to put it in the lobby straight away,
or pick a bot from the list to see its render, where it is and who is with
it, drive it, configure it or kill it. You give each one a name, class,
Section ID, level and look (costume, skin, face, head or hair, hair and name
colour, build and height, limited to what the class has on Ver.2), a behaviour
script (`say`, `wait`, `move`, `goto`, `face`, `drop`, `follow`, `home`,
`stop`, run in a loop) and chat answers ("when they say *gift*, reply
*Here you go, {name}* and drop *Saber +3*"). Players see the bot in the
lobby, its chat bubbles and the items it drops; the dashboard can also make
it talk, run to a player, join a player's game or drop an item by hand.
Items to drop are picked from your disc's item catalogue (written as
`#000100 +3`, since several items share a name) or typed by name.
The **item workshop** on the Items page makes items with your own rolls:
click any item in the catalogue, then set its grind, special, attributes,
unit slots, DEF/EVP bonus, unit modifier, stack size or technique level and
wrapping. You see its bytes as you go and anything the game wouldn't roll.
Saved items go in an item library (`data/bot_items.json`) and bots drop them
as `@name` in chat answers and script lines; the workshop can also drop one
straight away from a running bot.
Items exist only in games, so a drop for someone in a lobby waits until
they are in one. Weapons a bot drops carry its tag in data1 byte 11, which
the Bots view finds in players' inventories. Bots live in `data/bots.json`.
See `internal/bots` for the script language and item names.

**PSO history** (under How it works) tells the story of the community and
the cheaters: a sourced timeline from 2000 to the last official server in
2010, the people involved (Barubary, Broomop, Fuzziqer, Schthack, BlueCrab,
Sodaboy), a Ver.1 vs Ver.2 comparison (features, and the login, save and
game-list commands that differ on the wire), and how player killing, inventory wipes, freezes and crashes worked at the
packet level. Most of them come down to one byte pair: the client_id in a
subcommand, which Dreamcast clients trusted. An interactive demo shows which
versions obey a forged subcommand. The page also covers how Ver.2, the
GameCube release, proxies and community servers fixed it, and notes that
BoGoma, like Sega's 2001 servers, doesn't check it yet.

Quests can be imported and exported as `.qst`, the format quest packs are
shared in (DC, PC and GC framings, online and download quests). Drop
`.qst` files into `data/quests`, or use the API while the quest editor tab
is parked: `POST /api/quests/import` (form field `qst`) and
`GET /api/quests/{id}/qst`.

Every game is also recorded, packet by packet, to `data/sessions`. Access
keys, serials and e-mail addresses are masked before anything is written.
The **History** section rebuilds any recorded game from those packets.
You get a timeline you can scrub or play back on the floor map: where each
player was, their trails, enemy waves, hits, kills, deaths, broken boxes,
drops and who picked them up. Each game also gets a summary per player and
a table of every packet type seen, marked by whether it is decoded yet.
Because the rebuild reads the raw packets, a better decoder improves the
recordings already on disk. Old recordings are deleted after 30 days or
once they pass 1 GB, oldest first (both limits are under Server controls).
See sections 7, 8, 11 and 12 of the walkthrough.

Useful flags for `bogoma`: `-disc roms/pso.cdi` (game data from your disc),
`-verbose` (log every packet), `-dns :53`, `-no-dns`, `-ip 192.168.1.20`
(address sent to clients), `-dashboard :8080`, `-data data`, `-record=false`
(stop saving games to `data/sessions`), `-screen :99` (the **Watch** tab streams
the emulator's X display, via ffmpeg, while anyone has it open).

## 📦 Directory Structure

```text
├── cmd/
│   ├── bogoma/         # Server entry point: flags, config, DNS, dashboard, graceful shutdown
│   ├── mockclient/     # Headless PSO DC v2 client (scenarios: login, lobby, chat, game, quest, combat, stress)
│   ├── padbot/         # Scripted Dreamcast controller: uinput virtual pad or xdotool
│   └── testrunner/     # Server + RetroArch + padbot + screenshots + EXPECT checks → test_artifacts/
├── internal/
│   ├── crypto/         # PSO DC/PC stream cipher (lagged Fibonacci), heavily commented
│   ├── prs/            # Sega PRS compression / decompression
│   ├── protocol/       # Packet framing, encrypted Conn, commands, structs, subcommands, colour codes
│   ├── dns/            # UDP DNS responder for Sega's PSO hostnames
│   ├── config/         # Hot-reloadable data/server_config.json (MOTD, ships, quests, rates)
│   ├── quest/          # .bin/.dat parser, serializer, script assembler, .qst import/export, built-in Forest 1 quests
│   ├── world/          # Thread-safe players/lobbies/games, pub/sub broker, telemetry, packet log
│   ├── stats/          # Persistent per-character stats and event logs (data/players)
│   ├── recording/      # Every packet saved to data/sessions, one JSON-lines file per game; retention
│   ├── history/        # Rebuilds a recorded game: timeline, paths, drops, kills, packet coverage
│   ├── gamedata/       # One entry point to the disc parsers: maps, models, items, enemies, drop tables
│   ├── disc/ mapgeo/ ninja/ pvr/ arc/ avatar/  # disc image, floor plans, models, textures, archives, portraits
│   ├── bots/           # Server-side bot definitions: behaviour scripts, chat rules, item specs, tags (data/bots.json)
│   ├── server/         # Login gate and ship sessions: menus, lobbies, games, quests; runs the bots
│   ├── mockclient/     # Library behind cmd/mockclient (also used by the integration test)
│   ├── retroarch/      # RetroArch UDP network-command client
│   ├── padbot/         # Pad back ends and the .pad script interpreter
│   └── dashboard/      # Embedded web UI (7 sections, 13 views), SSE, config/quest APIs (the quest editor tab is parked; its API remains), live packet stream
├── testdata/scenarios/ # .pad scripts for each milestone (+ mock_only.pad, no emulator)
├── scripts/            # RetroArch config snippet, Flycast BBA options, setup script
├── docs/               # Protocol walkthrough and emulator setup
└── data/               # Created at first run: server_config.json, quests/, players/ (JSON, no database); maps/ models/ items/ enemies/ from your disc
```

## ✅ Status

| Milestone | Server side (tested headlessly) | On a real Dreamcast/Flycast |
|-----------|---------------------------------|-----------------------------|
| 1. DNS + encrypted handshake | cipher test vectors, DNS tests, mock login | ✅ verified (US Ver.2 disc, Flycast) |
| 2. Login, live config, ship/block menus, character data | integration test; live banner/ship edits reach the next login | ✅ verified: custom banner, ship menu, character data |
| 3. Lobby, movement, chat, guild cards | two mock clients see each other, chat, exchange cards | ✅ lobby, movement, chat bubbles, guild card exchange both ways (real client ↔ `mockclient -card-to`) |
| 4. Games, quest counter, quest download, combat telemetry | quest download to all players; kills/damage/deaths/pickups tracked | ✅ games, Hunter's Guild counter (categories, quest list, download), Forest 1 combat telemetry, the drop/pickup layouts |
| 5. Quest editor + PRS + `.qst` | edit → compile → download → re-parse round trip; `.qst` round trip and other formats; PRS and `.qst` fuzzed | ✅ title, description and dialogue edited through the dashboard show up at the counter and in the quest (the editor tab is parked for now; `/api/quests` still edits); `.qst` import/export to verify |
| Bots | mock clients see the bot (67/68/65), its chat answers, queued and live drops, the tag, pickups credited to it | ✅ bot model, name and chat bubbles in the lobby; its Saber and Frame drop beside the player, are picked up and saved; it joins the player's game and shows in the party; weapon tag survives pickup and the memory card |
| 6. Multi-client + docs | 30-client stress, ~18 MB RSS | ✅ real client + mock client in one lobby, 13 MB of Go runtime memory |

What still needs a real disc: the menu timings in the `.pad` scripts, the
built-in quests' Forest 1 enemy waves on hardware, the 6x70 layout that
gives a joining player's companions' HP, and the
emulator-network details flagged **(verify)** in the setup guide. EXP/Meseta/rare
multipliers are stored and editable but PSO Ver.2 calculates those on the
client, so the server can't apply them.

## 🧪 Testing

```sh
go test -race ./...                                           # unit + integration tests
go run ./cmd/testrunner -mock testdata/scenarios/mock_only.pad   # full stack, no emulator
go run ./cmd/testrunner                                       # milestones with RetroArch
```

GitHub Actions (`.github/workflows/ci.yml`) runs gofmt, vet, the race
tests, the mock-client full-stack run, and a short fuzz pass over every
parser that reads untrusted bytes, on each push.

`internal/server/server_test.go` drives two mock clients through the whole
lifecycle (login → lobby → chat → guild card → game → quest download → combat
→ disconnect) against a real server over TCP with encryption.

## 📚 References

- [newserv](https://github.com/fuzziqersoftware/newserv) (MIT): packet
  structures, cipher, PRS and quest formats were checked against it.
- Sylverant PSO documentation.
