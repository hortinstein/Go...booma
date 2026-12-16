# Driving PSO with Jev

An experiment in the style of [jevcraft](https://github.com/mrubens/jevcraft),
which beat Minecraft with [Jev](https://typesafe.ai/), TypeSafe's System One
model: a classifier that is given a list of options and returns a
probability for each in about 0.2 seconds. Jev never writes text, plans or
code. **Code lists what the character can really do right now, with what
each option costs and gains. Jev picks one.**

## Why the emulator plays

In PSO Ver.2 the game runs on the Dreamcast: enemy AI, damage and physics
are all on the client, and the server only relays packets. BoGoma's mock
client is a protocol puppet with no game behind it, so Jev driving it would
choose between made-up outcomes. Here a real Flycast emulator plays, and:

| jevcraft | BoGoma |
|----------|--------|
| mineflayer reads the world | BoGoma's world telemetry: position, floor and HP from the packets, which enemies are hurt and dead (6x0A), damage taken, party members, inventory |
| the server's own files give the facts | the disc: where every enemy is placed (`enemies.json` spots, new in extraction version 4) and each map section's position (`maps/sections.json`) |
| mineflayer acts | `cmd/jevbot` presses the pad with xdotool on the emulator's X display, steering by the positions the server sees |

## The loop

```
 BoGoma's world state ──► GET /api/jev/{session}          (internal/jev, internal/dashboard/jev.go)
                            state: health, floor, threats with distance and direction,
                            floor progress, party, items, recent positions, run clock,
                            the previous answer and why it is asked again
                            options, each priced: fight_nearest, finish_hurt, advance,
                            back_off, regroup, hold, none_good
                                    │
 jevbot: screenshot of the emulator ┤
                                    ▼
                 Jev: POST https://api.typesafe.ai/v1/systemone   (one call, ~0.2 s)
                            a probability for every option
                                    ▼
 jevbot checks the pick was offered, presses the pad, holds the answer
 while the facts it rested on stand (an enemy dies, one comes close,
 health moves 20 HP, the floor changes: ask again), and records it
 ──► POST /api/jev/decisions: data/jev/YYYY-MM-DD.jsonl, data/jev/shots/*.jpg,
     the dashboard's Live › Jev view and the Watch tab's narration
```

## Routes around walls

PSO's fields are rooms joined by corridors, and the room behind a wall can
be 150 units away in a straight line and a whole floor away on foot (Forest
1's exit room is right next to its start room). So distances and steering
go by the walking route:

- At extraction (`internal/gamedata`), each floor's collision mesh becomes a
  walkability grid, `data/maps/AA-LL.nav.json` (`mapgeo.BuildNav`, 8-unit
  cells): a cell is open when an upward floor triangle covers it and no
  wall crosses it. Invisible barriers (flag `0x40000000`) don't block: on
  Forest 1 they sit across the room openings.
- Each question walks the grid outward from the character once
  (`Nav.Distances`); every threat's distance is its walking distance, and
  an enemy with no route at all is left out of the options (it still
  counts in `floorProgress`, as `noRouteYet`).
- `GET /api/jev/path/{session}?x=&z=` returns the route's corners
  (A* with corner smoothing); jevbot walks it leg by leg and asks for a
  new route when a leg fails.
- Doors are not in the mesh. A `0x0080` door opens when its switch flag
  (low byte of parameter 4) is set; a `0x0081` console in the same room
  sets that flag when the character presses A at it. Doors start locked
  and the grid closes them; while any live enemy can be reached, routes
  keep to open ways. When none can, Jev is offered `open_door` (walk to
  the nearest reachable console of a shut door and press A), and once the
  harness has used a console it counts that door as open.

### Steering

The stick moves the character relative to the camera, and the camera
swings slowly behind a running character. The camera-reset button is not
mapped on the emulator's pad, so no key means a fixed direction. jevbot
learns it: every stick press is measured, and where the character went
updates the camera's direction and which way the sideways keys go; walking
and facing press the key that goes nearest the target. The earlier fixed
rule (turn left when the target is to the left) walked into rock in
Forest 1's narrow passes and never left the Medical Center.

As in jevcraft: there is no code fallback (if Jev doesn't answer, the bot
holds and asks again with backoff), `none_good` is always offered and
logged as a missing option, and a pick that was not offered is a bug.

## Running it

1. Start BoGoma with your disc (`-disc`, or the image in `roms/`). Data
   extracted before version 4 re-extracts on start to get enemy placements.
2. Boot the emulator (`./scripts/headless_retroarch.sh`), log in, create
   a game and walk into Forest 1. The harness plays field floors only:
   menus, the lobby and Pioneer 2 are still yours (or a padbot script's).
3. Watch what Jev would be asked: **Live › Jev** on the dashboard, or
   `go run ./cmd/jevbot -player NAME -dry-run -no-pad`.
4. Run it:

```sh
go run ./cmd/jevbot -player NAME -dry-run           # a declared stand-in decides (free), the pad moves
TYPESAFE_API_KEY=... go run ./cmd/jevbot -player NAME -display :99 -budget 1.00
```

Flags: `-dash` (dashboard URL), `-session` (instead of `-player`),
`-display`, `-no-pad`, `-no-shots`, `-run` (name in the flight record),
`-price` (USD per million input tokens), `-budget` (stop after spending
this much), `-turns`. The key is read from `TYPESAFE_API_KEY`
(`TYPESAFE_BASE_URL` and `TYPESAFE_DEFAULT_MODEL` as in jevcraft). Never
commit it.

### More than one emulator

```sh
INSTANCE=1 DISPLAY_NUM=98 ./scripts/headless_retroarch.sh
go run ./cmd/jevbot -player OTHER -display :98
```

Each instance gets its own command port (55355+N) and its own copy of
RetroArch's system folder (Flycast's flash and VMUs) under
`test_artifacts/instances/N`. Give it its own character: two clients on one
VMU would be the same character twice. Whether BoGoma accepts the same
serial twice at once has not been checked.

## What it costs

Jev's list price is **$0.042 per million input tokens; output is free**
(jevcraft's README, 2026-10; check typesafe.ai). The first real call
(December 2026, a Forest 1 fight at low health with five options) reported
**1,040 input tokens** and answered in 246 ms. The harness's own estimate
(four bytes a token, used for dry runs and when the service reports no
usage) gave 500–640 for similar scenes in dry runs, so it runs low by
about half; the recorded cost uses the service's count when it has one.

| | Cost |
|---|---|
| One decision | about $0.00004 |
| An hour at 4 decisions a minute | about $0.01 |
| A 100-hour run | about $1 |
| jevcraft's whole dragon run (25,700 decisions, bigger states) | about $4.30 |

The dashboard's Jev view keeps the running total, the cost per decision and
an hourly projection, and every decision in the flight record has its token
count and cost. `-budget` stops the bot at a spend limit (default $1).

The machine is the bigger cost. On the Pixelbook Go (Core i5-8200Y, 4
threads, 6.4 GB for the Linux VM), measured with PSO at the title screen:

| Emulators | CPU each | Memory each | Result |
|-----------|----------|-------------|--------|
| 1 | about 2.2 threads | about 340 MB | full speed |
| 2 | about 1.4 threads (with ~39% of the CPU stolen by ChromeOS) | about 340 MB | about two-thirds speed each |

So **one emulator at full speed**; two run, but slowed (and slower again
in a busy field). jevcraft ran 7 to 20 trials in parallel on a bigger
machine; a cloud VM with 8 or more cores (at very roughly $0.10–0.40 an
hour) would hold three or four.

## What is checked and what is not

- Checked: the context against real disc data (Forest 1 with 94–127
  enemies placed depending on the set variant), the client against a stub
  of the API and against the real service (one decision), the stand-in, cost accounting, screenshots from a running
  emulator, the dashboard view.
- Checked on a real client (December 2026, dry runs with the stand-in):
  - set-data positions in world coordinates: the character arrives on
    Forest 1 at the computed spawn point to the unit, and the Boomas it
    fought were 90–110 units from their computed spawn points (they walk
    toward the player once they appear). Every Forest 1 section has angle
    0, so the rotation in `mapgeo.Section.ToWorld` is still untested;
  - routing: from the far corner of Forest 1 jevbot walked about 500 units
    of route, round corners, to the first room, where the enemies
    appeared;
  - the three-hit combo lands: 6 hits, 94 damage, recorded by the server
    against the right enemy numbers;
  - doors: pressing A when blocked worked a door console.
- Live runs with Jev deciding (December 2026, runs `jev-live-1` to `-5`,
  about 150 decisions, under $0.01 in all):
  - Jev's picks were sensible for what it was told: `none_good` when no
    option could reach an enemy (run 1, the character stood in a doorway
    pocket; fixed by seeding searches from every open cell nearby),
    `fight_nearest` when one could, `back_off` at 23 of 40 HP;
  - a locked door stopped run 2 (fixed: consoles and `open_door`);
  - no kills yet. A level 1 HUmar meets Forest 1's packs of three Savage
    Wolves, which bite for about 9; the character died four times, dealing
    up to 59 damage a fight. Fights still aim at spawn points, because
    the server never learns where a monster has walked to;
  - after a death the last reported HP is 0 until the next hit, and Jev
    read that as dead (`none_good` at 0.8 for a dozen questions); a living
    character's 0 now reads as unknown;
  - not every hit reaches the HP the server knows: one fight went from 23
    to 0 between two checks.
- Seen on a real client and not handled yet:
  - fights aim at the enemy's spawn point; the screen shows where it is
    (see "Faster decisions" below);
  - after a death the game returns the character to Pioneer 2 and the bot
    waits: Pioneer 2 has no route grid (its doors are solid in the mesh),
    so getting back to the warp is a script's job.
- Not yet checked on a real client: enemy numbering in quests
  (`questPlaced`); free games use the numbering verified in December 2026.
- Not built yet: picking up drops, Pioneer 2 and the lobby, and an
  option's gain in minutes toward the goal (jevcraft's lesson 3). Healing
  is offered (`heal`, below 70% of an estimated max HP of twice the HP
  stat) and presses the palette's B slot, which holds the Monomates on a
  new character; that it heals has not been seen yet.

## Faster decisions

Jev answers in 50–400 ms; the loop is slow because an action runs until it
ends (a fight lasts up to 20 seconds) before Jev is asked again. Two ways
to make it quicker, neither built:

- Ask again every second or two during a fight, with the HP and hits since
  the last question, and let a new pick interrupt the action.
- Read the screen. Jev takes text, not pictures, so a screenshot would
  first go through something that turns it into facts: where the enemies
  on screen are relative to the character, the HP bar, the lock-on name.
  That would fix aiming at spawn points. It costs a vision step per
  question, which is far dearer and slower than Jev itself.
