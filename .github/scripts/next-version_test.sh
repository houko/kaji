#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/next-version.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
git init -q
git config user.name test
git config user.email test@example.invalid
git config commit.gpgsign false
git config tag.gpgsign false
mkdir -p apps/kaji packages/protocol

commit() {
  printf 'name: Kaji\nversion: %s\n' "$1" > apps/kaji/nsgo.yaml
  git add -A
  git commit -q --allow-empty -m "$1"
}
expect() {
  local got
  got=$("$script" "${3:-HEAD}" 2>/dev/null) || got=error
  if [[ "$got" != "$2" ]]; then
    echo "$1: got \"$got\", want \"$2\"" >&2
    exit 1
  fi
}

commit 0.1.0.1
expect 'no release yet' 0.1.0.1
git tag v0.1.0.1
expect 'already released' ''
older=$(git rev-parse HEAD)
commit 0.1.0.1
expect 'next build' 0.1.0.2
git tag v0.1.0.9
commit 0.1.0.1
git tag v0.1.0.10
expect 'released in a later commit' '' "$older"
commit 0.1.0.1
expect 'builds order as numbers' 0.1.0.11
git tag v0.1.0.99-beta
git tag v9.0.0
expect 'other tags do not count' 0.1.0.11
commit 0.2.0.0
expect 'raised by hand' 0.2.0.0
git tag v0.2.0.0
commit 0.2.0.0
expect 'build after a raise' 0.2.0.1
commit 0.1.5.0
expect 'below the newest release' error
commit 0.3.0
expect 'three numbers' error
protocol() { printf 'const (\n\tProtocolVersion = 9\n\tMinProtocolVersion = %s\n)\n' "$1" > packages/protocol/version.go; }
protocol 1
commit 0.2.0.0
expect 'version 1 is what releases without the file speak' 0.2.0.1
git tag v0.2.0.1
protocol 2
commit 0.2.0.0
expect 'a build must not shut out older apps' error
commit 0.3.0.0
expect 'a raised version may' 0.3.0.0
git tag v0.3.0.0
commit 0.3.0.0
expect 'build after that' 0.3.0.1
echo ok
