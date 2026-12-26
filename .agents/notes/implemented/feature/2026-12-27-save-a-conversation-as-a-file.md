# Agent Note: Save a conversation as a file

Status: implemented

## Problem

"Export conversation as Markdown" copied the conversation to the clipboard. To keep it as a file a person had to paste it into an editor, or know `kaji session export`.

## Decision

- **A second entry beside the first**: "Save conversation as a file…" in the menu of the chat, the menu of the workspace, the command center and the menu of a contact on the phone. It opens the system's own save dialog, so the app writes nowhere the user did not choose.
- **The first entry is now called what it does**, "Copy conversation as Markdown". Its test ids and `/export` stay as they were.
- **The same text both ways**, the one of `kaji session export`, and the whole conversation, not only the turns the chat has loaded.
- **The file has the session's title**, without characters that a file system reads as something else, and at most 80 characters of it.

## Alternatives considered

- **A choice of formats**, with JSON and with the input and output of tools: the full record is for programs, and the command line writes it.
- **Saving in place of copying**: people paste conversations into issues and messages, which a file does not help with.

## Consequences

- The menus have one more entry. The words of the older one changed, its place did not.
