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

// PictureViewer opens the pictures of a message, a reply and a file large, goes from one to the next, zooms and copies them.
func PictureViewer(t *testing.T) {
	t.Run("desktop", func(t *testing.T) {
		app, d := fixture.StartTestApp(t, 1280, 900)
		app.WaitFor("id:welcome-start-demo", 3*time.Second)
		ws := picturedConversation(t, fixture.DialTestDaemon(t, d))
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor(`id:assistant-message >> role:image "Before"`, 10*time.Second)
		app.Settle()
		app.Screenshot("picture-viewer/chat")

		app.Press(`id:assistant-message >> role:image "Before"`)
		app.WaitFor("id:picture-viewer >> text:2 / 3", 5*time.Second)
		app.WaitFor("id:picture-scale", 5*time.Second)
		app.Settle()
		app.Screenshot("picture-viewer/desktop")
		app.Key("right")
		app.WaitFor("id:picture-viewer >> text:After", 3*time.Second)
		app.Key("left")
		app.Key("left")
		app.WaitFor("id:picture-viewer >> text:chart.png", 3*time.Second)
		fitted := app.WaitFor("id:picture-scale", 5*time.Second).Text
		app.Press("id:picture-zoom-in")
		app.WaitUntil(3*time.Second, func() bool { return app.Find("id:picture-scale").Text != fitted })
		app.Press("id:picture-copy")
		app.WaitUntil(3*time.Second, func() bool { return !fixture.Headless() || len(app.ClipboardImage) > 0 })
		app.Key("escape")
		app.WaitForGone("id:picture-viewer", 3*time.Second)

		// A picture file stands among those of its folder.
		app.Press("id:assistant-message >> text:the file")
		app.WaitFor("id:editor-image-preview >> id:picture-scale", 5*time.Second)
		app.Settle()
		app.Screenshot("picture-viewer/file")
		app.Press("id:picture-expand")
		app.WaitFor("id:picture-viewer >> text:2 / 2", 5*time.Second)
		app.Press("id:picture-close")
		app.WaitForGone("id:picture-viewer", 3*time.Second)
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, _ := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		ws := picturedConversation(t, cl)
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor(`role:image "Before"`, 10*time.Second)
		app.Press(`role:image "Before"`)
		app.WaitFor("id:picture-viewer >> text:2 / 3", 5*time.Second)
		// The pages beside the one shown are there as well.
		app.WaitFor("id:picture-zoom >> nth=1", 5*time.Second)
		app.Settle()
		app.Screenshot("picture-viewer/phone")
		app.Scroll("id:picture-pages", app.Find("id:picture-pages").Frame.Size.Width)
		app.WaitFor("id:picture-viewer >> text:After", 3*time.Second)
		app.Press("id:picture-close")
		app.WaitForGone("id:picture-viewer", 3*time.Second)
	})
}

// picturedConversation makes a conversation whose message carries a picture and whose reply shows two files. It returns its workspace.
func picturedConversation(t *testing.T, cl *client.Client) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "pictures-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "harbor")
	if err := os.MkdirAll(filepath.Join(dir, "shots"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, sea := range map[string]color.RGBA{"after": {0x1f, 0x5f, 0x8b, 0xff}, "before": {0x3a, 0x7d, 0x5c, 0xff}} {
		if err := os.WriteFile(filepath.Join(dir, "shots", name+".png"), seaPicture(t, 1600, 1000, sea), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Harbor view", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Harbor view"}})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	sent := protocol.SessionAttachment{Type: "image", Name: "chart.png", MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(seaPicture(t, 2400, 900, color.RGBA{0x8a, 0x6d, 0x3b, 0xff}))}
	text := "The view changed, see [the file](shots/before.png)\n\n![Before](shots/before.png)\n\n![After](shots/after.png)"
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: text, Attachments: []protocol.SessionAttachment{sent}}); err != nil {
		t.Fatal(err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	return res.Workspace.ID
}

// seaPicture is a sky over a sea in the color sea, with a sun.
func seaPicture(t *testing.T, w, h int, sea color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	sunX, sunY, r := w*3/4, h/4, h/9
	for y := range h {
		for x := range w {
			c := color.RGBA{0xcf, 0xe3, uint8(0xf5 - 40*y/h), 0xff}
			if dx, dy := x-sunX, y-sunY; dx*dx+dy*dy < r*r {
				c = color.RGBA{0xf6, 0xc3, 0x4a, 0xff}
			}
			if y > h*3/5 {
				c = sea
				if (y/12+x/90)%5 == 0 {
					c.R, c.G, c.B = c.R+20, c.G+20, c.B+20
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
