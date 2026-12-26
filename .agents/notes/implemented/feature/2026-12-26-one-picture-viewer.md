# Agent Note: One picture viewer

Status: implemented

## Problem

A picture of a message opened in a dialog 320 points high, one in a reply or a document not at all, and a picture file filled its pane without a way to look closer. On a phone a picture had a page of its own that only zoomed. None of them led to the next picture, and none could be copied or saved, so a screenshot that an agent took could not be read or passed on.

## Decision

- `internal/ui/pictures` has the one viewer. It covers the app and shows the pictures of `AppState.PictureShow`, which `OpenPictures`, `OpenPictureAmong`, `OpenConversationPicture` and `OpenFolderPicture` set.
- What stands around a picture is its series: the pictures of messages and replies of a session in the order of its timeline, those of a document, or those of a file's folder. A picture that is none of them opens alone.
- With a pointer a picture is on NSGo's `base/camera`: the wheel, a pinch and a double click zoom, a drag moves, and the arrow keys change it. With fingers the pictures are pages of a paging scroll view, each in a zooming scroll view, so the platform decides between moving a zoomed picture and going to the next one.
- A phone saves into its photos and can share. A computer saves where the user chooses. Where the photo library is refused, the picture is saved as a file.
- The editor shows a picture file on the same stage, with a button that opens the viewer.
- The dialog for attachments stays for files that are no picture.

## Alternatives considered

- The camera on phones too: it takes every drag, so a swipe could not change the picture.
- Opening a picture in the editor's pane: a phone has no pane, and a picture on the web is no file of the workspace.

## Consequences

- The app now names a purpose for adding to the photo library. It cannot read the library.
- A picture on the web is read again by the app when it opens large, from the address the reply already showed it from.
- Another source of pictures in a chat adds its own to `conversationPictures`.

## Verification

- `TestViewerOnTheDesktop`, `TestViewerOnAPhone`, `TestViewerNamesItsPicture` and `TestFileName` in `internal/ui/pictures`, `TestConversationPictures`, `TestLinkedPicture` and `TestReadPictureURL` in `internal/state`, `TestImagesFindsEveryPicture` in `internal/chatview`.
- The scenarios `TestKajiCalmTranscript`, `TestKajiPictureMarkup` and `TestKajiPictureViewer`.
