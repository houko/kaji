# Agent Note: Kaji itself asks for the account that unlocks a remote Mac

Status: implemented

## Problem

A locked Mac shows its screen in a video session only after someone gives it an account. The question was the built-in card of nsgo-remote: in English whatever the language of the app, with an empty user name, and with the focus on that empty field. A refused password came back as an English sentence, and giving up ended the session with a protocol error.

## Decision

The view of the remote desktop asks the question.

- **Texts**: the card names the computer and is in the language of the app. That the last answer was refused is a flag; the host's sentence is not shown.
- **User name**: it is filled in with the account the daemon runs under, taken from the daemon's folder below `/Users`, and can be changed. The focus is then in the password field.
- **Password**: it goes to the host over the session and nowhere else. Kaji does not store or log it.
- **When the card goes**: with an answer, with Cancel, with the end of the session, and when pictures come again after a pause, which means that the Mac was unlocked in another way. The host does not say so by itself.
- **Cancel** ends the session, as the host shows nothing else, and the view says that the computer is still locked.

## Alternatives considered

- **Give nsgo-remote labels for its card**: it would solve the language only. The user name and the end of the question need what the app knows.
- **Keep the password for the next time**: it saves typing once per lock, and leaves the login password of another computer on this one.

## Consequences

- While Screen Sharing is off on the Mac, there is no question to ask. The session ends with `protocol.RemoteDesktopNoScreenSharing`, for which the app names the setting in its own language. An app from before that shows the sentence itself. Frames do not take over then, as they would not unlock the Mac either.
- A build for the web or for Android shows frames instead of video and never asks.

## Verification

`TestRemoteDesktopUnlockCard` drives the card. `TestRemoteDesktopUnlock` runs a real video session against a locked host where the machine has an H.264 encoder.
