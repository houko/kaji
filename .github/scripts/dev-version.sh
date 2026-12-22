#!/usr/bin/env bash
# Prints the version of a local build of commit $1 (default HEAD), such as 0.1.0.3-dev.11 for the eleventh commit after v0.1.0.2.
#
# It sorts after the newest release the commit contains and before the next one. Without release tags, as in a shallow clone, it starts from the version in apps/kaji/nsgo.yaml.
set -euo pipefail

sha=${1:-HEAD}
version=$(git show "$sha:apps/kaji/nsgo.yaml" | sed -nE 's/^version: *//p')
if described=$(git describe --tags --long --match 'v[0-9]*.[0-9]*.[0-9]*.[0-9]*' --exclude '*-*' "$sha" 2>/dev/null); then
  described=${described%-g*}
  commits=${described##*-}
  release=${described%-*}
  release=${release#v}
  next=${release%.*}.$((${release##*.} + 1))
  # A version raised by hand in nsgo.yaml is the next release.
  version=$(printf '%s\n%s\n' "$next" "$version" | sort -V | tail -1)
else
  commits=$(git rev-list --count "$sha")
fi
echo "$version-dev.$commits"
