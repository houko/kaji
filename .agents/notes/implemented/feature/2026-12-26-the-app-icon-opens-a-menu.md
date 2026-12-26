# Agent Note: The app icon opens a menu on phones

Status: implemented

## Problem

To give an agent something new, the user had to open Kaji, wait for the page it was left on and press the compose key. A thought that comes on the way is gone by then. iOS and Android both offer a menu on a long press of the app's icon, and Kaji had none.

## Decision

- The menu holds a new conversation, one that is dictated where the system recognizes speech, which Android does not offer yet, and up to two sessions that press most, in the order of the Live Activity.
- Every entry is a link. `kaji://compose` opens the page of a new conversation and `kaji://compose?dictate=1` also starts listening, so Shortcuts, widgets and other apps can use the same two.
- The menu is set while the app runs (`core.SetShortcuts`) and not in `nsgo.yaml`: its words follow the language of the app and it names sessions.
- It names no state of a session. The system keeps the menu while Kaji does not run, and "working" would soon be wrong.
- Listening starts when the page knows who the text goes to. After a cold start that is once the computer has answered; what was said earlier would go to nobody.
- Without a computer the menu is empty. While no computer answers it stays as it was.

## Alternatives considered

- Static entries in `nsgo.yaml`: there before the first start, but in one language, and useless before a computer is paired.
- Opening the spoken conversation instead of dictation: it sends by itself, which is wrong for a first message to a session that does not exist yet.

## Consequences

- Any app can open the page of a new conversation, and with `dictate=1` start the microphone in it. The system asks for the microphone first, the page shows that it listens, and nothing is sent without a press.
- On Android every entry shows the app's icon, since the pictures would have to be resources of the APK.

## Verification

`TestKajiMobileAppIconMenu` opens each entry against a real daemon, and `TestParseComposeLink` covers the links. The menu was not looked at on a device.
