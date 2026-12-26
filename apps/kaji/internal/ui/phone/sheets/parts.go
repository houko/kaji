package sheets

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sheetPart is a padded part of a sheet between rows that run to its edges, with room above and below its fields.
func sheetPart(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Gap: 10, Padding: core.Symmetric(6, phone.Inset)}, Children: children}
}

// sheetEnd holds the action a sheet ends with.
func sheetEnd(children ...core.Node) core.Node {
	return core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 10, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: children}
}

// sheetError says why the action of a sheet failed, once it did.
func sheetError(cx *core.Scope, text func() string) core.Node {
	return core.Show{When: func() bool { return text() != "" }, Then: func(cx *core.Scope) core.Node {
		return sheetPart(phone.Label(text, phone.TypeBody, phone.ColorsOf(cx).Danger, 0))
	}}
}

// sheetPick is ui.Select on a phone: a row with the current choice, which opens a sheet of all of them. The choices keep the test IDs they have in a Select.
type sheetPick struct {
	TestID   string
	Icon     phone.Icon
	Leading  core.Node
	Text     func() string
	Options  func() []ui.Option[string]
	Value    func() string
	OnChange func(string)
	Disabled func() bool
}

func (p sheetPick) Edge() core.Points {
	return phone.ActionRow{Icon: p.Icon, Leading: p.Leading}.Edge()
}

func (p sheetPick) Render(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	return core.Group{
		phone.ActionRow{TestID: p.TestID, Icon: p.Icon, Leading: p.Leading, Text: p.Text, Push: true, Disabled: p.Disabled, OnPress: func() { open.Set(true) }, Value: func() string {
			for _, o := range p.Options() {
				if o.Value == p.Value() {
					return optionText(o)
				}
			}
			return ""
		}},
		phone.Sheet{TestID: p.TestID + "-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: p.Text, Children: []core.Node{
			core.Each(p.Options, func(o ui.Option[string]) string { return o.Value }, func(cx *core.Scope, o func() ui.Option[string], i func() int) core.Node {
				opt := core.Untracked(cx, o)
				id := opt.TestID
				if id == "" {
					id = p.TestID + "-" + strconv.Itoa(core.Untracked(cx, i))
				}
				row := phone.ActionRow{TestID: id, Leading: opt.Leading, Text: func() string { return optionText(o()) }, Checked: func() bool { return p.Value() == opt.Value }, OnPress: func() {
					cx.PlayHaptic(core.HapticSelection)
					p.OnChange(opt.Value)
					open.Set(false)
				}}
				return core.Group{row, phone.Hairline(cx, row.Edge())}
			}),
		}},
	}
}

func optionText(o ui.Option[string]) string {
	if o.LabelFunc != nil {
		return o.LabelFunc()
	}
	return o.Label
}

// rowWords are the lines of a row of two: what it is, and quieter where or what for. The second line goes when there is nothing to say.
func rowWords(cx *core.Scope, text, detail func() string, detailStyle core.Style) core.Node {
	colors := phone.ColorsOf(cx)
	words := []core.Node{phone.Label(text, phone.TypeLabel, colors.Text, 1)}
	if detail != nil {
		words = append(words, core.Show{When: func() bool { return detail() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(detail, detailStyle, colors.Muted, 2) }})
	}
	return core.View{Style: phone.Grow.Merge(core.Style{Gap: 1}), Children: words}
}

// rowLabel is what assistive technology reads for a row of two lines, which is both.
func rowLabel(text, detail func() string) func() string {
	if detail == nil {
		return text
	}
	return func() string { return phone.Spoken(text(), detail()) }
}

// rowMark is the mark a row of two lines starts with, as wide as an ActionRow's icon.
func rowMark(mark core.Node) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(21), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{mark}}
}

// checkRow is a row of two lines that goes into or out of a choice of several. The place of its check mark stays when it is out, so that the text of all rows ends at the same edge.
func checkRow(cx *core.Scope, id string, mark core.Node, text, detail func() string, detailStyle core.Style, on func() bool, change func(bool)) core.Node {
	// The indicator comes first in a checkbox, and the reversed row puts it at the end.
	kids := []core.Node{rowWords(cx, text, detail, detailStyle)}
	if mark != nil {
		kids = append(kids, rowMark(mark))
	}
	return base.Checkbox{TestID: id, Checked: on, LabelFunc: rowLabel(text, detail), OnChange: change,
		Style: core.Style{Direction: core.RowReverse, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(52), Padding: core.Symmetric(6, phone.Inset)}, StyleFunc: phone.Pressed(cx),
		IndicatorStyle: core.Style{Width: core.Pt(20), Height: core.Pt(20), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
		Indicator:      core.Show{When: on, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 20, phone.ColorsOf(cx).AccentText) }},
		Children:       kids}
}

// choiceRow is a row of two lines that is taken by a press, with a check mark while it is the current one.
func choiceRow(cx *core.Scope, id string, mark core.Node, text, detail func() string, detailStyle core.Style, on func() bool, press func()) base.Button {
	kids := []core.Node{}
	if mark != nil {
		kids = append(kids, rowMark(mark))
	}
	kids = append(kids, rowWords(cx, text, detail, detailStyle))
	if on != nil {
		kids = append(kids, core.Show{When: on, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 20, phone.ColorsOf(cx).AccentText) }})
	}
	return base.Button{TestID: id, LabelFunc: rowLabel(text, detail), Selected: on, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(52), Padding: core.Symmetric(6, phone.Inset)}, StyleFunc: phone.Pressed(cx), Children: kids}
}

// sheetPath is shellkit.PathField on a phone: a folder of the connected computer, with the folders it could be under it.
type sheetPath struct {
	App    *state.AppState
	TestID string
	Label  func() string
	Value  *core.Signal[string]
}

func (p sheetPath) Render(cx *core.Scope) core.Node {
	hits, pick := shellkit.PathHits(cx, p.App, p.Value)
	return core.Group{
		sheetPart(phone.Field{TestID: p.TestID, Exact: true, Value: p.Value.Get, OnChange: p.Value.Set, Placeholder: p.Label}),
		core.Show{When: func() bool { return len(hits()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: p.TestID + "-suggestions", Children: []core.Node{
				core.Each(hits, func(d protocol.DirectorySuggestion) string { return d.Path }, func(cx *core.Scope, d func() protocol.DirectorySuggestion, _ func() int) core.Node {
					hit := core.Untracked(cx, d)
					return core.Group{choiceRow(cx, p.TestID+"-hit-"+hit.Name, theme.Icon(lucide.Folder, 21, phone.ColorsOf(cx).Muted), func() string { return d().Name }, func() string { return d().Path }, phone.TypeMono, nil, func() { pick(hit.Path) }), phone.Hairline(cx, phone.LabelEdge)}
				}),
			}}
		}},
	}
}
