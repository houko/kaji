package explorer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// View renders Paseo's Explorer sidebar/sheet: Files (with Git status badges, filter, create/delete), Git Changes, and Workspace Scripts.
type View struct {
	App        *state.AppState
	FullWidth  bool
	WithStripe bool   // Desktop uses the adjacent tool stripe. The mobile sheet owns its own tabs.
	OnNavigate func() // optional callback to close mobile sheet after picking an item
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	// Files tree (Paseo workspace-tree): directory listings load lazily per expanded folder, the root's included.
	listings := core.NewSignalFunc(cx, map[string][]protocol.FileEntry{}, nil)
	// listingSeq numbers the listing requests per folder. Replies can come back out of order, so only the latest request's reply is kept: an older one would put back entries created or deleted since.
	listingSeq := map[string]uint64{}
	expanded := core.NewSignalFunc(cx, map[string]bool{}, nil)
	// failed says why the last read of a folder did not work. The folder stays open with the entries it had, and is read again on request and once the host is back.
	failed := core.NewSignalFunc(cx, map[string]string{}, nil)
	filterQuery := core.NewSignal(cx, "")
	searchResults := core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil)
	searchedQuery := core.NewSignal(cx, "")
	creatingKind := core.NewSignal(cx, "") // "" | "file" | "directory"
	creatingParent := core.NewSignal(cx, "")
	newEntryName := core.NewSignal(cx, "")
	addingFolder := core.NewSignal(cx, false)
	renamingPath := core.NewSignal(cx, "")
	renameDraft := core.NewSignal(cx, "")
	renameError := core.NewSignal(cx, "")
	renameBusy := false
	openMenuPath := core.NewSignal(cx, "")
	// deletingPath is the entry the delete confirmation asks about: the daemon removes it and everything under it for good.
	deletingPath := core.NewSignal(cx, "")
	revealTarget := core.NewSignal(cx, "")
	// cut is the entry that waits for the folder it is to be moved to.
	cut := core.NewSignal(cx, "")
	scrollRef := &core.Ref{}
	contentRef := &core.Ref{}

	setListing := func(rel string, list []protocol.FileEntry) {
		listings.Update(func(prev map[string][]protocol.FileEntry) map[string][]protocol.FileEntry {
			next := make(map[string][]protocol.FileEntry, len(prev)+1)
			for k, v := range prev {
				next[k] = v
			}
			next[rel] = list
			return next
		})
	}
	setFailed := func(rel, reason string) {
		failed.Update(func(prev map[string]string) map[string]string {
			if prev[rel] == reason {
				return prev
			}
			next := maps.Clone(prev)
			if reason == "" {
				delete(next, rel)
			} else {
				next[rel] = reason
			}
			return next
		})
	}
	loadDir := func(rel string) {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if cl == nil || ws == nil {
			return
		}
		cwd := ws.Cwd
		listingSeq[rel]++
		seq := listingSeq[rel]
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			list, err := cl.ListFiles(ctx, cwd, rel)
			app.Scope.Post(func() {
				if ws := app.SelectedWorkspace(); ws == nil || ws.Cwd != cwd || listingSeq[rel] != seq {
					return
				}
				if err != nil {
					why := err.Error()
					if errors.Is(err, context.DeadlineExceeded) {
						why = locales.HostAnswerTimeout(cx)
					}
					setFailed(rel, why)
					return
				}
				setFailed(rel, "")
				setListing(rel, list)
				// The folder's own listing is what tells that a folder in it is gone.
				gone := func(dir string) bool { return missingFrom(list, rel, dir) }
				for dir := range failed.GetUntracked() {
					if gone(dir) {
						setFailed(dir, "")
					}
				}
				expanded.Update(func(prev map[string]bool) map[string]bool {
					for dir := range prev {
						if gone(dir) {
							prev = withoutKey(prev, dir)
						}
					}
					return prev
				})
			})
		}()
	}
	setExpanded := func(open bool, dirs ...string) {
		if len(dirs) == 0 {
			return
		}
		expanded.Update(func(prev map[string]bool) map[string]bool {
			changed := false
			for _, rel := range dirs {
				if prev[rel] != open {
					changed = true
					break
				}
			}
			if !changed {
				return prev
			}
			next := make(map[string]bool, len(prev)+len(dirs))
			for k, v := range prev {
				next[k] = v
			}
			for _, rel := range dirs {
				if open {
					next[rel] = true
				} else {
					delete(next, rel)
				}
			}
			return next
		})
		if open {
			for _, rel := range dirs {
				loadDir(rel)
			}
		}
	}
	// refreshTree reloads the root and every expanded folder.
	refreshTree := func() {
		loadDir("")
		for dir := range expanded.GetUntracked() {
			loadDir(dir)
		}
	}

	cx.Effect(func() {
		if app.ExplorerTab.Get() == "ports" {
			cx.Untrack(func() { app.RefreshListeningPorts() })
		}
	})

	// A new workspace starts with a collapsed tree.
	cx.Effect(func() {
		app.SelectedWorkspaceID.Get()
		cx.Untrack(func() {
			expanded.Set(map[string]bool{})
			listings.Set(map[string][]protocol.FileEntry{})
			failed.Set(map[string]string{})
			filterQuery.Set("")
			renamingPath.Set("")
			addingFolder.Set(false)
			cut.Set("")
		})
	})

	// The tree reloads whenever the workspace file list refreshes, on checkout status changes, so it stays live while sessions edit. That list only fills an empty root: it was read when its refresh started, and refreshes finish out of order, so it can predate entries the explorer itself has listed.
	cx.Effect(func() {
		files := app.WorkspaceFiles.Get()
		cx.Untrack(func() {
			if _, ok := listings.GetUntracked()[""]; !ok && files != nil {
				setListing("", files)
			}
			loadDir("")
			for dir := range expanded.GetUntracked() {
				loadDir(dir)
			}
		})
	})

	connected := core.NewMemo(cx, func() bool { return app.ConnStatus.Get() == "connected" })
	cx.Effect(func() {
		if !connected.Get() {
			return
		}
		cx.Untrack(func() {
			for dir := range failed.GetUntracked() {
				loadDir(dir)
			}
		})
	})

	rows := core.NewMemoFunc(cx, func() []treeRow {
		all, why := listings.Get(), failed.Get()
		if !connected.Get() {
			// The window already says that the host is away, so only a folder with nothing to show says it could not be read.
			why = maps.Clone(why)
			maps.DeleteFunc(why, func(dir, _ string) bool { return all[dir] != nil })
		}
		return buildTreeRows(all, expanded.Get(), why)
	}, nil)

	// Workspace-wide filter backed by the daemon's ranked search, debounced while typing.
	// searchSeq is read from the debounce timer goroutine, so it is atomic.
	var searchSeq atomic.Uint64
	cx.Effect(func() {
		q := strings.TrimSpace(filterQuery.Get())
		cx.Untrack(func() {
			seq := searchSeq.Add(1)
			if q == "" {
				searchResults.Set(nil)
				searchedQuery.Set("")
				return
			}
			cl := app.Client()
			ws := app.SelectedWorkspace()
			if cl == nil || ws == nil {
				return
			}
			cwd := ws.Cwd
			time.AfterFunc(150*time.Millisecond, func() {
				// A newer keystroke superseded this query during the debounce: skip the workspace walk.
				if seq != searchSeq.Load() {
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				list, err := cl.SearchFiles(ctx, cwd, q, 100)
				app.Scope.Post(func() {
					if seq != searchSeq.Load() {
						return
					}
					if err != nil {
						app.NotifyError(err.Error())
						return
					}
					searchResults.Set(list)
					searchedQuery.Set(q)
				})
			})
		})
	})

	// Reveal requests (from the editor) clear the filter, expand every ancestor, and scroll the row into view once it renders.
	cx.Effect(func() {
		target := app.RevealFilePath.Get()
		if target == "" {
			return
		}
		cx.Untrack(func() {
			app.RevealFilePath.Set("")
			filterQuery.Set("")
			// A trailing slash reveals a folder opened.
			expandSelf := strings.HasSuffix(target, "/")
			target = strings.TrimSuffix(target, "/")
			parts := strings.Split(target, "/")
			dirs := make([]string, 0, len(parts))
			for i := 1; i < len(parts); i++ {
				dirs = append(dirs, strings.Join(parts[:i], "/"))
			}
			if extra := app.ExtraDirOf(target); extra != "" {
				// What is above a further folder is not in the tree.
				dirs = slices.DeleteFunc(dirs, func(dir string) bool { return len(dir) < len(extra) })
			}
			if expandSelf {
				dirs = append(dirs, target)
			}
			setExpanded(true, dirs...)
			revealTarget.Set(target)
		})
	})

	// startCreate asks for the name of a new entry in the last of the folders of the row it was picked on, or in the root without one.
	startCreate := func(kind string, dirs ...string) {
		parent := ""
		if len(dirs) > 0 {
			parent = dirs[len(dirs)-1]
		}
		creatingKind.Set(kind)
		creatingParent.Set(parent)
		newEntryName.Set("")
		setExpanded(true, dirs...)
	}

	createEntry := func() {
		name := strings.TrimSpace(newEntryName.GetUntracked())
		kind := creatingKind.GetUntracked()
		parent := creatingParent.GetUntracked()
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if name == "" || kind == "" || cl == nil || ws == nil {
			return
		}
		newEntryName.Set("")
		creatingKind.Set("")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			rel, err := cl.CreateFileEntry(ctx, ws.Cwd, parent, name, kind)
			if err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				loadDir(parent)
				if kind == "file" {
					app.OpenFile(rel)
				}
				revealTarget.Set(rel)
			})
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}()
	}

	duplicateEntry := func(e protocol.FileEntry) {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if cl == nil || ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			rel, err := cl.DuplicateFileEntry(ctx, ws.Cwd, e.Path)
			if err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				loadDir(parentDir(e.Path))
				// The copy splits a row that merges folders, and shows inside the ones above it.
				dirs := rowDirs(e)
				setExpanded(true, dirs[:len(dirs)-1]...)
				revealTarget.Set(rel)
				app.NotifyInfo(locales.ExplorerDuplicated(cx, rel))
			})
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}()
	}

	submitRename := func() {
		oldRel := strings.TrimSpace(renamingPath.GetUntracked())
		newRel := strings.TrimSpace(renameDraft.GetUntracked())
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if renameBusy {
			return
		}
		if oldRel == "" || newRel == "" || oldRel == newRel || cl == nil || ws == nil {
			renamingPath.Set("")
			return
		}
		renameBusy = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := cl.RenameFile(ctx, ws.Cwd, oldRel, newRel)
			app.Scope.Post(func() {
				renameBusy = false
				// Another workspace may be on screen by now, with a file of the same path.
				here := app.SelectedWorkspaceID.GetUntracked() == ws.ID
				asking := here && renamingPath.GetUntracked() == oldRel
				if err != nil {
					// The name stays to be corrected, unless the field is gone.
					if asking {
						renameError.Set(err.Error())
					} else {
						app.NotifyError(err.Error())
					}
					return
				}
				if asking {
					renamingPath.Set("")
				}
				if here {
					app.FollowMovedFile(oldRel, newRel)
				}
				app.NotifyInfo(locales.ExplorerRenamed(cx, newRel))
				refreshTree()
			})
			if err == nil {
				app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
		}()
	}

	deleteEntry := func(rel string) {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if rel == "" || cl == nil || ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cl.DeleteFile(ctx, ws.Cwd, rel); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				for _, t := range app.OpenFiles.GetUntracked() {
					if t.Path == rel || strings.HasPrefix(t.Path, rel+"/") {
						app.CloseOpenFile(t.Path)
					}
				}
				app.NotifyInfo(locales.ExplorerDeleted(cx, rel))
				refreshTree()
			})
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}()
	}

	openEntry := func(e protocol.FileEntry) {
		if e.IsDir {
			setExpanded(!rowOpen(e, expanded.GetUntracked()), rowDirs(e)...)
			return
		}
		app.OpenFile(e.Path)
		if v.OnNavigate != nil {
			v.OnNavigate()
		}
	}

	attachToChat := func(e protocol.FileEntry) {
		ws := app.SelectedWorkspace()
		fullPath := e.Path
		if ws != nil {
			fullPath = state.FullPath(*ws, e.Path)
		}
		app.PendingAttachments.Update(func(prev []protocol.SessionAttachment) []protocol.SessionAttachment {
			return append(append([]protocol.SessionAttachment(nil), prev...), protocol.SessionAttachment{
				Type: "file",
				Name: e.Name,
				Path: fullPath,
			})
		})
		app.ActivePane.Set(state.PaneChat)
		app.NotifyInfo(locales.ExplorerAttached(cx, e.Name))
		if v.OnNavigate != nil {
			v.OnNavigate()
		}
	}

	gitBadgeColor := func(st string) core.Color {
		switch st {
		case "A", "?":
			return theme.StatusSuccess(cx.Dark())
		case "D":
			return theme.StatusDanger(cx.Dark())
		default:
			return theme.StatusWarning(cx.Dark())
		}
	}

	added := func(dirs []string) func([]string) {
		return func(paths []string) {
			if len(dirs) == 0 {
				loadDir("")
			}
			setExpanded(true, dirs...)
			if strings.TrimSpace(filterQuery.GetUntracked()) == "" {
				revealTarget.Set(paths[0])
			}
		}
	}
	pickFiles := func(dirs ...string) {
		cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: locales.ExplorerAddFiles(cx)}, func(files []core.File, err error) {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			if len(files) > 0 {
				app.AddFiles(lastDir(dirs), files, added(dirs))
			}
		})
	}
	moved := func(paths []string) {
		refreshTree()
		app.RevealFilePath.Set(paths[0])
	}
	move := func(rel, dir string) {
		cut.Set("")
		app.MoveFiles([]string{rel}, dir, moved)
	}
	drop := fileDrop{over: core.NewSignal(cx, dropPlace{}), move: move, add: func(uris []string, dirs ...string) {
		app.ExplorerTab.Set("files")
		if own := app.OwnFiles(uris); len(own) > 0 {
			app.MoveFiles(own, lastDir(dirs), moved)
			return
		}
		app.DropFiles(lastDir(dirs), uris, added(dirs))
	}}

	rootStyle := core.Style{
		Width:      core.Pt(256),
		FlexShrink: core.NoShrink,
		Borders:    core.Edges{Left: 1},
	}
	if v.FullWidth {
		rootStyle = core.Style{
			FlexGrow:  1,
			MinHeight: core.Pt(0),
			MinWidth:  core.Pt(0),
		}
	}

	rootStyle.Animated = motion.Swap(cx, func() { app.ExplorerTab.Get() })
	motion.Reflow(cx, func() { renamingPath.Get(); creatingKind.Get(); addingFolder.Get() })
	dragEnter, dragLeave, dropFiles := drop.into("")
	// A mouse drags a row, where a finger scrolls.
	desktop := cx.Env().Idiom() == core.IdiomDesktop
	panel := core.View{
		TestID:          "right-explorer",
		Style:           rootStyle,
		OnFileDragEnter: dragEnter,
		OnFileDragLeave: dragLeave,
		OnFileDrop:      dropFiles,
		StyleFunc: func() core.Style {
			if v.FullWidth {
				return core.Style{Background: colors.Surface()}
			}
			return core.Style{
				Background:   theme.SidebarSurface(cx),
				BorderColors: core.EdgeColors{Left: colors.Line()},
			}
		},
		Children: []core.Node{
			motion.QuietSky(colors.Accent),
			// A single title identifies the active desktop tool. Only the phone sheet needs inline tabs.
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 8),
					Borders:        core.Edges{Bottom: 1},
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						model := "pane-editor"
						if app.ExplorerTab.Get() == "ports" {
							model = "relay"
						}
						return motion.Miniature(model, 42, 36)
					}),
					core.Show{When: func() bool { return v.WithStripe }, Then: func(cx *core.Scope) core.Node {
						return core.Text{TestID: "explorer-title", ContentFunc: func() string {
							if app.ExplorerTab.Get() == "ports" {
								return locales.ExplorerPorts(cx)
							}
							return locales.ExplorerFiles(cx)
						}, MaxLines: 1, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FontWeight: ui.Medium, FontSize: 12.5, Padding: core.Edges{Left: 4}}, StyleFunc: theme.Colored(colors.Text)}
					}, Else: func(cx *core.Scope) core.Node {
						return core.Scroll{
							Horizontal: true,
							Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Style: core.Style{Direction: core.Row, Gap: 3},
									Children: []core.Node{
										tabBtn(cx, app, "files", func() string { return locales.ExplorerFiles(cx) }),
										tabBtn(cx, app, "ports", func() string { return locales.ExplorerPorts(cx) }),
									},
								},
							},
						}
					}},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 2},
						Children: []core.Node{
							motion.IconButton{
								Icon:      lucide.RefreshCw,
								Size:      24,
								LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
								OnPress: func() {
									if ws := app.SelectedWorkspace(); ws != nil {
										refreshTree()
										app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
									}
								},
							},
							core.Show{When: func() bool { return v.WithStripe }, Then: func(cx *core.Scope) core.Node {
								return motion.IconButton{TestID: "btn-toggle-explorer", Icon: lucide.Minus, Size: 24,
									LabelFunc: func() string { return locales.ExplorerToggle(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "sidebar.toggle.right"),
									OnPress: func() { app.ExplorerOpen.Set(false) },
								}
							}},
						},
					},
				},
			},

			// The checkout's changes are the Review pane's; one line counts them and opens it.
			changesLink(cx, app, v.OnNavigate),
			fileCopies(cx, app),
			dropHint(cx, app, drop.over.Get),

			// Body
			core.Scroll{
				Ref:   scrollRef,
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Ref:   contentRef,
						Style: core.Style{Padding: core.All(8), Gap: 4},
						Children: []core.Node{
							// Files tab
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "files" },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
											Children: []core.Node{
												motion.Input{
													TestID:          "explorer-filter-input",
													Value:           filterQuery.Get,
													OnChange:        filterQuery.Set,
													PlaceholderFunc: func() string { return locales.ExplorerFilterFiles(cx) },
													LabelFunc:       func() string { return locales.ExplorerFilterFiles(cx) },
													Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(28), FontSize: 12},
												},
												motion.IconButton{
													TestID:    "btn-explorer-new-file",
													Icon:      lucide.FilePlus,
													Size:      26,
													LabelFunc: func() string { return locales.ExplorerNewFile(cx) },
													OnPress: func() {
														if creatingKind.GetUntracked() == "file" && creatingParent.GetUntracked() == "" {
															creatingKind.Set("")
															return
														}
														startCreate("file")
													},
												},
												motion.IconButton{
													TestID:    "btn-explorer-new-folder",
													Icon:      lucide.FolderPlus,
													Size:      26,
													LabelFunc: func() string { return locales.ExplorerNewFolder(cx) },
													OnPress: func() {
														if creatingKind.GetUntracked() == "directory" && creatingParent.GetUntracked() == "" {
															creatingKind.Set("")
															return
														}
														startCreate("directory")
													},
												},
												motion.IconButton{
													TestID:    "btn-explorer-add-files",
													Icon:      lucide.Upload,
													Size:      26,
													LabelFunc: func() string { return locales.ExplorerAddFiles(cx) },
													OnPress:   func() { pickFiles() },
												},
												core.Show{When: app.CanAddFolders, Then: func(cx *core.Scope) core.Node {
													return motion.IconButton{
														TestID:    "btn-explorer-add-folder",
														Icon:      lucide.FolderSymlink,
														Size:      26,
														LabelFunc: func() string { return locales.ExplorerAddFolder(cx) },
														OnPress:   func() { addingFolder.Update(func(on bool) bool { return !on }) },
													}
												}},
											},
										},
										core.Show{When: addingFolder.Get, Then: func(cx *core.Scope) core.Node { return addFolderBar(cx, app, addingFolder) }},
										core.Show{
											When: func() bool { return creatingKind.Get() != "" },
											Then: func(cx *core.Scope) core.Node {
												placeholder := func() string {
													if creatingKind.Get() == "directory" {
														return locales.ExplorerNewFolder(cx)
													}
													return "filename.go"
												}
												return core.View{
													TestID: "explorer-create-bar",
													Style:  core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter},
													Children: []core.Node{
														core.Show{
															When: func() bool { return creatingParent.Get() != "" },
															Then: func(cx *core.Scope) core.Node {
																return core.Text{
																	ContentFunc: func() string { return creatingParent.Get() + "/" },
																	MaxLines:    1,
																	Style:       core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
																	StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
																}
															},
														},
														motion.Input{
															TestID:          "explorer-new-file-input",
															Value:           newEntryName.Get,
															OnChange:        newEntryName.Set,
															PlaceholderFunc: placeholder,
															LabelFunc:       placeholder,
															OnSubmit:        func(string) { createEntry() },
															Style:           core.Style{FlexGrow: 1, Height: core.Pt(28), FontSize: 12},
														},
														motion.Action{
															TestID:   "explorer-create-submit",
															TextFunc: func() string { return locales.ActionCreate(cx) },
															Variant:  ui.ButtonPrimary,
															Size:     ui.SizeSmall,
															OnPress:  createEntry,
														},
														motion.IconButton{
															Icon:    lucide.X,
															Size:    22,
															Label:   locales.ActionCancel(cx),
															OnPress: func() { creatingKind.Set("") },
														},
													},
												}
											},
										},
										core.Show{
											When: func() bool { return renamingPath.Get() != "" },
											Then: func(cx *core.Scope) core.Node {
												bar := core.View{
													TestID: "explorer-rename-bar",
													Style:  core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter},
													Children: []core.Node{
														motion.Input{
															TestID:   "explorer-rename-input",
															Value:    renameDraft.Get,
															OnChange: renameDraft.Set,
															OnSubmit: func(string) { submitRename() },
															Style:    core.Style{FlexGrow: 1, Height: core.Pt(28), FontSize: 12},
														},
														motion.Action{
															TextFunc: func() string { return locales.ActionSave(cx) },
															Variant:  ui.ButtonPrimary,
															Size:     ui.SizeSmall,
															OnPress:  submitRename,
														},
														motion.IconButton{
															Icon:    lucide.X,
															Size:    22,
															Label:   locales.ActionCancel(cx),
															OnPress: func() { renamingPath.Set("") },
														},
													},
												}
												return core.Group{bar, core.Show{
													When: func() bool { return renameError.Get() != "" },
													Then: func(cx *core.Scope) core.Node {
														return core.View{TestID: "explorer-rename-error", Style: core.Style{Padding: core.Symmetric(4, 0)}, Children: []core.Node{theme.Textf(renameError.Get, 12, ui.Regular, colors.Danger)}}
													},
												}}
											},
										},
										cutStrip(cx, cut, move),
										core.Show{
											When: func() bool { return strings.TrimSpace(filterQuery.Get()) == "" },
											Then: func(cx *core.Scope) core.Node {
												return core.Each(rows.Get, treeRow.key,
													func(cx *core.Scope, item func() treeRow, _ func() int) core.Node {
														if item().Entry == nil {
															return unreadRow(cx, item, func(dir string) {
																// The folder may be gone, which the one above it knows.
																if dir != "" {
																	loadDir(parentDir(dir))
																}
																loadDir(dir)
															})
														}
														return explorerRow(cx, rowDeps{
															app:          app,
															row:          item,
															open:         func(e protocol.FileEntry) bool { return rowOpen(e, expanded.Get()) },
															openMenuPath: openMenuPath,
															revealTarget: revealTarget,
															scrollRef:    scrollRef,
															contentRef:   contentRef,
															gitColor:     gitBadgeColor,
															onOpen:       openEntry,
															onAttach:     attachToChat,
															onCreate:     startCreate,
															onAddFiles:   pickFiles,
															drop:         drop,
															cut:          cut,
															dragged:      desktop && !core.Untracked(cx, app.FilesOnThisDevice),
															onDuplicate:  duplicateEntry,
															onRename: func(e protocol.FileEntry) {
																renamingPath.Set(e.Path)
																renameDraft.Set(e.Path)
																renameError.Set("")
															},
															onDelete: deletingPath.Set,
														})
													})
											},
											Else: func(cx *core.Scope) core.Node {
												return core.Show{
													When: func() bool {
														return len(searchResults.Get()) == 0 && searchedQuery.Get() == strings.TrimSpace(filterQuery.Get())
													},
													Then: func(cx *core.Scope) core.Node {
														return core.View{
															TestID:   "explorer-no-matches",
															Style:    core.Style{Padding: core.All(12), AlignItems: core.AlignCenter},
															Children: []core.Node{theme.Textf(func() string { return locales.ExplorerNoMatches(cx) }, 12, ui.Regular, colors.Muted)},
														}
													},
													Else: func(cx *core.Scope) core.Node {
														return core.Each(searchResults.Get, func(e protocol.FileEntry) string { return e.Path },
															func(cx *core.Scope, item func() protocol.FileEntry, _ func() int) core.Node {
																e := item()
																icon := lucide.FileText
																if e.IsDir {
																	icon = lucide.Folder
																}
																return motion.Button{
																	TestID: "explorer-result-" + e.Name,
																	Label:  e.Path,
																	OnPress: func(core.PressEvent) {
																		if e.IsDir {
																			app.RevealInExplorer(e.Path + "/")
																			return
																		}
																		app.OpenFile(e.Path)
																		app.RevealInExplorer(e.Path)
																		if v.OnNavigate != nil {
																			v.OnNavigate()
																		}
																	},
																	Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(5, 8), CornerRadius: 6, MinWidth: core.Pt(0)},
																	StyleFunc: func() core.Style {
																		if !e.IsDir && app.OpenFilePath.Get() == e.Path {
																			return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
																		}
																		return core.Style{Color: colors.Muted()}
																	},
																	Children: []core.Node{
																		theme.Icon(icon, 14, theme.Inherited),
																		core.Text{Content: e.Name, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexShrink: core.NoShrink}},
																		core.Text{
																			Content:   parentDir(e.Path),
																			MaxLines:  1,
																			Style:     core.Style{FontSize: 11, FlexShrink: core.Shrink(1)},
																			StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} },
																		},
																	},
																}
															})
													},
												}
											},
										},
									}
								},
							},

							// Ports tab (Orca-style live TCP listener discovery + 1-click preview)
							core.Show{
								When: func() bool { return app.ExplorerTab.Get() == "ports" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "explorer-ports-panel",
										Style:  core.Style{Gap: 6},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(2, 4)},
												Children: []core.Node{
													theme.Textf(func() string { return fmt.Sprintf("%s (%d)", locales.ExplorerPorts(cx), len(app.ListeningPorts.Get())) }, 11.5, ui.Medium, colors.Muted),
													motion.IconButton{
														TestID:    "btn-explorer-ports-refresh",
														Icon:      lucide.RefreshCw,
														Size:      22,
														LabelFunc: func() string { return locales.UsageRefresh(cx) },
														OnPress:   func() { app.RefreshListeningPorts() },
													},
												},
											},
											core.Show{
												When: func() bool { return len(app.ListeningPorts.Get()) == 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style:    core.Style{Padding: core.All(12), AlignItems: core.AlignCenter},
														Children: []core.Node{theme.Textf(func() string { return locales.ExplorerPortsEmpty(cx) }, 11.5, ui.Regular, colors.Muted)},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Each(app.ListeningPorts.Get, func(p protocol.ListeningPort) string { return fmt.Sprintf("%d:%d", p.Port, p.PID) },
														func(cx *core.Scope, item func() protocol.ListeningPort, _ func() int) core.Node {
															p := item()
															return core.View{
																TestID: fmt.Sprintf("explorer-port-%d", p.Port),
																Style: core.Style{
																	Padding:      core.Symmetric(7, 8),
																	CornerRadius: 8,
																	BorderWidth:  1,
																	Gap:          4,
																},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
																				Children: []core.Node{
																					core.View{
																						Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink},
																						StyleFunc: func() core.Style { return core.Style{Background: theme.DotSuccess(cx.Dark())} },
																					},
																					core.Text{
																						Content:   fmt.Sprintf(":%d", p.Port),
																						Style:     core.Style{FontFamily: ui.Mono, FontSize: 12, FontWeight: core.FontWeightSemibold},
																						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
																					},
																					core.Text{
																						Content:   p.Process,
																						MaxLines:  1,
																						Style:     core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
																						StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{Direction: core.Row, Gap: 3, FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					motion.Action{
																						TestID:   fmt.Sprintf("btn-port-preview-%d", p.Port),
																						TextFunc: func() string { return locales.ExplorerPortsPreview(cx) },
																						Variant:  ui.ButtonSecondary,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							app.OpenURLInBrowser(p.URL)
																							if v.OnNavigate != nil {
																								v.OnNavigate()
																							}
																						},
																					},
																					motion.IconButton{
																						Icon:      lucide.Copy,
																						Size:      22,
																						LabelFunc: func() string { return locales.ExplorerCopyURL(cx) },
																						OnPress: func() {
																							cx.SetClipboard(p.URL)
																							app.NotifyInfo(locales.ShellCopied(cx, p.URL))
																						},
																					},
																				},
																			},
																		},
																	},
																},
															}
														})
												},
											},
										},
									}
								},
							},
						},
					},
				},
			},

			// Delete removes the entry from disk, a folder with everything in it, so it asks first.
			motion.AlertDialog{
				TestID:          "explorer-delete-confirm",
				Open:            func() bool { return deletingPath.Get() != "" },
				TitleFunc:       func() string { return locales.ConfirmDeleteTitle(cx) },
				DescriptionFunc: func() string { return deletingPath.Get() + "\n" + locales.ConfirmDeleteDesc(cx) },
				OnOpenChange: func(open bool, _ base.Reason) {
					if !open {
						deletingPath.Set("")
					}
				},
				Actions: []ui.AlertAction{
					{
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Role:     core.AlertCancel,
						Variant:  ui.ButtonGhost,
						OnPress:  func() { deletingPath.Set("") },
					},
					{
						TestID:   "explorer-delete-confirm-run",
						TextFunc: func() string { return locales.ActionDelete(cx) },
						Role:     core.AlertDestructive,
						Variant:  ui.ButtonDanger,
						OnPress: func() {
							rel := deletingPath.GetUntracked()
							deletingPath.Set("")
							deleteEntry(rel)
						},
					},
				},
			},
		},
	}
	if !desktop {
		return panel
	}
	return dragdrop.Area{Children: []core.Node{drop.moveTarget(panel, "", "")}}
}

// ToolStripe stays on the same edge as its tool windows, including while they are hidden.
func ToolStripe(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	button := func(id string, icon func() *core.SVG, label func(*core.Scope) string) core.Node {
		active := func() bool { return app.ExplorerOpen.Get() && app.ExplorerTab.Get() == id }
		return motion.Button{TestID: "explorer-tab-" + id, Selected: active, LabelFunc: func() string { return label(cx) }, Children: []core.Node{motion.Crest(icon, 34, active)},
			OnPress: func(core.PressEvent) {
				if app.ExplorerOpen.GetUntracked() && app.ExplorerTab.GetUntracked() == id {
					app.ExplorerOpen.Set(false)
					return
				}
				cx.Batch(func() {
					app.ExplorerTab.Set(id)
					app.ExplorerOpen.Set(true)
				})
			},
		}
	}
	return core.View{
		TestID: "right-tool-stripe",
		Style:  core.Style{Width: core.Pt(40), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 4}, Borders: core.Edges{Left: 1}, Gap: 4},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Left: colors.Line()}}
		},
		Children: []core.Node{
			button("files", lucide.FolderTree, locales.ExplorerFiles),
			button("ports", lucide.Network, locales.ExplorerPorts),
		},
	}
}

func tabBtn(cx *core.Scope, app *state.AppState, id string, label func() string) core.Node {
	colors := ui.ColorsOf(cx)
	active := func() bool { return app.ExplorerTab.Get() == id }
	return motion.Button{
		TestID:    "explorer-tab-" + id,
		LabelFunc: label,
		OnPress:   func(core.PressEvent) { app.ExplorerTab.Set(id) },
		Style:     core.Style{Padding: core.Symmetric(4, 6), CornerRadius: 6},
		StyleFunc: func() core.Style {
			if active() {
				return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{
			core.Text{ContentFunc: label, Style: core.Style{FontSize: 12}},
		},
	}
}

// treeRow is an entry, or without one the notice that the folder Dir could not be read, for the reason Failed.
type treeRow struct {
	Entry       *protocol.FileEntry
	Depth       int
	Dir, Failed string
}

// rowKey is what a row is built with. The name and the depth of a path change when folders above it merge into one row or split.
type rowKey struct {
	path, name string
	depth      int
}

func (r treeRow) key() rowKey {
	if r.Entry == nil {
		// No entry is without a name.
		return rowKey{path: r.Dir, depth: r.Depth}
	}
	return rowKey{r.Entry.Path, r.Entry.Name, r.Depth}
}

// rowDirs lists the folders a row stands for, outermost first. The daemon merges a folder whose only entry is another folder into one row, named "a/b", and all of them expand and collapse together so the tree keeps its shape when one gets a second entry.
func rowDirs(e protocol.FileEntry) []string {
	n := strings.Count(e.Name, "/")
	dirs := make([]string, n+1)
	cur := e.Path
	for i := n; i >= 0; i-- {
		dirs[i] = cur
		if i > 0 {
			cur = parentDir(cur)
		}
	}
	return dirs
}

// buildTreeRows flattens the visible directory tree into rows with pre-allocated capacity.
func buildTreeRows(all map[string][]protocol.FileEntry, open map[string]bool, failed map[string]string) []treeRow {
	root := all[""]
	if len(open) == 0 && len(failed) == 0 {
		out := make([]treeRow, len(root))
		for i := range root {
			out[i] = treeRow{Entry: &root[i]}
		}
		return out
	}
	capOut := len(root) + len(failed)
	if len(all) <= len(open) {
		for dir, list := range all {
			if dir != "" && open[dir] {
				capOut += len(list)
			}
		}
	} else {
		for dir := range open {
			if dir != "" {
				capOut += len(all[dir])
			}
		}
	}
	out := make([]treeRow, 0, capOut)
	return walkTreeRows(out, all, open, failed, "", 0)
}

func walkTreeRows(out []treeRow, all map[string][]protocol.FileEntry, open map[string]bool, failed map[string]string, dir string, depth int) []treeRow {
	if why := failed[dir]; why != "" {
		out = append(out, treeRow{Depth: depth, Dir: dir, Failed: why})
	}
	entries := all[dir]
	for i := range entries {
		e := &entries[i]
		out = append(out, treeRow{Entry: e, Depth: depth})
		if e.IsDir && rowOpenPtr(e, open) {
			out = walkTreeRows(out, all, open, failed, e.Path, depth+1)
		}
	}
	return out
}

// missingFrom reports whether dir lies under the folder parent but in none of the folders list has, the entries of parent. An entry can stand for several folders, each holding only the next.
func missingFrom(list []protocol.FileEntry, parent, dir string) bool {
	if dir == parent || parent != "" && !strings.HasPrefix(dir, parent+"/") {
		return false
	}
	return !slices.ContainsFunc(list, func(e protocol.FileEntry) bool {
		return e.IsDir && (strings.HasPrefix(dir+"/", e.Path+"/") || strings.HasPrefix(e.Path, dir+"/"))
	})
}

// rowOpen reports whether a row shows what is inside it: a folder with every folder merged into its row expanded.
func rowOpen(e protocol.FileEntry, expanded map[string]bool) bool {
	return rowOpenPtr(&e, expanded)
}

func rowOpenPtr(e *protocol.FileEntry, expanded map[string]bool) bool {
	if !e.IsDir || !expanded[e.Path] {
		return false
	}
	idx := strings.IndexByte(e.Name, '/')
	if idx < 0 {
		return true
	}
	if off := len(e.Path) - len(e.Name); off >= 0 && e.Path[off:] == e.Name {
		for i := idx; i < len(e.Name); i++ {
			if e.Name[i] == '/' {
				if !expanded[e.Path[:off+i]] {
					return false
				}
			}
		}
		return true
	}
	cur := e.Path
	for i := idx; i < len(e.Name); i++ {
		if e.Name[i] == '/' {
			cur = parentDir(cur)
			if !expanded[cur] {
				return false
			}
		}
	}
	return true
}

// rowHasDir reports whether target equals e.Path or any ancestor folder merged into e's row, without allocating.
func rowHasDir(e protocol.FileEntry, target string) bool {
	if target == e.Path {
		return true
	}
	if len(target) >= len(e.Path) {
		return false
	}
	if len(target) == 0 {
		idx := strings.IndexByte(e.Name, '/')
		if idx < 0 {
			return false
		}
		return strings.Count(e.Name[idx:], "/") > strings.Count(e.Path, "/")
	}
	if e.Path[len(target)] != '/' || !strings.HasPrefix(e.Path, target) {
		return false
	}
	idx := strings.IndexByte(e.Name, '/')
	if idx < 0 {
		return false
	}
	return strings.Count(e.Path[len(target):], "/") <= strings.Count(e.Name[idx:], "/")
}

// unreadRow says under a folder that it could not be read, with the reason on hover; pressing it reads the folder again.
func unreadRow(cx *core.Scope, row func() treeRow, retry func(dir string)) core.Node {
	colors := ui.ColorsOf(cx)
	r := row()
	text := func() string { return locales.ExplorerReadFailed(cx) + " · " + locales.GitReadRetry(cx) }
	return ui.Tooltip{TextFunc: func() string { return row().Failed }, Trigger: motion.Button{
		TestID:    "explorer-unread",
		LabelFunc: func() string { return text() + ": " + row().Failed },
		OnPress:   func(core.PressEvent) { retry(r.Dir) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, CornerRadius: 6, MinWidth: core.Pt(0),
			Padding: core.Edges{Top: 5, Bottom: 5, Right: 8, Left: core.Points(20 + 12*r.Depth)}},
		StyleFunc: theme.Colored(colors.Muted),
		Children: []core.Node{
			theme.Icon(lucide.RefreshCw, 13, theme.Inherited),
			core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1)}},
		},
	}}
}

type rowDeps struct {
	app          *state.AppState
	row          func() treeRow
	open         func(protocol.FileEntry) bool
	openMenuPath *core.Signal[string]
	revealTarget *core.Signal[string]
	scrollRef    *core.Ref
	contentRef   *core.Ref
	gitColor     func(string) core.Color
	onOpen       func(protocol.FileEntry)
	onAttach     func(protocol.FileEntry)
	onCreate     func(kind string, dirs ...string)
	onAddFiles   func(dirs ...string)
	drop         fileDrop
	cut          *core.Signal[string]
	dragged      bool // the row is dragged within the tree; one of this device leaves the app as a file and comes back as one
	onDuplicate  func(protocol.FileEntry)
	onRename     func(protocol.FileEntry)
	onDelete     func(string)
}

// explorerRow renders one tree row: indentation by depth, a chevron for folders, Git badge, and the actions menu.
func explorerRow(cx *core.Scope, d rowDeps) core.Node {
	colors := ui.ColorsOf(cx)
	app := d.app
	r0 := d.row()
	e := *r0.Entry
	depth := r0.Depth
	// The mark changes while the row stays, so it is read from the row's current entry.
	gitState := func() string { return d.row().Entry.GitState }
	rowRef := &core.Ref{}

	// Scroll a revealed row into view once it is laid out.
	cx.Effect(func() {
		if target := d.revealTarget.Get(); target == "" || !rowHasDir(e, target) {
			return
		}
		cx.Untrack(func() {
			rowRef.Measure(func(_, page core.Bounds, ok bool) {
				if !ok {
					return
				}
				if content, ok := d.contentRef.Bounds(); ok {
					d.scrollRef.ScrollTo(core.Point{Y: max(page.Origin.Y-content.Origin.Y-48, 0)}, true)
				}
				if rowHasDir(e, d.revealTarget.GetUntracked()) {
					d.revealTarget.Set("")
				}
			})
		})
	})

	icon := lucide.FileText
	if e.IsDir {
		icon = lucide.Folder
	}
	if e.Extra {
		icon = lucide.FolderSymlink
	}
	// A long row of merged folders keeps the end in sight, the folder it opens.
	ellipsize := core.EllipsizeTail
	if strings.Contains(e.Name, "/") {
		ellipsize = core.EllipsizeHead
	}
	isOpen := core.NewMemo(cx, func() bool { return d.open(e) }).Get
	isSelected := core.NewMemo(cx, func() bool { return !e.IsDir && app.OpenFilePath.Get() == e.Path }).Get
	menuOpen := core.NewMemo(cx, func() bool { return d.openMenuPath.Get() == e.Path }).Get
	takes := core.NewMemo(cx, func() bool { over := d.drop.over.Get(); return e.IsDir && over.on && over.dir == e.Path }).Get
	dragEnter, dragLeave, dropFiles := d.drop.into(e.Path, dropDirs(e)...)
	isCut := core.NewMemo(cx, func() bool { return d.cut.Get() == e.Path }).Get
	var dragOut core.DesktopViewProps
	if !e.Extra {
		dragOut = app.DragOut(func() string { return e.Path })
	}
	row := core.View{
		Ref:   rowRef,
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
		StyleFunc: func() core.Style {
			if isCut() {
				return core.Style{Opacity: core.Alpha(.5)}
			}
			return core.Style{}
		},
		OnFileDragEnter: dragEnter,
		OnFileDragLeave: dragLeave,
		OnFileDrop:      dropFiles,
		Children: []core.Node{
			motion.Button{
				TestID:  "explorer-file-" + e.Name,
				Label:   e.Name,
				OnPress: func(core.PressEvent) { d.onOpen(e) },
				Desktop: dragOut,
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            6,
					Padding:        core.Edges{Top: 5, Bottom: 5, Right: 8, Left: core.Points(4 + 12*depth)},
					CornerRadius:   6,
					FlexGrow:       1,
					MinWidth:       core.Pt(0),
				},
				StyleFunc: func() core.Style {
					if takes() {
						return core.Style{Background: ui.Alpha(colors.Accent(), .15), Color: colors.Text()}
					}
					if isSelected() {
						return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
					}
					return core.Style{Color: colors.Muted()}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return e.IsDir },
								Then: func(cx *core.Scope) core.Node {
									return motion.Reveal{
										When: isOpen,
										Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronDown, 12, theme.Inherited) },
										Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 12, theme.Inherited) },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{Style: core.Style{Width: core.Pt(12), FlexShrink: core.NoShrink}}
								},
							},
							theme.Icon(icon, 14, theme.Inherited),
							core.Text{Content: e.Name, MaxLines: 1, EllipsizeMode: ellipsize, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), Margin: core.Edges{Left: 3}}},
						},
					},
					core.Show{
						When: func() bool { return gitState() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: gitState,
								Style:       core.Style{FontSize: 11, FontFamily: ui.Mono, FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink},
								StyleFunc:   func() core.Style { return core.Style{Color: d.gitColor(gitState())} },
							}
						},
					},
				},
			},
			motion.Menu{
				TestID: "explorer-menu-" + e.Name,
				Open:   menuOpen,
				OnOpenChange: func(open bool, _ base.Reason) {
					if open {
						d.openMenuPath.Set(e.Path)
					} else if d.openMenuPath.GetUntracked() == e.Path {
						d.openMenuPath.Set("")
					}
				},
				Trigger: ui.Button{
					Icon:    lucide.Ellipsis,
					Variant: ui.ButtonGhost,
					Size:    ui.SizeSmall,
					Label:   locales.ExplorerEntryActions(cx, e.Name),
					Style:   core.Style{Padding: core.All(3), MinWidth: core.Pt(20), Height: core.Pt(22)},
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return e.IsDir },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								motion.MenuItem{
									TestID:   "explorer-new-file-in-" + e.Name,
									TextFunc: func() string { return locales.ExplorerNewFile(cx) },
									Icon:     lucide.FilePlus,
									OnSelect: func() {
										d.openMenuPath.Set("")
										d.onCreate("file", rowDirs(e)...)
									},
								},
								motion.MenuItem{
									TestID:   "explorer-new-folder-in-" + e.Name,
									TextFunc: func() string { return locales.ExplorerNewFolder(cx) },
									Icon:     lucide.FolderPlus,
									OnSelect: func() {
										d.openMenuPath.Set("")
										d.onCreate("directory", rowDirs(e)...)
									},
								},
								motion.MenuItem{
									TestID:   "explorer-add-files-in-" + e.Name,
									TextFunc: func() string { return locales.ExplorerAddFiles(cx) },
									Icon:     lucide.Upload,
									OnSelect: func() {
										d.openMenuPath.Set("")
										d.onAddFiles(rowDirs(e)...)
									},
								},
								ui.MenuSeparator{},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return motion.MenuItem{
								TextFunc: func() string { return locales.ExplorerAttachChat(cx) },
								Icon:     lucide.Paperclip,
								OnSelect: func() {
									d.openMenuPath.Set("")
									d.onAttach(e)
								},
							}
						},
					},
					motion.MenuItem{
						TextFunc: func() string { return locales.ExplorerCopyPath(cx) },
						Icon:     lucide.Copy,
						OnSelect: func() {
							d.openMenuPath.Set("")
							cx.SetClipboard(e.Path)
							app.NotifyInfo(locales.ShellCopied(cx, e.Path))
						},
					},
					core.Show{
						When: app.FilesOnThisDevice,
						Then: func(cx *core.Scope) core.Node {
							return motion.MenuItem{
								TestID:   "explorer-reveal-" + e.Name,
								TextFunc: func() string { return locales.ExplorerRevealFinder(cx) },
								Icon:     lucide.FolderOpen,
								OnSelect: func() {
									d.openMenuPath.Set("")
									app.RevealInFileManager(e.Path)
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							if e.IsDir {
								return nil
							}
							return motion.MenuItem{
								TestID: "explorer-save-" + e.Name,
								TextFunc: func() string {
									if cx.Env().Idiom() != core.IdiomDesktop {
										return locales.ExplorerSaveToDevice(cx)
									}
									return locales.ExplorerSaveToComputer(cx)
								},
								Icon: lucide.Download,
								OnSelect: func() {
									d.openMenuPath.Set("")
									app.SaveFileHere(e)
								},
							}
						},
					},
					core.Show{When: func() bool { return e.Extra }, Then: func(cx *core.Scope) core.Node {
						return motion.MenuItem{
							TestID:   "explorer-remove-folder-" + e.Name,
							TextFunc: func() string { return locales.ExplorerRemoveFolder(cx) },
							Icon:     lucide.X,
							OnSelect: func() {
								d.openMenuPath.Set("")
								app.RemoveWorkspaceFolder(e.Path)
							},
						}
					}},
					entryOnly(e, motion.MenuItem{
						TestID:   "explorer-duplicate-" + e.Name,
						TextFunc: func() string { return locales.ExplorerDuplicate(cx) },
						Icon:     lucide.CopyPlus,
						OnSelect: func() {
							d.openMenuPath.Set("")
							d.onDuplicate(e)
						},
					}),
					entryOnly(e, motion.MenuItem{
						TestID:   "explorer-cut-" + e.Name,
						TextFunc: func() string { return locales.MenuCut(cx) },
						Icon:     lucide.Scissors,
						OnSelect: func() {
							d.openMenuPath.Set("")
							d.cut.Set(e.Path)
						},
					}),
					core.Show{
						When: func() bool { return e.IsDir && state.CanMoveFile(d.cut.Get(), e.Path) },
						Then: func(cx *core.Scope) core.Node {
							return motion.MenuItem{
								TestID:   "explorer-paste-" + e.Name,
								TextFunc: func() string { return locales.MenuPaste(cx) },
								Icon:     lucide.ClipboardPaste,
								OnSelect: func() {
									d.openMenuPath.Set("")
									d.drop.move(d.cut.GetUntracked(), e.Path)
								},
							}
						},
					},
					entryOnly(e, motion.MenuItem{
						TestID:   "explorer-rename-" + e.Name,
						TextFunc: func() string { return locales.ExplorerRename(cx) },
						Icon:     lucide.Pencil,
						OnSelect: func() {
							d.openMenuPath.Set("")
							d.onRename(e)
						},
					}),
					entryOnly(e, ui.MenuSeparator{}),
					entryOnly(e, motion.MenuItem{
						TextFunc: func() string { return locales.ActionDelete(cx) },
						Icon:     lucide.Trash,
						OnSelect: func() {
							d.openMenuPath.Set("")
							d.onDelete(e.Path)
						},
					}),
				},
			},
		},
	}
	if !d.dragged {
		return row
	}
	if !e.Extra {
		row.Children[0] = moveSource(row.Children[0], e)
	}
	return d.drop.moveTarget(row, e.Path, lastDir(dropDirs(e)))
}

func withKey(m map[string]bool, key string) map[string]bool {
	if m[key] {
		return m
	}
	next := make(map[string]bool, len(m)+1)
	for k, v := range m {
		next[k] = v
	}
	next[key] = true
	return next
}

func withoutKey(m map[string]bool, key string) map[string]bool {
	if !m[key] {
		return m
	}
	next := make(map[string]bool, len(m))
	for k, v := range m {
		if k != key {
			next[k] = v
		}
	}
	return next
}

// parentDir is the slash-separated parent of a workspace-relative path, "" at the root.
func parentDir(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

// changesLink is one line under the Explorer's tabs, "Changes +N −M", which opens the Review pane; it shows while the checkout has changes, and leaves the counts out when those have no lines, as for pictures.
func changesLink(cx *core.Scope, app *state.AppState, onNavigate func()) core.Node {
	colors := ui.ColorsOf(cx)
	counts := func() (int, int) {
		if st := app.CheckoutStatus.Get(); st != nil {
			return st.Additions, st.Deletions
		}
		return 0, 0
	}
	return core.Show{
		When: func() bool {
			st := app.CheckoutStatus.Get()
			return st != nil && (st.Dirty || st.Additions+st.Deletions > 0)
		},
		Then: func(cx *core.Scope) core.Node {
			return motion.Button{
				TestID: "explorer-changes-link",
				LabelFunc: func() string {
					if a, d := counts(); a+d > 0 {
						return fmt.Sprintf("%s +%d −%d", locales.ExplorerChanges(cx), a, d)
					}
					return locales.ExplorerChanges(cx)
				},
				OnPress: func(core.PressEvent) {
					app.ActiveNav.Set(state.NavWorkspace)
					app.ActivePane.Set(state.PaneDiff)
					if onNavigate != nil {
						onNavigate()
					}
				},
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.GitCompare, 13, colors.Muted),
					theme.Textf(func() string { return locales.ExplorerChanges(cx) }, 12, ui.Medium, colors.Text),
					core.Text{
						ContentFunc: func() string {
							if a, d := counts(); a+d > 0 {
								return fmt.Sprintf("+%d", a)
							}
							return ""
						},
						Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono},
						StyleFunc: func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
					},
					core.Text{
						ContentFunc: func() string {
							if a, d := counts(); a+d > 0 {
								return fmt.Sprintf("−%d", d)
							}
							return ""
						},
						Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1},
						StyleFunc: func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
					},
					theme.Icon(lucide.ChevronRight, 13, colors.Muted),
				},
			}
		},
	}
}
