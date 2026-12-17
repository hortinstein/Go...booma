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
swings slowly behind a running character. jevbot learns it: every stick
press is measured, and where the character went updates the camera's
direction and which way the sideways keys go; walking and facing press the
key that goes nearest the target. The earlier fixed rule (turn left when
the target is to the left) walked into rock in Forest 1's narrow passes and
never left the Medical Center.

The camera-reset button is now mapped too: the Dreamcast's L trigger,
which Flycast takes from RetroArch's L2, is `c` (and the R trigger is `v`)
in `scripts/retroarch-bogoma.cfg`. After a sideways press long enough that
the character faces where it went, the pilot presses it: the camera swings
behind, its direction is then known exactly, and the next presses are
forward ones, which run straight. What didn't work: holding a key down and
steering every 150 ms (the client reports its position only about every
0.6 s while running, and a sideways key held down runs in circles as the
camera follows), and short turn taps before the reset (a 120 ms tap only
partly turns the character, so the facing it gave was wrong). A
RetroArch that saves its config on exit keeps its own `input_player1_l2`;
set it there as well, or the appended file's binding is what applies.

#### Cruise: steering on the move (`-steer cruise`, the default)

Measured presses stop after every press to see where it went. Cruise
drives like a car instead: forward held down, forward plus a side key
held to turn, nothing released between (`cmd/jevbot/cruise.go`). With the
camera behind the character, forward runs straight and forward plus a
side key turns steadily toward that side, so all it needs to know is
which side turns which way. Between the client's position reports (one
about every 0.6 s, 6 to 8 units apart) it dead-reckons the position from
the last report's heading and speed and a learned turn rate, and it aims
at a point 45 units along the route ahead (pure pursuit), so corners are
cut instead of stopped at. A turn sharper than 100° gets one measured
press and a camera reset, and the run carries on.

What it can't handle it hands back to measured presses: no position
report for 3 s while a key is held (a wall), less than 8 units of progress
along the route in 3 s (sliding along a wall), two sharp-turn presses that
didn't move, or arriving by reckoning but not by the real position.

The heading is measured from where it was last taken, not from the last
report. Sliding along a wall gives reports only 2 or 3 units apart, and
before this change (run `cruise-3`) such reports never moved the reckoned
heading: it stayed at −20° while the character slid toward +90°, and
cruise held forward into the warp platform's rim for 20 s.

Measured on the same legs:

| Where | Measured presses | Cruise |
|---|---|---|
| Pioneer 2, 90 units | 11.1–23.9 s, one stall | 10.3–11.2 s, no stalls |
| Forest 1, about 75 units | (not timed) | about 7 s of driving per leg, no hand-backs, three legs |

The real run speed is about 14 units a second (47 units in 3 s in the
lobby, 90 in about 10 s in Pioneer 2), not the 60 assumed at first, so
`jev.RunSpeed` is now 14 and walking time limits and move prices are four
times longer than before.

**Text boxes.** A message capsule (Rico's, in Forest 1) or a console opens
a text box when A is pressed beside it, and nothing moves until it's paged
through. The pilot's "blocked: press A" did exactly that, and every walk
after it ended "blocked". The screen reader now sees a text box (two near
white rows across its place, `Sight.Text`; none of 199 earlier frames read
as one), and the pilot pages through it with held A presses (xdotool's
bare tap is too short to advance the text) before walking and after its A
press.

As in jevcraft: there is no code fallback (if Jev doesn't answer, the bot
holds and asks again with backoff), `none_good` is always offered and
logged as a missing option, and a pick that was not offered is a bug.

## Three tiers: Claude plans, a pilot drives, Jev fights

`-strategist claude` splits the work by how fast each part has to be:

| Tier | Who | How often | What it does |
|---|---|---|---|
| 1. Strategist | Claude, through the Claude Code CLI (`claude -p`, no tools, a JSON schema of the offered option keys) | at the start, when its goal stops being offered, after two failures in a row, after a death, after a fight that couldn't reach its enemies, and every 4 minutes as a check-in | picks a standing goal from the same priced floor-level options Jev is offered, with a reason, given what happened since it was last asked |
| 2. Pilot | deterministic code, no model (`cmd/jevbot/cruise.go`, `pilot.go`) | keys held and steered every 100 ms (cruise; see Steering), falling back to a press at a time (forward up to 1.5 s, sideways 0.5 s) measured after each; reads the screen every 0.5 s in its own goroutine (a grab takes about 0.45 s) | carries the goal out again and again against fresh state: follows the map's route around walls, closed doors and laser fences; after a long sideways press resets the camera behind the character so the next presses go forward; presses A when blocked; notices a stall (no 10 units of progress along the route in 8 s), backs off and reports it; hands off on danger (an enemy close on the radar, or HP falling) |
| 3. Fights | Jev | every 1.5–2 s | every move, as below; `close_in` now follows the route toward the enemy instead of running straight at it |

A fight in which five moves in a row are blocked ends as "stuck" (the
radar sees through walls, so the dots can be in a room not open yet). The
pilot then ignores the radar for 20 seconds and Claude is asked again with
that reason. Claude's goals and the pilot's runs go to the decision log
like Jev's (modes `goal` and `pilot`), so Live › Jev shows all three.

Claude's calls take 6–10 s (the first of a run took 79 s) and cost about
$0.02 each at API prices. The CLI bills them to the Claude account it's
signed in to. That's fine for a tier asked a few times a minute at most;
it would not do for fight moves. `-claude-model` picks the model and
`-claude-budget` caps the spend (default $2).

### Laser fences and switch flags

Laser fences (object 0x0082) are parsed with the doors (their switch flag,
turn and length), and a closed fence blocks the route along its whole
line. Forest 1's fence flags (0x1e to 0x23) belong to no console: the
game's wave events set them when a room is cleared. So the server now
records the switch flags clients set (6x05) per room and floor, shown as
`switch_flags` in `/api/rooms/{id}`, and a door or fence counts as open
once its flag is set. Not yet seen working: no room was cleared in these
runs, so no flag has been recorded. The fence's length is a guess (about
20 units either side plus 15 a step of its length parameter).

### Results so far (runs `tiers-1` to `tiers-7`, December 2026)

- The loop runs as designed: Claude picks a goal, the pilot repeats it,
  Jev fights, and failures go back to Claude, whose reasons are to the
  point (a Booma that "wasn't on the radar yet" means its wave spawns when
  the character enters the room, so `advance`; at 2 of 40 HP, `hold`
  rather than charge). Claude's calls took a median of 9 s and cost
  $0.37 for 18 calls.
- No kills in these runs. Run 9 under Jev alone (2,000 decisions,
  69 fights, $0.08) got the first: a Savage Wolf, with 20 of 262 combos
  landing and 47 deaths.
- What held the pilot up, in order: a laser fence across the way, which the
  route grid didn't have (now parsed; see above); radar dots behind walls
  starting fights the character couldn't reach (now `stuck`, back to
  Claude); steering (see Steering); and walking slowly, because each press
  stopped to measure (now cruise, see above).
- Run `cruise-3` (`-v`, the stand-in for Jev): 4.5 of 6 minutes went on
  reaching the warp. Its platform has a rim and is entered from the west,
  but a retried walk started at the waypoint nearest the character, which
  from the north is the warp itself; so Bogo pushed into the rim again and
  again. The warp walk now always goes through the approach point, and
  as one route rather than a walk a waypoint (each of those started with a
  press and a camera reset: 2 to 4 s a waypoint).
- Run `cruise-4` (after those fixes): the progress check handed a wall
  slide back in 3 s; a 147 s fight with the stand-in ended in a death; the
  walk back from the Medical Center ran straight with no hand-backs and
  reached the warp. The one-route warp walk hasn't been seen live yet.
- Run `cruise-2` (cruise steering, recorded): Claude picked `advance` and
  then `fight_nearest` ($0.04 for 2 calls), the pilot walked to the wolves
  and the fight began, but Jev answered 401: the TypeSafe key had
  expired. Fights need a fresh key.

### Video

`-record DIR` films the emulator's display with ffmpeg (x11grab, 640x480 at
15 frames a second) for the whole run, and on exit writes `<run>.srt`, a
caption for every tier's move ("[claude] goal: advance (...)", "[pilot]
advance: stalled", "[jev] attack (62%): swung a combo at a locked
target"), and burns them into `<run>-captioned.mp4`. `-minutes N` ends a
run cleanly so the video is closed properly. Videos hold game frames, so
keep them under `data/` (git-ignored).

## Fights: Jev picks every move

The floor-level plan above asks Jev every few seconds at most, and a
`fight_nearest` used to run a scripted 20-second fight. Now, when an enemy
shows within about 120 units on the radar (checked every 1.5 s while
walking), jevbot hands the fight to Jev a move at a time
(`cmd/jevbot/fight.go`, `internal/jev/fight.go`):

```
 loop until no enemy on the radar for three looks, or the character dies
   look:  screenshot → jev.Read: HP off the HUD bar, enemy dots and door
          bars off the radar                         (pixel counting, a few ms)
   ask:   BuildFight: HP and HP lost in the last 3 s, enemies with distance
          and bearing, Monomates, the fight's record so far; options
          attack / attack_other (in reach), close_in (out of reach),
          back_off, sidestep, heal, wait, none_good   (Jev: 50–150 ms)
   move:  about a second of pad: face and swing a three-hit combo, run a
          step toward, away or across, use the B palette slot, or stand
   price: the HP lost until the next look and the damage the server
          recorded are added to that move's record in this fight
```

A fight step takes about two seconds end to end: the screenshot and
reading it about 0.3 s, Jev about 0.1 s, the move itself about 1–1.5 s.

**Every option carries its price.** Each fight option's description ends
with what that move has cost and gained so far in this fight ("taken 20
times; 43% of max HP lost and 0 damage dealt while doing it"), and the
state says how many times in a row the same move was chosen. The first
fight without this (run 6) was 54 sidesteps out of 59 moves while wolves
took Bogo from full health to dead: an unpriced move looked free, which is
the failure jevcraft's lessons warn about.

### Reading the screen

`internal/jev/sight.go` reads PSO Ver.2's HUD by pixel colour, at any
multiple of 640x480:

- **HP bar** (under "HP n/m"): green (yellow when low) is HP left, red is
  HP just lost, grey is empty. It read 23/40 as 0.57 and 6/40 as 0.15 on
  real frames. It is the better witness in a fight: the server learns HP
  only from hit packets, which arrive late or not at all.
- **Radar** (top right, a blue frame): enemies are orange dots, doors are
  bars (red locked, green open), and the character is the red arrow at the
  centre. The radar is a fixed map, world +x right and +z down, about 270
  world units from centre to edge. That was measured by moving the
  character and watching two door bars shift, on Forest 1, where the
  camera barely turns. A radar that turns with the camera is not ruled out
  yet; with the camera-reset trigger mapped it can now be checked.

- **Target box** (lower left, the enemy's name and attribute in a blue
  frame like the radar's): PSO shows it when an enemy is in front and in
  lock-on range. It is read from the frame's top and left borders and the
  dark inside, and it was right on every saved frame checked (true on the
  three with a box, false on the others, the death screen and a town NPC).
  A swing waits for it: jevbot taps toward the enemy, then by the other
  stick keys, until it shows, and does not swing if it never does. Jev's
  attack option says whether the box is up.

This is the screen as a sensor, not a vision model: no per-question cost,
a few milliseconds, and no reading errors to price in.

### Prices on every move

Each fight option carries what it has cost and gained so far in this fight
("taken 22 times; 0% of max HP lost and 0 damage dealt"), and the state
says how many times in a row the last move was taken. This is jevcraft's
lesson that every option needs a price in units that compare. Before it,
one run spent 54 of 59 moves sidestepping. With it Jev mixes moves, but a
move that costs nothing and gains nothing (stepping in place while an
enemy holds still) can still repeat; its price reads as free.

### Getting back after a death

The death prompt is answered (it comes up a few seconds after the fall
with the cursor on No, so jevbot waits, presses Up twice, since Up stops at
Yes rather than wrapping, answers, and tries again while the HUD still
reads 0 HP; menus take the d-pad, not the stick), the Medical Center's greeting and menu are closed, and jevbot walks
fixed waypoints from the Medical Center (or Pioneer 2's spawn point) to
the Ragol warp and takes it. Pioneer 2 has no route grid, because its
doors are solid in the mesh. In town the walker never presses A, which
starts NPC conversations. A run now carries on through deaths unattended.

### How other projects do it

| Project | Who acts, and how often | Perception |
|---|---|---|
| [jevcraft](https://github.com/mrubens/jevcraft) (Minecraft, Jev) | code lists up to 15 priced options; Jev picks; code carries it out. An answer is held until a fact it rested on changes, then asked again | game state from mineflayer, as text |
| [Voyager](https://arxiv.org/abs/2305.16291) (Minecraft, GPT-4) | the LLM writes skills (code) and calls them; combat is a stored skill | game state from mineflayer |
| [Cradle](https://arxiv.org/abs/2403.03186) (many games) | a vision-language model issues keyboard and mouse actions | screenshots |
| [Lumine](https://arxiv.org/abs/2511.08892) (Genshin Impact) | a trained model acts at 30 Hz with action chunks | pixels at 5 Hz |
| [VideoGameBench](https://arxiv.org/abs/2505.18134) | VLMs act on raw frames; a "Lite" track pauses the game while the model thinks, because latency sinks real-time play | screenshots |

The real-time lesson repeats across them: a model that thinks slowly can't
steer every frame, so either code executes short skills (Voyager, and the
GameSense line of work) or a model is trained to act fast (Lumine). This
harness takes jevcraft's split at fight speed. Code reads the screen and
executes one-second moves; Jev, which answers in about 0.1 s, chooses
every move.

## Watching it: Live › Jev

The dashboard view is built to answer "what is Jev doing, and is it
working":

- **Tiles:** decisions (fight steps and floor plans), pace, Jev's answer
  time (p50, p95, max), kills under Jev, `none_good` share (a missing
  option), the longest run of the same answer (loop watch), spend, and the
  cost of a 100-hour run at this pace.
- **Live** (refreshes every second): the newest question's screenshot with
  what code read drawn over it (the HP bar and its reading, the radar and
  each enemy dot), the radar redrawn as data (enemies, doors, rings for a
  combo's reach and where a fight starts), the pick with every option's
  probability, and what it came to.
- **Fights:** for each recent fight, HP (from the HUD) over its seconds
  with a mark at every move, coloured and shaped by kind (attack, move,
  heal or wait), kills marked; hover a mark for the move, its probability,
  the enemies on the radar, Jev's latency and the outcome.
- **What Jev picks:** per mode, each option's share and mean probability
  when chosen; the latest `none_good` answers.
- The floor-level question as it would be asked now, and the decision log
  (filter: all, fight, plan) with each decision's screenshot and reading.

`GET /api/jev/stats` and `GET /api/jev/latest` feed it; the flight record
(`data/jev/*.jsonl`) is read back on a restart.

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
TYPESAFE_API_KEY=... go run ./cmd/jevbot -player NAME -strategist claude -record data/jev/video -minutes 20   # three tiers, filmed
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
- Live runs with Jev taking every fight move (runs `jev-live-6` to `-9`,
  about 600 decisions, about $0.03 in all; 40 to 110 ms an answer, a move
  every 1.5 to 2 s):
  - the loop works end to end: radar, fight questions, moves, death,
    revive, the walk back through Pioneer 2 and the warp, the next fight,
    all unattended;
  - still no kills. The fights are against Savage Wolf packs: they knock a
    level 1 HUmar down (moves come back "blocked") and bite for about 17.
    Across these runs the server recorded one hit (4 damage) for 69 taken
    and three deaths;
  - what went wrong, in order: sidestep loops (fixed with prices), combos
    swung facing away (fixed: the target box gates a swing), stepping in
    place 8 units at a time just outside the 45-unit reach (attack is now
    offered out to 1.5 times reach), and a walk caught on scenery for
    minutes (a stalled walk now ends after 8 s and asks for a new route);
  - next: try weaker rooms first (Boomas and Rag Rappies), a level or two
    from the scripted fighter, and the server's hit counter in each
    attack's price, so a swing that whiffs costs something.
- Seen on a real client and not handled yet: the radar dot is the enemy's
  real place, but which enemy number it is isn't known, so kills are
  matched by name.
- Not yet checked on a real client: enemy numbering in quests
  (`questPlaced`); free games use the numbering verified in December 2026.
- Not built yet: picking up drops, Pioneer 2 and the lobby, and an
  option's gain in minutes toward the goal (jevcraft's lesson 3). Healing
  is offered (`heal`, below 70% of an estimated max HP of twice the HP
  stat) and presses the palette's B slot, which holds the Monomates on a
  new character; that it heals has not been seen yet.
