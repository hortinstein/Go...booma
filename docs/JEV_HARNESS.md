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
(jevcraft's README, 2026-10; check typesafe.ai). A question here is about
**500–600 input tokens** (the dashboard estimates it from the request size
until the service reports usage), so:

| | Cost |
|---|---|
| One decision | about $0.000025 |
| An hour at 4 decisions a minute | about $0.006 |
| A 100-hour run | about $0.60 |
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

- Checked: the context against real disc data (Forest 1 with 94–96 enemies
  placed, threats with distances and directions), the client against a stub
  of the API, the stand-in, cost accounting, screenshots from a running
  emulator, the dashboard view.
- Not yet checked on a real client:
  - the section rotation that turns set-data positions into world
    positions (`mapgeo.Section.ToWorld`). Check it by killing an enemy:
    the player stands near the enemy's computed position.
  - enemy numbering in quests (`questPlaced`); free games use the
    numbering verified in December 2026.
  - the steering and three-hit combo in `cmd/jevbot`. The steering is the
    position-feedback loop that walked a real client before; the combo is
    untested.
- Not built yet: items (healing needs menu navigation), Pioneer 2 and the
  lobby, picking up drops, and an option's gain in minutes toward the goal
  (jevcraft's lesson 3).
