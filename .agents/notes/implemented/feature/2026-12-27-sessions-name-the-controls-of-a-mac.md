# Agent Note: Sessions name the controls of a Mac

Status: implemented

## Problem

A session that operates a computer takes a screenshot, guesses where a button is and clicks there. Each step costs a picture, a small mistake hits the control beside it, the user's pointer moves away, and a window behind another one cannot be reached.

## Decision

On a Mac, three more tools use what macOS tells assistive software: `computer_controls` lists the named controls of an app's window or menu bar with a number each, `computer_press` presses one or has it do another action, and `computer_set_text` replaces the text of a field.

- **The same consent**: they need the switch "Let sessions control this computer", which is off at first, and the Accessibility grant that clicks need already. Kaji asks for nothing new. Each call shows the session in the notice, and Disconnect shuts it out as before.
- **Some apps are off limits**: System Settings, the prompts of macOS, password managers and Kaji itself. A session must not read a vault or answer its own request for permission. The value of a password field is never read.
- **A number is worth one reading**: it belongs to the session's latest list and to the control itself, not to its place. A control that is gone says so instead of hitting what is there now.
- **Points stay available**: each line has the pixel of the screenshot, for a click where an app has no action, and the description says when to take a picture instead.
- **Bounded**: a reading ends after five seconds, 6,000 nodes or 300 controls, says that there is more, and can be narrowed with a search.
- **Pages of browser engines**: Electron apps describe their pages only once asked to. The daemon asks one whose window looks empty, and only then, because it makes the app slower until it quits.

## Alternatives considered

- **alma's helper program**: it is a Swift app with its own grants, overlay and event paths. Kaji's daemon has the grant already and reaches the same interface from Go without cgo.
- **One tool with modes**: models pick a tool by its name more reliably than a mode by its value.
- **The same for Windows and Linux**: their interfaces are others, UI Automation and AT-SPI. The tools are not offered there until they work.

## Consequences

- An app that draws its own controls, as many games do, has an empty list. The screenshot tools work there as before.
- An app may ignore a text that is set from outside. When the field stays empty the tool says so and points to `computer_type`.

## Verification

`TestComputerControls` covers the switch, the list, pressing, text, search, the apps that are off limits and Disconnect over MCP with a fake computer. `packages/daemon/remotedesktop` tests that the interface loads on a Mac, and reads the menu bar of the app in front where the test may use Accessibility.
