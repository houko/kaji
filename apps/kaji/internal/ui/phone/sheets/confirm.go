package sheets

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// whileOpen follows value only while a sheet is open. Closing one clears what it was about, and the sheet would empty and shrink as it slides away.
func whileOpen[T any](cx *core.Scope, open func() bool, value func() T) func() T {
	kept := core.NewSignalFunc(cx, core.Untracked(cx, value), nil)
	cx.Effect(func() {
		if open() {
			kept.Set(value())
		}
	})
	return kept.Get
}

// confirmText is what a confirmation says about its action.
func confirmText(cx *core.Scope, text func() string) core.Node {
	return phone.Label(text, phone.TypeBody, phone.ColorsOf(cx).Muted, 0)
}

// ArchiveConfirmSheet is archiveConfirmDialog on a phone. Only a worktree has files that archiving can delete.
func ArchiveConfirmSheet(cx *core.Scope, app *state.AppState, archive func(deleteWorktree bool)) core.Node {
	open := func() bool { return app.ArchiveConfirmWS.Get() != nil }
	worktree := whileOpen(cx, open, func() bool {
		w := app.ArchiveConfirmWS.Get()
		return w != nil && w.OwnsWorktree()
	})
	text := whileOpen(cx, open, func() string { return formdata.ArchiveConfirmDescription(cx, app) })
	remove := whileOpen(cx, open, func() string {
		r, _ := formdata.ArchiveConfirmRisk(app)
		return formdata.ArchiveDeleteLabel(cx, r.LocalFiles.Risky(), locales.ArchiveDeleteWorktree)
	})
	return phone.Sheet{TestID: "archive-confirm-dialog", Open: open, OnClose: func() { app.ArchiveConfirmWS.Set(nil) }, Title: func() string { return locales.ConfirmArchiveTitle(cx) }, Children: []core.Node{phone.Pad(12,
		confirmText(cx, text),
		core.Show{When: worktree, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Button{TestID: "archive-confirm-keep", Kind: phone.Primary, Text: func() string { return locales.ArchiveKeepWorktree(cx) }, OnPress: func() { archive(false) }},
				phone.DangerAction(cx, "archive-confirm-delete", remove, nil, func() { archive(true) }),
			}
		}, Else: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "archive-confirm-delete", Kind: phone.Primary, Text: func() string { return locales.SessionArchive(cx) }, OnPress: func() { archive(false) }}
		}},
	)}}
}

// BulkArchiveSheet is bulkArchiveDialog on a phone: each workspace that could lose work, and what it would lose.
func BulkArchiveSheet(cx *core.Scope, app *state.AppState) core.Node {
	sh, colors := app.Shell, phone.ColorsOf(cx)
	open := func() bool { return len(sh.BulkArchiveRisks.Get()) > 0 }
	risks := whileOpen(cx, open, sh.BulkArchiveRisks.Get)
	risky := func() []state.ArchiveRisk {
		return slices.DeleteFunc(slices.Clone(risks()), func(r state.ArchiveRisk) bool { return len(formdata.ArchiveRiskReasons(cx, r)) == 0 })
	}
	return phone.Sheet{TestID: "bulk-archive-dialog", Open: open, OnClose: func() { sh.BulkArchiveRisks.Set(nil) }, Title: func() string { return locales.ShellArchiveCountTitle(cx, len(risks())) }, Children: []core.Node{phone.Pad(12,
		core.Each(risky, func(r state.ArchiveRisk) string { return r.Workspace.ID }, func(cx *core.Scope, risk func() state.ArchiveRisk, _ func() int) core.Node {
			return core.View{Children: []core.Node{
				phone.Label(func() string { return risk().Workspace.Title }, phone.TypeLabel, colors.Text, 1),
				confirmText(cx, func() string { return strings.Join(formdata.ArchiveRiskReasons(cx, risk()), ", ") }),
			}}
		}),
		phone.DangerAction(cx, "bulk-archive-confirm", func() string {
			return formdata.ArchiveDeleteLabel(cx, slices.ContainsFunc(risks(), func(r state.ArchiveRisk) bool { return r.LocalFiles.Risky() }), locales.SessionArchive)
		}, nil, sh.ConfirmBulkArchive),
	)}}
}

// DirtyCloseSheet is dirtyCloseDialog on a phone.
func DirtyCloseSheet(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	open := func() bool { return sh.DirtyClose.Get() != nil }
	files := whileOpen(cx, open, func() []string {
		if req := sh.DirtyClose.Get(); req != nil {
			return req.Dirty
		}
		return nil
	})
	return phone.Sheet{TestID: "dirty-close-dialog", Open: open, OnClose: func() { sh.DirtyClose.Set(nil) }, Title: func() string { return locales.ShellDiscardTitle(cx) }, Children: []core.Node{phone.Pad(12,
		core.Each(files, func(path string) string { return path }, func(cx *core.Scope, path func() string, _ func() int) core.Node {
			return phone.Label(func() string { return filepath.Base(path()) }, phone.TypeMonoName, phone.ColorsOf(cx).Muted, 1)
		}),
		phone.DangerAction(cx, "dirty-close-discard", func() string { return locales.ShellDiscard(cx) }, nil, sh.ConfirmDirtyClose),
	)}}
}

// ResourceEndSheet is resourceEndDialog on a phone.
func ResourceEndSheet(cx *core.Scope, app *state.AppState, title, text func() string) core.Node {
	res := app.Resources
	open := func() bool { return res.EndTarget.Get() != nil }
	return phone.Sheet{TestID: "resource-end-dialog", Open: open, OnClose: func() { res.EndTarget.Set(nil) }, Title: whileOpen(cx, open, title), Children: []core.Node{phone.Pad(12,
		confirmText(cx, whileOpen(cx, open, text)),
		phone.DangerAction(cx, "resource-end-confirm", func() string { return locales.ResourcesEnd(cx) }, nil, res.End),
	)}}
}

// TitleRegenerateSheet is titleRegenerateDialog on a phone. The question holds the whole title, which is too long for a sheet's own title line.
func TitleRegenerateSheet(cx *core.Scope, app *state.AppState, question func() string) core.Node {
	pending := app.Titles.Pending
	open := func() bool { return pending.Get() != nil }
	return phone.Sheet{TestID: "title-regenerate-dialog", Open: open, OnClose: func() { pending.Set(nil) }, Title: func() string { return locales.TitleRegenerate(cx) }, Children: []core.Node{phone.Pad(12,
		confirmText(cx, whileOpen(cx, open, question)),
		phone.Button{TestID: "title-regenerate-confirm", Kind: phone.Primary, Text: func() string { return locales.TitleRegenerateConfirm(cx) }, OnPress: app.Titles.Confirm},
	)}}
}
