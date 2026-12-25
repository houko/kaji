//go:build !js

package modals

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAttachmentPreviewNamesItsPicture opens pictures that came with and without a name, as every client may send them.
func TestAttachmentPreviewNamesItsPicture(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return attachmentLightboxDialog(cx, st)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
	for _, tc := range []struct{ name, path, want string }{
		{"chart.png", "uploads/1.png", "chart.png"},
		{"", "uploads/1.png", "1.png"},
		{"", filepath.Join("uploads", "2.png"), "2.png"},
		{"", "", "Attachment Preview"},
	} {
		st.LightboxAttachment.Set(&protocol.SessionAttachment{Type: "image", Name: tc.name, Path: tc.path, MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(data.Bytes())})
		app.Settle()
		if len(app.Query("id:attachment-lightbox-dialog >> role:image \""+tc.want+"\"")) != 1 {
			t.Errorf("no picture called %q for the name %q at %q", tc.want, tc.name, tc.path)
		}
		st.LightboxAttachment.Set(nil)
		app.Settle()
	}
}
