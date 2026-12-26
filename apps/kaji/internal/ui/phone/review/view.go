package review

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
)

// PhoneCounts are lines added and removed, each in its color and left out when there are none.
func PhoneCounts(cx *core.Scope, id string, style core.Style, added, removed func() int) core.Node {
	colors := phone.ColorsOf(cx)
	count := func(sign string, n func() int, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return n() > 0 }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return sign + strconv.Itoa(n()) }, style, tint, 1)
		}}
	}
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexShrink: core.NoShrink}, Children: []core.Node{
		count("+", added, colors.AddText), count("−", removed, colors.DelText),
	}}
}
