package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// officeLook is the desk's: compact controls side by side on the office's panel.
func officeLook(row core.Style, inset func() core.Color, small func(string, func() *core.SVG, func() string, func()) core.Node) companydata.MissionLook {
	return companydata.MissionLook{
		Small: small, Act: small, Danger: small,
		Line: func(children ...core.Node) core.Node { return core.View{Style: row, Children: children} },
		Block: func(id string, children []core.Node) core.Node {
			return core.View{TestID: id, Style: core.Style{Gap: 5, Padding: core.All(10), CornerRadius: 10}, StyleFunc: theme.Filled(inset), Children: children}
		},
		Say: func(text func() string, size core.Points, weight core.FontWeight, tint func() core.Color) core.Node {
			return theme.Textf(text, size, weight, tint)
		},
		Prose: func(t core.Text) core.Node { return t },
		Field: func(in motion.Input) core.Node { return in },
		Run:   func(a motion.Action) core.Node { return a },
		Quote: func(children ...core.Node) core.Node {
			return core.View{Style: core.Style{Gap: 8, Padding: core.All(12), CornerRadius: 10}, StyleFunc: theme.Filled(inset), Children: children}
		},
		Rows: func(nodes ...core.Node) []core.Node { return nodes },
		Bad:  func() core.Color { return core.RGB(0xff918a) },
		Good: func() core.Color { return core.RGB(0x70dbb7) },
	}
}
