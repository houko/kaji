#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

cp "$root/apps/kaji/nsgo.yaml" "$dir/nsgo.yaml"
"$root/.github/scripts/no-mac-widgets.sh" "$dir/nsgo.yaml"
# Only the widgets block may go: what is left, with the block put back, is the file it started from.
changes=$(diff "$root/apps/kaji/nsgo.yaml" "$dir/nsgo.yaml" || true)
gone=$(sed -nE 's/^< //p' <<< "$changes")
added=$(grep -c '^>' <<< "$changes" || true)
if [[ "$(head -1 <<< "$gone")" != 'widgets:' || "$added" != 0 ]] || grep -E '^[^[:space:]]' <<< "$gone" | grep -qv '^widgets:$'; then
  echo "took out more than the widgets:" >&2
  echo "$gone" >&2
  exit 1
fi
