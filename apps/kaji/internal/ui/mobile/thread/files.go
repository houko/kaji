package thread

import (
	"context"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneFiles is the workspace's files: one folder at a time, and one open file. A page that opens with a file starts at it, another at the workspace's root.
type phoneFiles struct {
	app    *state.AppState
	colors phone.Colors
	// listing shows the folder instead of the open file, dir is the folder and listed whether the file was opened from it, so back returns there.
	listing, listed *core.Signal[bool]
	dir             *core.Signal[string]
	entries         *core.Signal[map[string][]protocol.FileEntry]
	// query filters the whole workspace while searching.
	searching *core.Signal[bool]
	query     *core.Signal[string]
	found     *core.Signal[[]protocol.FileEntry]
	// answered is the query found is for.
	answered *core.Signal[string]
	// at is the entry whose menu is open, and naming what the name asked for is of: "file" or "directory" to create, "rename" for at.
	at     *core.Signal[protocol.FileEntry]
	menu   *core.Signal[bool]
	naming *core.Signal[bool]
	named  *core.Signal[string]
	name   *core.Signal[string]
	// refused is why the last rename failed, shown under the name, and renaming that one is on its way.
	refused  *core.Signal[string]
	renaming atomic.Bool
	deleting *core.Signal[bool]
	// noTrash is why the trash did not take the entry that is to be deleted.
	noTrash *core.Signal[string]
	// tools is the open file's menu, and outlined shows the outline of the document in it.
	tools, outlined *core.Signal[bool]
	outline         *workspace.DocumentOutline
}

func phoneFilesPage(cx *core.Scope, app *state.AppState) core.Node {
	flag := func(on bool) *core.Signal[bool] { return core.NewSignal(cx, on) }
	text := func() *core.Signal[string] { return core.NewSignal(cx, "") }
	f := &phoneFiles{app: app, colors: phone.ColorsOf(cx), listing: flag(app.OpenFilePath.GetUntracked() == ""), listed: flag(false), dir: text(),
		entries: core.NewSignalFunc(cx, map[string][]protocol.FileEntry{}, nil), searching: flag(false), query: text(), found: core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil), answered: text(),
		at: core.NewSignal(cx, protocol.FileEntry{}), menu: flag(false), naming: flag(false), named: text(), name: text(), refused: text(), deleting: flag(false), noTrash: text(), tools: flag(false), outlined: flag(false), outline: workspace.NewDocumentOutline(cx, app)}
	f.outline.Separate = cx.Env().Idiom() == core.IdiomPhone
	f.follow(cx)
	open := func() bool { return app.OpenFilePath.Get() != "" }
	list := func() bool { return f.listing.Get() || !open() }
	phone.InPage(cx, func() bool { return !list() && f.listed.Get() }, func() { f.listing.Set(true) })
	phone.InPage(cx, func() bool { return f.listing.Get() && !f.listed.Get() && open() }, func() { f.listing.Set(false) })
	phone.InPage(cx, func() bool { return list() && f.dir.Get() != "" && (f.listed.Get() || !open()) }, func() { f.enter(f.above(f.dir.GetUntracked())) })
	phone.InPage(cx, f.searching.Get, f.endSearch)
	return core.View{TestID: "pane-editor", Style: phone.Fill, Children: []core.Node{
		core.Show{When: list, Then: f.folder, Else: f.file},
		f.sheets(cx),
	}}
}

// parentFolder is the folder rel is in, "" for the root.
func parentFolder(rel string) string {
	if dir := path.Dir(rel); dir != "." {
		return dir
	}
	return ""
}

// follow keeps the folder on screen fresh, answers the search and turns to a file as it opens.
func (f *phoneFiles) follow(cx *core.Scope) {
	app := f.app
	cx.Effect(func() {
		app.SelectedWorkspaceID.Get()
		cx.Untrack(func() {
			f.dir.Set("")
			f.entries.Set(map[string][]protocol.FileEntry{})
			f.endSearch()
		})
	})
	// The workspace's list changes with every refresh of the checkout, so the folder stays live while a session works.
	cx.Effect(func() {
		app.WorkspaceFiles.Get()
		dir := f.dir.Get()
		if !f.listing.Get() && app.OpenFilePath.Get() != "" || !phone.Online(app) {
			return
		}
		f.call(cx, func(ctx context.Context, cl *client.Client, cwd string) (func(), error) {
			list, err := cl.ListFiles(ctx, cwd, dir)
			return func() { f.put(dir, list) }, err
		})
	})
	cx.Effect(func() {
		q := strings.TrimSpace(f.query.Get())
		if q == "" {
			f.found.Set(nil)
			f.answered.Set("")
			return
		}
		// A key that follows at once replaces the search.
		timer := time.AfterFunc(150*time.Millisecond, func() {
			cx.Post(func() {
				f.call(cx, func(ctx context.Context, cl *client.Client, cwd string) (func(), error) {
					list, err := cl.SearchFiles(ctx, cwd, q, 100)
					return func() {
						if strings.TrimSpace(f.query.GetUntracked()) == q {
							f.found.Set(list)
							f.answered.Set(q)
						}
					}, err
				})
			})
		})
		cx.Cleanup(func() { timer.Stop() })
	})
	shown := app.OpenFilePath.GetUntracked()
	cx.Effect(func() {
		if at := app.OpenFilePath.Get(); at != shown {
			shown = at
			f.listing.Set(at == "")
		}
	})
}

func (f *phoneFiles) put(dir string, list []protocol.FileEntry) {
	next := map[string][]protocol.FileEntry{}
	for k, v := range f.entries.GetUntracked() {
		next[k] = v
	}
	next[dir] = list
	f.entries.Set(next)
}

// call asks the host for something about the workspace's files, and drops an answer that comes for a workspace no longer shown.
func (f *phoneFiles) call(cx *core.Scope, ask func(ctx context.Context, cl *client.Client, cwd string) (func(), error)) {
	cl, ws := f.app.Client(), core.Untracked(cx, f.app.SelectedWorkspace)
	if cl == nil || ws == nil {
		return
	}
	id, cwd := ws.ID, ws.Cwd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		done, err := ask(ctx, cl, cwd)
		cx.Post(func() {
			switch {
			case f.app.SelectedWorkspaceID.GetUntracked() != id:
			case err != nil:
				f.app.NotifyError(err.Error())
			default:
				done()
			}
		})
	}()
}

func (f *phoneFiles) enter(dir string) {
	f.endSearch()
	f.dir.Set(dir)
}

// above is the folder whose list has dir: further up than its parent when dir's row merges folders that hold nothing but the next.
func (f *phoneFiles) above(dir string) string {
	entries := f.entries.GetUntracked()
	for up := parentFolder(dir); ; up = parentFolder(up) {
		if slices.ContainsFunc(entries[up], func(e protocol.FileEntry) bool { return e.Path == dir }) {
			return up
		}
		if up == "" {
			return parentFolder(dir)
		}
	}
}

func (f *phoneFiles) endSearch() {
	f.searching.Set(false)
	f.query.Set("")
}

func (f *phoneFiles) open(e protocol.FileEntry) {
	if e.IsDir {
		f.enter(e.Path)
		return
	}
	f.listed.Set(true)
	f.app.OpenFile(e.Path)
	if f.app.OpenFilePath.GetUntracked() == e.Path {
		f.listing.Set(false)
	}
}

// folder lists one folder, its folders first.
func (f *phoneFiles) folder(cx *core.Scope) core.Node {
	app := f.app
	list := core.NewMemoFunc(cx, func() []protocol.FileEntry {
		if f.query.Get() != "" {
			return f.found.Get()
		}
		out := slices.Clone(f.entries.Get()[f.dir.Get()])
		slices.SortStableFunc(out, func(a, b protocol.FileEntry) int {
			switch {
			case a.IsDir == b.IsDir:
				return 0
			case a.IsDir:
				return -1
			}
			return 1
		})
		return out
	}, nil).Get
	return core.View{TestID: "right-explorer", Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{Title: func() string {
			if dir := f.dir.Get(); dir != "" {
				return path.Base(dir)
			}
			return toolTitle(cx, state.PaneEditor)()
		}, Detail: func() string {
			if dir := parentFolder(f.dir.Get()); dir != "" {
				return dir
			}
			return toolDetail(app)()
		}, Lined: true, Back: phone.Back(cx, app), Trailing: core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.NoShrink}, Children: []core.Node{
			phone.IconButton{TestID: "explorer-filter", Icon: lucide.Search, Label: reviewdata.Saying(cx, locales.ExplorerFilterFiles), OnPress: func() { f.searching.Set(true) }},
			phone.IconButton{TestID: "explorer-new", Icon: lucide.Plus, Label: reviewdata.Saying(cx, locales.ActionCreate), Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
				f.at.Set(protocol.FileEntry{IsDir: true, Path: f.dir.GetUntracked()})
				f.named.Set("")
				f.menu.Set(true)
			}},
		}}},
		phone.OfflineBar(cx, app),
		core.Show{When: f.searching.Get, Then: func(cx *core.Scope) core.Node {
			return phone.FilterField(cx, "explorer-filter-input", f.query.Get, f.query.Set, reviewdata.Saying(cx, locales.ExplorerFilterFiles), f.endSearch)
		}},
		phone.Column("explorer-files",
			core.EachFunc(list, func(e protocol.FileEntry) string { return e.Path }, workspace.EqualFileEntry, func(cx *core.Scope, e func() protocol.FileEntry, _ func() int) core.Node { return f.row(cx, e) }),
			core.Show{When: func() bool {
				q := strings.TrimSpace(f.query.Get())
				return q != "" && f.answered.Get() == q && len(f.found.Get()) == 0
			}, Then: func(cx *core.Scope) core.Node {
				return phone.EmptyList(cx, lucide.FileSearch, reviewdata.Saying(cx, locales.ExplorerNoMatches))
			}},
		),
	}}
}

// row is a file or a folder: a tap opens it, the button at its end holds what else can be done.
func (f *phoneFiles) row(cx *core.Scope, e func() protocol.FileEntry) core.Node {
	colors := f.colors
	first := core.Untracked(cx, e)
	icon := lucide.FileText
	if first.IsDir {
		icon = lucide.Folder
	}
	where := func() string {
		if f.query.Get() == "" {
			return ""
		}
		return parentFolder(e().Path)
	}
	return core.Group{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}}, Children: []core.Node{
		base.Button{TestID: "explorer-entry-" + first.Name, LabelFunc: func() string { return phone.Spoken(e().Name, where(), gitStateLabel(cx, e().GitState)) }, OnPress: func(core.PressEvent) { f.open(core.Untracked(cx, e)) }, OnLongPress: func(core.PressEvent) { f.about(core.Untracked(cx, e)) },
			Style: phone.Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(48), Padding: core.Edges{Left: phone.Inset, Top: 5, Bottom: 5}}), StyleFunc: phone.Pressed(cx), Children: []core.Node{
				theme.Icon(icon, 21, colors.Muted),
				core.View{Style: phone.Grow, Children: []core.Node{
					phone.Label(func() string { return e().Name }, phone.TypeLabel, colors.Text, 1),
					core.Show{When: func() bool { return where() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(where, phone.TypeMeta, colors.Faint, 1) }},
				}},
				phone.Label(func() string { return e().GitState }, phone.TypeMonoName, func() core.Color {
					switch e().GitState {
					case "A", "?":
						return colors.AddText()
					case "D":
						return colors.DelText()
					}
					return colors.Waiting()
				}, 1),
			}},
		phone.IconButton{TestID: "explorer-menu-" + first.Name, Icon: lucide.Ellipsis, Size: 20, Label: func() string { return locales.ExplorerEntryActions(cx, e().Name) }, OnPress: func() { f.about(core.Untracked(cx, e)) }},
	}}, phone.Hairline(cx, 50)}
}

// gitStateLabel says a file's Git mark in words.
func gitStateLabel(cx *core.Scope, mark string) string {
	switch mark {
	case "":
		return ""
	case "A":
		return locales.ExplorerGitAdded(cx)
	case "D":
		return locales.ExplorerGitDeleted(cx)
	case "R":
		return locales.ExplorerGitRenamed(cx)
	case "?":
		return locales.ExplorerGitUntracked(cx)
	}
	return locales.ExplorerGitModified(cx)
}

func (f *phoneFiles) about(e protocol.FileEntry) {
	f.at.Set(e)
	f.menu.Set(true)
}

// ask asks for a name: of a new file or folder in dir, or the new one of the entry.
func (f *phoneFiles) ask(what, name string) func() {
	return func() {
		f.named.Set(what)
		f.name.Set(name)
		f.refused.Set("")
		f.naming.Set(true)
	}
}

// changed reads the checkout again after the files did.
func (f *phoneFiles) changed() { workspace.RefreshCheckout(f.app) }

func (f *phoneFiles) save(cx *core.Scope) {
	e, what, name := f.at.GetUntracked(), f.named.GetUntracked(), strings.TrimSpace(f.name.GetUntracked())
	if what == "rename" {
		f.rename(cx, e.Path, name)
		return
	}
	f.naming.Set(false)
	f.call(cx, func(ctx context.Context, cl *client.Client, cwd string) (func(), error) {
		rel, err := cl.CreateFileEntry(ctx, cwd, e.Path, name, what)
		return func() {
			f.changed()
			f.open(protocol.FileEntry{Path: rel, IsDir: what == "directory"})
		}, err
	})
}

// rename moves the entry at from to name. The sheet stays until that worked, so that a refused name can be corrected.
func (f *phoneFiles) rename(cx *core.Scope, from, name string) {
	if name == from {
		f.naming.Set(false)
		return
	}
	app := f.app
	f.call(cx, func(ctx context.Context, cl *client.Client, cwd string) (func(), error) {
		if !f.renaming.CompareAndSwap(false, true) {
			return func() {}, nil
		}
		defer f.renaming.Store(false)
		err := cl.RenameFile(ctx, cwd, from, name)
		return func() {
			asking := f.naming.GetUntracked() && f.named.GetUntracked() == "rename" && f.at.GetUntracked().Path == from
			switch {
			case err != nil && asking:
				f.refused.Set(err.Error())
				return
			case err != nil:
				app.NotifyError(err.Error())
				return
			case asking:
				f.naming.Set(false)
			}
			app.FollowMovedFile(from, name)
			app.NotifyInfo(locales.ExplorerRenamed(cx, name))
			f.changed()
		}, nil
	})
}

func (f *phoneFiles) duplicate(cx *core.Scope, e protocol.FileEntry) {
	f.call(cx, func(ctx context.Context, cl *client.Client, cwd string) (func(), error) {
		rel, err := cl.DuplicateFileEntry(ctx, cwd, e.Path)
		return func() {
			f.app.NotifyInfo(locales.ExplorerDuplicated(cx, rel))
			f.changed()
		}, err
	})
}

// remove deletes the entry of the menu. When the trash does not take it, the question comes again, about deleting it for good.
func (f *phoneFiles) remove() {
	e := f.at.GetUntracked()
	f.app.DeleteEntry(e.Path, f.noTrash.GetUntracked() != "", f.changed, func(reason string) {
		f.at.Set(e)
		f.noTrash.Set(reason)
		f.deleting.Set(true)
	})
}

// removeAsk asks before the entry of the menu is deleted.
func (f *phoneFiles) removeAsk(cx *core.Scope) core.Node {
	return ui.AlertDialog{TestID: "explorer-delete-dialog", Open: f.deleting.Get, OnOpenChange: func(v bool, _ base.Reason) { f.deleting.Set(v) }, TitleFunc: func() string { return locales.PhThreadDeleteAsk(cx, f.at.Get().Name) }, DescriptionFunc: func() string { return f.app.DeleteWarning(f.noTrash.Get()) }, Actions: []ui.AlertAction{
		{TestID: "explorer-delete-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
		{TestID: "explorer-delete-confirm", Variant: ui.ButtonPrimary, TextFunc: func() string { return locales.ActionDelete(cx) }, OnPress: f.remove},
	}}
}

// attach puts a file in the next message.
func (f *phoneFiles) attach(cx *core.Scope, e protocol.FileEntry) {
	app, full := f.app, e.Path
	if ws := core.Untracked(cx, app.SelectedWorkspace); ws != nil {
		full = state.FullPath(*ws, e.Path)
	}
	app.PendingAttachments.Update(func(prev []protocol.SessionAttachment) []protocol.SessionAttachment {
		return append(slices.Clone(prev), protocol.SessionAttachment{Type: "file", Name: path.Base(e.Path), Path: full})
	})
	app.ActivePane.Set(state.PaneChat)
}

// entryRows are what can be done with the entry of the menu, or in the folder itself, which has no name.
func (f *phoneFiles) entryRows(cx *core.Scope) core.Node {
	offline := func() bool { return !phone.Online(f.app) }
	row := func(id string, icon phone.Icon, text func(*core.Scope) string, press func()) phone.ActionRow {
		return closing(f.menu, phone.ActionRow{TestID: id, Icon: icon, Text: reviewdata.Saying(cx, text), Disabled: offline, OnPress: press})
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		e := f.at.Get()
		var rows []core.Node
		if e.IsDir {
			rows = append(rows, row("btn-explorer-new-file", lucide.FilePlus, locales.ExplorerNewFile, f.ask("file", "")), row("btn-explorer-new-folder", lucide.FolderPlus, locales.ExplorerNewFolder, f.ask("directory", "")))
		} else {
			rows = append(rows, row("explorer-attach", lucide.Paperclip, locales.ExplorerAttachChat, func() { f.attach(cx, e) }), row("explorer-save", lucide.Download, locales.ExplorerSaveToDevice, func() { f.app.SaveFileHere(e) }))
		}
		if e.Name != "" {
			copying := row("explorer-copy-path", lucide.Copy, locales.ExplorerCopyPath, func() { cx.SetClipboard(e.Path); cx.PlayHaptic(core.HapticLight) })
			copying.Disabled = nil
			remove := row("explorer-delete", lucide.Trash, locales.ActionDelete, func() { f.noTrash.Set(""); f.deleting.Set(true) })
			remove.Danger = true
			if e.Extra {
				// A further folder of the workspace is no entry of it.
				return phone.Actions(cx, append(rows, copying)...)
			}
			rows = append(rows, copying, row("explorer-duplicate", lucide.CopyPlus, locales.ExplorerDuplicate, func() { f.duplicate(cx, e) }), row("explorer-rename", lucide.Pencil, locales.ExplorerRename, f.ask("rename", e.Path)), remove)
		}
		return phone.Actions(cx, rows...)
	})
}

func (f *phoneFiles) sheets(cx *core.Scope) core.Node {
	return core.Group{
		phone.Sheet{TestID: "explorer-menu", Open: f.menu.Get, OnClose: func() { f.menu.Set(false) }, Title: func() string { return f.at.Get().Name }, NoTitle: true, Children: []core.Node{core.Func(f.entryRows)}},
		nameSheet(cx, "explorer-name", f.naming, func(cx *core.Scope) string {
			switch f.named.Get() {
			case "rename":
				return strings.TrimSuffix(locales.ExplorerRename(cx), "…")
			case "directory":
				return locales.ExplorerNewFolder(cx)
			}
			return locales.ExplorerNewFile(cx)
		}, f.name, locales.ActionSave, func() { f.save(cx) }, core.Show{When: func() bool { return f.refused.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "explorer-name-error", Children: []core.Node{phone.Label(f.refused.Get, phone.TypeBody, f.colors.Danger, 0)}}
		}}),
		f.removeAsk(cx),
		phone.Sheet{TestID: "editor-menu", Open: f.tools.Get, OnClose: func() { f.tools.Set(false) }, Title: func() string { return path.Base(f.app.OpenFilePath.Get()) }, NoTitle: true, Children: []core.Node{core.Func(f.fileRows)}},
		phone.Sheet{TestID: "editor-outline-sheet", Open: f.outlined.Get, OnClose: func() { f.outlined.Set(false) }, Title: reviewdata.Saying(cx, locales.DocumentOutline), Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			return outlineRows(f.outline, cx, func() { f.outlined.Set(false) })
		})}},
	}
}

// file is the open file with its tabs, when there are several.
func (f *phoneFiles) file(cx *core.Scope) core.Node {
	app := f.app
	dirty := func() bool { t, ok := app.ActiveOpenFileTab(); return ok && t.Dirty() }
	// The next file opens without the find bar.
	cx.Cleanup(func() { app.PaneFindOpen.Set(false) })
	return core.View{Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{Title: func() string { return path.Base(app.OpenFilePath.Get()) }, Detail: func() string { return parentFolder(app.OpenFilePath.Get()) }, Lined: true, Back: phone.Back(cx, app), Trailing: core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Show{When: dirty, Then: func(cx *core.Scope) core.Node {
				return phone.TextAction(cx, "editor-save", reviewdata.Saying(cx, locales.EditorSave), func() {
					app.SaveOpenFile()
					cx.DismissKeyboard()
				})
			}, Else: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "editor-open-files", Icon: lucide.FolderOpen, Label: reviewdata.Saying(cx, locales.PaneFiles), OnPress: func() {
					f.listed.Set(false)
					f.dir.Set(parentFolder(app.OpenFilePath.GetUntracked()))
					f.listing.Set(true)
				}}
			}},
			phone.IconButton{TestID: "editor-more", Icon: lucide.Ellipsis, Label: reviewdata.Saying(cx, locales.WorkspaceHeaderMore), OnPress: func() { f.tools.Set(true) }},
		}}},
		phone.OfflineBar(cx, app),
		core.Show{When: func() bool { return len(app.OpenFiles.Get()) > 1 }, Then: func(cx *core.Scope) core.Node {
			return phoneStrip(cx, "editor-tabs", core.EachFunc(app.OpenFiles.Get, func(t state.OpenFileTab) string { return t.Path }, workspace.EqualOpenFileTab, func(cx *core.Scope, t func() state.OpenFileTab, _ func() int) core.Node {
				at := core.Untracked(cx, t).Path
				return stripTab{TestID: "editor-tab-" + path.Base(at), Text: func() string {
					if t().Dirty() {
						return path.Base(at) + " •"
					}
					return path.Base(at)
				}, Label: func() string { return at }, On: func() bool { return app.OpenFilePath.Get() == at }, OnPress: func() { app.SwitchOpenFile(at) }}
			}), phone.IconButton{TestID: "editor-tab-close", Icon: lucide.X, Size: 19, Label: reviewdata.Saying(cx, locales.ShellCloseTab), OnPress: func() { app.Shell.RequestCloseFiles([]string{app.OpenFilePath.GetUntracked()}) }})
		}},
		f.notices(cx),
		core.Show{When: func() bool { return app.PaneFindOpen.Get() && !workspace.OfficeOpen(app) }, Then: f.find},
		workspace.EditorSurface(cx, app, f.outline, false, nil),
	}}
}

// notices say that the file changed on disk, or that it is the copy kept from the last time the host answered.
func (f *phoneFiles) notices(cx *core.Scope) core.Node {
	app, colors := f.app, f.colors
	tab := func() state.OpenFileTab { t, _ := app.ActiveOpenFileTab(); return t }
	return core.Group{
		core.Show{When: func() bool { return tab().DiskState != "" }, Then: func(cx *core.Scope) core.Node {
			gone := func() bool { return tab().DiskState == state.DiskDeleted }
			return phoneNotice{TestID: "editor-conflict-banner", Icon: lucide.TriangleAlert, Tint: colors.Waiting, Text: func() string {
				if gone() {
					return locales.FileDeletedOnDisk(cx)
				}
				return locales.FileChangedOnDisk(cx)
			}, ActionID: "editor-conflict-reload", Action: func() string {
				if gone() {
					return ""
				}
				return locales.FileReload(cx)
			}, Run: func() { app.ReloadOpenFile(app.OpenFilePath.GetUntracked()) }}
		}},
		core.Show{When: func() bool { return !tab().OfflineAt.IsZero() }, Then: func(cx *core.Scope) core.Node {
			return phoneNotice{TestID: "editor-offline-banner", Icon: lucide.CloudOff, Tint: colors.Muted, Text: func() string {
				return locales.EditorOfflineCopy(cx, workspace.OfflineCopyTime(cx, tab().OfflineAt, cx.WallTime()))
			}}
		}},
	}
}

// find looks for text in the open file and replaces it.
func (f *phoneFiles) find(cx *core.Scope) core.Node {
	app := f.app
	with, at := core.NewSignal(cx, ""), core.NewSignal(cx, -1)
	matches := core.NewMemoFunc(cx, func() [][]int {
		q := strings.TrimSpace(app.PaneFindQuery.Get())
		if q == "" {
			return nil
		}
		return workspace.FindPattern(q).FindAllStringIndex(app.OpenFileContent.Get(), -1)
	}, nil).Get
	step := func(by int) func() {
		return func() {
			all, text := core.Untracked(cx, matches), app.OpenFileContent.GetUntracked()
			if len(all) == 0 {
				return
			}
			from := at.GetUntracked()
			if by < 0 {
				from = max(from, 0)
			}
			n := (from + by + len(all)) % len(all)
			at.Set(n)
			app.EditorReveal.Set(revealOf(app.OpenFilePath.GetUntracked(), text, all[n][0], all[n][1]))
		}
	}
	return core.View{TestID: "editor-find-bar", Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
		phoneFind{ID: "editor-find", Value: app.PaneFindQuery.Get, OnChange: func(q string) { at.Set(-1); app.PaneFindQuery.Set(q) }, Placeholder: reviewdata.Saying(cx, locales.EditorFindPlaceholder),
			At: func() string { return workspace.MatchAt(min(at.Get()+1, len(matches())), len(matches())) }, None: func() bool { return len(matches()) == 0 }, Prev: step(-1), Next: step(1), Close: func() { app.PaneFindOpen.Set(false) }},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Left: phone.Inset, Right: 8, Bottom: 6}}, Children: []core.Node{
			phone.Field{TestID: "editor-replace-input", Exact: true, Value: with.Get, OnChange: with.Set, Placeholder: reviewdata.Saying(cx, locales.EditorReplacePlaceholder)},
			phone.TextAction(cx, "editor-replace-one", reviewdata.Saying(cx, locales.EditorReplace), func() { workspace.ReplaceInFile(app, with.GetUntracked(), false) }),
			phone.TextAction(cx, "editor-replace-all", reviewdata.Saying(cx, locales.EditorReplaceAll), func() { workspace.ReplaceInFile(app, with.GetUntracked(), true) }),
		}},
	}}
}

// revealOf is the place of the bytes from start to end of text in the editor.
func revealOf(file, text string, start, end int) state.EditorReveal {
	line := strings.LastIndexByte(text[:start], '\n') + 1
	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	return state.EditorReveal{Path: file, Line: strings.Count(text[:start], "\n") + 1, Column: units(text[line:start]), Length: units(text[start:end])}
}

// fileRows are what can be done with the open file.
func (f *phoneFiles) fileRows(cx *core.Scope) core.Node {
	app := f.app
	tab := func() state.OpenFileTab { t, _ := app.ActiveOpenFileTab(); return t }
	row := func(id string, icon phone.Icon, text func(*core.Scope) string, press func()) phone.ActionRow {
		return closing(f.tools, phone.ActionRow{TestID: id, Icon: icon, Text: reviewdata.Saying(cx, text), OnPress: press})
	}
	clean := func() bool { return !tab().Dirty() }
	revert := row("editor-revert", lucide.Undo2, locales.EditorRevert, func() { app.UpdateOpenFileContent(app.OpenFileOriginal.GetUntracked()) })
	revert.Disabled = clean
	find := row("editor-find-toggle", lucide.Search, locales.EditorFindPlaceholder, func() { app.PaneFindOpen.Set(true) })
	find.Disabled = func() bool { return workspace.OfficeOpen(app) }
	return core.Group{
		core.Show{When: func() bool {
			t := tab()
			return !t.Binary && !workspace.RasterImage(t) && state.PreviewKind(t.Path, t.Kind) != ""
		}, Then: func(cx *core.Scope) core.Node {
			return switchRow(cx, "editor-view-preview", reviewdata.Saying(cx, locales.EditorViewPreview), func() bool { return app.FileViewer(tab().Path, tab().Kind) == state.FileViewerPreview }, func(on bool) {
				view := state.FileViewerSource
				if on {
					view = state.FileViewerPreview
				}
				app.SetFileViewer(app.OpenFilePath.GetUntracked(), view)
			})
		}},
		phone.Actions(cx,
			find,
			core.Show{When: f.outline.Available, Then: func(cx *core.Scope) core.Node {
				return row("editor-outline", lucide.ListTree, locales.DocumentOutline, func() { f.outlined.Set(true) })
			}},
			row("editor-attach", lucide.Paperclip, locales.ExplorerAttachChat, func() { f.attach(cx, protocol.FileEntry{Path: app.OpenFilePath.GetUntracked()}) }),
			row("editor-copy-path", lucide.Copy, locales.ExplorerCopyPath, func() { cx.SetClipboard(app.OpenFilePath.GetUntracked()); cx.PlayHaptic(core.HapticLight) }),
			row("editor-reveal-in-files", lucide.FolderOpen, locales.EditorRevealInFiles, func() {
				f.listed.Set(false)
				f.dir.Set(parentFolder(app.OpenFilePath.GetUntracked()))
				f.listing.Set(true)
			}),
			revert,
			core.Show{When: func() bool { return tab().DiskState == state.DiskChanged }, Then: func(cx *core.Scope) core.Node {
				return row("editor-conflict-overwrite", lucide.Save, locales.FileOverwrite, func() { app.OverwriteOpenFile(app.OpenFilePath.GetUntracked()) })
			}},
			row("editor-close-file", lucide.X, locales.ShellCloseTab, func() { app.Shell.RequestCloseFiles([]string{app.OpenFilePath.GetUntracked()}) }),
		),
	}
}
