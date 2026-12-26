# Agent Note: Release builds count from 100

Status: implemented

## Problem

The releases page opened with v0.1.1.8 while v0.1.1.24 was the latest, so a visitor who downloads the first entry gets an old version. GitHub lists releases by day, and those of one day by their tags. A tag of three numbers is a semantic version there and sorts by number. One of four numbers is compared as text, which puts 8 above 24. Kaji released every merge to main then, often more than ten times a day.

This order is what the releases of Kaji and of three other repositories show. It was not found in GitHub's documentation.

## Decision

`.github/scripts/next-version.sh` gives the first release of a MAJOR.MINOR.PATCH the BUILD 100, and goes on to 100 from a lower one. From 100 to 999 the order as text is the order by number.

Tags keep their four numbers. Every published daemon and command reads the newest release from its tag and accepts only four numbers without leading zeros (`Version` in `packages/daemon/backendrelease/manifest.go`), so 100 is an ordinary BUILD to it.

The title of a release adds the UTC day it was published, as in "v0.2.0.101 · 2026-12-25". Nothing reads the title; the version is only in the tag.

## Alternatives considered

- **Tags of three numbers**: GitHub then orders them by number without a trick, and it is the usual form. Standalone daemons that are already installed would read no version from such a tag and never update by themselves again. It would also need another rule for what opens "What's new", which a new PATCH does today.
- **Leading zeros, as in v0.2.0.02**: the numbers would start small. Installed versions refuse a number with a leading zero, with the same result.
- **The date as the first number, as in v20261225.0.2.100**: the day is then in the version itself, and installed versions accept the form. The order within a day still depends on the last number, a number is lost for the versions that open "What's new" and that may shut out older ones, Windows keeps only 16 bits of each number, and no later version could go back to a number like 1.0.0. The title shows the day without any of this.
- **Fewer releases a day**: it makes the wrong order rarer, but two releases on one day are enough for it, and a merge would reach users later.

## Consequences

- The newest release of a day comes first on the page.
- Releases published before this change stay where they are, and so does the order of the day on which builds jump to 100.
- After 900 releases of one MAJOR.MINOR.PATCH, BUILD reaches 1000 and the page is out of order for that one day.
- MAJOR, MINOR and PATCH of two digits are still compared as text when both are released on one day, as in 0.9.0 and 0.10.0.

## Verification

`.github/scripts/next-version_test.sh` covers the first release, the step from a low BUILD to 100, and a raised version.
