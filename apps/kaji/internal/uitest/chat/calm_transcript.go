//go:build !js

package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CalmTranscript covers what a conversation shows between its replies: a sent picture as a thumbnail that opens in full, other sessions' news as one line that opens them, and a reply's actions in its menu. A phone words the same news the same way.
func CalmTranscript(t *testing.T) {
	t.Run("desktop", func(t *testing.T) {
		app, d := fixture.StartTestApp(t, 1280, 900)
		app.WaitFor("id:welcome-start-demo", 3*time.Second)
		ws := calmConversation(t, fixture.DialTestDaemon(t, d))
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("text:Check the links finished", 10*time.Second)
		app.WaitFor("text:Publish the draft did not finish", 5*time.Second)
		app.Settle()
		app.Screenshot("calm-transcript/desktop")

		// A turn names its speaker and offers its actions once.
		for _, id := range []string{"reply-speaker", "reply-actions"} {
			if got, want := len(app.Query("id:"+id)), len(app.Query("id:assistant-message")); got != want {
				t.Errorf("%d of %s for %d turns of one reply", got, id, want)
			}
		}
		app.RightClick("id:assistant-message >> nth=0")
		app.WaitFor("id:reply-menu-fork", 3*time.Second)
		app.Press("id:reply-menu-rule")
		app.WaitFor("id:rule-dialog", 3*time.Second)
		app.Key("escape")
		app.WaitForGone("id:rule-dialog", 3*time.Second)

		app.Press("id:sent-picture")
		app.WaitFor("id:attachment-lightbox-dialog >> text:chart.png", 3*time.Second)
		app.Key("escape")
		app.WaitForGone("id:attachment-lightbox-dialog", 3*time.Second)

		app.Press("label:Show message >> nth=0")
		app.WaitFor("text:/session-response/ >> nth=0", 3*time.Second)
		app.Press("label:/^Check the links finished/")
		app.WaitFor("id:pane-session-split", 5*time.Second)
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, _ := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		ws := calmConversation(t, cl)
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("text:Check the links finished", 10*time.Second)
		app.WaitFor("text:/Publish the draft did not finish/", 5*time.Second)
		app.Settle()
		app.Screenshot("calm-transcript/phone")
	})
}

// calmConversation makes a conversation that got a picture and heard from two sessions it started, one that finished and one that was stopped. It returns its workspace.
func calmConversation(t *testing.T, cl *client.Client) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "calm-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "harbor")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	idle := func(id string) {
		t.Helper()
		fixture.WaitSessionIdle(t, ctx, cl, id)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Release notes", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Release notes"}})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	lead := res.Session.ID
	picture := protocol.SessionAttachment{Type: "image", Name: "chart.png", MimeType: "image/png", Data: harborPicture(t)}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: lead, Text: "Draft the release notes from this", Attachments: []protocol.SessionAttachment{picture}}); err != nil {
		t.Fatal(err)
	}
	idle(lead)
	start := func(title, prompt string) string {
		t.Helper()
		a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Config: protocol.SessionConfig{Provider: "demo", Title: title}, Prompt: prompt, CallerSessionID: lead, NotifyOnFinish: true})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	idle(start("Check the links", "Check the links"))
	idle(lead)
	stopped := start("Publish the draft", "Upload it, hang forever")
	fixture.WaitSessionStatus(t, ctx, cl, stopped, protocol.SessionStatusRunning)
	if err := cl.AbortSession(ctx, stopped); err != nil {
		t.Fatal(err)
	}
	// The news names a publish, for which the demo agent asks permission. The workspace then moves to another group of the sidebar, so its row can be pressed only after that.
	if !fixture.Poll(20*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, lead).PendingPermissions) == 1 }) {
		t.Fatal("the lead session does not ask for permission")
	}
	return res.Workspace.ID
}

func harborPicture(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 360, 240))
	for y := range 240 {
		for x := range 360 {
			c := color.RGBA{0x9f, 0xc8, 0xe0, 0xff}
			if y > 150 {
				c = color.RGBA{0x2f, 0x6f, 0x92, 0xff}
			}
			if dx, dy := x-250, y-80; dx*dx+dy*dy < 900 {
				c = color.RGBA{0xf4, 0xc9, 0x5d, 0xff}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}
