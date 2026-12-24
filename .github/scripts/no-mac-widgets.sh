#!/usr/bin/env bash
# Takes the Home Screen widget out of nsgo.yaml ($1, default apps/kaji/nsgo.yaml) before a macOS build in a disposable checkout.
#
# NSGo puts the widgets into every Apple build and has no switch for the Mac alone. There they add a signed extension of their own to the notarized Developer ID app, which no Kaji release has shipped yet. Only iOS and Android need them.
set -euo pipefail

file=${1:-apps/kaji/nsgo.yaml}
out=$(awk '/^widgets:/ { skip = 1; next } /^[^[:space:]#-]/ { skip = 0 } !skip' "$file")
printf '%s\n' "$out" > "$file"
if grep -q '^widgets:' "$file" || ! grep -q '^live_activities:' "$file"; then
  echo "$file: could not take out the widgets" >&2
  exit 1
fi
