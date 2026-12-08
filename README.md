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

## 📦 Directory Structure

```text
├── cmd/
│   ├── bogoma/         # Server entry point, config, and listeners
│   ├── mockclient/     # Headless Go PSO DC client for automated tests
│   └── testrunner/     # RetroArch input & screenshot test harness
├── internal/
│   ├── crypto/         # PSO v2 Dreamcast stream cipher & PRS compression
│   ├── protocol/       # Binary packet framing, commands, and subcommands
│   ├── dns/            # Local UDP DNS responder (Sega hostname mapping)
│   ├── config/         # Hot-reloadable server configuration (MOTD, quests)
│   ├── quest/          # .bin/.dat binary quest parser & serializer
│   ├── world/          # Thread-safe world state, ships, blocks, and rooms
│   └── dashboard/      # Embedded web UI, SSE telemetry, and admin controls
├── docs/               # Protocol walkthroughs & emulator configuration
└── data/               # Persistent SQLite / JSON data storage
