# Agent Note: A picture can be drawn on before it is sent

Status: implemented

## Problem

A screenshot often needs a pointer to the place that is wrong. The composer could only attach it as it was, so the user described the place in words or left Kaji for an image editor and attached the edited file again.

## Decision

Pressing a picture that waits in a composer opens it in a dialog with four tools: box, arrow, pen and numbered note. The picture preview of a sent message offers the same and puts the copy into the composer. `internal/markup` holds the marks, their undo steps and how they are drawn, and knows nothing about sessions or files.

- **The copy is a new file**: it uploads under a name of its own, so the original stays for messages and tasks that already name it. It takes the original's place in the composer.
- **Notes are read twice**: the picture carries the number and the prompt carries the text under the same number. The user sees the text and can edit it before sending, and a model that reads small text badly still gets the words.
- **Marks are in the picture's pixels**: a stroke is as wide as the picture's longer side needs, so the dialog and the exported file show the same thing, and resizing the window moves nothing.
- **Nothing is lost on a failure**: the dialog closes only once the copy is on the host. A failed upload leaves every mark for another try.
- **A JPEG stays a JPEG**: a photo saved as a PNG would grow many times and could pass the upload limit. Any other type becomes a PNG, which keeps the text in a screenshot sharp.

## Alternatives considered

- **Send the marks as structured data beside the original**: no agent understands such data, while each one that takes pictures reads a drawn arrow.
- **Write the note's text onto the picture**: it covers the place it speaks about, and long text does not fit.
- **Overwrite the original**: a sent message would then show marks that it did not have when the agent answered it.

## Consequences

- The dialog needs a platform that renders drawings off the screen. Elsewhere a picture's chip is not pressable, as before.
- The phone composer does not open the dialog yet. Its picture tray has its own layout, and the phone sheet is dismissed with the drag that would draw.
- Pictures over 4096 pixels on the longer side are scaled down to it when they are marked, as a rendered drawing has at most 16 Mi pixels.

## Verification

`internal/markup` tests the steps, the prompt text and the file names. `TestMarkedPictureReplacesTheOriginal` covers where the copy and the text go. `TestKajiPictureMarkup` draws with every kind of input in the running app, and checks the uploaded copy's pixels and that the original did not change.
