#!/bin/bash
# Renders the portraits of the phone from the models of the 3D cast, so that a person looks the same on every device. Needs the kiln command.
# usage: render.sh <models directory of kaji-assets/runtime> <output directory>
set -eu
M="$1"; O="$2"; mkdir -p "$O"
shot() { # name, look-at x, look-at y, camera x offset, distance, background
  p=$(python3 -c "print(f'{$2+$4:.3f},{$3+.06:.3f},{$5}')")
  kiln render -shading unlit -cam-pos "$p" -look-at "$2,$3,0.05" -focal-length 109 -size 384x384 -ss 3 -bg-color "$6" -o "$O/$1.png" "$M/$1.glb" > /dev/null
}
shot ceo    0.00 1.49 0.30 3.7 '#c98b5a' &
shot mira   0.02 1.43 0.30 3.7 '#e3c79c' &
shot ken   -0.01 1.48 0.30 3.7 '#3f6f73' &
shot luna   0.02 1.42 0.30 3.8 '#6f659c' &
shot scout -0.02 1.43 0.30 3.7 '#46665c' &
shot pilot -0.03 1.30 0.30 3.7 '#98484e' &
shot maker -0.02 1.46 0.30 3.7 '#e6bf68' &
wait
