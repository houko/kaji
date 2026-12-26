# Agent Note: HEIC photos reach the model

Status: implemented

## Problem

iPhones and Macs keep photos as HEIC, a format no model takes and Go cannot decode. Dropped into the composer, such a photo went to the agent as the name of a file, and most agents answered that they cannot open it.

## Decision

The daemon has the photo written as a JPEG by the decoder of the computer it runs on, and goes on with it as with any other picture: turned upright, scaled down and sent in the way each agent takes pictures.

- macOS decodes with `/usr/bin/sips`, which every Mac has. Linux decodes with `heif-dec`, or `heif-convert` as it was called before libheif 1.19, when it is installed.
- The attached file stays as it is. The JPEG exists for the request only.
- Claude opens the files a prompt names by itself but not these, so it gets the picture and the name.
- The file is told by its first bytes, or by its name where the system does not know the type. AVIF has the same container and goes the same way.

## Alternatives considered

- **A decoder in the daemon** (`github.com/gen2brain/h265`, MIT, pure Go): works on every host, but HEVC is patented, and an application that ships a decoder may need a licence. The systems that bring one have paid for it. `github.com/gen2brain/heic` also contains a decoder under the AGPL.
- **Convert in the app before the upload**: covers a Mac in front of a Linux host, but replaces the file the user attached, and leaves out photos that already are in the project.

## Consequences

- On Windows, and on Linux without the tools of libheif, such a photo is still named as a file.
- Photos picked on a phone arrive as JPEG already, as the system's picker converts them.

## Verification

`TestHEICPhotosReachTheModel` sends a photo that is stored on its side. On macOS `sips` writes the HEIC file and reads it again; elsewhere a script stands in for `heif-dec`.
