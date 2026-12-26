package workspace

import (
	"cmp"
	"encoding/base64"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// IsPicture reports whether att is an image.
func IsPicture(att protocol.SessionAttachment) bool {
	return att.Type == "image" || strings.HasPrefix(strings.ToLower(att.MimeType), "image/")
}

// PictureName is what assistive technology calls a picture. A client may send one without its name, or its data alone.
func PictureName(cx *core.Scope, att protocol.SessionAttachment) string {
	if att.Name == "" && att.Path == "" {
		return locales.LightboxTitle(cx)
	}
	return cmp.Or(att.Name, filepath.Base(att.Path))
}

// HostImage is a picture an attachment carries, or keeps in the workspace.
func HostImage(cx *core.Scope, app *state.AppState, att protocol.SessionAttachment, style core.Style, fit core.ResizeMode) core.Node {
	colors := phone.ColorsOf(cx)
	cwd := ""
	if ws := core.Untracked(cx, app.SelectedWorkspace); ws != nil {
		cwd = ws.Cwd
	}
	data := pictureData(cx, app, cwd, att)
	return core.Show{When: func() bool { return len(data.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Image{SourceFunc: func() core.ImageSource { return core.ImageSource{Data: data.Get()} }, ResizeMode: fit, Style: style, LabelFunc: func() string { return PictureName(cx, att) }}
	}, Else: func(*core.Scope) core.Node {
		return core.View{Style: style.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), StyleFunc: theme.Filled(colors.Surface2), Children: []core.Node{theme.Icon(lucide.Image, 22, colors.Faint)}}
	}}
}

// pictureData is the picture att carries, or keeps in the directory cwd. It is empty until the picture is read, and stays so when that fails.
func pictureData(cx *core.Scope, app *state.AppState, cwd string, att protocol.SessionAttachment) *core.Signal[[]byte] {
	data := core.NewSignalFunc(cx, []byte(nil), nil)
	if att.Data != "" {
		if b, err := base64.StdEncoding.DecodeString(att.Data); err == nil {
			data.Set(b)
		}
	}
	if cwd != "" && att.Path != "" && len(data.GetUntracked()) == 0 {
		// A task started from Home names its files by their full path.
		reviewdata.HostImageData(cx, app, cwd, strings.TrimPrefix(att.Path, cwd), data.Set)
	}
	return data
}
