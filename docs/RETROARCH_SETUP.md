# RetroArch + Flycast setup for BoGoma

This guide gets PSO Ver.2 running in RetroArch (Flycast core) and talking to
a BoGoma server on the same machine, then sets up the automated test loop
(`padbot` + `testrunner`).

> **Status:** everything on the server side is tested headlessly with the mock
> client (`go test ./...`, `testrunner -mock`). The emulator steps below
> follow the Flycast and newserv documentation but still need to be checked
> on real hardware. Steps marked **(verify)** are the likely trouble spots.

## 1. What you need

| Item | Where it goes |
|------|---------------|
| RetroArch 1.15+ | `apt install retroarch` or the Flatpak `org.libretro.RetroArch` |
| Flycast core | RetroArch → Online Updater → Core Downloader → *Sega - Dreamcast/Naomi (Flycast)* |
| Dreamcast BIOS | `dc_boot.bin` and `dc_flash.bin` in `~/.config/retroarch/system/dc/` |
| PSO Ver.2 disc image | `.gdi`/`.cdi`/`.chd` from your own disc |

Then run `./scripts/setup_retroarch.sh` once: it creates `test_artifacts/`,
sets up `/dev/uinput` access for `padbot`, and lists anything missing.

## 2. Flycast core options (Broadband Adapter)

Quick Menu → Core Options (or copy `scripts/flycast-bba.opt` into
`~/.config/retroarch/config/Flycast/Flycast.opt`):

| Option | Value | Why |
|--------|-------|-----|
| *Broadband Adapter Emulation* (`reicast_emulate_bba`) | **Enabled** | PSO Ver.2 supports the BBA, which is simpler and faster than the emulated modem |
| *DNS* (`reicast_dns`, newer builds only) | the IP of the machine running BoGoma | Flycast's built-in network sends the Dreamcast's DNS queries here |
| *Region* | match your disc (USA/Europe/Japan) | |
| *Internal resolution* | 640x480 | keeps screenshots small and the Pixelbook's GPU happy |

Flycast emulates the network itself (a user-mode TCP/IP stack with NAT), so
you do **not** need a TAP device, root or a DreamPi: the Dreamcast's TCP
connections come out of the RetroArch process as normal sockets on the host.

## 3. Pointing the Dreamcast at BoGoma

PSO looks up Sega's old server names (`pso-us01.sonic.sega.jp`,
`pso-eu01.sonic.sega.jp`, `auth01.dricas.com`, ...). BoGoma answers those
with its own IP using the built-in DNS server (`internal/dns`).

**Option A: Flycast DNS core option (simplest).** Set *DNS* to your LAN IP,
and run BoGoma's DNS on port 53:

```sh
go build -o bogoma ./cmd/bogoma
sudo setcap cap_net_bind_service=+ep ./bogoma   # allow port 53 without root
./bogoma -dns :53
```

or keep the default `:5353` and redirect: `sudo iptables -t nat -A PREROUTING -p udp --dport 53 -j REDIRECT --to-ports 5353`
(PREROUTING doesn't see local traffic; for same-host use `-A OUTPUT -o lo`).

**Option B: Dreamcast network settings.** If your Flycast build has no DNS
option, the DNS server comes from the ISP settings stored in the Dreamcast's
flash. Recent Flycast versions fill these in automatically when BBA
emulation is on **(verify)**. Otherwise boot a browser disc that supports the
BBA (Broadband Passport / PlanetWeb 3.0) once and enter:

| Setting | Value |
|---------|-------|
| IP mode | Static (or DHCP if your Flycast hands out an address) |
| IP / gateway / netmask | Flycast's virtual network: e.g. `192.168.167.2` / `192.168.167.1` / `255.255.255.0` **(verify in Flycast's log)** |
| Primary DNS | the IP of the machine running BoGoma |

The settings are saved in `dc_flash.bin`/nvmem and reused by PSO.

**Advertised IP.** In the `0x19` redirect BoGoma tells the client which IP
to reconnect to. By default it uses the local address of the client's
connection; set `network.advertised_ip` in `data/server_config.json` (or
`-ip`) if the Dreamcast ends up connecting to an unreachable address.

> **Same-host gotcha (verify):** newserv documents that Flycast running on the
> same machine as the server sometimes cannot resolve through a DNS server on
> that machine. If the client never reaches the login gate while the
> dashboard's DNS events show no queries, run BoGoma on another machine on the
> LAN, or use a Flycast build with the DNS core option.

## 4. US vs. EU discs and the Hunter's License

| Disc | Online check | What to do |
|------|--------------|------------|
| PSO Ver.2 **EU (PAL)** | none | works as is; uses login ports 9200/9201 |
| PSO Ver.2 **US** | Hunter's License (Sega's paid-account check, server long gone) | needs the license check removed |
| PSO Ver.2 **JP** | Hunter's License | same as US |

Ways to bypass the Hunter's License on US/JP discs:

1. **Use the EU disc** if you have one. Easiest.
2. **Patched disc image.** The community (newserv, Sylverant) distributes
   patches that remove the license check from the US/JP executables. Apply it
   to your image once.
3. **Cheat codes.** RetroArch supports CodeBreaker/Action Replay codes for
   Flycast (Quick Menu → Cheats). Load a Hunter's License skip code for your
   exact disc version. We don't ship codes because they differ per release;
   check the newserv README's client-patch section for current ones.

BoGoma itself accepts every serial number and access key (`0x9A`/`0x9C`
always succeed, `allow_unregistered` in the config), so once the license step
is skipped you get straight to the welcome banner.

BoGoma listens on every port DC versions use: **9000, 9001** (JP),
**9100** (US), **9200, 9201** (EU), and ships on **5110+**.

## 5. Save State Slot 1 (one-time, manual)

The automated tests start from a known state:

1. `go run ./cmd/bogoma`
2. Start RetroArch with the test config:

   ```sh
   retroarch -L ~/.config/retroarch/cores/flycast_libretro.so \
     --appendconfig scripts/retroarch-bogoma.cfg "PSO Ver.2.gdi"
   ```

3. Pass the title screen and go to the main menu so **ONLINE GAME** is
   highlighted. Make sure a character exists on the VMU.
4. Press **F2** (save state) with slot 1 selected. The file lands in
   `test_artifacts/states/`.

Optionally do the same in the lobby with slot 2 (milestone 3+ scenarios can
start from there).

## 6. Automation

`scripts/retroarch-bogoma.cfg` turns on RetroArch's UDP command port
(`network_cmd_enable = "true"`, port 55355) and points screenshots at
`./test_artifacts/screenshots/`. Run RetroArch from the repository root so the
relative paths work.

**Controller input (`cmd/padbot`).**

- *uinput* (preferred): `padbot` creates a virtual pad named "BoGoma PadBot"
  (USB 1209:B060, D-pad as hat axes, A/B/X/Y/Start/L/R as standard gamepad
  buttons). In RetroArch → Settings → Input → Port 1 Controls, set
  *Device Index* to *BoGoma PadBot* and bind the buttons once (*Set All
  Controls*, pressing each with `go run ./cmd/padbot A`, etc.). Then save a
  remap or autoconfig.
- *xdotool* fallback (no `/dev/uinput`, e.g. Crostini without the module):
  start RetroArch under XWayland (`sommelier -X retroarch ...`) and keep its
  window focused. `padbot -backend xdotool` sends RetroArch's default keys:
  arrows, `z` (Dreamcast A), `x` (B), `a`, `s`, `Return` (Start).

```sh
go run ./cmd/padbot -dry DOWN A 'WAIT 500'                # print only
go run ./cmd/padbot -script testdata/scenarios/_to_ship_menu.pad
go run ./cmd/testrunner                                   # all milestones
go run ./cmd/testrunner testdata/scenarios/milestone2_ship_menu.pad
go run ./cmd/testrunner -mock testdata/scenarios/mock_only.pad   # no emulator
```

`testrunner` builds the server and mock client, starts the server (state in
`test_artifacts/data`), loads slot 1, plays the scenario, takes RetroArch
screenshots (`SCREENSHOT`) and headless-Chromium screenshots of dashboard tabs
(`DASHBOARD`), checks the server state (`EXPECT`), and writes
`test_artifacts/report.md`.

The menu paths in `testdata/scenarios/*.pad` are best guesses (number of
presses, wait times, walking routes in the lobby and on Pioneer 2). Calibrate
them once on your setup: run the shared prefixes `_to_ship_menu.pad` and
`_to_lobby.pad` with `padbot` and adjust the `WAIT`s until each step lands.

## 7. Troubleshooting

| Symptom | Check |
|---------|-------|
| No DNS events on the dashboard | Flycast DNS option / flash DNS setting; port 53 permissions; same-host gotcha above |
| DNS answered but no connection on 9100/9200 | firewall (`sudo ufw allow 9000:9201/tcp`), correct disc region |
| Connects, then disconnects after the welcome | run `bogoma -verbose` and look at the last packets; open an issue with the log |
| Stuck at the license check | US/JP disc: section 4 |
| Ship menu works, lobby never loads | `advertised_ip` (the client can't reach the ship port it was redirected to) |
| `padbot: open /dev/uinput: permission denied` | `./scripts/setup_retroarch.sh`, then log out and in |
| RetroArch ignores the pad | bind *BoGoma PadBot* in Port 1 Controls; RetroArch only scans new devices on start on some builds |
| `testrunner`: no screenshot | `screenshot_directory` must be `./test_artifacts/screenshots/` and RetroArch started from the repo root |
