# Agent Note: Attached pictures show in the desktop composer

Status: implemented

## Problem

A picture waiting in the desktop composer, in the split or on Home was a paperclip with a name. Pasted pictures get random names, so several could not be told apart before they were sent. The phone already showed them.

## Decision

`ComposerAttachmentChip` puts a small picture where the paperclip was and keeps the name and the remove button. Pressing the chip opens the whole picture in the dialog that draws on it.

- **Where it is read**: each composer passes the directory it uploads to, because the picture of a split or of Home need not be in the workspace on screen. `pictureData` is shared with the phone.
- **One target**: the picture and its name are one button. A thumbnail that opened the picture beside a name that opened the drawing dialog would be two targets for nearly the same view.
- **Where nothing can be drawn**: the thumbnail opens the lightbox, which gets the bytes the thumbnail already read, since it would look in the workspace on screen.
- **Same name in two drafts**: uploads keep their own names, so the key of a chip also says whose draft it is in. Without that the thumbnail of the session shown before stayed.
- **Not readable**: an icon shows until the picture is read, and stays when it cannot be.

## Alternatives considered

- **Large tiles, as on the phone**: easier to recognize. They would double the height of the composer, where the draft needs the room, and one press opens the whole picture anyway.

## Consequences

- An attached picture is read from the host once more to be shown, also when it is never opened.

## Verification

`composer_picture_test.go` in `apps/kaji/internal/ui/workspace` covers the key, the directory and an unreadable picture, and the scenario `TestKajiComposerPictures` the three composers.
