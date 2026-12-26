package reviewdata

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func UpperFirst(s string) string {
	if s == "" {
		return ""
	}
	if b := s[0]; b < utf8.RuneSelf {
		if b < 'a' || b > 'z' {
			return s
		}
		var out strings.Builder
		out.Grow(len(s))
		out.WriteByte(b - ('a' - 'A'))
		out.WriteString(s[1:])
		return out.String()
	}
	r, size := utf8.DecodeRuneInString(s)
	up := unicode.ToUpper(r)
	if up == r {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + utf8.UTFMax)
	out.WriteRune(up)
	out.WriteString(s[size:])
	return out.String()
}

// OpenReplyLink opens a link pressed in an assistant reply: a file in the editor, a URL where OpenWebLink says (Paseo assistant-file-links).
func OpenReplyLink(app *state.AppState, url string) {
	OpenLink(app, chatview.ClassifyLink(url, WorkspaceRoot(app)))
}

func WorkspaceRoot(app *state.AppState) string {
	if ws := app.SelectedWorkspace(); ws != nil {
		return ws.Cwd
	}
	return ""
}

func OpenLink(app *state.AppState, l chatview.Link) {
	switch l.Kind {
	case chatview.LinkExternal:
		app.OpenWebLink(l.URL)
	case chatview.LinkFile:
		app.OpenFileReference(l)
	}
}

// HostImageData reads a picture of folder cwd from the host for done, which gets nil when that fails.
func HostImageData(cx *core.Scope, app *state.AppState, cwd, rel string, done func([]byte)) {
	cl := app.Client()
	if cl == nil {
		done(nil)
		return
	}
	// The download is the image view's: unmounting it cancels the transfer and drops the result.
	parent := cx.Context()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		b, err := cl.DownloadFile(ctx, cwd, rel)
		if err != nil {
			b = nil
		}
		cx.Post(func() { done(b) })
	}()
}

// ReplyImage shows an image a reply refers to: a URL the platform loads, or a workspace file read through the daemon (Paseo assistant-image/file-acquisition.ts).
func ReplyImage(cx *core.Scope, app *state.AppState, img textview.Image) core.Node {
	root := ""
	if ws := app.SelectedWorkspace(); ws != nil {
		root = ws.Cwd
	}
	remote, rel := chatview.ImageSource(img.Src, root)
	return LinkedImage(cx, app, img, remote, rel)
}

// OpenReplyImage shows a picture of a reply large, with the other pictures of session sessionID.
func OpenReplyImage(app *state.AppState, sessionID string, img textview.Image) {
	app.OpenConversationPicture(sessionID, state.LinkedPicture(img.Src, img.Alt, "", app.PictureDirectory(sessionID)))
}

// LinkedImage shows img from the URL remote, or else from the workspace file rel. The text view around it already names it by its alternative text.
func LinkedImage(cx *core.Scope, app *state.AppState, img textview.Image, remote, rel string) core.Node {
	ws := app.SelectedWorkspace()
	style := core.Style{MaxWidth: core.Pct(100), MaxHeight: core.Pt(420), CornerRadius: 6}
	if remote != "" {
		return core.Image{Source: core.ImageSource{URI: remote}, ResizeMode: core.Contain, Style: style.Merge(core.Style{Width: core.Pct(100), Height: core.Pt(240)})}
	}
	data := core.NewSignalFunc(cx, []byte(nil), nil)
	failed := core.NewSignal(cx, false)
	if ws != nil && rel != "" {
		HostImageData(cx, app, ws.Cwd, rel, func(b []byte) {
			if len(b) == 0 {
				failed.Set(true)
				return
			}
			data.Set(b)
		})
	} else {
		failed.Set(true)
	}
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return len(data.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.Image{SourceFunc: func() core.ImageSource { return core.ImageSource{Data: data.Get()} }, ResizeMode: core.Contain, Style: style.Merge(core.Style{Width: core.Pct(100), Height: core.Pt(240)})}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Text{
				ContentFunc: func() string {
					if failed.Get() {
						return NonEmpty(img.Alt, img.Src)
					}
					return ""
				},
				Style:     core.Style{FontSize: 12},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			}
		},
	}
}
