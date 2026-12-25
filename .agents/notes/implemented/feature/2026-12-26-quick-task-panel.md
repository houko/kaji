# Agent Note: A system-wide key opens a panel that starts a task

Status: implemented

## Problem

A task often comes to mind in another app. Starting it meant bringing the window to the front, going to Home, sending, and going back. Kaji also had no way to bind a key that works outside its own window.

## Decision

`task.quick` is the first action of the new scope `ScopeSystem`. Its key is registered with the operating system and shows or hides a panel with Home's dispatch bar over any app. Sending hides the panel and leaves the window on its page.

- **No default key**: a system-wide key is taken away from every other app, so the user picks one. For the same reason the scope refuses keys without Command, Control, Alt or Meta, function keys and Escape.
- **One draft**: the panel shows the same bar and state as Home, so the project, the session settings and a half-written task are the same in both.
- **Failures come back**: a task that could not start shows the panel again, where its record offers Retry, because nobody is looking at Home then.
- **The settings row says why a key does not work**: another app has it, or the system has no such keys. The operating system decides this, so it cannot be refused while recording.

## Alternatives considered

- **Bring the window to Home**: no second surface, but it changes the page the user left open and moves them out of the app they work in.
- **A draft of its own for the panel**: two half-written tasks with the same bar, and Home's settings would have to be copied both ways.
- **Ship a default such as Alt+Space**: popular launchers and Windows itself use the obvious keys.

## Consequences

- A system key conflicts with every other binding, since it is live inside the app too.
- The panel has a fixed size, larger than the bar, so that the bar's menus fit. The rest of it is transparent, and a press there closes it. A Linux desktop without a compositor cannot show a transparent window, so the rest has the color of a surface there.

## Verification

`TestKajiQuickTask` records the key, opens and closes the panel with it, checks the shared draft and sends a task from it by its button, and another by key with "Press Enter to send" off. `TestKajiShortcutScopes` and the state tests cover what the scope refuses and what it conflicts with.
