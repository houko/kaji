#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/carry-desktop.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/bin" "$dir/latest"
export GITHUB_REPOSITORY=yldm-ai/kaji LATEST="$dir/latest" PATH="$dir/bin:$PATH"

# Stands in for "gh release download", with the latest release in $LATEST.
cat > "$dir/bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
clobber=
while (( $# )); do
  case "$1" in
    --clobber) clobber=yes ;;
    --dir) folder=$2; shift ;;
    --pattern) for file in "$LATEST"/$2; do [[ ! -e "$file" || -e "$folder/${file##*/}" && -z "$clobber" ]] || cp "$file" "$folder"; done; shift ;;
  esac
  shift
done
GH
chmod +x "$dir/bin/gh"

mac=(kaji-0.1.1.20-macos-arm64.dmg kaji-0.1.1.20-macos-arm64.dmg.sha256 appcast-macos_arm64.xml appcast-macos_arm64.xml.sha256 install.sh)
windows=(kaji-0.1.1.20-windows-x64-setup.exe kaji-0.1.1.20-windows-x64-setup.exe.sha256 appcast-windows_x64.xml appcast-windows_x64.xml.sha256 install.ps1 kaji-cli-windows-amd64.exe)
list=(nsgo-update.yaml nsgo-update.yaml.sha256)
for file in "${mac[@]}" "${windows[@]}" "${list[@]}" kaji-backend.yaml kaji-cli-darwin-arm64 kaji-cli-linux-amd64; do echo old > "$LATEST/$file"; done

# expect NAME TARGETS OUTPUT FILE...: with a list built now, the folder gets exactly these files.
expect() {
  local name=$1 targets=$2 output=$3 folder="$dir/releases" got
  shift 3
  rm -rf "$folder"
  got=$("$script" "$targets" "$folder")
  [[ "$got" == "$output" ]] || { echo "$name: printed \"$got\", want \"$output\"" >&2; exit 1; }
  got=$(if [[ -d "$folder" ]]; then ls "$folder"; fi | LC_ALL=C sort)
  [[ "$got" == "$(if (( $# )); then printf '%s\n' "$@"; fi | LC_ALL=C sort)" ]] || { echo "$name: carried $got" >&2; exit 1; }
}
expect 'nothing built' '' $'macOS 0.1.1.20\nWindows 0.1.1.20' "${mac[@]}" "${windows[@]}" "${list[@]}"
expect 'macOS built' macos_arm64 'Windows 0.1.1.20' "${windows[@]}"
expect 'Windows built' windows_x64 'macOS 0.1.1.20' "${mac[@]}"
expect 'both built' windows_x64,macos_arm64 ''

# The build for macOS also writes a script that installs its version on Windows, which has no installer: the script of the carried installer replaces it. What was built stays, and is not reported as carried over.
mkdir -p "$dir/new"
echo new > "$dir/new/install.ps1"
echo new > "$dir/new/kaji-0.1.1.40-macos-arm64.dmg"
[[ "$("$script" macos_arm64 "$dir/new")" == 'Windows 0.1.1.20' ]]
[[ "$(cat "$dir/new/install.ps1")" == old ]]
[[ "$(cat "$dir/new/kaji-0.1.1.40-macos-arm64.dmg")" == new ]]

rm "$LATEST/install.sh"
if "$script" '' "$dir/incomplete" >/dev/null 2>&1; then
  echo 'a latest release without install.sh was accepted' >&2
  exit 1
fi
echo ok
