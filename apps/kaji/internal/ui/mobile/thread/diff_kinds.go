package thread

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneDiffKinds says the same above a phone's list of the files.
func phoneDiffKinds(cx *core.Scope, files func() []protocol.CheckoutDiffFile) core.Node {
	colors := phone.ColorsOf(cx)
	return workspace.EachDiffKind(cx, files, func(kinds core.Node) core.Node {
		return core.View{TestID: "diff-kinds", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: 18, RowGap: 4, Padding: core.Symmetric(8, phone.Inset)}, Children: []core.Node{kinds}}
	}, func(cx *core.Scope, id string, name func() string, added, removed func() int) core.Node {
		return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 7, FlexShrink: core.NoShrink}, Children: []core.Node{
			phone.Label(name, phone.TypeMeta, colors.Muted, 1),
			reviewui.PhoneCounts(cx, "", phone.TypeMonoName, added, removed),
		}}
	})
}
