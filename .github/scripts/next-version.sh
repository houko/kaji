#!/usr/bin/env bash
# Prints the version to release commit $1 as, or nothing when a release already contains it.
#
# apps/kaji/nsgo.yaml sets MAJOR.MINOR.PATCH, and the version to start from. Each release after the first raises only BUILD.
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
echo "$version"
