//go:build !js

package chat

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// checkoutPage is a drawn page with a bar far from the button it belongs to, as a picture a user would mark up.
func checkoutPage(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1200, 700))
	fill := func(x, y, w, h int, c uint32) {
		draw.Draw(img, image.Rect(x, y, x+w, y+h), image.NewUniform(color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 255}), image.Point{}, draw.Src)
	}
	fill(0, 0, 1200, 700, 0xf4f5f7)
	fill(0, 0, 1200, 72, 0x1f2937)
	fill(40, 26, 160, 20, 0xe5e7eb)
	for i, c := range []uint32{0xbfdbfe, 0xbbf7d0, 0xfde68a} {
		x := 60 + i*370
		fill(x, 110, 340, 210, 0xffffff)
		fill(x, 110, 340, 120, c)
		fill(x+24, 250, 200, 16, 0x374151)
		fill(x+24, 280, 280, 10, 0xd1d5db)
	}
	fill(620, 368, 512, 70, 0xffffff)
	fill(644, 386, 150, 14, 0x374151)
	fill(644, 412, 240, 10, 0xd1d5db)
	fill(1010, 392, 96, 22, 0x374151)
	fill(940, 600, 200, 52, 0x2563eb)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// PictureMarkup draws on a picture waiting in the composer: a box, an arrow and a numbered note, one of them undone and redone. The marked copy takes the picture's place, the note's text joins the prompt and the original stays on the host.
func PictureMarkup(t *testing.T) {
	// Headless, a stand in draws, as not every host has a windowless canvas player. A platform draws by itself.
	app, d := fixture.StartTestApp(t, 1280, 900, nsgotest.DrawingRenderer(func(_ *core.Drawing, size core.Size, _ float64) (*image.RGBA, error) {
		return image.NewRGBA(image.Rect(0, 0, int(size.Width), int(size.Height))), nil
	}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	original := checkoutPage(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("sessions %v, %v", sessions, err)
	}
	if fixture.Headless() {
		app.Paste("id:session-composer-input", core.PasteEvent{Files: []core.PastedFile{{Name: "checkout.png", MIME: "image/png", Data: original}}})
		app.WaitFor("id:composer-picture >> text:checkout.png", 5*time.Second)
		app.Press("id:composer-picture")
	} else {
		// A test cannot paste on a platform, so the picture comes from a sent message there, whose preview offers the same.
		const path = ".kaji/uploads/checkout.png"
		if err := cl.UploadFile(ctx, sessions[0].Cwd, path, "image/png", original); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessions[0].ID, Text: "The total is far from the button",
			Attachments: []protocol.SessionAttachment{{Type: "uploaded_file", Name: "checkout.png", Path: path, MimeType: "image/png"}}}); err != nil {
			t.Fatal(err)
		}
		app.WaitFor("id:sent-picture", 10*time.Second)
		app.Press("id:sent-picture")
		app.WaitFor("id:lightbox-markup", 5*time.Second)
		app.Press("id:lightbox-markup")
	}
	app.WaitFor("id:markup-picture", 10*time.Second)
	if !app.Find("id:markup-save").Props.Disabled {
		t.Fatal("a picture without marks can be added")
	}
	size := app.Find("id:markup-picture").Frame.Size
	at := func(x, y float64) core.Point {
		return core.Point{X: size.Width * core.Points(x), Y: size.Height * core.Points(y)}
	}
	// A box around the bar and an arrow to where it belongs; a drag starts in the middle of the picture.
	app.Drag("id:markup-picture", at(.46, .15))
	app.Press("id:markup-arrow")
	app.Drag("id:markup-picture", at(-.2, .25), at(.3, .33))
	app.Press("id:markup-undo")
	app.WaitUntil(3*time.Second, func() bool { return !app.Find("id:markup-redo").Props.Disabled })
	app.Press("id:markup-redo")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:markup-redo").Props.Disabled })
	app.Press("id:markup-note")
	app.PressAt("id:markup-picture", at(.96, .5))
	app.WaitFor("id:markup-note-text", 3*time.Second)
	app.Type("id:markup-note-text", "Show the total right above the button")
	app.Settle()
	app.Screenshot("picture-markup/after")

	app.Press("id:markup-save")
	app.WaitForGone("id:markup-picture", 15*time.Second)
	app.WaitFor("id:composer-picture >> text:checkout-marked.png", 5*time.Second)
	if n := len(app.Query("id:composer-picture")); n != 1 {
		t.Fatalf("%d pictures wait in the composer, want the marked copy alone", n)
	}
	if got, want := app.Find("id:session-composer-input").Text, "checkout-marked.png:\n1. Show the total right above the button"; got != want {
		t.Fatalf("composer = %q, want %q", got, want)
	}
	app.Settle()
	app.Screenshot("picture-markup/after-composer")

	var kept, marked []byte
	err = filepath.WalkDir(sessions[0].Cwd, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		switch ok, _ := filepath.Match("*-checkout-marked.png", e.Name()); {
		case e.Name() == "checkout.png":
			kept, err = os.ReadFile(path)
		case ok:
			marked, err = os.ReadFile(path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kept, original) {
		t.Fatal("marking up a picture changed the original")
	}
	img, err := png.Decode(bytes.NewReader(marked))
	if err != nil {
		t.Fatalf("the marked copy: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 1200 || b.Dy() != 700 {
		t.Fatalf("the marked copy is %v, want the picture's 1200x700", b)
	}
	if fixture.Headless() {
		return
	}
	red := 0
	for y := range 700 {
		for x := range 1200 {
			if r, g, b, _ := img.At(x, y).RGBA(); r > 0xe000 && g < 0x6000 && b < 0x5000 {
				red++
			}
		}
	}
	if red < 2000 {
		t.Fatalf("the marked copy has %d red pixels, so the marks are missing", red)
	}
}
