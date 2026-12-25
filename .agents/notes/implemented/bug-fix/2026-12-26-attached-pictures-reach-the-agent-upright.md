# Agent Note: Attached pictures reach the agent, upright and in a size it takes

Status: implemented

## Problem

The composer uploads a picture into `.kaji/uploads` of the session's working directory and names it by that relative path. Kaji Agent, the ACP agents (Gemini CLI, Qwen Code, goose and others) and Pi read the file relative to the daemon's own working directory, did not find it, and sent its name instead of the picture. ACP agents also got the link `file://.kaji/uploads/photo.jpg`, which leads nowhere. Muse got only pictures of at most 512 KB, whose bytes travel with the message. Claude got no trace of a picture that has bytes but no file, such as the screenshot of an element picked in the browser.

Pictures that did arrive were sent as they are stored. A phone writes a photo on its side and says in EXIF how to turn it. Codex, given such a photo, sends OpenAI the pixels still on their side. A photo larger than 10 MB was not sent as a picture at all, and one between 5 and 10 MB is more than Anthropic takes.

## Decision

- `openPicture` in `packages/daemon/providers/pictures.go` is the one place that reads an attached picture for a model. It looks below the session's working directory, and falls back to the bytes that travel with the message.
- A picture that is upright, at most 2000 pixels on its longer side and at most 3.75 MB (5 MB as base64) goes as it is. Any other one is turned, scaled down and written again: a JPEG as a JPEG, everything else as a PNG, or as a JPEG if the PNG is too heavy.
- The type sent is the one of the bytes, not of the file name, since models refuse a request where they differ.
- What no model reads (HEIC, SVG, a broken file) stays a file that the agent can open by its path, and the ACP link now has the whole path.
- Codex takes pictures by path, so one that had to be changed goes through a temporary file that is removed after the turn.
- Claude Code turns and scales a file by itself, so it still gets the path, and only a picture without a file goes into the message.

## Alternatives considered

- **Make the paths absolute when the message is sent**: one line, but the conversation would show and store paths of this computer, and photos would still lie on their side.
- **Turn the picture when it is uploaded**: the file in the workspace would no longer be the one the user attached, and pictures attached by path would be left out.
- **`disintegration/imaging`**: smaller, but without a release since 2019. `kovidgoyal/imaging` is its maintained successor. Its fallback to an installed ImageMagick is switched off.
- **Read EXIF and turn the pixels ourselves**: alma does that in 170 lines. A library does it too, and also converts wide-gamut colours to sRGB.

## Consequences

- The daemon gets the decoders of the library, JPEG XL among them.
- A changed picture loses its EXIF data, including the place where it was taken.
- A HEIC photo is not turned into a JPEG, because there is no pure Go decoder for it here. Agents see its path only.
- An animated GIF that has to be scaled becomes its first frame.

## Verification

`TestAgentsGetAnUploadedPhotoUpright` sends a sideways 2400 by 1800 JPEG, named as the composer names it, through the request of each agent. On main Kaji Agent, ACP, Pi and Muse get no picture, and Codex gets it on its side. The installed Codex 0.180.0 and Claude Code 2.1.358 were also run through Kaji's providers against a local stand-in for their APIs: Codex sent 1824 by 1368 before and 1367 by 1823 after, and Claude Code sent the picture without a file only after the change.
