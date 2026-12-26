//go:build !js

package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestConversationPictures(t *testing.T) {
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	s.TimelineSignal("a").Set([]protocol.TimelineRow{
		{Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "![not mine](typed.png)", Attachments: []protocol.SessionAttachment{
			{Type: "image", Path: "shots/one.png"}, {Type: "file", Path: "notes.md"}, {Type: "uploaded_file", Path: "shots/two.png", MimeType: "image/png"},
		}}},
		{Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "![again](shots/one.png) and ![Three](https://example.com/three.png?x=1)"}},
	})
	var got []string
	for _, p := range s.conversationPictures("a") {
		got = append(got, p.Name)
	}
	if want := []string{"one.png", "two.png", "Three"}; !slices.Equal(got, want) {
		t.Errorf("pictures %q, want %q", got, want)
	}
	s.OpenConversationPicture("a", LinkedPicture("https://example.com/three.png?x=1", "Three", "", ""))
	if show := s.PictureShow.GetUntracked(); show == nil || show.At != 2 || len(show.Pictures) != 3 {
		t.Errorf("opened %+v", show)
	}
	s.OpenConversationPicture("a", Picture{Name: "elsewhere.png", Path: "elsewhere.png"})
	if show := s.PictureShow.GetUntracked(); show.At != 0 || len(show.Pictures) != 1 {
		t.Errorf("a picture of no message opened %+v", show)
	}
}

func TestLinkedPicture(t *testing.T) {
	for _, tc := range []struct {
		src, alt, doc string
		want          Picture
	}{
		{"b.png", "", "docs/a.md", Picture{Name: "b.png", Path: "docs/b.png", Cwd: "/w"}},
		{"b.png", "Plan", "", Picture{Name: "Plan", Path: "b.png", Cwd: "/w"}},
		{"/w/x/b.png", "", "", Picture{Name: "b.png", Path: "x/b.png", Cwd: "/w"}},
		{"https://example.com/p/b.png?w=2", "", "docs/a.md", Picture{Name: "b.png", URL: "https://example.com/p/b.png?w=2", Cwd: "/w"}},
	} {
		if got := LinkedPicture(tc.src, tc.alt, tc.doc, "/w"); got.Name != tc.want.Name || got.Path != tc.want.Path || got.URL != tc.want.URL || got.Cwd != tc.want.Cwd {
			t.Errorf("LinkedPicture(%q, %q, %q) = %+v, want %+v", tc.src, tc.alt, tc.doc, got, tc.want)
		}
	}
}

func TestReadPictureURL(t *testing.T) {
	if b, err := readPictureURL(t.Context(), "data:image/png;base64,aGk="); err != nil || string(b) != "hi" {
		t.Errorf("a data: URL gave %q, %v", b, err)
	}
	if _, err := readPictureURL(t.Context(), "data:image/svg+xml,<svg/>"); err == nil {
		t.Error("a data: URL that is not base64 was read")
	}
}
