//go:build !js

package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ComposerPictures covers pictures waiting in the composer: each shows as a thumbnail that opens it whole, one too large to travel with the draft is read from the workspace, and one whose file is gone shows as a paperclip like any other file.
func ComposerPictures(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sessions, err := fixture.DialTestDaemon(t, d).ListSessions(ctx, "", false)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("%d sessions, %v", len(sessions), err)
	}

	harbor, err := base64.StdEncoding.DecodeString(harborPicture(t))
	if err != nil {
		t.Fatal(err)
	}
	// Noise does not compress, so this one is over the 512 KB a draft carries itself.
	noise := image.NewRGBA(image.Rect(0, 0, 480, 480))
	for i := range noise.Pix {
		noise.Pix[i] = byte(rand.Uint32())
	}
	var sand bytes.Buffer
	if err := png.Encode(&sand, noise); err != nil {
		t.Fatal(err)
	}
	attach := func(name, mime string, data []byte) {
		t.Helper()
		app.Paste("id:session-composer-input", core.PasteEvent{Files: []core.PastedFile{{Name: name, MIME: mime, Data: data}}})
		app.WaitFor("id:session-composer >> text:"+name, 5*time.Second)
	}
	pictures := func(n int) func() bool {
		return func() bool { return len(app.Query("id:composer-attachment-picture")) == n }
	}
	attach("harbor.png", "image/png", harbor)
	attach("notes.txt", "text/plain", []byte("Low tide at noon\n"))
	attach("sand.png", "image/png", sand.Bytes())
	app.WaitUntil(5*time.Second, pictures(2))
	app.Settle()
	app.Screenshot("composer-pictures/thumbnails")

	app.Press("id:composer-attachment-picture >> nth=1")
	app.WaitFor("id:attachment-lightbox-dialog >> text:sand.png", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:attachment-lightbox-dialog", 3*time.Second)
	app.Press("id:composer-attachment-picture >> nth=0")
	app.WaitFor("id:attachment-lightbox-dialog >> text:harbor.png", 3*time.Second)
	app.Settle()
	app.Screenshot("composer-pictures/whole")
	app.Key("escape")
	app.WaitForGone("id:attachment-lightbox-dialog", 3*time.Second)

	app.Press("id:session-composer >> label:Remove attachment >> nth=0")
	app.WaitForGone("id:session-composer >> text:harbor.png", 3*time.Second)
	app.WaitUntil(3*time.Second, pictures(1))
	app.WaitFor("id:session-composer >> text:sand.png", 3*time.Second)

	// The draft comes back after its picture's file was deleted.
	if err := os.Remove(filepath.Join(sessions[0].Cwd, filepath.FromSlash(protocol.AttachmentUploadPath("sand.png")))); err != nil {
		t.Fatal(err)
	}
	fixture.NewSessionDraft(app)
	app.WaitForGone("id:session-composer >> text:sand.png", 3*time.Second)
	app.Press("id:session-tab-" + sessions[0].ID)
	app.WaitFor("id:session-composer >> text:sand.png", 5*time.Second)
	app.Settle()
	if n := len(app.Query("id:composer-attachment-picture")); n != 0 {
		t.Fatalf("%d thumbnails of a deleted picture", n)
	}
	app.Screenshot("composer-pictures/deleted")
}
