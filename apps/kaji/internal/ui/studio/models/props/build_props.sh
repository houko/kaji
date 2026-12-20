#!/bin/sh
# Bake only the parametric pieces used in office rooms. Shared furniture is built by props_ai.py.
set -eu
dest=$(cd "${1:-$(dirname "$0")}" && pwd)
cd "$(dirname "$0")"

cad() {
	src=$1
	out=$2
	shift 2
	kiln cad "$src" -o "$dest/$out" "$@" >/dev/null
}

cad desk.cad.yaml desk.glb
cad monitor.cad.yaml monitor_tablet.glb
cad board.cad.yaml board.glb
cad board.cad.yaml board_countdown.glb -param w=2.2 -param h=1.0
cad board.cad.yaml board_mobile.glb -param w=1.32 -param h=0.8
cad shelf.cad.yaml shelf_tall.glb
