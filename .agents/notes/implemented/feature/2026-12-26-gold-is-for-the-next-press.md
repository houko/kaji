# Agent Note: Solid gold is for the button to press next

Status: implemented

## Problem

The banner of an open workspace showed up to five solid gold buttons at once: every open panel's switch, and the way back to the map. Solid gold marks the main action elsewhere, so the one that mattered, such as a waiting review, did not stand out.

## Decision

- A panel's switch that is on looks like the open tool in the tool belt: teal inside a gold rim, with a gold icon.
- The way back to the map is an ordinary button.
- The switches also tell screen readers that they are on, which only their color did.

## Alternatives considered

- **Changing the shared round button**: other places use its gold for a main action, such as talking to a guide.

## Consequences

- What is open or on takes `chosen`; solid gold stays for the next press.

## Verification

The scenarios that open and close the panels, and pictures of a workspace in light, dark and zinc before and after.
