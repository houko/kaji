# Agent Note: A file that failed to upload stays with the message

Status: implemented

## Problem

A file added to a message shows a chip while it is on its way, and the message waits for it. When the upload failed, the chip went away with a passing notice. The next press of Enter sent the message without the file, and the file had to be found and added again. Stashing a message while a file was on its way put the text into the stash and the file into the emptied composer.

## Decision

- **A failed upload keeps its chip**, marked as failed, with a button that tries again and one that removes it. The reason is in the notice and in the tooltip of the button.
- **The message waits for it** as it does for one on its way, and the notice names the file. Leaving the file out is a choice of the user, made by removing it.
- **A file added while the computer cannot be reached** is kept the same way.
- **The stash waits too**, for the main composer and for the split.

## Alternatives considered

- **Let the message go without the file**: this was the rule before. The message then talks about a picture that is not there, and a session starts working on it.
- **Try again by itself**: a full disk or a refused file fails each time, and the user would wait without knowing why.

## Consequences

- A failed file is kept in memory, not on disk, so it is gone when the app closes.

## Verification

`composer_uploads_test.go` in `internal/state` covers the failure, trying again, removing, a computer that cannot be reached and the stash.
