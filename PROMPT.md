# Project: "BoGoma" — Educational Phantasy Star Online Ver. 2 (Dreamcast) Server & Live Introspection Dashboard

## 1. Objective & Constraints
Build a clean, well-documented, modular **Phantasy Star Online Ver. 2 (Sega Dreamcast)** server implementation in **Go (Golang)** designed so I can read the code and understand how the PSO v2 protocol, stream cipher, lobby synchronization, combat telemetry, and quest files work under the hood.

### Hardware & Environment Constraints
- **Host Machine:** Google Pixelbook Go (Intel Core m3-8100Y, 8GB RAM, Crostini Linux).
- **Resource Discipline:** Keep the server lightweight (<60 MB RAM footprint), avoid heavy ORMs or Node.js/Webpack frontend build pipelines, and use Go's standard library (`net`, `encoding/binary`, `net/http`, `html/template`) plus minimal dependencies (e.g., `modernc.org/sqlite` or JSON persistence).
- **Client Testing:** I will provide the PSO v2 Dreamcast ISO and test using **RetroArch with the Flycast core** (Broadband Adapter emulation enabled).

---

## 2. Core Architecture Requirements

Organize the repository cleanly into readable packages:
1. `cmd/bogoma/`: Entry point, CLI flags, config loader, and graceful shutdown.
2. `cmd/mockclient/`: Headless Go mock PSO DC client speaking the v2 handshake and packet protocol for rapid automated testing.
3. `cmd/padbot/` & `cmd/testrunner/`: Automated RetroArch input injector and screenshot/save-state test orchestrator.
4. `internal/crypto/` & `internal/prs/`:
   - PSO Dreamcast stream cipher (PRNG keystream generator initialized by the 32-bit server/client seeds in the `0x17` Welcome packet), clearly commented with bit-level explanations.
   - Sega PRS compression/decompression for PSO quest files.
5. `internal/protocol/`:
   - Binary packet reader/writer (little-endian framing: 2-byte size, 1-byte command ID, 1-byte flags, payload).
   - Well-named constants and structs for PSO v2 packets (`0x17` Welcome, `0x93`/`0x9D` Login, `0x19` Redirect, `0xA0` Ship List, `0xE2`/`0xE5` Character Data, `0x60`/`0x62` Game/Lobby Action Subcommands, `0x06` Chat, `0x09`/`0x0A` Guild Cards, `0xA2`/`0xA3` Quest List & Quest Data download).
   - Reference `fuzziqersoftware/newserv` and Sylverant PSO DC protocol specifications for accurate PSO v2 Dreamcast packet structures and quest binary layouts.
6. `internal/dns/`: Lightweight local UDP DNS interceptor (configurable port, default `5353` or `53`) that resolves Sega/SonicTeam PSO hostnames (`pso-us01.sonic.sega.jp`, `pso-eu01.sonic.sega.jp`, `auth01.dricas.com`, etc.) to the host's local IP.
7. `internal/config/`: Hot-reloadable runtime server configuration persisted to `data/server_config.json`, supporting live updates without restarting the server:
   - **Welcome Menu & MOTD:** Custom Welcome Banner text (supporting PSO color codes like `$C2`, `$C6`), Ship Name, Block Names, and Lobby Greeting.
   - **Offered Quests:** Active quest catalog (toggle which quests appear at the Hunter's Guild counter, set quest categories, and serve `.bin`/`.dat` files).
   - **Gameplay Multipliers:** Configurable EXP rate, Meseta rate, and Rare Drop boost toggles.
8. `internal/quest/`: Parser, serializer, and editor for PSO v2 quest files (`.bin` script/metadata + `.dat` entity/enemy spawn layout):
   - Parse and edit quest title, short/long descriptions, NPC dialogue strings, and `.dat` enemy/object spawn tables (enemy type IDs, coordinates, wave numbers).
   - Include at least 2 built-in sample/homebrew starter quests (e.g., a custom Forest 1 Patrol quest) generated cleanly in Go so the Guild Counter works out of the box even before importing external quest packs.
9. `internal/world/`: Thread-safe state manager (using `sync.RWMutex` and an event pub/sub broker) tracking:
   - Connected clients, active Ships, Blocks, Lobbies, and Pioneer 2/Ragol game rooms.
   - Character profiles (Name, Class, Level, Section ID, HP/TP, Meseta, Inventory summary).
   - Combat & activity metrics (Damage dealt per player, damage taken, player deaths, enemy kills, chat log, Guild Card exchanges).
10. `internal/dashboard/`: Embedded single-page web UI (`http://localhost:8080`) using clean HTML/CSS + Server-Sent Events (SSE) or WebSockets (no heavy JS frameworks) with 5 focused tabs:
    - **Live Sessions & World:** Logged-in players, IP/port, current Ship/Block/Area, active rooms, and live Lobby Chat feed.
    - **Characters & Guild Cards:** Live character stats, Section ID badges, and Guild Card directory.
    - **Combat Telemetry:** Real-time stream of damage events, damage leaderboard, enemy kills, and player deaths.
    - **Server Controls (Live Config):** Interactive forms to edit the **Welcome Menu / MOTD banner** (with live PSO color preview), rename Ships/Blocks, adjust EXP/Drop rates, and toggle **Offered Quests** on/off in real time.
    - **Quest Editor & Packet Inspector:**
      - **Quest Editor:** Select any quest, edit its Title, Description, NPC dialogue lines, and Enemy Spawn Waves (swap enemy types/counts), and save/export valid PRS-compressed `.bin`/`.dat` files.
      - **Telemetry & Packet Log:** Go heap memory (`runtime.MemStats`), goroutine count, packets/sec, and a toggleable live hex/decoded packet log.

---

## 3. Automated RetroArch Control & Screenshot Harness (Phase 0 Setup)

Configure a headless-capable test harness (`cmd/testrunner/` and `cmd/padbot/`) so you (Antigravity) can autonomously drive RetroArch and capture verification screenshots on ChromeOS Crostini without manual clicking:
1. **RetroArch Network Control Interface (`network_cmd_enable = "true"`):**
   - Configure RetroArch (`~/.config/retroarch/retroarch.cfg`) with `network_cmd_enable = "true"`, `network_cmd_port = "55355"`, `auto_screenshot_filename = "true"`, and `screenshot_directory` pointing to `./test_artifacts/screenshots/`.
   - Use UDP commands sent to `127.0.0.1:55355` (`SCREENSHOT`, `LOAD_STATE`, `SAVE_STATE`, `RESET`, `FRAMEADVANCE`) to reset the emulator to a known title-screen save state before each milestone test and capture clean framebuffer PNGs.
2. **Input Automation (`cmd/padbot/`):**
   - Check if `/dev/uinput` is writable in the Crostini container. If yes, build a tiny Go `uinput` virtual gamepad CLI (`./padbot`) that RetroArch binds to Player 1 so you can script deterministic menu sequences (`D-Pad`, `A`, `B`, `Start`, `WAIT`).
   - If `/dev/uinput` is unavailable in the container, configure RetroArch to launch under XWayland (`sommelier -X retroarch`) and use `xdotool` keyboard injection mapped to RetroArch's default RetroPad keys (`Arrow keys`, `X` = A, `Z` = B, `Enter` = Start).
3. **Combined Dashboard + Emulator Verification:**
   - For each milestone, run your automated test script to: (a) boot the Go server, (b) load the RetroArch title save state via UDP `LOAD_STATE`, (c) execute the scripted controller sequence to log in / enter the lobby / start a quest, (d) trigger a RetroArch UDP `SCREENSHOT`, and (e) use your browser tool to capture a matching screenshot of the Go Introspection Dashboard (`http://localhost:8080`).

---

## 4. Phased Implementation & Verification Workflow

Execute this project **one milestone at a time**. Do NOT proceed to the next milestone until the current milestone passes automated tests and we capture verification screenshots.

### Phase 0: Environment, RetroArch Setup & Automation Harness
- Inspect the local Linux environment (`go version`, `retroarch`, `/dev/uinput`, `xdotool`, `iptables`/port permissions).
- Create a `docs/RETROARCH_SETUP.md` guide detailing:
  - Exact RetroArch Flycast core options to enable Broadband Adapter (BBA) emulation.
  - How to configure Dreamcast network settings (Static IP, Gateway, DNS pointing to our Go DNS server).
  - Notes on PSO v2 US vs. EU ISO (how to bypass the Sega Hunter's License SSL check via CodeBreaker/cheat file or EU ISO).
- Build `cmd/mockclient/`, `cmd/padbot/`, and `cmd/testrunner/`, and configure `retroarch.cfg` for UDP commands (`55355`) and screenshot output.

### Milestone 1: DNS Resolution & Encrypted Handshake (`0x17` -> `0x93`)
- Implement `internal/dns`, `internal/crypto`, and the TCP Login Gate listener.
- Write unit tests verifying the PSO Dreamcast cipher encrypts/decrypts known test vectors identically to the Dreamcast client.
- Ask me once to boot my PSO v2 ISO in RetroArch and save `State Slot 1` at the main menu ("Online Game" highlighted) so all future runs are automated.
- **Milestone 1 Deliverable:** Capture Screenshot #1 (RetroArch passing DNS/handshake + terminal showing decrypted client packets).

### Milestone 2: Authentication, Live Server Config, Ship/Block Menu & Character Stats
- Implement `internal/config` (hot-reloadable JSON config), Serial/Access Key registration, Welcome Banner (`0x17`/`0xEE`), Ship/Block list transmission, and Character Data (`0xE2`/`0xE5`) parsing.
- Stand up the Dashboard (`:8080`) with **Live Sessions**, **Characters**, and **Server Controls** (allowing live edits to the Welcome Menu text and Ship/Block names).
- **Milestone 2 Deliverable:** Run automated test script and capture Screenshot #2 (RetroArch displaying custom Welcome Menu & Ship name edited via the Dashboard + Dashboard showing the connected character's stats).

### Milestone 3: Pioneer 2 Lobby, Movement, Chat & Guild Cards
- Implement Lobby state synchronization (`0x67`/`0x68`), player position/animation broadcasts (`0x60`), overhead chat bubbles (`0x06`), and Guild Card registration/sending (`0x09`/`0x0A`).
- Add the Live Chat Feed and Guild Card viewer to the Dashboard.
- **Milestone 3 Deliverable:** Run automated test script and capture Screenshot #3 (Character in Pioneer 2 lobby speaking in a chat bubble + Dashboard showing chat log and Guild Card data).

### Milestone 4: Hunter's Guild Quest Counter, Forest 1 Combat & Damage/Death Telemetry
- Implement team/game room creation (`0x64`), Hunter's Guild Quest selection & download (`0xA2`/`0xA3`), Pioneer 2 -> Forest 1 warp transitions, and combat action subcommand parsing (`0x60`/`0x62`) to extract damage numbers, enemy kills, and player deaths.
- Update the Dashboard with **Offered Quests** toggles and live **Combat Telemetry**.
- **Milestone 4 Deliverable:** Run automated test script and capture Screenshot #4 (Player accepting an offered quest at the Guild Counter and fighting in Forest 1 in RetroArch + Dashboard displaying live damage and death events).

### Milestone 5: Web Quest Editor & PRS Compression Pipeline
- Implement Sega PRS compression/decompression (`internal/prs`) and `.bin`/`.dat` quest parsing/serialization (`internal/quest`).
- Enable the **Quest Editor** tab in the Dashboard so I can modify quest titles, NPC text, and enemy spawn waves, save the modified quest, and immediately play it in RetroArch.
- **Milestone 5 Deliverable:** Run automated test script and capture Screenshot #5 (Quest Editor tab showing a modified quest + RetroArch loading the edited quest text/enemies in-game).

### Milestone 6: Multi-Client Stress Test & Architecture Walkthrough Docs
- Run `mockclient` alongside RetroArch in the same lobby/room to verify multi-player state broadcasting and measure total RAM/CPU usage on the Pixelbook Go.
- Generate `docs/PROTOCOL_WALKTHROUGH.md` mapping each phase of the PSO v2 connection lifecycle directly to the corresponding Go files and functions.
- **Milestone 6 Deliverable:** Run automated test script and capture Screenshot #6 (Two characters visible together in RetroArch + Dashboard showing multi-session metrics and <60 MB RAM usage).

---

## 5. Immediate First Step
Start now with **Phase 0**:
1. Check Go, RetroArch, `/dev/uinput`, and X11/Wayland utilities in the terminal.
2. Scaffold the Go module (`go mod init bogoma`) and directory layout.
3. Build `cmd/padbot` and configure RetroArch's UDP Network Command interface.
4. Write `docs/RETROARCH_SETUP.md` and `README.md`.
5. Present the Phase 0 summary and confirm readiness to begin **Milestone 1**.
