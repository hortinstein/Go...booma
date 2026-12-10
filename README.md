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
open http://localhost:8080          # dashboard
go run ./cmd/mockclient             # a headless Dreamcast logs in, chats, takes a quest, fights
go run ./cmd/mockclient -scenario stress -n 30
go test -race ./...
```

To play from RetroArch/Flycast, follow [docs/RETROARCH_SETUP.md](docs/RETROARCH_SETUP.md)
(BBA options, DNS, US/EU discs and the Hunter's License). To learn how the
protocol works, read [docs/PROTOCOL_WALKTHROUGH.md](docs/PROTOCOL_WALKTHROUGH.md).

Useful flags for `bogoma`: `-verbose` (log every packet), `-dns :53`,
`-no-dns`, `-ip 192.168.1.20` (address sent to clients), `-dashboard :8080`,
`-data data`.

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
│   ├── quest/          # .bin/.dat parser, serializer, script assembler, built-in Forest 1 quests
│   ├── world/          # Thread-safe players/lobbies/games, pub/sub broker, telemetry, packet log
│   ├── server/         # Login gate and ship sessions: menus, lobbies, games, quests
│   ├── mockclient/     # Library behind cmd/mockclient (also used by the integration test)
│   ├── retroarch/      # RetroArch UDP network-command client
│   ├── padbot/         # Pad back ends and the .pad script interpreter
│   └── dashboard/      # Embedded web UI (5 tabs), SSE, config and quest editor APIs
├── testdata/scenarios/ # .pad scripts for each milestone (+ mock_only.pad, no emulator)
├── scripts/            # RetroArch config snippet, Flycast BBA options, setup script
├── docs/               # Protocol walkthrough and emulator setup
└── data/               # Created at first run: server_config.json, quests/ (JSON, no database)
```

## ✅ Status

| Milestone | Server side (tested headlessly) | On a real Dreamcast/Flycast |
|-----------|---------------------------------|-----------------------------|
| 1. DNS + encrypted handshake | cipher test vectors, DNS tests, mock login | to verify (`milestone1_handshake.pad`) |
| 2. Login, live config, ship/block menus, character data | integration test; live banner/ship edits reach the next login | to verify (`milestone2_ship_menu.pad`) |
| 3. Lobby, movement, chat, guild cards | two mock clients see each other, chat, exchange cards | to verify (`milestone3_lobby.pad`) |
| 4. Games, quest counter, quest download, combat telemetry | quest download to all players; kills/damage/deaths tracked | to verify (`milestone4_quest_combat.pad`) |
| 5. Quest editor + PRS | edit → compile → download → re-parse round trip; PRS fuzzed | to verify (`milestone5_quest_editor.pad`) |
| 6. Multi-client + docs | 30-client stress, ~16 MB RSS | to verify (`milestone6_stress.pad`) |

What still needs a real disc: the menu timings in the `.pad` scripts, the
built-in quests' scripts and object sets on hardware, and the
emulator-network details flagged **(verify)** in the setup guide. EXP/Meseta/rare
multipliers are stored and editable but PSO Ver.2 calculates those on the
client, so the server can't apply them.

## 🧪 Testing

```sh
go test -race ./...                                           # unit + integration tests
go run ./cmd/testrunner -mock testdata/scenarios/mock_only.pad   # full stack, no emulator
go run ./cmd/testrunner                                       # milestones with RetroArch
```

`internal/server/server_test.go` drives two mock clients through the whole
lifecycle (login → lobby → chat → guild card → game → quest download → combat
→ disconnect) against a real server over TCP with encryption.

## 📚 References

- [newserv](https://github.com/fuzziqersoftware/newserv) (MIT): packet
  structures, cipher, PRS and quest formats were checked against it.
- Sylverant PSO documentation.
