# Agent Note: Booted iOS simulators are displays of the remote desktop

Status: implemented

## Problem

[Attached Android devices](2026-12-26-attached-devices-are-displays.md) are displays of the remote desktop, but an iOS simulator was visible only with Simulator.app open on the Mac's own screen and with the grants for screen recording and accessibility. On a Mac reached over SSH, where simulators usually run without Simulator.app, neither a person nor a session could see the app they built.

## Decision

On a Mac with Xcode, every booted iOS simulator is one more device display, with the same menu, tools, switches and notice as an Android device.

- **Xcode's private frameworks**: CoreSimulator gives the simulator's framebuffer and SimulatorKit takes touches, keys and buttons. There is no public interface for either. The calls are those of alma's SimTool, made from Go with purego, so the build needs no Xcode and no cgo.
- **A process of its own**: `kaji _ios-simulator` operates one simulator and answers one operation after the other on stdin and stdout. The frameworks change with every Xcode and can crash, which must not take the daemon and its sessions down. The daemon starts the process when someone looks and ends it after a minute without use.
- **`simctl` for the rest**: it lists the booted simulators and fills their clipboard. The daemon looks for it in the chosen Xcode instead of calling `xcrun`, which opens an installer on a Mac that has only the Command Line Tools.
- **Live touches**: a finger goes down, moves and lifts as it does in the app. A jump is made in steps, and a tap is held for 50 ms, because iOS ignores anything faster.
- **Keys**: ASCII text is typed as a US keyboard would. Other text goes through the clipboard and cmd+V. A right click holds the finger down, home opens the home screen, and cmd with the left or right arrow turns the device.

## Alternatives considered

- **`simctl io screenshot`**: public, but about a second for each picture, and `simctl` has no input at all.
- **alma's Objective-C helper**: it is a program that has to be compiled with Xcode, signed and shipped for each architecture. Calls from Go go into the command line program that is shipped anyway.
- **WebDriverAgent or idb**: both have to be installed and built for the Xcode in use, only to reach the same frameworks or the slower test interface.

## Consequences

- A new Xcode can break this. The process then ends with a message, which the remote desktop shows, and the rest keeps working.
- A real iPhone or iPad is not covered: it takes no input without a signed test runner on it.
- An app that supports only portrait lies on its side when the simulator is turned, as it does on a phone.
- The clipboard of the simulator changes when text outside ASCII is typed.

## Verification

`packages/daemon/devices` tests the list, the gestures, the keys, idle stop and a process that dies against a fake Xcode, and `iossim` tests the format, the four orientations and the points. On an iPhone 18 Pro simulator with iOS 27 on a Mac reached only over SSH, a swipe opened Spotlight, typed text arrived, a scroll moved the list, turning gave a 2622x1206 picture and a held finger opened the home screen's edit mode. A 1206x2622 picture took about 35 ms.
