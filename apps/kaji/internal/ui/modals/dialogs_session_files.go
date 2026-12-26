package modals

import (
	"path"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionFileFolder is the folder of file p, "" for one directly in the session's folder.
func sessionFileFolder(p string) string {
	if dir := path.Dir(p); dir != "." {
		return dir
	}
	return ""
}

// sessionFileWhen is when f was changed last, or that it is gone.
func sessionFileWhen(cx *core.Scope, f protocol.SessionFile) string {
	if f.Deleted {
		return locales.ExplorerGitDeleted(cx)
	}
	return searchDate(cx, f.Timestamp)
}

// sessionFilesEmpty is what stands where no file is listed (tracked).
func sessionFilesEmpty(cx *core.Scope, sf *state.SessionFilesState) string {
	if len(sf.Result.Get().Files) == 0 {
		return locales.SessionFilesNone(cx)
	}
	return locales.ExplorerNoMatches(cx)
}

// sessionFilesDialog lists the files a session wrote or edited, the last changed first; choosing one opens it.
func sessionFilesDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return sessionFilesSheet(cx, app)
	}
	sf := app.SessionFiles
	colors := ui.ColorsOf(cx)
	title := func() string { return locales.SessionFilesTitle(cx) }
	return motion.CommandDialog{
		TestID: "session-files-dialog",
		Open:   func() bool { return sf.Session.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sf.Close()
			}
		},
		Command: ui.Command{
			TestID:          "session-files",
			PlaceholderFunc: title,
			SearchLabelFunc: title,
			EmptyTextFunc:   func() string { return sessionFilesEmpty(cx, sf) },
			Loading:         sf.Loading.Get,
			Error:           sf.Error.Get,
			Items: func() []base.CommandItem {
				files := sf.Result.Get().Files
				out := make([]base.CommandItem, 0, len(files))
				for _, f := range files {
					out = append(out, base.CommandItem{
						ID:          f.Path,
						Label:       path.Base(f.Path),
						Description: sessionFileFolder(f.Path),
						Keywords:    []string{f.Path},
						Icon:        lucide.FileCode(),
						Trailing:    core.Text{Content: sessionFileWhen(cx, f), MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: core.NoShrink}), StyleFunc: theme.Colored(colors.Muted)},
						Disabled:    f.Deleted,
					})
				}
				return out
			},
			Footer: core.Show{When: func() bool { return sf.Result.Get().Truncated }, Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "session-files-older", ContentFunc: func() string { return sessionFilesOlder(cx, sf) }, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{Padding: core.Symmetric(8, 18), FlexShrink: core.NoShrink}), StyleFunc: theme.Colored(colors.Muted)}
			}},
			OnSelect: sf.OpenFile,
		},
	}
}

// sessionFilesOlder says that the list leaves the oldest files out.
func sessionFilesOlder(cx *core.Scope, sf *state.SessionFilesState) string {
	return locales.SessionFilesOlder(cx, strconv.Itoa(len(sf.Result.Get().Files)))
}

// sessionFilesSheet is the list on a phone.
func sessionFilesSheet(cx *core.Scope, app *state.AppState) core.Node {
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
					return sessionFilesEmpty(cx, sf)
				})
			}},
			core.Each(files, func(f protocol.SessionFile) string { return f.Path }, func(cx *core.Scope, item func() protocol.SessionFile, _ func() int) core.Node {
				folder := func() string { return sessionFileFolder(item().Path) }
				return searchRow{TestID: "session-file-" + item().Path,
					Mark:  theme.Icon(lucide.FileCode, 20, colors.Muted),
					Title: func() string { return path.Base(item().Path) },
					Aside: func() string { return sessionFileWhen(cx, item()) },
					Lines: []core.Node{core.Show{When: func() bool { return folder() != "" }, Then: func(*core.Scope) core.Node {
						return phone.Label(folder, phone.TypeMeta, colors.Faint, 1)
					}}},
					Detail:   func() string { return folder() + " " + sessionFileWhen(cx, item()) },
					Disabled: func() bool { return item().Deleted },
					OnPress:  func() { sf.OpenFile(core.Untracked(cx, item).Path) },
				}
			}),
			core.Show{When: func() bool { return sf.Result.Get().Truncated }, Then: func(cx *core.Scope) core.Node {
				return searchLine(cx, func() bool { return false }, func() string { return sessionFilesOlder(cx, sf) })
			}},
		)
	})}}
}
