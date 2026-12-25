#!/usr/bin/env bash
# Prints the version to release commit $1 as, or nothing when a release already contains it.
#
# apps/kaji/nsgo.yaml sets MAJOR.MINOR.PATCH, and the version to start from. Each release after the first raises only BUILD, which counts from 100: GitHub lists the releases of a day by their tags as text, where v0.2.0.9 comes above v0.2.0.10, and numbers of three digits sort the same as text.
set -euo pipefail

sha=$1
number='(0|[1-9][0-9]*)'
pattern="$number\.$number\.$number\.$number"
version=$(git show "$sha:apps/kaji/nsgo.yaml" | sed -nE 's/^version: *//p')
if ! [[ "$version" =~ ^$pattern$ ]]; then
  echo "apps/kaji/nsgo.yaml: version \"$version\" does not have four numbers" >&2
  exit 1
fi

# releases lists the released versions, oldest first, that the given git tag options select.
releases() {
  git tag --list "$@" | sed -nE "s/^v($pattern)$/\1/p" | sort -V
}

if [[ -n "$(releases --contains "$sha")" ]]; then
  exit 0
fi
newest=$(releases | tail -1)
if [[ "${newest%.*}" == "${version%.*}" ]]; then
  version=${newest%.*}.$((${newest##*.} + 1))
elif [[ "$(printf '%s\n%s\n' "$newest" "$version" | sort -V | tail -1)" != "$version" ]]; then
  echo "version $version is not newer than the released $newest: raise version in apps/kaji/nsgo.yaml" >&2
  exit 1
fi
if (( ${version##*.} < 100 )); then version=${version%.*}.100; fi
# Apps install a BUILD by themselves, so one must not shut out the apps, tools and daemons that work with the release before it.
min_protocol() {
  { git show "$1:packages/protocol/version.go" 2>/dev/null || true; } | sed -nE 's/^[[:space:]]*MinProtocolVersion = ([0-9]+)$/\1/p'
}
if [[ -n "$newest" && "${newest%.*}" == "${version%.*}" ]]; then
  before=$(min_protocol "v$newest")
  now=$(min_protocol "$sha")
  if (( ${now:-1} > ${before:-1} )); then
    echo "MinProtocolVersion went from ${before:-1} to $now since $newest: raise MAJOR.MINOR.PATCH in apps/kaji/nsgo.yaml for a release that older apps cannot connect to" >&2
    exit 1
  fi
fi
echo "$version"
