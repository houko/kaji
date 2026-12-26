package phone

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Find is a bar that looks for a word in what the page shows. While it is open, back closes it and not the page. ID starts the test ids of its parts.
type Find struct {
	ID          string
	Value       func() string
	OnChange    func(string)
	Placeholder func() string
	// At is where among how many matches the page stands, and None whether there is nothing to step through.
	At         func() string
	None       func() bool
	Prev, Next func()
	Close      func()
}

func (f Find) Render(cx *core.Scope) core.Node {
	colors, field := ColorsOf(cx), &core.Ref{}
	cx.Post(field.Focus)
	InPage(cx, func() bool { return true }, f.Close)
	return core.View{TestID: f.ID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.Edges{Left: Inset, Right: 4, Top: 6, Bottom: 6}, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		ui.Input{TestID: f.ID + "-input", Ref: field, Value: f.Value, OnChange: f.OnChange, OnSubmit: func(string) { f.Next() }, PlaceholderFunc: f.Placeholder, LabelFunc: f.Placeholder, Style: Grow.Merge(core.Style{MinHeight: core.Pt(Target), FontSize: 16}).Merge(Rounded(RadiusButton))},
		core.Show{When: func() bool { return f.Value() != "" }, Then: func(*core.Scope) core.Node {
			at := Label(f.At, TypeMeta.Merge(core.Style{Padding: core.Edges{Left: 8}, FlexShrink: core.NoShrink}), colors.Muted, 1)
			at.TestID = f.ID + "-count"
			return at
		}},
		IconButton{TestID: f.ID + "-prev", Icon: lucide.ChevronUp, Label: func() string { return locales.PhThreadFindPrev(cx) }, Disabled: f.None, OnPress: f.Prev},
		IconButton{TestID: f.ID + "-next", Icon: lucide.ChevronDown, Label: func() string { return locales.PhThreadFindNext(cx) }, Disabled: f.None, OnPress: f.Next},
		IconButton{TestID: f.ID + "-close", Icon: lucide.X, Label: func() string { return locales.ActionClose(cx) }, OnPress: f.Close},
	}}
}
