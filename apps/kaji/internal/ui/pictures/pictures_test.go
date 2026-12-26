//go:build !js

package pictures

import (
	"bytes"
	"image"
	"image/png"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func startViewer(t *testing.T, env core.Environment) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Viewer(cx, st)
	}, nsgotest.Environment(env))
	return app, st
}

func TestViewerOnTheDesktop(t *testing.T) {
	app, st := startViewer(t, core.Environment{Idiom: core.IdiomDesktop, Locale: "en"})
	st.OpenPictures([]state.Picture{{Name: "one.png", Data: pngOf(t, 4000, 3000)}, {Name: "two.png", Data: pngOf(t, 40, 30)}, {Name: "gone.png"}}, 0)
	app.Settle()
	app.Find("id:picture-viewer >> text:1 / 3")
	fitted := app.Find("id:picture-scale").Text
	if fitted == "100%" {
		t.Errorf("a picture larger than the window shows at %s", fitted)
	}
	app.Press("id:picture-zoom-in")
	if got := app.Find("id:picture-scale").Text; got == fitted {
		t.Errorf("the zoom stays at %s", got)
	}
	app.Press("id:picture-fit")
	if got := app.Find("id:picture-scale").Text; got != fitted {
		t.Errorf("fitted at %s, before %s", got, fitted)
	}
	if !app.Find("id:picture-previous").Props.Disabled {
		t.Error("there is a picture before the first")
	}
	app.Key("right")
	app.Find("id:picture-viewer >> text:two.png")
	if got := app.Find("id:picture-scale").Text; got != "100%" {
		t.Errorf("a small picture shows at %s", got)
	}
	app.Press("id:picture-copy")
	if len(app.ClipboardImage) == 0 {
		t.Error("nothing was copied")
	}
	app.Press("id:picture-next")
	app.WaitFor("id:picture-unreadable", 5*time.Second)
	if !app.Find("id:picture-next").Props.Disabled || !app.Find("id:picture-save").Props.Disabled {
		t.Error("the last picture has a next one, or one that cannot be read can be saved")
	}
	app.Key("escape")
	app.Settle()
	if st.PictureShow.GetUntracked() != nil {
		t.Error("Escape leaves the viewer open")
	}
}

func TestViewerOnAPhone(t *testing.T) {
	app, st := startViewer(t, core.Environment{Idiom: core.IdiomPhone, Locale: "en"})
	st.OpenPictures([]state.Picture{{Name: "one.png", Data: pngOf(t, 1200, 2600)}, {Name: "two.png", Data: pngOf(t, 2600, 1200)}}, 1)
	app.Settle()
	app.Find("id:picture-viewer >> text:two.png")
	page := app.Find("id:picture-pages").Frame.Size.Width
	app.Scroll("id:picture-pages", -page)
	app.Settle()
	app.Find("id:picture-viewer >> text:one.png")
	zoom := app.Find("id:picture-zoom >> nth=0")
	fitted := zoom.Scroll.MinZoomScale
	if fitted >= 1 || zoom.ZoomScale != fitted {
		t.Errorf("a large picture starts at %v, its least zoom %v", zoom.ZoomScale, fitted)
	}
	app.PinchZoom("id:picture-zoom >> nth=0", 2)
	if got := app.Find("id:picture-zoom >> nth=0").ZoomScale; got <= fitted {
		t.Errorf("a pinch leaves the zoom at %v", got)
	}
	app.Press("id:picture-close")
	app.Settle()
	if st.PictureShow.GetUntracked() != nil {
		t.Error("the viewer stays open")
	}
}

// TestViewerNamesItsPicture opens pictures that came with and without a name, as every client may send them.
func TestViewerNamesItsPicture(t *testing.T) {
	app, st := startViewer(t, core.Environment{Idiom: core.IdiomDesktop, Locale: "en"})
	data := pngOf(t, 2, 2)
	for _, tc := range []struct{ name, path, want string }{
		{"chart.png", "uploads/1.png", "chart.png"},
		{"", "uploads/1.png", "1.png"},
		{"", filepath.Join("uploads", "2.png"), "2.png"},
		{"", "", "Attachment Preview"},
	} {
		p := state.AttachedPicture(protocol.SessionAttachment{Type: "image", Name: tc.name, Path: tc.path, MimeType: "image/png"}, "")
		p.Data = data
		st.OpenPictures([]state.Picture{p}, 0)
		app.Settle()
		if len(app.Query("id:picture-viewer >> role:image \""+tc.want+"\"")) != 1 {
			t.Errorf("no picture called %q for the name %q at %q", tc.want, tc.name, tc.path)
		}
		st.PictureShow.Set(nil)
		app.Settle()
	}
}

func TestFileName(t *testing.T) {
	for _, tc := range []struct {
		p    state.Picture
		want string
	}{
		{state.Picture{Name: "The chart", Path: "docs/chart.png"}, "chart.png"},
		{state.Picture{Name: "The chart", URL: "https://example.com/a/plot.webp?size=2"}, "plot.webp"},
		{state.Picture{Name: "The chart", URL: "data:image/png;base64,AA=="}, "The chart.png"},
		{state.Picture{URL: "https://example.com"}, "picture.png"},
	} {
		if got := fileName(tc.p, "image/png"); got != tc.want {
			t.Errorf("fileName(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}
