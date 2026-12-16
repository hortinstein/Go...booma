# AGENT.md: working on BoGoma

Notes for coding agents (and people) changing this repository. Read
`PROMPT.md` for the goals and `docs/RETROARCH_SETUP.md` for the emulator.

## Use newserv as the protocol reference

[fuzziqersoftware/newserv](https://github.com/fuzziqersoftware/newserv) is the
most complete open description of the PSO wire protocol. When a field, size or
offset is unclear, check newserv before guessing, and cite it in the comment.

```sh
git clone --depth 1 https://github.com/fuzziqersoftware/newserv.git /tmp/newserv
```

Last checked against commit `000c8adab70d` (2026-12-05).

| Question | newserv file | BoGoma file |
|----------|--------------|-------------|
| Packet layouts (`struct C_*` / `S_*`, with offsets and sizes) | `src/CommandFormats.hh` | `internal/protocol/structs.go` |
| Game subcommands (`6xNN`: `G_*` structs) | `src/CommandFormats.hh`, `src/ReceiveSubcommands.cc` | `internal/protocol/subcommands.go`, `internal/world/telemetry.go` |
| How the server answers each command | `src/ReceiveCommands.cc` (`on_9A`, `on_9D`, ...) | `internal/server/session.go` |
| Character data (`0x61`), stats, inventory | `src/PlayerSubordinates.hh`, `src/LevelTable.hh` | `internal/protocol/structs.go` (`ParseCharacter`) |
| Accounts, serial numbers, guild card numbers | `src/Account.cc`, `src/DCSerialNumbers.hh` | `internal/world/world.go` (`AssignGuildCard`) |
| Quest `.bin` header and script opcodes | `src/QuestScript.hh` | `internal/quest/bin.go` |
| PRS compression | `src/Compression.cc` | `internal/prs` |
| Drop tables (`ITEMPT`/`ITEMRT`), rare rate byte | `src/CommonItemSet.hh`, `src/RareItemSet.cc` | `internal/gamedata/loot.go` |

When you add or change a packet layout, also annotate it in
`internal/protocol/describe.go` (the dashboard's Packets tab shows those
fields next to the hex). Mark credentials with `secret()` so they are masked
in the stored hex, and run `go test -fuzz FuzzDescribe ./internal/protocol`
for a minute. Forwarded data goes through `Player.Relay(from, ...)`, not
`Send`, so the inspector can show where it came from.

`TestStructSizes` in `internal/protocol/protocol_test.go` pins our struct
sizes to newserv's `__packed_ws__` sizes. Keep it in step when adding packets.

newserv covers every PSO version. The `DC_V2` cases are the ones that apply
here; DCv1 uses `90`/`93` where v2 uses `9A`/`9D`.

## Verified against a real PSO Ver.2 client

These were checked with `roms/IVES_PSOV2_US_R2_EP.cdi` in Flycast. Where the
real client differs from newserv's comments, the real client wins: keep
regression tests built from captured bytes (`TestParseRealDCv2Login`).

| Topic | newserv | Real DCv2 client / BoGoma |
|-------|---------|---------------------------|
| `9A` bytes 0x40–0x47 | named `player_tag`, `guild_card_number` | contains the 8-byte hardware ID (the same bytes as `9D` 0x08). newserv's `on_9A` ignores the field for `DC_V2`, and BoGoma does too |
| Client storage of the number | n/a | the client doesn't keep it between boots (each login gate `9D` says unset), but other players' memory cards keep it in saved guild cards, so it must be reproducible |
| `9D` unset guild card | comment says `0xFFFFFFFF` | a fresh save sends `player_tag = 0xFFFF0000`, `guild_card_number = 0x0000FFFF`. `world.UnsetGuildCard` accepts 0, 0xFFFF and 0xFFFFFFFF |
| Guild card number | account ID = serial number parsed as hex (the number reveals the serial; everyone on a shared serial collides) | **BoGoma differs on purpose**: HMAC-SHA256 of serial + access key + hardware ID + character name under a per-server secret, mapped to 8 digits; collisions take the next free number. Secret and assignments live in `data/guild_cards.json` (keep it private, back it up: losing it renumbers everyone). Assigned at `9D`; the number the client sends is not trusted. See `internal/world/guildcards.go` |
| Serial/access key check | `DCSerialNumbers.cc` reimplements Sega's algorithm | the game validates the serial **locally** before connecting, so made-up serials are rejected on screen. Never commit real serial/access keys; ask the user for them |
| Player max HP | not derived from character data | `0x61` has only the HP *stat* (20 for a level 1 HUmar, whose pool is 40). HP is unknown until `6x4B`/`6x4C` reports `current_hp`, or `6x70` (sent to a joiner by each player already in the game) carries it. No max-HP formula is published and newserv has none: don't invent one |
| `6x70` (DCv2) | `G_SyncPlayerDispAndInventory_DC_PC_6x70`, 0x490, `current_hp` at subcommand 0x2A | **not yet checked on a real client.** Capture a join into a running game, check the HP against the game's display, then mark it checked in `internal/protocol/items.go` |
| `6x5F`, `6x5D`, `6x59`, `6x5A`, `6x29` | `G_*` structs | checked (12-minute Forest 1 game). `6x2A` (player drops an item) is newserv's layout, unchecked. The decoders are in `internal/protocol/items.go`, shared by `world` and `history` |
| `6x0A`, `6x4B/4C`, `6x4D`, `6x1F/20/21`, `6x3E/3F/40/42` | `G_*` structs | offsets in `subcommands.go` match |
| `0x61` (DCv2) | `C_CharacterData_DCv2_61_98`, 0x4F0 | matches; name, class, Section ID, stats and items decode correctly |
| Item data2 (the last 4 bytes of an item) | weapons, armor and tools leave it zero; mags and meseta use it | **not stored by a DCv2 client**: a server-dropped item with data2 set comes back zero in 6x70 after pickup and in 61 after saving, and mags carry zeros there too (v2 packs mag data into data1) |
| Spare item bytes (checked 2026-12, server drops, pickup, memory card) | n/a | weapon byte 11 (amount of an empty third attribute) is kept and the weapon looks and equips normally: server bots put their tag there. Weapon byte 5 and armor byte 3 are kept but make the item "????" (can't equip). Armor bytes 10-11 are cleared on pickup |
| Server-made drops | `$item`: 6x5D from the server, item ID from 0xCC000000 | work as is: the item appears, the leader's client grants the pickup (6x59) and the ID is saved to the memory card until the next game renumbers it |
| Quest header 0x0C/0x0E/0x11 | `unknown_a1..a3` | still unknown; write 0xFFFF, 0xFFFF, 0 as newserv does |

When newserv itself says "unknown", leave the field named `unknown` with
newserv's default value rather than inventing a meaning.

## Testing

- `go test ./...` must pass. The server tests use the mock client and need no
  emulator.
- Real-client tests run RetroArch + Flycast headless (Xvfb), driven by
  xdotool. See section 0 of `docs/RETROARCH_SETUP.md`. Points that cost time:
  - **Turn DCNet off** (`reicast_dcnet = "disabled"`). It is on by default in
    newer cores and sends the Dreamcast's traffic, including the license
    check with the serial/access key, to Flycast's cloud service instead of
    BoGoma.
  - Flycast maps the `z` key to Dreamcast **A** and `x` to **B**. Hold keys
    about 0.1 s; longer holds auto-repeat in menus.
  - Save states don't work with this core setup. Boot from the title screen
    (about 45 s to the lobby); the VMU and flash persist.
  - To reach enemies fast, use the newserv-style cheats (on when
    `gameplay.allow_cheats` is true): `$warp <floor>` (6x94 to the sender)
    and `$unlock` (newserv's `$swsetall`: 256 6x05 switch flags in one 6C to
    the game, which opens locked doors and fences, the red ones on the
    minimap). Blue laser fences are passable without it. On the pad, send them as
    registered chat shortcuts. A real client sends `$` literally; in the mock
    write `$$` because its text encoder turns `$` into a colour escape.
  - Co-op combat test (2026-12): real client "Bogo" plus mock `BotBuddy`
    (`mockclient -scenario combat -join <game> -stay`) in one game on Forest 1.
    Telemetry matched the game: hits, HP (10 after hits, 0 on death), deaths,
    and per-enemy kill dedupe.
- Two real clients at once (2026-12): a second RetroArch with its own
  `--config` (copy of `retroarch.cfg` with `system_directory`,
  `savefile_directory`, `rgui_config_directory` pointing at a copy under
  `test_artifacts/`), its own `network_cmd_port`, on its own Xvfb display.
  Each memory card port holds one character; create the second one with NEW
  GAME on Port B. Notes:
  - On the second display the keypad sends `KP_Up/KP_Down/KP_Left/KP_Right`,
    not `KP_8` etc.
  - A new character's first online login asks for the serial and access
    key, pre-filled from flash, then shows both on a confirm screen. Don't
    keep or share screenshots of those screens.
  - Prompts default to "No" (connect, server terms): press Up, then A. Wait
    for the text to finish typing before pressing A, or it starts over.
  - Two copies of the *same* character share a guild card number (the
    identity includes the name), so use two characters.
  - The flash stores the DNS address entered at setup. If the host's IP has
    changed, add the old one to `lo` (`sudo ip addr add <old>/32 dev lo`) and
    run `bogoma -dns <old>:53 -ip <old>`; remove it afterwards.
- Recordings (2026-12): every game is saved to `data/sessions` (git-ignored).
  To check a new decoder against real traffic, grep the JSON lines for the
  subcommand (`grep -oE '"p":"6[02]00[0-9a-f]{4}5f[0-9a-f]*'`) and open the
  game in History; the packet table there lists what isn't decoded
  yet. Login packets are redacted on disk; keep it that way (and never quote
  `connections.jsonl` lines from a real console anywhere else).
- Finding a route on a real client: render `data/maps/<key>.svg` (origin in
  `data/maps/maps.json`'s fit, scale 1) with a world grid, pick waypoints,
  then walk them with the step-and-measure loop below.
- Enemy index check (2026-12): with the match view's position samples
  and `data/maps/sections.json`, set entries can be placed in world
  coordinates (rotate the entry's position by its section's Y angle, then
  add the section's position). Comparing the player's position at a hit
  with that is how Pioneer 2's NPCs were shown to take indexes. Steering a
  real client to a spot works best as a loop: step forward, read the
  position from `/api/players/{session}`, pick the keypad direction
  relative to the measured heading. The camera follows the player, so fixed
  directions drift.
- Pixelbook Go / Crostini (2026-12): start RetroArch with
  `scripts/headless_retroarch.sh` (otherwise it opens on the real screen
  through Wayland). Build a setcap `bogoma` into the git-ignored `bin/`, not
  `/tmp` (mounted `nosuid`, so file capabilities are ignored). Don't
  `pkill -f`/`pgrep -f` a pattern that also appears in your own shell
  command line: it kills the shell.
- Watch tab: run `bogoma -screen :99` and open `http://localhost:8080/?tab=watch`
  to show the person the emulator live. Say what you're doing with
  `curl -d 'Walking to the guild counter' localhost:8080/api/narration` (or
  JSON `{"text":..., "kind":"say|keys|ok|problem"}`); post button presses as
  `keys`. Headless `chromium --screenshot` exits before the first frame
  arrives, so check the video with `/api/screen.jpg` instead.
- Soft keyboard (serial, access key, names, team name): **A** types the
  highlighted key, B deletes, Start does nothing; move to the bottom row's
  Enter and press A. From Enter, Up lands on `9`.
- Hunter's Guild (verified 2026-12): a new game puts players on the
  section 10 spawn points (`0x0000` objects in `MAP_CITY00_00O.DAT`). The
  clerk is the only NPC in that room, type `0x1D`, at world ≈ (179, 342);
  step toward it with the position loop below and press A, then A through
  three lines to reach the categories. B at the list leaves the guild.
- Quest text colours (verified 2026-12): `window_msg` draws a **white**
  box, so `$C7` (white) is invisible there; `$C0`–`$C6` and `$C8` show,
  and `$C9` draws nothing. Banners, ship info and quest descriptions are on
  dark windows, where `$C7` is right. (The parked quest editor tab previewed
  dialogue on white for this reason; it is in git history before the
  Overview tab was added.)
- Guild card exchange (verified 2026-12): `mockclient -scenario lobby -stay
  -card-to <name>` sends the bot's card to a real client, which asks "Do you
  receive Guild Card?"; the real client sends back with Start → Chat → Guild
  Card → MY Card → Send. Both show in the dashboard's exchanges.
- Server bots (2026-12, `internal/bots`, Bots tab): a bot entering a lobby
  (68) shows on a real client with its model, name and chat bubbles; the
  client places it until the bot sends a position, and a newcomer's 6x1F
  gets the bot's 6x20. A bot joining a real player's game (65) gets the
  leader's state burst (6x6B-6x72) and is ignored; the joining
  player's 6x3F right after the 65 can be missed, leaving the bot
  invisible (a later 6x3F/6x42 shows it), so the bot sends it again 4 s
  later. Never let a bot lead a game: it can't send a joiner the game
  state, so it leaves when the last real player does. After a bot leaves
  and re-enters a lobby the real client also drew an orange name label
  over the counter; not understood yet.
- Codespaces port forwarding probes the listening ports every few seconds.
  Those show up as short sessions with `unexpected EOF` and fill the
  dashboard's packet log. They aren't clients.

## Data that grows

- `data/sessions` is pruned by the config's `recording` limits (age, then
  total size) at startup and hourly. Files still open are never pruned.
- `data/players/<gc>.jsonl` (the per-character event log) is not pruned;
  it grows by a few hundred bytes per game.
- The dashboard's Server controls form must keep config fields it doesn't
  show: build objects as `{...CFG.section, field: value}`. Leaving out the
  spread once silently turned `allow_cheats` off on every save.

## Rules

- Disc images (`*.cdi`, `*.gdi`, `*.chd`, `roms/`) and `test_artifacts/` are
  git-ignored. Keep them that way.
- Anything extracted from a disc (`cmd/extract` output: `data/maps/*.svg`,
  `maps.json`, `sections.json`, the `data/models/` model and texture files,
  and anything rendered from them) is game data: it
  stays under the git-ignored `data/` and is never committed. Tests that need
  a real disc read it from `BOGOMA_DISC` and skip without it; unit tests use
  synthetic files.
- No real serial numbers or access keys in code, tests, docs or commits; use
  dummy values in captured-packet tests (parsers don't validate them). Keep
  masking access keys in logs (`mask()` in `session.go`).
