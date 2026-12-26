//go:build !js && !ios && !android

package state

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The conversation keeps only a marker of a large picture's bytes, so the picture is read from its file then.
func TestReadPictureOfAnEarlierMessage(t *testing.T) {
	_, owner := startPairingDaemon(t)
	s := newComposerTestState(mapBackend{})
	s.client, s.clientHostID = owner, "local"
	cwd := t.TempDir()
	read := func(size int, path string) (got, want []byte, err error) {
		t.Helper()
		picture := bytes.Repeat([]byte("picture "), size/8)
		if path != "" {
			if err := os.WriteFile(filepath.Join(cwd, path), picture, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		sent := protocol.SessionAttachment{Type: "image", Name: "shot.png", Path: path, MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(picture)}
		kept := protocol.BoundTimelineItem(protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Look", Attachments: []protocol.SessionAttachment{sent}})
		got, err = s.ReadPicture(t.Context(), cwd, kept.Attachments[0])
		return got, picture, err
	}

	if got, want, err := read(400<<10, "shot.png"); err != nil || !bytes.Equal(got, want) {
		t.Errorf("a large picture: read %d of %d bytes, %v", len(got), len(want), err)
	}
	if got, want, err := read(8<<10, ""); err != nil || !bytes.Equal(got, want) {
		t.Errorf("a small picture without a file: read %d of %d bytes, %v", len(got), len(want), err)
	}
	if got, _, err := read(400<<10, ""); err == nil {
		t.Errorf("a large picture without a file: read %d bytes", len(got))
	}
}
