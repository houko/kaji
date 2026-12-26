//go:build !js

package server_test

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestToolPictureDownload downloads a picture that a tool returned, whole and as a thumbnail, and only from the session that has it.
func TestToolPictureDownload(t *testing.T) {
	cl, ctx := startOpsDaemon(t)
	session, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: session.ID, Text: "Take screenshots of the page"}); err != nil {
		t.Fatal(err)
	}
	var shots []protocol.ToolPicture
	for deadline := time.Now().Add(20 * time.Second); len(shots) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no row of the conversation has pictures")
		}
		tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: session.ID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range tl.Rows {
			if d := r.Item.Detail; d != nil && len(d.Pictures) > 0 {
				shots = d.Pictures
			}
		}
	}
	for maxSide, want := range map[int]image.Point{0: {X: 1280, Y: 800}, 320: {X: 320, Y: 200}} {
		b, err := cl.DownloadToolPicture(ctx, session.ID, shots[0].ID, maxSide)
		if err != nil {
			t.Fatal(err)
		}
		if c, _, err := image.DecodeConfig(bytes.NewReader(b)); err != nil || c.Width != want.X || c.Height != want.Y {
			t.Errorf("at most %d wide it is %dx%d (%v), want %v", maxSide, c.Width, c.Height, err, want)
		}
	}
	for _, from := range [][2]string{{"another", shots[0].ID}, {session.ID, "../kaji.db"}} {
		if _, err := cl.DownloadToolPicture(ctx, from[0], from[1], 0); err == nil {
			t.Errorf("read %q of session %q", from[1], from[0])
		}
	}
}
