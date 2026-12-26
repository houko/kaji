# Agent Note: Scenes let the display sleep

Status: implemented

## Problem

A Mac on which Kaji showed the campus never turned its display off. The game loop behind each scene asks the system to keep the display on while it runs, and the campus runs its loop for as long as it is in view. macOS calls a window hidden only once its display sleeps, so the scene also went on drawing all night. The office, the city, the beach and the canvas of a swarm at work held the display in the same way, on a phone too, where the canvas kept the screen lit and used the battery.

## Decision

All four loops set `AllowDisplaySleep`, which nsgo-game added for this: the loop runs as before and asks for nothing. Kaji has no scene that is played with a controller, the one case in which the system cannot see that somebody is there.

## Alternatives considered

- **Pause the loops after some minutes without input**: it ends the hold as well, but late, and the display then waits its own time from that moment. It is worth doing for the processor, not for the display.
- **Hold the display only in the city**: its games are played with the keyboard and the pointer, and the system counts both as use.

## Consequences

The display follows the system's setting in every scene. A person who watches the campus or a swarm paint without touching anything sees the display turn off after that time. Two holds stay, both wanted: the computer, not its display, stays awake while agents work, which has a setting, and the display stays on while somebody watches it from another device.

## Verification

`TestKajiDisplaySleep` opens the campus, the city, the beach, the office and the canvas of a swarm at work, the last on a desktop and on a phone, and reads every hold the app took from the headless platform. Without the change every one of these scenes fails.
