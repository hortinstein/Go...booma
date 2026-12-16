#!/usr/bin/env bash
# Boot PSO in RetroArch + Flycast on a virtual X display, for the testrunner
# and xdotool-driven checks.
#   ./scripts/headless_retroarch.sh            # display :99, disc from roms/
#   DISPLAY_NUM=98 PSO_DISC=path.cdi ./scripts/headless_retroarch.sh
#   INSTANCE=1 DISPLAY_NUM=98 ./scripts/headless_retroarch.sh   # a second emulator
#
# INSTANCE=N (1, 2, ...) runs another emulator beside the first: its own
# network command port (55355+N) and its own copy of RetroArch's system
# folder (Flycast's flash and VMUs, dc/) and saves under
# test_artifacts/instances/N, copied from yours the first time. Give each
# instance its own character (and display); two clients on one VMU would
# be the same character twice.
#
# On ChromeOS (Crostini) the session exports WAYLAND_DISPLAY and
# XDG_SESSION_TYPE=wayland, and RetroArch picks a Wayland GL context even
# with DISPLAY set: the window opens on the real screen and Xvfb stays
# black. Clearing those variables and forcing video_context_driver = "x"
# keeps it on the virtual display.
set -euo pipefail
cd "$(dirname "$0")/.."

NUM="${DISPLAY_NUM:-99}"
DISC="${PSO_DISC:-roms/IVES_PSOV2_US_R2_EP.cdi}"
CORE="${FLYCAST_CORE:-$HOME/.config/retroarch/cores/flycast_libretro.so}"
mkdir -p test_artifacts/screenshots test_artifacts/states

[ -f "$DISC" ] || { echo "missing $DISC (set PSO_DISC)"; exit 1; }
[ -f "$CORE" ] || { echo "missing $CORE (set FLYCAST_CORE)"; exit 1; }

# Test the display itself: a stale socket file outlives a killed Xvfb.
if ! xdpyinfo -display ":$NUM" >/dev/null 2>&1; then
  Xvfb ":$NUM" -screen 0 1280x960x24 >"test_artifacts/xvfb-$NUM.log" 2>&1 &
  sleep 2
fi

# Force the X context, and make the window exactly fill the 1280x960 screen
# (Dreamcast 640x480 at scale 2). With the default scale 3 the window is
# 1440x1080 and the right and bottom of the picture fall off the screen,
# so screenshots and the dashboard's Watch tab show a clipped game.
X11CFG="test_artifacts/retroarch-x11.cfg"
cat >"$X11CFG" <<CFG
video_context_driver = "x"
video_scale = "2"
video_window_save_positions = "false"
video_windowed_fullscreen = "false"
video_fullscreen = "false"
CFG

if [ -n "${INSTANCE:-}" ] && [ "${INSTANCE}" != 0 ]; then
  IDIR="test_artifacts/instances/${INSTANCE}"
  if [ ! -d "$IDIR/system" ]; then
    mkdir -p "$IDIR/saves" "$IDIR/screenshots"
    cp -r "$HOME/.config/retroarch/system" "$IDIR/system"
    echo "instance ${INSTANCE}: copied your RetroArch system folder (flash, VMUs) to $IDIR/system"
  fi
  X11CFG="test_artifacts/retroarch-x11-${INSTANCE}.cfg"
  cat >"$X11CFG" <<CFG
video_context_driver = "x"
video_scale = "2"
video_window_save_positions = "false"
video_windowed_fullscreen = "false"
video_fullscreen = "false"
network_cmd_port = "$((55355 + INSTANCE))"
system_directory = "$(pwd)/$IDIR/system"
savefile_directory = "$(pwd)/$IDIR/saves"
screenshot_directory = "$(pwd)/$IDIR/screenshots"
CFG
fi

env -u WAYLAND_DISPLAY -u WAYLAND_DISPLAY_LOW_DENSITY XDG_SESSION_TYPE=x11 DISPLAY=":$NUM" \
  nohup retroarch -L "$CORE" --appendconfig "scripts/retroarch-bogoma.cfg|$X11CFG" "$DISC" \
  >"test_artifacts/retroarch-$NUM.log" 2>&1 &
echo "RetroArch pid $! on :$NUM (log test_artifacts/retroarch-$NUM.log)"
echo "Quit cleanly (Flycast writes the flash on exit):"
echo "  python3 -c \"import socket;socket.socket(2,2).sendto(b'QUIT',('127.0.0.1',55355))\""
