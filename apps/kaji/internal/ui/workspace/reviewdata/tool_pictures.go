package reviewdata

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// toolPictureHeight is how high a tool's picture stands in the conversation, and toolPictureWidth how wide it gets at most.
	toolPictureHeight core.Points = 96
	toolPictureWidth  core.Points = 240
	// toolPicturePixels is the longest side of what is read for it, enough for dense screens.
	toolPicturePixels = 720
)

// ToolPictures shows the pictures a tool call returned, small and in a row. Pressing one shows it large, with the other pictures of its session.
func ToolPictures(cx *core.Scope, app *state.AppState, row func() protocol.TimelineRow, style core.Style) core.Node {
	pictures := core.NewMemoFunc(cx, func() []protocol.ToolPicture {
		if d := row().Item.Detail; d != nil {
			return d.Pictures
		}
		return nil
	}, nil).Get
	return core.Show{When: func() bool { return len(pictures()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "tool-pictures", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}.Merge(style), Children: []core.Node{
			core.Each(pictures, func(p protocol.ToolPicture) string { return p.ID }, func(cx *core.Scope, item func() protocol.ToolPicture, index func() int) core.Node {
				return toolPicture(cx, app, core.Untracked(cx, item), func() state.Picture {
					if all := state.ToolPictures(row()); index() < len(all) {
						return all[index()]
					}
					return state.Picture{}
				})
			}),
		}}
	}}
}

func toolPicture(cx *core.Scope, app *state.AppState, shape protocol.ToolPicture, picture func() state.Picture) core.Node {
	colors := ui.ColorsOf(cx)
	data := core.NewSignalFunc(cx, []byte(nil), nil)
	ctx, p := cx.Context(), core.Untracked(cx, picture)
	go func() {
		// A picture that cannot be read keeps its place, and the viewer says why it shows nothing.
		if b, err := app.ReadToolPicture(ctx, p, toolPicturePixels); err == nil {
			cx.Post(func() { data.Set(b) })
		}
	}()
	size := toolPictureSize(shape)
	style := core.Style{Width: core.Pt(size.Width), Height: core.Pt(size.Height)}
	return motion.Button{
		TestID:    "tool-picture",
		LabelFunc: func() string { return picture().Name },
		OnPress:   func(core.PressEvent) { app.OpenConversationPicture(p.SessionID, core.Untracked(cx, picture)) },
		Style:     core.Style{CornerRadius: 8, Overflow: core.Hidden, FlexShrink: core.NoShrink},
		Children: []core.Node{core.Show{When: func() bool { return len(data.Get()) > 0 }, Then: func(*core.Scope) core.Node {
			return core.Image{SourceFunc: func() core.ImageSource { return core.ImageSource{Data: data.Get()} }, ResizeMode: core.Cover, Style: style, ElementsHidden: true, OnError: func(error) { data.Set(nil) }}
		}, Else: func(*core.Scope) core.Node {
			return core.View{Style: style.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), StyleFunc: theme.Filled(colors.Inset), Children: []core.Node{theme.Icon(lucide.Image, 20, colors.Faint)}}
		}}},
	}
}

// toolPictureSize is the room of a picture in the conversation, in its own proportions unless it is much wider or narrower than a screen.
func toolPictureSize(p protocol.ToolPicture) core.Size {
	size := core.Size{Width: toolPictureHeight * 4 / 3, Height: toolPictureHeight}
	if p.Width > 0 && p.Height > 0 {
		size.Width = min(max(toolPictureHeight*core.Points(p.Width)/core.Points(p.Height), toolPictureHeight/2), toolPictureWidth)
	}
	return size
}
