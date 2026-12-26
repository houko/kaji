# Agent Note: A reply in the language of the app

Status: implemented

## Problem

Sessions answer in the language of the prompt, the repository or the model's habit, which is not always the one the reader is quickest in. Until now the reader had to ask the session to say it again, which costs a turn of the working model and stays in the conversation, or copy the text elsewhere, where code and file names came back translated.

## Decision

Each finished reply has "Translate" among its actions, in the menu of the desktop and of the phone. The metadata model translates it into the language of the app; the translation takes the place of the reply, with a line below that leads back to the original.

- **On request, one reply at a time**: unless the reader switches it on, nothing is sent to a model because a conversation is open.
- **Settings > General > Translate replies does it without a press**, off by default. Only the reply that ends the latest turn of a conversation on screen is translated, once the turn is over: what an agent says between its steps stays as it is, and opening an old conversation costs one call and not one for every reply in it. Stopping such a translation, or going back to the original, holds for that reply. A failure is told once for each reason, and a reply that needs no translation says nothing; "Translating…" shows only once a request takes longer than the daemon needs to see that.
- **The daemon leaves out what is surely in the reader's language**: before an automatic translation it looks at the prose without code. Characters tell Chinese and Japanese, each counting as much as a Latin word because their replies are full of English terms, and whatlanggo (MIT, pure Go, trigrams) tells the languages in Latin letters. When in doubt the model decides. A press always asks the model.
- **Code never reaches the model**: the daemon cuts the reply into its top-level Markdown blocks with goldmark and sends only those with prose. Inline code, code inside lists, link addresses and file paths in the prose must be in the answer as they were; otherwise the model is asked again, and after three answers the translation fails with the reason.
- **The translation belongs to the window**: the timeline, the session, other devices and exports keep what the session wrote. Copy, read aloud and select take what shows. The window remembers a translation, so going back and forth asks no model.
- The request needs the permission to work in the workspace, like a message to the session, because it costs model usage too.

## Alternatives considered

- **Translate while the reply is written, as alma's live translation does**: every sentence between two steps would cost a model call, and both texts would move while they are read. The switch translates what a turn ends with, after it has ended.
- **Store translations in the daemon**: they would survive a restart and reach other devices, but need a table, an age limit and a rule for edited replies. A second press costs one small call.
- **Replace code by placeholders before the model sees it**: models drop and renumber placeholders. Checking that the original strings are in the answer finds the same mistakes and keeps the text readable for the model.
- **lingua-go for the language**: more exact on a few words, but it brings over 100 MB of models. A wrong guess costs one small call here.
- **Detect the language first and hide the action**: short replies full of identifiers are often misjudged. A reply that comes back unchanged says that it is in the reader's language already.

## Consequences

- The daemon depends on goldmark, which the app used already, and on whatlanggo, whose last release is from 2019; it is tables of letters and trigrams, with nothing in it that ages.
- Two devices that show the same conversation with the switch on each ask for their own translation.
- A daemon from before the switch ignores that a request is automatic and asks its model for every reply.
- Stopping a translation drops its answer; the model's turn in the daemon still ends by itself.
- A reply with more than 60,000 bytes of prose is refused.
- The action is hidden on a daemon from before this change.

## Verification

`packages/daemon/metadata` tests the split into blocks, that they join to the same reply, what the model gets, the second question after a changed file name and giving up, and `TestWrittenIn` what counts as the reader's language. `TestMetadataGenerationDaemonFlows` covers the request, `TestTranslateAReply`, `TestRepliesTranslatedAsTheyArrive` and `TestStoppedAndFailedTranslationsLeaveTheOriginal` the state of the app, and `TestKajiReplyTranslation` the conversation on the desktop and on the phone.
