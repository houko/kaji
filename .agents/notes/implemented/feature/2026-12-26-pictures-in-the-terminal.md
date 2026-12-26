# Agent Note: Terminals show Sixel and iTerm2 pictures

Status: implemented

## Problem

A program that prints a chart or a preview got no picture in a Kaji terminal. NSGo showed those of the Kitty protocol only, while plotting tools and image viewers mostly print Sixel or the sequence of iTerm2, and dropped both.

## Decision

NSGo's terminal now stores a picture of either kind as one of the Kitty protocol and writes the cells it covers. So the app needs nothing of its own, and the daemon's emulator hands the picture on to an app that opens the terminal later. A program asks before it prints one (XTSMGRAPHICS), and the daemon now follows that question as it follows the others, so two apps that show a terminal give one answer.

- **The size of a window in pixels is left to the apps**: the daemon's emulator has no window, and a program that nobody watches gets no answer to that question, as with the size of a cell.

## Alternatives considered

- **Naming a terminal in `TERM_PROGRAM`** to have more tools print pictures by themselves: they would also expect everything else of that terminal. The tools that ask find out without it.

## Consequences

- The daemon keeps a terminal's pictures in memory up to NSGo's default limit.

## Verification

`TestTerminalKeepsPictures` prints one picture of each kind and opens the terminal afterwards. `TestTerminalQueryGetsOneAnswer` asks for the number of colors with no app, one and two.
