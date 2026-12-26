# Agent Note: A voice call talks to the agent of the session

Status: implemented

## Problem

Kaji has dictation, reading aloud and a voice mode, which is a separate assistant that manages sessions. None of them lets the user talk to the agent that does the work: the one with the conversation, the workspace and the tools. A call must feel direct, so words show while they are said, the agent begins to speak before its reply is finished, and talking over it silences it. All speech has to go through EveryAPI.

## Decision

A call is a cascade around the existing session, not a second agent. `state.CallState` opens one duplex sound stream with NSGo's `audio/voice`, whose echo cancellation lets the microphone stay on while the agent speaks. `turnDetector` cuts what it hears into utterances. Each utterance streams to the daemon over the dictation messages with the site `call`, and its final text goes to the session as an ordinary message with `ActiveTurnBehavior: steer` and `Spoken: true`. The replies are read from the session's own event stream: `replyReader` hands out complete sentences while the text grows, and `callVoice` synthesizes and plays them in order.

- The site `call` always uses EveryAPI: `volc.seedasr.sauc.duration` over the WebSocket `/v1/audio/stream` for recognition, `seed-tts-2.0` for speech. The other speech settings do not apply to it, and it never falls back to another provider or a local model.
- The daemon takes the credential from `everyapi auth credential` on its own computer, keeps it for five minutes, and asks again after a 401 or 403. The key never reaches the app.
- `Spoken` is stored with a queued message. `spokenPrompt` adds a `<kaji-voice-call>` note for the agent only, which asks for short sentences without markup; the conversation shows the user's words alone.
- Code blocks, tables, pictures and bare addresses are not read aloud.
- Beginning to speak drops everything of the reply that is not played yet, speech that is still being synthesized included.
- The app shows the call button only when the host announces the feature `VoiceCall`. An older daemon would treat the unknown site as dictation and use another provider.
- The call belongs to the app, not to the screen: it goes on while the user looks at another session, and ends with its session or its host.

## Alternatives considered

- **A speech-to-speech model through `/v1/realtime`.** It would answer sooner and hear tone of voice. EveryAPI has no channel for one (`gpt-realtime`, `gpt-realtime-mini` and `gpt-4o-realtime-preview` answer 503), and such a model would take the place of the session's agent instead of speaking for it.
- **Batch transcription through `/v1/audio/transcriptions`.** It is one simple request. It took 1.5 to 2.2 seconds after the last word, against about 0.3 seconds for the stream, and shows nothing while the user speaks.
- **The hidden session of the voice mode.** It exists already. It is another agent, which could only relay what the session's agent says.
- **`microphone` with `audio.Output`.** Both are in use for dictation and reading aloud. Without echo cancellation the agent hears and interrupts itself through the speakers.
- **Queueing the words until the turn ends.** No turn is ever disturbed. In a conversation, "wait, not that file" has to arrive while the work goes on.
- **Falling back to the local speech models without EveryAPI.** A call would work offline. The owner of the project wants calls on EveryAPI alone, and a silent change of provider also changes who hears the user.

## Consequences

- Every agent that Kaji runs can be called, with its tools, permissions and history, and the call is an ordinary part of the conversation afterwards.
- An answer comes as fast as the agent writes its first sentence, about a second of synthesis on top. A coding agent that thinks first is slower than a speech-to-speech model.
- Agents that cannot take a message during a turn are interrupted for it, as with any steered message.
- Turns are found by loudness: 700 ms of quiet end an utterance, and a loud room can begin one. Names may be misspelled, which the note tells the agent.
- A device without echo cancellation needs a louder voice to talk over the agent.
- A call sends the user's speech and the agent's replies to EveryAPI and is charged to the account that is signed in on the daemon's computer.
