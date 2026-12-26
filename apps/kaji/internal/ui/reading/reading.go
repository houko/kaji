// Package reading gives the views of Markdown what every one of them needs: colored code with a button to copy it, formulas, diagrams in the colors of the app, and tables that can be copied.
package reading

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-rich/diagram"
	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
)

const (
	codeGroup  = "reading-code"
	tableGroup = "reading-table"
	buttonSize = core.Points(24)
	// touchSize is the size of a button for fingers in a line of its own.
	touchSize = core.Points(36)
	// tableWidth is the widest a table grows alone in the viewer.
	tableWidth = core.Points(1600)
	// copiedFor is how long a copy button shows its check.
	copiedFor = 1600 * time.Millisecond
)

// Text is v with what every view of Markdown has. What v sets itself stays.
func Text(cx *core.Scope, app *state.AppState, v ui.TextView) ui.TextView {
	colors := ui.ColorsOf(cx)
	if v.Highlighter == nil {
		v.Highlighter = highlight.New(cx)
	}
	v.Plugins = append(Plugins(cx, app), v.Plugins...)
	// A view with buttons of its own on code places them itself.
	placed := v.CodeBlockActions != nil
	if !placed {
		v.CodeBlockActions = []textview.CodeAction{{ID: textview.CopyAction, Label: locales.ActionCopy(cx)}}
		v.RenderCodeBlockAction = func(_ *core.Scope, a textview.CodeBlockAction) core.Node {
			return theme.IconOf(copyIcon(a.Done), 14, colors.Muted)
		}
	}
	// Where no pointer can rest, a table has one button, over it rather than on its first row; the viewer has the others.
	touch := ui.Touch(cx)
	if v.RenderTableActions == nil {
		v.RenderTableActions = func(cx *core.Scope, table textview.Table) core.Node {
			open := button(cx, "table-expand", lucide.Maximize2, locales.PictureExpand, func() { openTable(cx, app, v, table) })
			if touch {
				return open
			}
			return core.Group{open, copyButton(cx, "table-copy", func() { CopyTable(cx, table) })}
		}
	}
	// A button over text shows while the pointer or the keyboard is in its block.
	overlay := func(group string) core.Style {
		s := core.Style{Position: core.Absolute, Top: core.Pt(4), Right: core.Pt(4), Padding: core.All(core.Zero), Direction: core.Row, Gap: 4, ZIndex: 1}
		if !touch {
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
			if !placed {
				s = overlay(codeGroup)
			}
		case textview.PartCodeBlockAction:
			if placed {
				break
			}
			s = core.Style{Width: core.Pt(buttonSize), Height: core.Pt(buttonSize), Padding: core.All(core.Zero), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
		case textview.PartTable:
			s = core.Style{Group: tableGroup}
		case textview.PartTableActions:
			s = core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(core.Zero)}
			if !touch {
				s = overlay(tableGroup)
			}
		}
		if own != nil {
			s = s.Merge(own(p))
		}
		return s
	}
	return v
}

// Plugins draw formulas and, in the colors of the app, Mermaid diagrams, which open large.
func Plugins(cx *core.Scope, app *state.AppState) []textview.Plugin {
	colors := ui.ColorsOf(cx)
	return []textview.Plugin{formula.Plugin(), {CodeLanguage: "mermaid", RenderCode: func(cx *core.Scope, code textview.CodeBlock) core.Node {
		draw := func(cx *core.Scope) core.Node { return Diagram(ui.ColorsOf(cx), code.Code) }
		return base.Button{
			TestID: "diagram-expand", LabelFunc: func() string { return locales.PictureExpand(cx) }, Style: core.Style{CornerRadius: ui.RadiusControl},
			OnPress: func(core.PressEvent) {
				app.OpenPictures([]state.Picture{{Name: locales.PictureDiagram(cx), Draw: draw, Copy: func(cx *core.Scope) { cx.SetClipboard(code.Code) }}}, 0)
			},
			Children: []core.Node{Diagram(colors, code.Code)},
		}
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

// openTable shows table alone in the viewer, as wide as its cells want to be, in the look of the view v it is in.
func openTable(cx *core.Scope, app *state.AppState, v ui.TextView, table textview.Table) {
	doc := textview.Document{Blocks: []textview.Block{table}}
	app.OpenPictures([]state.Picture{{
		Name: locales.PictureTable(cx),
		Draw: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{MaxWidth: core.Pt(tableWidth)}, Children: []core.Node{ui.TextView{
				Document: doc, Plugins: []textview.Plugin{formula.Plugin()}, OnLinkPress: v.OnLinkPress,
				StyleOf: func(p textview.Part) core.Style {
					if p == textview.PartCode {
						return core.Style{FontFamily: app.CodeFamily()}
					}
					return core.Style{}
				},
			}}}
		},
		Copy: func(cx *core.Scope) { CopyTable(cx, table) },
	}}, 0)
}

// button is one of the small buttons that lie over a block.
func button(cx *core.Scope, id string, icon func() *core.SVG, label func(*core.Scope) string, press func()) core.Node {
	colors := ui.ColorsOf(cx)
	b := motion.IconButton{
		TestID: id, Icon: icon, Size: buttonSize, IconSize: 14, Tint: colors.Muted, LabelFunc: func() string { return label(cx) }, OnPress: press,
	}
	if ui.Touch(cx) {
		b.Size, b.IconSize = touchSize, 16
	} else {
		c := colors.Now()
		b.Style = core.Style{BorderWidth: 1, CornerRadius: ui.RadiusSmall, Background: c.Raised, BorderColor: c.Border}
	}
	return b
}

// copyButton is a button that shows a check for a moment after copy ran.
func copyButton(cx *core.Scope, id string, copy func()) core.Node {
	done := core.NewSignal(cx, false)
	var stop func() bool
	return button(cx, id, copyIcon(done.Get), locales.ActionCopy, func() {
		copy()
		if stop != nil {
			stop()
		}
		done.Set(true)
		stop = cx.AfterFunc(copiedFor, func() { done.Set(false) })
	})
}

func copyIcon(done func() bool) func() *core.SVG {
	return func() *core.SVG {
		if done() {
			return lucide.Check()
		}
		return lucide.Copy()
	}
}

// CopyTable puts table on the clipboard as HTML, which a spreadsheet and a document take as a table, and as text with tabs, or as the text alone where the platform takes only that.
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

// Document is v as the view of a Markdown file: Text, with the front matter the file opens with as a short table.
func Document(cx *core.Scope, app *state.AppState, v ui.TextView) ui.TextView {
	v.Options.Frontmatter = true
	custom := v.RenderCustom
	v.RenderCustom = func(cx *core.Scope, node textview.Custom) core.Node {
		if node.Name == "frontmatter" {
			return properties(cx, app, node.Text)
		}
		if custom != nil {
			return custom(cx, node)
		}
		return nil
	}
	return Text(cx, app, v)
}

// properties shows front matter: a name and its value on each line, or the YAML as it is written when it cannot be read.
func properties(cx *core.Scope, app *state.AppState, yaml string) core.Node {
	colors := ui.ColorsOf(cx)
	fields, ok := frontmatter.Ordered([]byte(yaml))
	text := func(s string, style core.Style, color func() core.Color) core.Node {
		return core.Text{Content: s, Selectable: core.SelectableOn, Style: core.Style{FontSize: 12.5, LineHeight: 19}.Merge(style), StyleFunc: theme.Colored(color)}
	}
	var rows []core.Node
	if !ok {
		rows = []core.Node{text(strings.TrimSpace(yaml), core.Style{FontFamily: app.CodeFamily()}, colors.Text)}
	}
	for _, f := range fields {
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: []core.Node{
			text(f.Name, core.Style{Width: core.Pct(28), MaxWidth: core.Pt(160), FlexShrink: core.NoShrink}, colors.Muted),
			text(f.Value, core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, colors.Text),
		}})
	}
	return core.View{
		TestID:    "document-properties",
		Style:     core.Style{Gap: 5, Padding: core.Symmetric(10, 12), BorderWidth: 1, CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
		Children:  rows,
	}
}
