#!/usr/bin/env bash
# Copies the desktop files a release does not build from the latest release into its folder, and prints the desktop version they are of.
#
#   carry-desktop.sh TARGETS FOLDER
#
# TARGETS is the comma-separated list of the NSGo desktop targets the release builds, "" for none. The website, install.sh, install.ps1 and the update check of installed apps all read releases/latest/download/, so each release has to hold an installer for every platform, if only an earlier one.
# With CARRY_CACHE set to a folder, the files are kept there under their SHA-256, and the next release takes those that did not change from it.
set -euo pipefail
targets=",$1,"
folder=$2

patterns=()
[[ "$targets" == *,macos_arm64,* ]] || patterns+=('kaji-*-macos-arm64.dmg*' 'appcast-macos_arm64.xml*' 'install.sh')
[[ "$targets" == *,windows_x64,* ]] || patterns+=('kaji-*-windows-x64-setup.exe*' 'appcast-windows_x64.xml*' 'install.ps1' 'kaji-cli-windows-amd64.exe')
# The app reads the installers of its platform from this signed list. One built now lists only the platforms built now, which installed apps of the other platforms read as "up to date".
[[ "$targets" != ,, ]] || patterns+=('nsgo-update.yaml*')
(( ${#patterns[@]} )) || exit 0

mkdir -p "$folder"
# NSGo writes the install scripts of all platforms on every build, for the version it builds. The one of a platform that is not built would ask for an installer nobody uploads, so the carried one takes its place.
# A connection to GitHub's storage sometimes slows to a crawl while a new one is fast, so curl gives up below 200 kB/s and goes on from there with a new one.
download() {
  local file="$folder/$1" try
  for try in {1..20}; do
    if curl -fsSL -C - --connect-timeout 20 --speed-limit 200000 --speed-time 20 -o "$file" "$2"; then return; fi
    echo "$1: the download stopped, try $try" >&2
    sleep 1
  done
  return 1
}
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
cache=${CARRY_CACHE:-}
used=' '
# fetch NAME URL SHA256
fetch() {
  local file="$folder/$1" kept="$cache/$3"
  rm -f "$file"
  if [[ -z "$cache" ]]; then download "$1" "$2"; return; fi
  if [[ ! -f "$kept" || "$(sha256 "$kept")" != "$3" ]]; then
    download "$1" "$2"
    if [[ "$(sha256 "$file")" != "$3" ]]; then echo "$1: the download is damaged" >&2; return 1; fi
    mv "$file" "$kept"
  fi
  cp "$kept" "$file"
  used+="$3 "
}
[[ -z "$cache" ]] || mkdir -p "$cache"
assets=$(gh api "repos/$GITHUB_REPOSITORY/releases/latest" --jq '.assets[] | "\(.name) \(.browser_download_url) \(.digest // "" | ltrimstr("sha256:"))"')
while read -r name url sum; do
  for pattern in "${patterns[@]}"; do
    # shellcheck disable=SC2053 # The pattern is one.
    if [[ "$name" == $pattern ]]; then fetch "$name" "$url" "$sum"; break; fi
  done
done <<< "$assets"
if [[ -n "$cache" ]]; then
  for kept in "$cache"/*; do [[ "$used" == *" ${kept##*/} "* ]] || rm -f "$kept"; done
fi

# A missing file would break downloads and updates for everybody, so the release stops here.
for pattern in "${patterns[@]}"; do
  if ! compgen -G "$folder/$pattern" >/dev/null; then
    echo "::error::The latest release has no $pattern to carry over. Set the variable KAJI_DESKTOP_TARGETS and release again to build it." >&2
    exit 1
  fi
done
for file in "$folder"/kaji-*-macos-arm64.dmg "$folder"/kaji-*-windows-x64-setup.exe; do
  name=${file##*/kaji-}
  case "$name" in
    *-macos-arm64.dmg) [[ "$targets" == *,macos_arm64,* ]] || echo "macOS ${name%-macos-arm64.dmg}" ;;
    *-windows-x64-setup.exe) [[ "$targets" == *,windows_x64,* ]] || echo "Windows ${name%-windows-x64-setup.exe}" ;;
  esac
done
