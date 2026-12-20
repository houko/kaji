#!/bin/sh
# Exports every hero prop's *.cad.yaml as a .glb with kiln cad, into the directory given as the first argument (default: beside the sources): the default parameters give <name>.glb, and the variants build.py places get their own files (parameter overrides, or a material swap for the beanbag colours). build.py runs it into a temporary directory and bakes the results into the office models. Run from anywhere: sh build_props.sh [dir].
set -eu
dest=$(cd "${1:-$(dirname "$0")}" && pwd)
cd "$(dirname "$0")"

cad() {
	src=$1
	out=$2
	shift 2
	kiln cad "$src" -o "$dest/$out" "$@" >/dev/null
}

cad chair.cad.yaml chair.glb
cad desk.cad.yaml desk.glb
cad meridian.cad.yaml meridian.glb
cad meridian.cad.yaml meridian_short.glb -param width=1.44
cad hoops.cad.yaml hoops.glb
cad finish.cad.yaml finish.glb
cad round_top.cad.yaml round_top.glb
cad monitor.cad.yaml monitor.glb
# Alternate standalone 0.52 x 0.32 display.
cad monitor.cad.yaml monitor_dual.glb -param w=0.52 -param h=0.32
# Angled display on a 0.06 m post.
cad monitor.cad.yaml monitor_tablet.glb -param post=0.06 -param tilt=-0.5
# The lobby reception screen.
cad monitor.cad.yaml monitor_lobby.glb -param w=0.4 -param h=0.26 -param post=0.05
cad plant.cad.yaml plant.glb
cad sofa.cad.yaml sofa.glb
cad sofa.cad.yaml sofa_long.glb -param length=2.2
cad board.cad.yaml board.glb
cad board.cad.yaml board_countdown.glb -param w=2.2 -param h=1.0
cad board.cad.yaml board_mobile.glb -param w=1.32 -param h=0.8
cad rack.cad.yaml rack.glb
cad rack.cad.yaml rack4.glb -param units=4
cad cooler.cad.yaml cooler.glb
cad shelf.cad.yaml shelf.glb
cad books.cad.yaml books.glb
cad shelf.cad.yaml shelf_tall.glb -param w=0.35 -param h=1.1 -param depth=0.35
cad lift_door.cad.yaml lift_door.glb
cad lift_door.cad.yaml lift_door_l.glb -param side=-1

# kiln cad takes no material parameter, so each beanbag colour is the same file with its palette entry swapped.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for colour in jade:18c5b6 gold:ffbb45 rose:fb92ac; do
	name=${colour%%:*}
	hex=${colour#*:}
	sed -e "s/^  jade: {color: '#18c5b6'/  $name: {color: '#$hex'/" -e "s/material: jade$/material: $name/" beanbag.cad.yaml >"$tmp/beanbag.cad.yaml"
	cad "$tmp/beanbag.cad.yaml" "beanbag_$name.glb"
done

# The props a company type other than a game studio gets in place of the lobby statues and the lounge arcade cabinet (companyProps in kinds.go). The office loads them at run time, so they are written straight to models/prop_<name>.glb rather than baked into a room; the props without a glowing face are packed into one palette-atlas primitive.
kiln cad award.cad.yaml -o ../prop_award.glb -palette-atlas >/dev/null
kiln cad easel.cad.yaml -o ../prop_easel.glb -palette-atlas >/dev/null
kiln cad kiosk.cad.yaml -o ../prop_kiosk.glb >/dev/null
kiln cad camera.cad.yaml -o ../prop_camera.glb >/dev/null
