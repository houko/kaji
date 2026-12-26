# Agent Note: Scenes rest when nobody needs them

Status: implemented

## Problem

The portrait beside every page is the campus itself, drawn in 3D. It drew at least 30 frames a second for as long as the window was open, and at the full rate of the display while anything else in the window moved, such as the spinner of a working agent. On an idle Mac this took most of a processor core. The city also drew a street that stood still, and every scene kept its rate with nobody at the computer.

## Decision

- The portrait moves for two seconds after a page opens or after its people change, then its loop goes idle and the last frame stays. Agents at work make the floor anew all the time, so only a change of what the portrait shows counts.
- A GPU view draws a frame only if the loop has made a step since the last one, or if its drawable is new. Its rate is then that of the loop, whatever the display does.
- The city draws only if its clock, the camera or its size changed. It stands still under the tram map and with reduced motion.
- After a minute without input in any app the campus, the office, the city, the beach and the canvas of a swarm draw 10 frames a second. Their steps keep their rate, so people walk as fast as before.

## Alternatives considered

- **`ViewProps.OnDemand` with a wake for each step**: a wake from outside the frame draws one frame later, and the names over people would then swim while the camera turns.
- **Take the portrait away while a page is open**: each return to the campus would build the scene and its textures again.
- **A lower step rate while nobody is there**: the people would walk in long steps and could miss the points at which they turn.

## Consequences

The portrait is a picture most of the time. A window that is covered, minimised or hidden already stopped all of this, as did a display that sleeps.

## Verification

`TestPortraitComesToRest` counts the frames on a display at 120 Hz: at most 150 in the first ten seconds and none in the minute after, where the view drew 1200 and 7200 before. `TestKajiIdleScreens` checks 30 frames a second in the office, 10 with nobody at the computer, and 30 again after the first input.
