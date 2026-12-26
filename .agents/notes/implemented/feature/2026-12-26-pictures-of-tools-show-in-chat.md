# Agent Note: Pictures of tools show in the chat

Status: implemented

## Problem

A tool that returned a picture, such as a browser's screenshot, showed as text only. What the agent had looked at to decide its next step could not be seen, and the encoded picture was cut out of the output or filled it.

## Decision

- The daemon takes the pictures out of what a tool returned and keeps them as files under `session-pictures/<session>/`, named by their content. The timeline row carries their ID and size (`ToolCallDetail.Pictures`), so neither the database nor the messages to the apps grow with them.
- An app reads one with a file download that names the session and the picture. It can ask for a smaller one, which is what the row does, also on a phone.
- The row of the call shows them small, always, without being opened. A press opens the picture viewer, where they stand among the other pictures of the session.
- A fork gets a copy. Deleting a session deletes them, and a start of the daemon clears out folders of sessions that are gone.
- Claude Code, Codex, agents over ACP and Pi are read. Apps that do not know the field show the text as before, and a daemon that does not know it sends none.

## Alternatives considered

- The picture in the row, as data: every fetch of the conversation, every phone and every backup would carry it.
- Reading it again from the agent's own transcript: the format differs per agent, and agents delete their transcripts.
- Showing it only when the row is opened: a picture says at a glance what a line of text about it cannot.

## Consequences

- Pictures do not travel with a session that moves to another computer, and conversations imported from an agent's history have none.
- The events of Kaji's own agent do not carry what a tool returned as a picture, so its rows have none.

## Verification

- `TestToolPicture*` in `packages/daemon/providers` and `packages/daemon/session`, `TestToolPictureDownload` in `packages/daemon/server`, `TestToolPictureSize` in `internal/ui/workspace`.
- The scenario `TestKajiToolPictures` on a desktop and a phone.
