//go:build !js && !android

package workspace

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A picture waiting in a composer shows as a thumbnail that opens it, any other file and a picture that cannot be read as a paperclip.
func TestComposerShowsPicturesAsThumbnails(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(b.Bytes())
	picture := func(name, data string) protocol.SessionAttachment {
		return protocol.SessionAttachment{Type: "image", Name: name, MimeType: "image/png", Path: ".kaji/uploads/" + name, Data: data}
	}
	harbor, tower, gone := picture("harbor.png", data), picture("tower.png", data), picture("gone.png", "")
	notes := protocol.SessionAttachment{Type: "uploaded_file", Name: "notes.txt", MimeType: "text/plain", Path: ".kaji/uploads/notes.txt"}

	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.PendingAttachments.Set([]protocol.SessionAttachment{harbor, notes, tower, gone})
		return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
			core.Each(s.PendingAttachments.Get, state.AttachmentKey, func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
				att := item()
				return core.View{TestID: att.Name, Children: []core.Node{ComposerAttachmentChip(cx, s, "/work", att, func() { s.RemovePendingAttachment(att) })}}
			}),
		}}
	}, nsgotest.Size(900, 100))
	app.Settle()
	for name, want := range map[string]bool{"harbor.png": true, "tower.png": true, "notes.txt": false, "gone.png": false} {
		if got := app.Exists("id:" + name + " >> id:composer-attachment-picture"); got != want {
			t.Errorf("%s shows a thumbnail: %v, want %v", name, got, want)
		}
	}

	app.Press("id:harbor.png >> label:Remove attachment")
	app.Settle()
	if left := s.PendingAttachments.GetUntracked(); len(left) != 3 || left[1] != tower {
		t.Fatalf("left %+v", left)
	}
	if s.LightboxAttachment.GetUntracked() != nil {
		t.Fatal("removing a picture opened it")
	}
	app.Press("id:composer-attachment-picture")
	if open := s.LightboxAttachment.GetUntracked(); open == nil || open.Name != "tower.png" || open.Data != data {
		t.Fatalf("opened %+v", open)
	}
}
