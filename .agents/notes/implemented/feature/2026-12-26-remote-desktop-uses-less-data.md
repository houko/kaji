# Agent Note: The remote desktop over a paid connection

Status: implemented

## Problem

A video session used whatever the connection carried. Over a fast mobile network that is the encoder's full bit rate, several gigabytes an hour, and the app had no way to ask for less.

## Decision

- "Use less data" in the menu at the top right. The other computer then sends at most 20 pictures a second and a third of the bit rate, about a ninth of the data of a busy screen. With "Stay sharp" on as well it keeps the bit rate and sends ten.
- The choice is kept on the device for every computer.
- It is nsgo-remote's `SaveData`, which an older computer does not know; the switch shows only where the session can.

## Alternatives considered

- Turning it on by itself on a mobile network: the picture would change without a word, and an unmetered plan needs none of it.
- A smaller picture: Kaji leaves the other computer's display mode alone, and text scaled down is what cannot be read on a phone.

## Consequences

- A picture that several devices watch at once is sent whole.
- A still screen sends next to nothing either way.

## Verification

- nsgo-remote's tests for the controller and for a session. `TestRemoteDesktopVideoFromPhone` turns the switch on and sees at most 20 pictures a second.
