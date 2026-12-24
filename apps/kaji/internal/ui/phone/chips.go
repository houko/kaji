package phone

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Chip is a filter over a list: its name and how many rows it leaves, 0 for a filter that does not count.
type Chip struct {
	ID, Text string
	Count    int
	// Waits sets the count in the waiting color.
	Waits bool
}

// Chips is a line of filters that scrolls sideways. The chosen one filters the list under it in place.
func Chips(cx *core.Scope, id string, chips func() []Chip, current func() string, set func(string)) core.Node {
	colors := ColorsOf(cx)
	return core.Scroll{Behavior: Typing, TestID: id, Horizontal: true, HideIndicator: true, Style: core.Style{Height: core.Pt(Target), FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Role: core.RoleTabList, Style: core.Style{Direction: core.Row, Gap: 2, Padding: core.Symmetric(0, 10)}, Children: []core.Node{
			core.Each(chips, func(c Chip) string { return c.ID }, func(cx *core.Scope, item func() Chip, _ func() int) core.Node {
				on := func() bool { return current() == item().ID }
				count := func() string {
					if n := item().Count; n > 0 {
						return strconv.Itoa(n)
					}
					return ""
				}
				name := Label(func() string { return item().Text }, TypeBody, nil, 1)
				name.StyleFunc = func() core.Style {
					if on() {
						return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
					}
					return core.Style{Color: colors.Muted(), FontWeight: ui.Medium}
				}
				number := Label(count, TypeBody.Merge(core.Style{FontVariant: core.FontTabularNums}), nil, 1)
				number.StyleFunc = func() core.Style {
					if item().Waits {
						return core.Style{Color: colors.Waiting(), FontWeight: ui.Bold}
					}
					return core.Style{Color: colors.Faint(), FontWeight: ui.Medium}
				}
				return base.Button{Role: core.RoleTab, TestID: id + "-" + item().ID, Selected: on, LabelFunc: func() string {
					if n := count(); n != "" {
						return item().Text + ", " + n
					}
					return item().Text
				}, OnPress: func(core.PressEvent) {
					if !core.Untracked(cx, on) {
						cx.PlayHaptic(core.HapticSelection)
						set(item().ID)
					}
				}, Style: core.Style{Height: core.Pt(Target), MinWidth: core.Pt(Target), JustifyContent: core.JustifyCenter}, StyleFunc: Pressed(cx), Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 5, Height: core.Pt(34), CornerRadius: 17, Padding: core.Symmetric(0, 10)}, StyleFunc: func() core.Style {
						if on() {
							return core.Style{Background: colors.ChipFill()}
						}
						return core.Style{}
					}, Children: []core.Node{name, core.Show{When: func() bool { return count() != "" }, Then: func(*core.Scope) core.Node { return number }}}},
				}}
			}),
		}},
	}}
}
