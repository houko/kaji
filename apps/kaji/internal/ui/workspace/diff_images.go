package workspace

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

const (
	// diffImageMaxHeight keeps a tall image from filling the diff, and diffImageMinWidth leaves room for the captions over an icon.
	diffImageMaxHeight = 480
	diffImageMinWidth  = 280
	// diffImageTimeout bounds the download of both versions.
	diffImageTimeout = 30 * time.Second
)

// DiffShowsImages reports an image whose versions the daemon can send. An older one names none (tracked).
func DiffShowsImages(f protocol.CheckoutDiffFile) bool {
	return f.Binary && protocol.IsImagePath(f.Path) && (f.OldBlob != "" || f.NewBlob != "")
}

// imageVersion is one side of a changed image.
type imageVersion struct {
	data []byte
	// size is zero for a format whose size is not known before it is drawn.
	size core.Size
}

func newImageVersion(data []byte) imageVersion {
	v := imageVersion{data: data}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		v.size = core.Size{Width: core.Points(cfg.Width), Height: core.Points(cfg.Height)}
	}
	return v
}

// describe is the version's size in pixels and bytes, or nothing for a side without the file.
func (v imageVersion) describe() string {
	if v.data == nil {
		return ""
	}
	text := protocol.FormatBytes(uint64(len(v.data)))
	if v.size.Width > 0 {
		text = fmt.Sprintf("%.0f × %.0f, %s", v.size.Width, v.size.Height, text)
	}
	return text
}

// DiffImages shows what changed in an image: both versions with a divider to drag between them, or the only one that an added or deleted image has. The versions load when it is mounted, which an unfolded file is.
func DiffImages(cx *core.Scope, app *state.AppState, file func() protocol.CheckoutDiffFile, vertical bool) core.Node {
	type versions struct{ path, oldPath, oldBlob, newBlob string }
	want := core.NewMemo(cx, func() versions {
		f := file()
		return versions{f.Path, reviewdata.NonEmpty(f.OldPath, f.Path), f.OldBlob, f.NewBlob}
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		v := want.Get()
		type result struct {
			before, after imageVersion
			err           error
		}
		loaded := core.NewSignalFunc(cx, (*result)(nil), nil)
		cl, ws := app.Client(), core.Untracked(cx, app.GitWorkspace)
		if cl == nil || ws == nil {
			return nil
		}
		parent := cx.Context()
		go func() {
			ctx, cancel := context.WithTimeout(parent, diffImageTimeout)
			defer cancel()
			var r result
			load := func(path, blob string) imageVersion {
				if blob == "" || r.err != nil {
					return imageVersion{}
				}
				var data []byte
				data, r.err = cl.DownloadFileVersion(ctx, ws.Cwd, path, blob)
				return newImageVersion(data)
			}
			r.before = load(v.oldPath, v.oldBlob)
			r.after = load(v.path, v.newBlob)
			cx.Post(func() { loaded.Set(&r) })
		}()
		colors := ui.ColorsOf(cx)
		return core.View{
			TestID: "diff-images",
			Style:  core.Style{Padding: core.All(12), Gap: 8, MinHeight: core.Pt(120), JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
			Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
				r := loaded.Get()
				if r == nil {
					return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 16}}}
				}
				if r.err != nil {
					return theme.Textf(func() string { return locales.DiffImageFailed(cx, r.err.Error()) }, 12.5, ui.Regular, colors.Muted)
				}
				return core.Group{
					imageVersionsView(cx, r.before, r.after, vertical),
					core.Text{TestID: "diff-image-sizes", Content: joinVersions(r.before.describe(), r.after.describe()), Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)},
				}
			})},
		}
	})
}

func joinVersions(before, after string) string {
	if before == "" || after == "" {
		return before + after
	}
	return before + "  →  " + after
}

func imageVersionsView(cx *core.Scope, before, after imageVersion, vertical bool) core.Node {
	frame, ratio := imageFrame(before.size, after.size)
	picture := func(v imageVersion, label string) core.Image {
		return core.Image{Source: core.ImageSource{Data: v.data}, ResizeMode: core.Contain, Label: label, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}}
	}
	if before.data == nil || after.data == nil {
		one, label := after, locales.DiffImageAfter(cx)
		if one.data == nil {
			one, label = before, locales.DiffImageBefore(cx)
		}
		return core.View{TestID: "diff-image-single", Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(frame), AspectRatio: ratio}, Children: []core.Node{picture(one, label)}}
	}
	at := core.NewSignal(cx, float32(50))
	return ui.ImageCompare{
		TestID: "diff-image-compare",
		Before: picture(before, locales.DiffImageBefore(cx)), After: picture(after, locales.DiffImageAfter(cx)),
		BeforeLabel: locales.DiffImageBefore(cx), AfterLabel: locales.DiffImageAfter(cx),
		Position: at.Get, OnChange: func(v float32) { at.Set(v) },
		Vertical: vertical, AspectRatio: ratio,
		Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(frame)},
	}
}

// imageFrame is the width and the aspect ratio of a frame that holds both versions, neither larger than it is nor higher than diffImageMaxHeight.
func imageFrame(before, after core.Size) (width core.Points, ratio float32) {
	w, h := max(before.Width, after.Width), max(before.Height, after.Height)
	if w <= 0 || h <= 0 {
		w, h = diffImageMinWidth, diffImageMinWidth
	}
	ratio = float32(w / h)
	return max(min(w, diffImageMaxHeight*w/h), diffImageMinWidth), ratio
}
