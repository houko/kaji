package sidebar

import (
	"cmp"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StatusGlyph leads a row with its workspace's attention kind, by shape and color, quiet's when nothing goes on.
func StatusGlyph(cx *core.Scope, testID string, kind func() state.AttentionKind, quiet func() core.Color) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(14), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
		Children: []core.Node{core.Icon{
			TestID:    testID,
			SVGFunc:   func() *core.SVG { return theme.AttentionGlyph(kind())() },
			LabelFunc: func() string { return theme.AttentionLabel(cx, kind()) },
			Style:     core.Style{Width: core.Pt(12), Height: core.Pt(12), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Color: theme.AttentionColor(kind(), cx.Dark(), quiet())}
			},
		}},
	}
}

func WaitingLabelFromSummary(cx *core.Scope, st WsSessionSummary) string {
	if !st.hasWaitingOn {
		return ""
	}
	if st.waitingLock != "" {
		return locales.AttentionWaitingLock(cx, st.waitingLock)
	}
	return locales.AttentionWaitingSessions(cx, st.waitingCount)
}

func WorkingLabelFromSummary(cx *core.Scope, st WsSessionSummary) string {
	if st.activity == protocol.ActivityWaiting {
		return cmp.Or(WaitingLabelFromSummary(cx, st), theme.ActivityLabel(cx, st.activity))
	}
	return cmp.Or(theme.ActivityLabel(cx, st.activity), WaitingLabelFromSummary(cx, st))
}

func RowStatusTextFromSummary(cx *core.Scope, app *state.AppState, w protocol.Workspace, st WsSessionSummary, kind state.AttentionKind, now time.Time, age func(time.Duration) string) string {
	if !w.Archived && app.Shell.IsCompleted(w.ID) {
		return locales.InboxDone(cx)
	}
	switch kind {
	case state.AttentionPermission:
		return locales.SidebarStatusApproval(cx)
	case state.AttentionQuestion:
		return locales.SidebarStatusQuestion(cx)
	case state.AttentionFailed:
		return locales.AttentionFailed(cx)
	case state.AttentionUsageLimited:
		return locales.SidebarStatusLimit(cx)
	case state.AttentionSnoozed:
		return shellkit.SnoozedLabel(cx, w)
	}
	if kind == state.AttentionWorking {
		if waits := WaitingLabelFromSummary(cx, st); waits != "" && WorkingLabelFromSummary(cx, st) == waits {
			return waits
		}
		if since := st.workingSince; !since.IsZero() {
			return age(app.HostTime(now).Sub(since))
		}
	}
	since := w.UpdatedAt
	if st.latestAt.After(since) {
		since = st.latestAt
	}
	if kind.NeedsUser() && !w.Archived && !st.waitingSince.IsZero() {
		since = st.waitingSince
	}
	if since.IsZero() {
		return ""
	}
	return age(now.Sub(since))
}

// rowStatusText names what a workspace waits on while it waits on the user, on other sessions or on a lock, its wake time while snoozed, how long its longest turn has run while it works, else how long ago it was last active, as age writes it.
func rowStatusText(cx *core.Scope, app *state.AppState, w protocol.Workspace, kind state.AttentionKind, now time.Time, age func(time.Duration) string) string {
	return rowStatusTextWith(cx, app, w, app.Sessions.Get(), kind, now, age)
}

func rowStatusTextWith(cx *core.Scope, app *state.AppState, w protocol.Workspace, sessions []protocol.SessionSnapshot, kind state.AttentionKind, now time.Time, age func(time.Duration) string) string {
	if !w.Archived && app.Shell.IsCompleted(w.ID) {
		return locales.InboxDone(cx)
	}
	switch kind {
	case state.AttentionPermission:
		return locales.SidebarStatusApproval(cx)
	case state.AttentionQuestion:
		return locales.SidebarStatusQuestion(cx)
	case state.AttentionFailed:
		return locales.AttentionFailed(cx)
	case state.AttentionUsageLimited:
		return locales.SidebarStatusLimit(cx)
	case state.AttentionSnoozed:
		return shellkit.SnoozedLabel(cx, w)
	}
	ranked := state.RankWorkspace(w, sessions, now)
	if kind == state.AttentionWorking {
		if waits := theme.WaitingLabel(cx, ranked.Top); waits != "" && theme.WorkingLabel(cx, sessions, w.ID, ranked.Top) == waits {
			return waits
		}
		if since := state.WorkingSince(sessions, w.ID); !since.IsZero() {
			return age(app.HostTime(now).Sub(since))
		}
	}
	if ranked.Since.IsZero() {
		return ""
	}
	return age(now.Sub(ranked.Since))
}

// RowMenu is a row's context menu: the verbs used most, then More with the rest.
func RowMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, bucket func() string, summary func() WsSessionSummary, idx *SidebarIndex) []core.Node {
	sh := app.Shell
	active := func() bool { return !item().Archived }
	return []core.Node{
		motion.MenuItem{
			TestID: "ws-menu-pin-" + item().ID,
			TextFunc: func() string {
				if item().Pinned {
					return locales.ActionUnpin(cx)
				}
				return locales.ActionPin(cx)
			},
			Icon:     lucide.Pin,
			OnSelect: func() { sh.TogglePin(item().ID) },
		},
		core.Show{When: active, Then: func(cx *core.Scope) core.Node { return snoozeSubmenu(cx, app, item) }},
		core.Show{When: active, Then: func(cx *core.Scope) core.Node {
			var panes []core.Node
			for _, k := range shellkit.WorkspacePanes {
				if !app.HasPane(k) {
					continue
				}
				icon, label := shellkit.PaneMeta(cx, k)
				panes = append(panes, motion.MenuItem{
					TestID:   "ws-menu-pane-" + string(k) + "-" + item().ID,
					TextFunc: label, Icon: icon,
					OnSelect: func() { app.OpenWorkspacePane(item().ID, k) },
				})
			}
			return motion.Submenu{
				TestID: "ws-menu-panes-" + item().ID,
				Text:   locales.ShellGroupPanes(cx), Icon: lucide.LayoutGrid, Back: locales.ShellBack(cx),
				Children: panes,
			}
		}},
		core.Show{
			When: active,
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID: "ws-menu-done-" + item().ID,
					TextFunc: func() string {
						if sh.IsCompleted(item().ID) {
							return locales.DiffNoteReopen(cx)
						}
						return locales.InboxMarkDone(cx)
					},
					Disabled: func() bool { return !sh.IsCompleted(item().ID) && !sh.CanComplete(item().ID) },
					Icon:     lucide.Check,
					OnSelect: func() {
						if sh.IsCompleted(item().ID) {
							sh.ReopenTask(item().ID)
							return
						}
						sh.DoneWorkspace(item().ID)
					},
				}
			},
		},
		motion.MenuItem{
			TestID:   "ws-menu-rename-" + item().ID,
			TextFunc: func() string { return locales.ShellRename(cx) },
			Icon:     lucide.Pencil,
			OnSelect: func() { app.RenameWorkspaceID.Set(item().ID) },
		},
		core.Show{
			When: active,
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-archive-" + item().ID,
					TextFunc: func() string { return locales.SessionArchive(cx) },
					Icon:     lucide.Archive,
					OnSelect: func() { sh.ConfirmArchiveWorkspace(item(), false) },
				}
			},
		},
		sessionRefMenuItems(cx, app, item, summary, idx),
		core.Show{
			When: func() bool {
				return app.ActiveNav.Get() == state.NavWorkspace && summary().canOpenInSplit(app.SelectedSessionID.Get)
			},
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-split-" + item().ID,
					TextFunc: func() string { return locales.SessionSplitOpen(cx) },
					Icon:     lucide.Columns2,
					OnSelect: func() { app.OpenWorkspaceInSplit(item().ID) },
				}
			},
		},
		motion.Submenu{
			TestID:   "ws-menu-more-" + item().ID,
			Text:     locales.NavMore(cx),
			Icon:     lucide.Ellipsis,
			Back:     locales.ShellBack(cx),
			Children: rowMoreMenu(cx, app, item, bucket, summary, idx),
		},
	}
}

// rowMoreMenu is the rest of a row's menu: read state, mute, color, title, window, tab, selection, mirror and the archives that take more than the row.
func rowMoreMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, bucket func() string, summary func() WsSessionSummary, idx *SidebarIndex) []core.Node {
	sh := app.Shell
	wsID := core.Untracked(cx, item).ID
	return []core.Node{
		core.Show{
			When: func() bool {
				b := bucket()
				return b == protocol.BucketAttention || b == protocol.BucketFailed || b == protocol.BucketWaitingReset
			},
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-mark-read-" + wsID,
					TextFunc: func() string { return locales.WorkspaceMarkRead(cx) },
					Icon:     lucide.CheckCheck,
					OnSelect: func() { app.MarkWorkspaceRead(item().ID) },
				}
			},
		},
		core.Show{
			When: func() bool { return bucket() == protocol.BucketDone && summary().hasSettled },
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-mark-unread-" + item().ID,
					TextFunc: func() string { return locales.WorkspaceMarkUnread(cx) },
					Icon:     lucide.CircleDot,
					OnSelect: func() { app.MarkWorkspaceUnread(item().ID) },
				}
			},
		},
		core.Show{
			When: func() bool { return !item().Archived },
			Then: func(cx *core.Scope) core.Node { return rowMuteMenu(cx, app, item) },
		},
		core.Show{
			When: func() bool { return !item().Archived },
			Then: func(cx *core.Scope) core.Node { return shellkit.ColorMenu(cx, app, item) },
		},
		motion.MenuItem{
			TestID:   "ws-menu-regenerate-title-" + item().ID,
			TextFunc: func() string { return locales.TitleRegenerate(cx) },
			Icon:     lucide.Sparkles,
			Disabled: func() bool { return app.Titles.WorkspaceRunning(item().ID) },
			OnSelect: func() { app.Titles.RegenerateWorkspace(item().ID) },
		},
		// A platform without windows, such as a phone, leaves the item out rather than showing it disabled.
		core.Show{When: func() bool { return sh.OpenWindowWithWS != nil }, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   "ws-menu-new-window-" + item().ID,
				TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
				Icon:     lucide.AppWindow,
				OnSelect: func() { sh.OpenWindowWithWS(item().ID) },
			}
		}},
		// The workspace tab row's menu items, for a workspace open as a tab, as the row itself is hidden unless Settings → Appearance shows it. The compact layout has no tabs.
		core.Show{
			When: func() bool { return !app.CompactLayout.Get() && idx.isOpenTab(wsID) },
			Then: func(cx *core.Scope) core.Node {
				id := item().ID
				return motion.Submenu{
					TestID: "ws-menu-tab-" + id,
					Text:   locales.ShellWorkspaceTab(cx),
					Icon:   lucide.PanelTop,
					Back:   locales.ShellWorkspaceTab(cx),
					Children: []core.Node{
						motion.MenuItem{TestID: "ws-menu-tab-close-" + id, TextFunc: func() string { return locales.ShellCloseTab(cx) }, Icon: lucide.X, OnSelect: func() { app.CloseWorkspaceTab(id) }},
						motion.MenuItem{TestID: "ws-menu-tab-close-others-" + id, TextFunc: func() string { return locales.ShellCloseOthers(cx) }, OnSelect: func() { sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(id, "others")) }},
						motion.MenuItem{TestID: "ws-menu-tab-close-left-" + id, TextFunc: func() string { return locales.ShellCloseLeft(cx) }, Icon: lucide.ArrowLeftToLine, OnSelect: func() { sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(id, "left")) }},
						motion.MenuItem{TestID: "ws-menu-tab-close-right-" + id, TextFunc: func() string { return locales.ShellCloseRight(cx) }, Icon: lucide.ArrowRightToLine, OnSelect: func() { sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(id, "right")) }},
					},
				}
			},
		},
		motion.MenuItem{
			TestID:   "ws-menu-select-" + item().ID,
			TextFunc: func() string { return locales.ShellSelect(cx) },
			Icon:     lucide.SquareCheck,
			OnSelect: func() { sh.ToggleWorkspaceSelected(item().ID) },
		},
		core.Show{
			// While another host is active, its workspaces can be mirrored into a checkout on this machine when the local daemon is linked to it.
			When: func() bool {
				return app.ActiveHostID.Get() != "local" && !item().Archived && app.Mirror.CanMirror(app.ServerInfo.Get().ServerID)
			},
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-mirror-" + item().ID,
					TextFunc: func() string { return locales.WorkspaceMirrorAction(cx) },
					Icon:     lucide.FolderSync,
					OnSelect: func() { app.Mirror.OpenActive(item()) },
				}
			},
		},
		motion.MenuItem{
			TextFunc: func() string { return locales.ShellArchiveProject(cx) },
			Icon:     lucide.FolderArchive,
			Disabled: func() bool { return item().ProjectID == "" },
			OnSelect: func() { sh.ArchiveProjectWorkspaces(item().ProjectID) },
		},
		core.Show{
			When: func() bool { return !item().Archived && idx.hasActiveDescendant(wsID) },
			Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "ws-menu-archive-tree-" + item().ID,
					TextFunc: func() string { return locales.ShellArchiveWithDescendants(cx) },
					Icon:     lucide.FolderTree,
					OnSelect: func() { sh.RequestArchiveWithDescendants([]string{item().ID}) },
				}
			},
		},
	}
}

// hasSettledSession reports whether the workspace has a root session that finished or failed, which Mark as unread can bring back.
func hasSettledSession(app *state.AppState, wsID string) bool {
	for _, a := range app.Sessions.Get() {
		if a.WorkspaceID != wsID || a.Archived || a.ParentSessionID != "" {
			continue
		}
		switch a.Status {
		case protocol.SessionStatusIdle, protocol.SessionStatusClosed, protocol.SessionStatusError:
			return true
		}
	}
	return false
}

// SectionTitle names a sidebar group.
func SectionTitle(cx *core.Scope, sec state.SidebarSection) string {
	switch sec.Kind {
	case "pinned":
		return locales.ShellPinned(cx)
	case "project":
		if sec.Name == "" {
			return locales.ShellNoProject(cx)
		}
		return sec.Name
	case "inbox":
		return inboxSectionTitle(cx, sec.Name)
	case "timeline":
		return sec.Name
	}
	return ""
}
