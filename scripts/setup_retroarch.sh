#!/usr/bin/env bash
# Prepare a Linux machine for the BoGoma visual test loop.
#   ./scripts/setup_retroarch.sh
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p test_artifacts/screenshots test_artifacts/states

echo "== uinput (virtual gamepad for padbot)"
if [ ! -e /dev/uinput ]; then
  echo "loading uinput module (sudo)"; sudo modprobe uinput
fi
if [ ! -w /dev/uinput ]; then
  echo "allowing group 'input' to write /dev/uinput (sudo)"
  echo 'KERNEL=="uinput", GROUP="input", MODE="0660", OPTIONS+="static_node=uinput"' | sudo tee /etc/udev/rules.d/99-bogoma-uinput.rules >/dev/null
  sudo udevadm control --reload-rules && sudo udevadm trigger /dev/uinput || true
  sudo usermod -aG input "$USER"
  echo "log out and back in (or run 'newgrp input') for the group to apply"
fi

echo "== RetroArch"
command -v retroarch >/dev/null || echo "retroarch not found: install it (apt install retroarch / flatpak org.libretro.RetroArch)"
echo "Install the Flycast core from Online Updater > Core Downloader, then put dc_boot.bin/dc_flash.bin in system/dc/."

echo "== PSO Ver.2 disc image"
DISC="${PSO_DISC:-roms/IVES_PSOV2_US_R2_EP.cdi}"
if [ -f "$DISC" ]; then echo "found $DISC"; else echo "missing $DISC: put your disc image in roms/ (or set PSO_DISC)"; fi

echo "== xdotool fallback"
command -v xdotool >/dev/null || echo "optional: apt install xdotool"

cat <<MSG

Next:
  1. go run ./cmd/bogoma
  2. retroarch -L <flycast core> --appendconfig scripts/retroarch-bogoma.cfg "$DISC"
  3. In the game, set DNS to this machine (see docs/RETROARCH_SETUP.md),
     get to the main menu with ONLINE GAME highlighted, press F2 (save state slot 1).
  4. go run ./cmd/testrunner
MSG
