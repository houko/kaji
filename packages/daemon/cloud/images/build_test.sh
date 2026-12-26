#!/usr/bin/env bash
# Runs build.sh against a cloud and a Packer that exist only here: which images it makes, leaves alone and removes.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export STATE=$tmp/state KAJI_IMAGE_PROJECT=test PATH=$tmp/bin:$PATH
mkdir "$tmp/bin" "$tmp/images" "$STATE"
echo '[]' >"$STATE/images"
echo ubuntu-1 >"$STATE/ubuntu"

cat >"$tmp/bin/gcloud" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  "auth print-access-token") echo token ;;
  "compute images list"*) jq --arg family "$(sed -n 's/.*labels.kaji-image=\([^ ]*\) .*/\1/p' <<<"$*")" '[.[] | select(.labels["kaji-image"] == $family)]' "$STATE/images" ;;
  "compute images delete"*)
    echo "delete $4" >>"$STATE/log"
    jq --arg name "$4" '[.[] | select(.name != $name)]' "$STATE/images" >"$STATE/new.$$"
    mv "$STATE/new.$$" "$STATE/images"
    ;;
  "compute images describe-from-family"*) cat "$STATE/ubuntu" ;;
  *) echo "unexpected: gcloud $*" >&2; exit 1 ;;
esac
EOF
cat >"$tmp/bin/packer" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[ "$1" = build ] || exit 0
for arg in "$@"; do
  case "$arg" in layer=*) layer=${arg#*=} ;; fingerprint=*) fingerprint=${arg#*=} ;; parent=*) parent=${arg#*=} ;; esac
done
if grep -qx "$layer" "$STATE/broken" 2>/dev/null; then exit 1; fi
# Layers are made at the same time. The mkdir of Ubuntu 26.04 (uutils) lets two of them have the same directory, so the lock is a file that bash creates.
until (set -C; : >"$STATE/lock") 2>/dev/null; do sleep 0.05; done
trap 'rm "$STATE/lock"' EXIT
number=$(($(cat "$STATE/number" 2>/dev/null || echo 100) + 1))
echo "$number" >"$STATE/number"
echo "$layer on $parent" >>"$STATE/log"
jq --arg name "kaji-$layer-amd64-$number" --arg fingerprint "$fingerprint" --arg family "kaji-$layer-amd64" \
  '. + [{name: $name, labels: {"kaji-image": $family, "kaji-fingerprint": $fingerprint}}]' "$STATE/images" >"$STATE/new.$$"
mv "$STATE/new.$$" "$STATE/images"
EOF
chmod +x "$tmp"/bin/*
cp "$here/build.sh" "$here/kaji.pkr.hcl" "$tmp/images/"
# The versions come from files, so the test needs no network.
# shellcheck disable=SC2016
echo 'echo "$2 $(cat "$STATE/version-$2" 2>/dev/null || echo 1.0)"' >"$tmp/images/provision.sh"

# expect STATUS LOG ARGS... runs build.sh; LOG is what it makes and removes, sorted.
expect() {
  local want=$1 log=$2 status=0
  shift 2
  : >"$STATE/log"
  bash "$tmp/images/build.sh" gcp "$@" >"$tmp/out" 2>&1 || status=$?
  if [ "$status" != "$want" ] || [ "$(sort "$STATE/log" | paste -sd, -)" != "$log" ]; then
    echo "build.sh gcp $*: status $status, want $want; did '$(sort "$STATE/log" | paste -sd, -)', want '$log'" >&2
    cat "$tmp/out" >&2
    exit 1
  fi
}

export LC_ALL=C
base=kaji-base-amd64 go=kaji-go-amd64

# --check makes nothing.
expect 3 '' --check
# A language brings its base.
expect 0 "base on ubuntu-1,go on $base-101" go
expect 0 "node on $base-101,python on $base-101,rust on $base-101"
expect 0 ''
expect 0 '' --check

# A new version makes its own layer again.
echo 2.0 >"$STATE/version-go"
expect 3 '' --check
expect 0 "go on $base-101"

# A new Ubuntu makes base again and with it what is on it. The third image of a layer replaces the first.
echo ubuntu-2 >"$STATE/ubuntu"
expect 0 "base on ubuntu-2,delete $go-102,go on $base-107" go

# A layer that fails does not stop the others, and the run fails.
echo 3.0 >"$STATE/version-go"
echo rust >"$STATE/broken"
expect 1 "delete $go-106,go on $base-107" go rust
rm "$STATE/broken"

expect 0 "base on ubuntu-2,delete $base-101,delete $go-108,go on $base-110" --force go
echo "build.sh: ok"
