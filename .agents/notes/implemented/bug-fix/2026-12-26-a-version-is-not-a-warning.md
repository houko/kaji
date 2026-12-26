# Agent Note: The version of an agent is not the warning beside it

Status: implemented

## Problem

Kaji ran an agent's program with `--version` and took the first line of its output and its errors together. Codex first warns on the error output when it cannot write to its folder, so the warning was shown as its version, and the check for a newer release had no version to compare.

`TestKajiFirstRunAgent` met this where npm is in `/usr/local/bin`. The daemon adds the usual folders of command line tools to PATH, so the scenario installed a real Codex instead of failing to.

## Decision

- **Version**: it is read from the program's output. The error output counts only when there is no other, because some programs print their version there.
- **Scenario**: a failing `npm` stands first in its PATH, so no real package manager runs.

## Alternatives considered

- **Look for the first line with a number like a version**: a warning can name a version too, and versions without such a number exist.

## Consequences

- A program that prints a banner before its version on the same output still shows the banner.

## Verification

`TestVersionIsNotTheWarningBesideIt` and `TestKajiFirstRunAgent`.
