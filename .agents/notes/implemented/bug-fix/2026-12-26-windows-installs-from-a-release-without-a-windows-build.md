# Agent Note: A release without a Windows build keeps the Windows install script that works

Status: implemented

## Problem

Every release holds an installer for each platform, and `.github/scripts/carry-desktop.sh` copies those it does not build from the latest release. NSGo writes `install.ps1` and `install.sh` on every build, with the version it builds in them. A release that built only the macOS app therefore already had an `install.ps1`, the script skipped the carried one, and `irm …/install.ps1 | iex` asked for a Windows installer of a version that has none. The same holds for `install.sh` in a release that builds only Windows. It was found before v0.2.0.171 was published, the first release since the script came that builds one desktop app and not the other.

## Decision

The carried file replaces the one that is there (`gh release download --clobber`). The patterns name only files of platforms that the release does not build, so nothing that belongs to the release is replaced.

## Alternatives considered

- **Delete the scripts of the other platforms after the build**: the same result with a second list of platforms to keep in step.
- **Have NSGo leave out the script of a platform it does not build**: other projects build the platforms in separate jobs and may upload what any of them wrote.
- **Always build both desktop apps**: it takes twice as long and more disk, and a release made on one computer would need a Windows build that nobody there has run.

## Consequences

- Windows gets the version the carried installer has, as the notes of the release say.

## Verification

`carry-desktop_test.sh` puts a new `install.ps1` and a new macOS image into the folder and expects the old script and the new image.
