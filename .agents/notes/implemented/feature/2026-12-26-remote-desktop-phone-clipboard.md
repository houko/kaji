# Agent Note: Copying between a phone and the computer it controls

Status: implemented

## Problem

On a computer the remote desktop keeps both clipboards in step. On an iPhone it left them apart: the phone's clipboard is shared with the user's other Apple devices, and a copy at the other computer must not replace it. So nothing could be carried over, not even a link.

## Decision

- What is copied at the computer waits. For eight seconds the view offers it over the top of the picture; after that it stays in the menu at the top right. A tap puts it on the phone's clipboard.
- "Send this clipboard to …" in the same menu puts the phone's text, or its picture, on the computer's clipboard. The phone's clipboard is read only then, so the system's paste notice comes when the user asked for it.
- What the computer's clipboard held before the session is in the menu, but not offered.
- Text and pictures only. Copied files stay behind: each copy would download them, also over a mobile connection.
- nsgo-remote's `OnClipboard` and `Session.SendClipboard` carry it.

## Alternatives considered

- Keeping them in step as on a computer: it replaces what the user copied on the phone, and on their Mac through the shared clipboard, without a word.
- Typing the phone's text at the computer instead: slow for a long one, and editors indent it anew.
- Pressing the paste shortcut at the computer after sending: the wrong window may have the focus, and the keys can arrive before the content.

## Consequences

- Android and the web show single pictures and have no session that carries a clipboard, so the menu has no such items there.

## Verification

- `TestRemoteDesktopPhoneClipboard`: a copy at the host is offered, the phone's clipboard stays as it is until the offer is taken, and sending puts the phone's text on the host's.
