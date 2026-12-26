//go:build !js && !android

package workspace

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pngData is an empty picture size pixels wide and high, as an attachment carries it.
func pngData(t *testing.T, size int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, size, size))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// A picture waiting in a composer shows as a thumbnail that opens it to draw on, any other file and a picture that cannot be read as an icon.
func TestComposerShowsPicturesAsThumbnails(t *testing.T) {
	data := pngData(t, 4)
	picture := func(name, data string) protocol.SessionAttachment {
		return protocol.SessionAttachment{Type: "image", Name: name, MimeType: "image/png", Path: ".kaji/uploads/" + name, Data: data}
	}
	harbor, tower, gone := picture("harbor.png", data), picture("tower.png", data), picture("gone.png", "")
	notes := protocol.SessionAttachment{Type: "uploaded_file", Name: "notes.txt", MimeType: "text/plain", Path: ".kaji/uploads/notes.txt"}

	var s *state.AppState
	opened := ""
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
			core.Each(s.PendingAttachments.Get, state.AttachmentKey, func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
				att := item()
				return core.View{TestID: att.Name, Children: []core.Node{workspace.ComposerAttachmentChip(cx, s, "/work", att, func() { opened = att.Name }, func() { s.RemovePendingAttachment(att) })}}
			}),
		}}
	}, nsgotest.Size(900, 100))
	app.Post(func() { s.PendingAttachments.Set([]protocol.SessionAttachment{harbor, notes, tower, gone}) })
	app.Settle()
	for name, want := range map[string]bool{"harbor.png": true, "tower.png": true, "notes.txt": false, "gone.png": false} {
		if got := app.Exists("id:" + name + " >> id:composer-thumbnail"); got != want {
			t.Errorf("%s shows a thumbnail: %v, want %v", name, got, want)
		}
	}

	app.Press("id:harbor.png >> label:Remove attachment")
	app.Settle()
	if left := s.PendingAttachments.GetUntracked(); len(left) != 3 || left[1] != tower {
		t.Fatalf("left %+v", left)
	}
	if opened != "" {
		t.Fatal("removing a picture opened it")
	}
	app.Press("id:tower.png >> id:composer-picture")
	if opened != "tower.png" {
		t.Fatalf("pressing tower.png opened %q", opened)
	}
}

// Two sessions' drafts can hold different pictures of one name, which are uploaded to one path; each composer shows its own.
func TestComposerPictureFollowsItsSession(t *testing.T) {
	shot := func(data string) []protocol.SessionAttachment {
		return []protocol.SessionAttachment{{Type: "image", Name: "error.png", MimeType: "image/png", Path: ".kaji/uploads/error.png", Data: data}}
	}
	first, second := pngData(t, 4), pngData(t, 8)
	for _, pane := range []struct {
		name  string
		build func(*core.Scope, *state.AppState) core.Node
		show  func(s *state.AppState, session string)
		atts  func(*state.AppState) *core.Signal[[]protocol.SessionAttachment]
	}{
		{"main", func(cx *core.Scope, s *state.AppState) core.Node {
			return ComposerDock(cx, s, nil, func() bool { return true }, func() bool { return true }, nil)
		}, func(s *state.AppState, session string) { s.SelectedSessionID.Set(session) }, func(s *state.AppState) *core.Signal[[]protocol.SessionAttachment] { return s.PendingAttachments }},
		{"split", sessionSplitPane, func(s *state.AppState, session string) {
			s.SplitSessionID.Set(session)
			s.SplitPane.Set(state.PaneSessionChat)
		}, func(s *state.AppState) *core.Signal[[]protocol.SessionAttachment] { return s.SplitAttachments }},
	} {
		t.Run(pane.name, func(t *testing.T) {
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				return dragdrop.Area{Children: []core.Node{pane.build(cx, s)}}
			}, nsgotest.Size(900, 600), nsgotest.Idiom(core.IdiomDesktop))
			show := func(session string) {
				app.Post(func() { pane.show(s, session) })
				app.Settle()
			}
			attach := func(data string) {
				app.Post(func() { pane.atts(s).Set(shot(data)) })
				app.Settle()
			}
			show("se-1")
			attach(first)
			show("se-2")
			attach(second)
			show("se-1")
			if shown := app.Find("id:composer-thumbnail").Image.Source.Data; base64.StdEncoding.EncodeToString(shown) != first {
				t.Fatal("the first session's composer shows the picture of the second")
			}
		})
	}
}
