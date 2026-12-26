package sheets

import (
	"path"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CommitSheet commits on a phone: the changed files, each a row to tap into or out of the commit, then the message and the commit itself.
func CommitSheet(cx *core.Scope, app *state.AppState, f formdata.CommitForm) core.Node {
	colors := phone.ColorsOf(cx)
	return phone.Sheet{TestID: "ship-commit-dialog", Open: app.Ship.CommitOpen.Get, OnClose: func() { app.Ship.CommitOpen.Set(false) }, Title: func() string { return locales.ShipCommitTitle(cx) }, Children: []core.Node{
		core.Show{When: func() bool { return len(f.Files.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				core.View{TestID: "ship-commit-files", Children: []core.Node{
					core.Each(f.Files.Get, func(d protocol.CheckoutDiffFile) string { return d.Path }, func(cx *core.Scope, d func() protocol.CheckoutDiffFile, _ func() int) core.Node {
						return commitFileRow(cx, f, d)
					}),
				}},
				commitMessage(cx, app, f),
			}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: f.Loading.Get, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{}}}
			}, Else: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Label(func() string { return locales.ShipBlockNoChanges(cx) }, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(12, 0)}), colors.Muted, 0))
			}}
		}},
	}}
}

// commitFileRow is a changed file. The place of its check mark stays when it is left out, so that the counts of all rows line up.
func commitFileRow(cx *core.Scope, f formdata.CommitForm, file func() protocol.CheckoutDiffFile) core.Node {
	colors := phone.ColorsOf(cx)
	p := core.Untracked(cx, file).Path
	on := func() bool { return f.Included(p) }
	count := func(sign string, n func() int, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return n() > 0 }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return sign + strconv.Itoa(n()) }, phone.TypeMonoName, tint, 1)
		}}
	}
	words := []core.Node{phone.Label(func() string { return path.Base(p) }, phone.TypeLabel, func() core.Color {
		if on() {
			return colors.Text()
		}
		return colors.Muted()
	}, 1)}
	if dir := path.Dir(p); dir != "." {
		words = append(words, phone.Label(func() string { return dir }, phone.TypeMeta, colors.Muted, 1))
	}
	return core.Group{
		// The indicator comes first in a checkbox, and the reversed row puts it at the end.
		base.Checkbox{TestID: "ship-commit-file-" + p, Checked: on, LabelFunc: func() string { return locales.ShipCommitFileToggle(cx, p) }, OnChange: func(v bool) { f.Include(p, v) },
			Style: core.Style{Direction: core.RowReverse, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(52), Padding: core.Symmetric(6, phone.Inset)}, StyleFunc: phone.Pressed(cx),
			IndicatorStyle: core.Style{Width: core.Pt(20), Height: core.Pt(20), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
			Indicator:      core.Show{When: on, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 20, colors.AccentText) }},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexShrink: core.NoShrink}, Children: []core.Node{
					count("+", func() int { return file().Additions }, colors.AddText), count("−", func() int { return file().Deletions }, colors.DelText),
					core.Show{When: func() bool { return file().Binary }, Then: func(*core.Scope) core.Node {
						return phone.Label(func() string { return formdata.CommitFileStat(file()) }, phone.TypeMonoName, colors.Faint, 1)
					}},
				}},
				core.View{Style: phone.Grow.Merge(core.Style{Gap: 1}), Children: words},
			}},
		phone.Hairline(cx, phone.Inset),
	}
}

// commitMessage takes the message, which can be written for the user, and commits.
func commitMessage(cx *core.Scope, app *state.AppState, f formdata.CommitForm) core.Node {
	colors := phone.ColorsOf(cx)
	off := func() bool { return f.Chosen() == 0 || f.Generating.Get() || !phone.Online(app) }
	return core.View{Style: core.Style{Gap: 10, Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: 4}, Children: []core.Node{
			phone.Field{TestID: "ship-commit-msg", Multiline: true, Value: f.Message.Get, OnChange: f.Message.Set, Placeholder: func() string { return locales.MetadataCommitPlaceholder(cx) }},
			core.Show{When: f.Generating.Get, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.AccentText}}}
			}, Else: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "ship-commit-generate", Icon: lucide.Sparkles, Tint: colors.AccentText, Label: func() string { return locales.MetadataGenerateCommit(cx) }, Disabled: off, OnPress: f.Generate}
			}},
		}},
		phone.Button{TestID: "ship-commit-submit", Kind: phone.Primary, Text: func() string { return locales.DiffCommit(cx) + " · " + locales.GitCommitFiles(cx, f.Chosen()) }, Disabled: off, OnPress: f.Commit},
	}}
}
