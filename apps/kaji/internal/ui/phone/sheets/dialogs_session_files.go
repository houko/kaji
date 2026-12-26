package sheets

import (
	"path"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionFilesSheet is the list on a phone.
func SessionFilesSheet(cx *core.Scope, app *state.AppState) core.Node {
	sf := app.SessionFiles
	return phone.Sheet{TestID: "session-files-dialog", Open: func() bool { return sf.Session.Get() != "" }, OnClose: sf.Close, Title: func() string { return locales.SessionFilesTitle(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		query := core.NewSignal(cx, "")
		files := core.NewMemoFunc(cx, func() []protocol.SessionFile {
			files := sf.Result.Get().Files
			items := make([]base.CommandItem, len(files))
			byPath := make(map[string]protocol.SessionFile, len(files))
			for i, f := range files {
				items[i] = base.CommandItem{ID: f.Path, Label: path.Base(f.Path), Keywords: []string{f.Path}}
				byPath[f.Path] = f
			}
			found := base.FilterCommands(items, query.Get())
			out := make([]protocol.SessionFile, len(found))
			for i, it := range found {
				out[i] = byPath[it.ID]
			}
			return out
		}, nil).Get
		return searchBody(cx, "",
			phone.FilterField(cx, "session-files-input", query.Get, query.Set, func() string { return locales.SidebarSearch(cx) }, func() { query.Set("") }),
			core.Show{When: func() bool { return len(files()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return searchLine(cx, sf.Loading.Get, func() string {
					if err := sf.Error.Get(); err != "" {
						return err
					}
					return formdata.SessionFilesEmpty(cx, sf)
				})
			}},
			core.Each(files, func(f protocol.SessionFile) string { return f.Path }, func(cx *core.Scope, item func() protocol.SessionFile, _ func() int) core.Node {
				folder := func() string { return formdata.SessionFileFolder(item().Path) }
				return searchRow{TestID: "session-file-" + item().Path,
					Mark:  theme.Icon(lucide.FileCode, 20, colors.Muted),
					Title: func() string { return path.Base(item().Path) },
					Aside: func() string { return formdata.SessionFileWhen(cx, item()) },
					Lines: []core.Node{core.Show{When: func() bool { return folder() != "" }, Then: func(*core.Scope) core.Node {
						return phone.Label(folder, phone.TypeMeta, colors.Faint, 1)
					}}},
					Detail:   func() string { return folder() + " " + formdata.SessionFileWhen(cx, item()) },
					Disabled: func() bool { return item().Deleted },
					OnPress:  func() { sf.OpenFile(core.Untracked(cx, item).Path) },
				}
			}),
			core.Show{When: func() bool { return sf.Result.Get().Truncated }, Then: func(cx *core.Scope) core.Node {
				return searchLine(cx, func() bool { return false }, func() string { return formdata.SessionFilesOlder(cx, sf) })
			}},
		)
	})}}
}
