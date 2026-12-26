// Package reading gives the views of Markdown what every one of them needs: colored code with a button to copy it, formulas, diagrams in the colors of the app, and tables that can be copied.
package reading

import (
	"time"

	"github.com/nsgo-dev/nsgo-rich/diagram"
	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	codeGroup  = "reading-code"
	tableGroup = "reading-table"
	buttonSize = core.Points(24)
	// copiedFor is how long a copy button of a table shows its check.
	copiedFor = 1600 * time.Millisecond
)

// Text is v with what every Markdown view of the desktop has. What v sets itself stays.
func Text(cx *core.Scope, app *state.AppState, v ui.TextView) ui.TextView {
	colors := ui.ColorsOf(cx)
	if v.Highlighter == nil {
		v.Highlighter = highlight.New(cx)
	}
	v.Plugins = append(Plugins(cx), v.Plugins...)
	if v.CodeBlockActions == nil {
		v.CodeBlockActions = []textview.CodeAction{{ID: textview.CopyAction, Label: locales.ActionCopy(cx)}}
		v.RenderCodeBlockAction = func(_ *core.Scope, a textview.CodeBlockAction) core.Node {
			return theme.IconOf(copyIcon(a.Done), 14, colors.Muted)
		}
	}
	if v.RenderTableActions == nil {
		v.RenderTableActions = func(cx *core.Scope, table textview.Table) core.Node { return tableCopy(cx, table) }
	}
	// A button over text shows while the pointer or the keyboard is in its block, and always where no pointer can rest.
	overlay := func(group string) core.Style {
		s := core.Style{Position: core.Absolute, Top: core.Pt(4), Right: core.Pt(4), Padding: core.All(core.Zero), ZIndex: 1}
		if cx.Env().Pointer() != core.PointerCoarse {
			s.Opacity = core.Alpha(0)
			shown := &core.Style{Opacity: core.Alpha(1)}
			s.GroupStyle = &core.GroupStyle{Name: group, Hover: shown, FocusWithin: shown}
		}
		return s
	}
	own := v.StyleOf
	v.StyleOf = func(p textview.Part) core.Style {
		var s core.Style
		switch p {
		case textview.PartCode, textview.PartCodeBlockCode:
			s = core.Style{FontFamily: app.CodeFamily()}
		case textview.PartCodeBlock:
			s = core.Style{Group: codeGroup}
		case textview.PartCodeBlockHeader:
			s = overlay(codeGroup)
		case textview.PartCodeBlockAction:
			s = core.Style{Width: core.Pt(buttonSize), Height: core.Pt(buttonSize), Padding: core.All(core.Zero), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
		case textview.PartTable:
			s = core.Style{Group: tableGroup}
		case textview.PartTableActions:
			s = overlay(tableGroup)
		}
		if own != nil {
			s = s.Merge(own(p))
		}
		return s
	}
	return v
}

// Plugins draw formulas and, in the colors of the app, Mermaid diagrams.
func Plugins(cx *core.Scope) []textview.Plugin {
	colors := ui.ColorsOf(cx)
	return []textview.Plugin{formula.Plugin(), {CodeLanguage: "mermaid", RenderCode: func(_ *core.Scope, code textview.CodeBlock) core.Node {
		return Diagram(colors, code.Code)
	}}}
}

// Diagram is a Mermaid diagram in the colors of the app. One that cannot be drawn shows its source.
func Diagram(colors ui.Colors, source string) diagram.View {
	return diagram.View{Source: source, FontSize: 14, ErrorStyle: core.Style{FontFamily: core.FontMonospace}, ThemeFunc: func() *diagram.Theme {
		c := colors.Now()
		return &diagram.Theme{
			Background: c.Inset, Text: c.Text, Muted: c.Muted, Line: c.Muted,
			Surface: c.Surface, SurfaceAlt: c.Raised, Border: c.Border,
			Accent: c.Accent, Critical: c.Danger,
			Series: [8]core.Color{c.Accent, c.Up, c.Warn, c.Danger, c.Info, c.Muted, c.AccentFill, c.Down},
			Radius: float32(ui.RadiusControl), StrokeWidth: 1,
		}
	}}
}

func copyIcon(done func() bool) func() *core.SVG {
	return func() *core.SVG {
		if done() {
			return lucide.Check()
		}
		return lucide.Copy()
	}
}

// tableCopy copies table as cells, which a spreadsheet and a document take as a table and a plain field as text with tabs.
func tableCopy(cx *core.Scope, table textview.Table) core.Node {
	colors := ui.ColorsOf(cx)
	done := core.NewSignal(cx, false)
	var stop func() bool
	return motion.IconButton{
		TestID: "table-copy", Icon: copyIcon(done.Get), Size: buttonSize, IconSize: 14, Tint: colors.Muted,
		LabelFunc: func() string { return locales.ActionCopy(cx) },
		Style:     core.Style{BorderWidth: 1, CornerRadius: ui.RadiusSmall, Background: colors.Now().Raised, BorderColor: colors.Now().Border},
		OnPress: func() {
			CopyTable(cx, table)
			if stop != nil {
				stop()
			}
			done.Set(true)
			stop = cx.AfterFunc(copiedFor, func() { done.Set(false) })
		},
	}
}

// CopyTable puts table on the clipboard as HTML and as text with tabs, or as the text alone where the platform takes only that.
func CopyTable(cx *core.Scope, table textview.Table) {
	doc := textview.Document{Blocks: []textview.Block{table}}
	text := doc.PlainText()
	cx.WriteClipboardItems([]core.ClipboardItem{{Representations: []core.ClipboardRepresentation{
		{Type: "text/html", Data: []byte(doc.HTML())}, {Type: "text/plain", Data: []byte(text)},
	}}}, func(err error) {
		if err != nil {
			cx.SetClipboard(text)
		}
	})
}
