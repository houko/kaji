#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/dev-version.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
git init -q
git config user.name test
git config user.email test@example.invalid
git config commit.gpgsign false
git config tag.gpgsign false
mkdir -p apps/kaji

commit() {
  printf 'name: Kaji\nversion: %s\n' "$1" > apps/kaji/nsgo.yaml
  git add -A
  git commit -q --allow-empty -m "$1"
}
expect() {
  local got
  got=$("$script") || got=error
  if [[ "$got" != "$2" ]]; then
    echo "$1: got \"$got\", want \"$2\"" >&2
    exit 1
  fi
}

commit 0.1.0.1
expect 'no release yet' 0.1.0.1-dev.1
git tag v0.1.0
expect 'a three number tag does not count' 0.1.0.1-dev.1
git tag v0.1.0.1
expect 'at a release' 0.1.0.2-dev.0
commit 0.1.0.1
commit 0.1.0.1
expect 'after a release' 0.1.0.2-dev.2
git tag v0.1.0.2-beta
expect 'a beta does not count' 0.1.0.2-dev.2
git tag v0.1.0.9
commit 0.1.0.1
expect 'builds count as numbers' 0.1.0.10-dev.1
commit 0.2.0.0
expect 'raised by hand' 0.2.0.0-dev.2
echo ok
