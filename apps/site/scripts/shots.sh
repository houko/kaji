#!/bin/sh
# Rebuilds the product images in src/assets/shots.
#
#   scripts/shots.sh            the app images, captured from TestKajiSiteShots on macOS, and the Skyport ones
#   scripts/shots.sh --skyport  only the Skyport images, from docs/skyport
#
# Needs cwebp (brew install webp), and for the app images a built CLI: make cli.
set -eu
site=$(cd "$(dirname "$0")/.." && pwd)
root=$(cd "$site/../.." && pwd)
out="$site/src/assets/shots"
mkdir -p "$out"

convert() { # source, name, width, and the options of cwebp that crop
  cwebp -quiet -q 82 -m 6 -sharp_yuv -resize "$3" 0 ${4:-} "$1" -o "$out/$2.webp"
  cwebp -quiet -q 80 -m 6 -sharp_yuv -resize "$(($3 / 2))" 0 ${4:-} "$1" -o "$out/$2-small.webp"
}

convert "$root"/docs/skyport/gate-*.png gate 2400
convert "$root"/docs/skyport/waterfront.png waterfront 2000
convert "$root"/docs/skyport/guild-*.png guild 1600
convert "$root"/docs/skyport/atlas-*.png atlas 1600
[ "${1:-}" != --skyport ] || exit 0

cd "$root/apps/kaji"
KAJI_CLI_PATH="$root/bin/kaji" go tool nsgo test -target macos -timeout 12m -env KAJI_SITE_SHOTS=1 -run '^TestKajiSiteShots$' .
shots=.nsgo/test/screenshots/macos/site
convert $shots/hero.png hero 2400
convert $shots/crew.png crew 2400
# These are shown at half the page's width, so they are cut down to the part that matters.
convert $shots/review.png review 1712 "-crop 576 370 1712 684"
convert $shots/control.png control 1712 "-crop 576 580 1712 1070"
convert $shots/board.png board 2272 "-crop 592 752 2272 1048"
