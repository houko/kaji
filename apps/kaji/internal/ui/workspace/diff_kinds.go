package workspace

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/protocol/diffrank"
)

// diffKindIDs tell the kinds apart in test IDs.
var diffKindIDs = map[diffrank.Kind]string{diffrank.KindCode: "code", diffrank.KindTests: "tests", diffrank.KindGenerated: "generated", diffrank.KindDocuments: "documents"}

// diffKindName names a kind of changed files.
func diffKindName(cx *core.Scope, k diffrank.Kind) string {
	switch k {
	case diffrank.KindTests:
		return locales.DiffKindTests(cx)
	case diffrank.KindGenerated:
		return locales.DiffKindGenerated(cx)
	case diffrank.KindDocuments:
		return locales.DiffKindDocuments(cx)
	}
	return locales.DiffKindCode(cx)
}

// eachDiffKind shows the lines files change of each kind with row, and nothing for a change of one kind.
func eachDiffKind(cx *core.Scope, files func() []protocol.CheckoutDiffFile, around func(core.Node) core.Node, row func(cx *core.Scope, id string, name func() string, added, removed func() int) core.Node) core.Node {
	kinds := core.NewMemoFunc(cx, func() []state.DiffKind { return state.DiffKinds(files()) }, slices.Equal[[]state.DiffKind]).Get
	return core.Show{When: func() bool { return len(kinds()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return around(core.Each(kinds, func(k state.DiffKind) string { return strconv.Itoa(int(k.Kind)) }, func(cx *core.Scope, k func() state.DiffKind, _ func() int) core.Node {
			kind := core.Untracked(cx, k).Kind
			return row(cx, "diff-kind-"+diffKindIDs[kind], func() string { return diffKindName(cx, kind) }, func() int { return k().Additions }, func() int { return k().Deletions })
		}))
	}}
}

// diffKindsBar says above the files of a change how much of it is code, tests, generated files and documents.
func diffKindsBar(cx *core.Scope, files func() []protocol.CheckoutDiffFile) core.Node {
	colors := ui.ColorsOf(cx)
	return eachDiffKind(cx, files, func(kinds core.Node) core.Node {
		return core.View{
			TestID: "diff-kinds",
			Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 14, Padding: core.Symmetric(5, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{kinds},
		}
	}, func(cx *core.Scope, id string, name func() string, added, removed func() int) core.Node {
		return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 6, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Text{ContentFunc: name, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: theme.Colored(colors.Muted)},
			diffCounts(cx, added, removed),
		}}
	})
}

// phoneDiffKinds says the same above a phone's list of the files.
func phoneDiffKinds(cx *core.Scope, files func() []protocol.CheckoutDiffFile) core.Node {
	colors := phone.ColorsOf(cx)
	return eachDiffKind(cx, files, func(kinds core.Node) core.Node {
		return core.View{TestID: "diff-kinds", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: 18, RowGap: 4, Padding: core.Symmetric(8, phone.Inset)}, Children: []core.Node{kinds}}
	}, func(cx *core.Scope, id string, name func() string, added, removed func() int) core.Node {
		return core.View{TestID: id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 7, FlexShrink: core.NoShrink}, Children: []core.Node{
			phone.Label(name, phone.TypeMeta, colors.Muted, 1),
			phoneCounts(cx, "", phone.TypeMonoName, added, removed),
		}}
	})
}
