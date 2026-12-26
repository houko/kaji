# Agent Note: Read aloud where you are

Status: implemented

## Problem

"Read aloud" sent the whole Markdown source of a reply to the host in one request. Without a voice service the host spoke it through its own loudspeaker, so on a phone nothing was heard. With one, nothing was heard until all of it was made, a long reply ran into the time limit of 20 seconds, and code, addresses and Markdown signs were read too. Only the voice settings could stop it.

## Decision

- `chatview.Spoken` makes the text to say from the parsed Markdown: no code blocks, diagrams, formulas, pictures, addresses or emoji. It comes in parts, the first of one sentence so that the voice begins soon, the others of whole sentences up to about 300 characters. `uax29` finds the sentences.
- The sound comes from the device the app runs on. Where the host has the voice service that the user set up, the host makes the parts, two ahead of the one that plays. Else NSGo's `Scope.Speak` says them in the device's own voice, and the text does not leave the device.
- A device without a voice, such as Linux without speech-dispatcher, still asks the host as before.
- `AppState.ReadingAloud` names the message that is read, and its action turns into "Stop reading". Reading another reply, or the voice of voice mode, takes its place.
- Leaving the conversation stops the voice: another session, another page, a session that is archived or deleted, or going back to the list on a phone. A tool of the same workspace over the conversation does not, so a reply can be heard while its changes are read.
- The app's scope speaks, not the button that was pressed: that one goes away as soon as the reading begins.

## Alternatives considered

- A stream of audio in the protocol: older daemons do not know it, and parts of a few sentences start as soon.
- The device's own voice always: a user who set up a voice service chose how it sounds.

## Consequences

- A host with only `say` or `espeak` no longer speaks when the app can.
- A long reply costs several requests to the voice service, of the same text in total, less what is left out.

## Verification

- `TestSpokenLeavesOutWhatHasNoSound`, `TestSpokenComesInParts` and `TestSpokenLanguage` in `internal/chatview`, `TestReadAloudOnTheDevice` and `TestReadAloudInTheVoiceTheUserSetUp` in `internal/state`.
- The scenario `TestKajiReadAloud`.
