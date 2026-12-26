package modals

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// commandCenter is the ⌘K palette: actions, navigation, panes, workspaces and sessions, plus Paseo's workspace file search (command-center/workspace-file-search.ts), session controls (agent-control-contributions.ts), archived workspace search (archived-workspaces), tab commands (workspace-contributions.ts) and sidebar grouping (root-contributions.ts).
// The empty query triages instead: the workspaces that need the user, which the digits 1 to 6 open, the recently opened sessions and the actions that apply now. A prefix narrows a search (parsePaletteQuery): ">" to the actions, "@" to the sessions, "#" to the change requests and issues, "," to the settings, and label:, host: and is:archived to the workspaces they keep.
// run performs a keyboard action by id, for the rows of actions the palette has no row of its own for.
func commandCenter(cx *core.Scope, app *state.AppState, run func(id string) bool) core.Node {
	sh := app.Shell
	query := core.NewSignal(cx, "")
	selected := core.NewSignal(cx, scopeAll)
	parse := func(raw string) paletteQuery {
		q := parsePaletteQuery(raw)
		if q.Scope == scopeAll {
			q.Scope = selected.Get()
		}
		return q
	}
	// scope is the query read without its words, so the rows are built again only as the prefix or the filters change.
	scope := core.NewMemoFunc(cx, func() paletteQuery {
		q := parse(query.Get())
		if !q.Empty() {
			q.Text = "*"
		}
		return q
	}, func(a, b paletteQuery) bool { return sameScope(a, b) && a.Empty() == b.Empty() })
	// needs are the workspaces of the Needs you rows, while the palette shows.
	needs := core.NewMemoFunc(cx, func() []state.RankedWorkspace {
		if !app.CommandOpen.Get() {
			return nil
		}
		return paletteNeeds(app)
	}, nil)
	digits := core.NewMemo(cx, func() int { return min(len(needs.Get()), paletteDigitKeys) })
	// slotFocus is set when a Needs you row landed on a session that waits: its attention slot takes the keyboard once the palette is gone, since no view below a modal can.
	slotFocus := false
	openAttention := func(key string) {
		app.CommandOpen.Set(false)
		// A question about the page comes after the palette is gone, and its answer has the keyboard.
		asked := app.Cloudflare.Unsaved()
		app.Cloudflare.Leave(func() {
			if hostID, wsID := state.SplitRemoteHostKey(key); hostID != "" {
				app.OpenRemoteAttention(hostID, wsID)
				return
			}
			slotFocus = app.OpenAttention(key) && !asked
		})
	}
	fileHits := core.NewSignalFunc(cx, []protocol.DirectorySuggestion(nil), slices.Equal)
	searching := core.NewSignal(cx, false)
	var (
		timerMu      sync.Mutex
		timer        *time.Timer
		pendingQuery string
		pendingSeq   int
	)
	seq := 0

	cx.Effect(func() {
		if app.CommandOpen.Get() {
			return
		}
		cx.Untrack(func() {
			seq++
			timerMu.Lock()
			pendingSeq = seq
			if timer != nil {
				timer.Stop()
			}
			timerMu.Unlock()
			selected.Set(scopeAll)
			query.Set("")
			searching.Set(false)
			fileHits.Set(nil)
			sh.CommandFilesOnly.Set(false)
			sh.CommandComposerOnly.Set(false)
			sh.CommandWorkspacesOnly.Set(false)
		})
	})
	// The issues and change requests "#" lists load as it is typed, unless they are current.
	cx.Effect(func() {
		if scope.Get().Scope == scopeForge && !sh.CommandFilesOnly.Get() && !sh.CommandComposerOnly.Get() && !sh.CommandWorkspacesOnly.Get() {
			cx.Untrack(app.EnsureForgeItems)
		}
	})
	onQuery := func(q string) {
		query.Set(q)
		seq++
		mine := seq
		// Files are searched by a query's words, unless a prefix or a filter narrows it to other rows.
		if !sh.CommandFilesOnly.GetUntracked() {
			pq := core.Untracked(cx, func() paletteQuery { return parse(q) })
			if pq.Scope != scopeAll && pq.Scope != scopeFiles {
				q = ""
			}
		}
		if strings.TrimSpace(q) == "" || app.SelectedWorkspaceID.GetUntracked() == "" || sh.CommandWorkspacesOnly.GetUntracked() {
			timerMu.Lock()
			pendingSeq = mine
			if timer != nil {
				timer.Stop()
			}
			timerMu.Unlock()
			fileHits.Set(nil)
			searching.Set(false)
			return
		}
		fileHits.Set(nil)
		searching.Set(true)
		timerMu.Lock()
		pendingSeq = mine
		pendingQuery = q
		if timer == nil {
			timer = time.AfterFunc(150*time.Millisecond, func() {
				timerMu.Lock()
				fireSeq := pendingSeq
				fireQ := pendingQuery
				timerMu.Unlock()
				app.Scope.Post(func() {
					if fireSeq != seq {
						return
					}
					sh.SearchWorkspaceFiles(fireQ, func(hits []protocol.DirectorySuggestion) {
						if fireSeq != seq {
							return
						}
						searching.Set(false)
						fileHits.Set(hits)
					})
				})
			})
		} else {
			timer.Reset(150 * time.Millisecond)
		}
		timerMu.Unlock()
	}
	cx.Cleanup(func() {
		timerMu.Lock()
		pendingSeq++
		if timer != nil {
			timer.Stop()
		}
		timerMu.Unlock()
	})

	fileItems := func() []base.CommandItem {
		hits := fileHits.Get()
		if len(hits) == 0 {
			return nil
		}
		group := locales.ShellGroupFiles(cx)
		icon := lucide.FileCode()
		out := make([]base.CommandItem, len(hits))
		for i, f := range hits {
			out[i] = base.CommandItem{
				ID:          "file:" + f.Path,
				Label:       filepath.Base(f.Path),
				Description: f.Path,
				Keywords:    []string{f.Path},
				Group:       group,
				Icon:        icon,
			}
		}
		return out
	}

	var lastAllItems []base.CommandItem
	allItemsMemo := core.NewMemoFunc(cx, func() []base.CommandItem {
		if !app.CommandOpen.Get() {
			lastAllItems = nil
			return nil
		}
		out := commandItems(cx, app, fileItems())
		lastAllItems = out
		return out
	}, nil)

	items := func() []base.CommandItem {
		if sh.CommandFilesOnly.Get() {
			return fileItems()
		}
		if sh.CommandComposerOnly.Get() {
			return composerCommandItems(cx, app)
		}
		q := scope.Get()
		if q.Scope == scopeFiles {
			return fileItems()
		}
		if sh.CommandWorkspacesOnly.Get() {
			if q.Scope == scopeWorkspaces {
				return filteredWorkspaceItems(cx, app, q)
			}
			return workspaceItems(cx, app)
		}
		if q.Empty() {
			return triageItems(cx, app, needs.Get())
		}
		if q.Scope == scopeAll {
			return allItemsMemo.Get()
		}
		return paletteItems(cx, app, q, fileItems)
	}
	// filter matches the rows by the query's words, without the prefix and the filters that chose the rows.
	// Keep a dedicated filter cache for allItemsMemo so clearing the query (triageItems) and typing again does not evict and rebuild the full-list lowercase index.
	pfAll := &paletteFilter{}
	pfOther := &paletteFilter{}
	filter := func(items []base.CommandItem, q string) []base.CommandItem {
		pf := pfOther
		if len(items) > 0 && len(lastAllItems) == len(items) && &lastAllItems[0] == &items[0] {
			pf = pfAll
		}
		if sh.CommandFilesOnly.Get() || sh.CommandComposerOnly.Get() {
			return pf.Filter(items, q)
		}
		pq := parse(q)
		if sh.CommandWorkspacesOnly.Get() && pq.Scope != scopeWorkspaces {
			return pf.Filter(items, q)
		}
		return pf.Filter(items, pq.Text)
	}
	// The digits open the Needs you rows while the query is empty; otherwise they are typed.
	digitKeys := core.Show{
		When: func() bool {
			return scope.Get().Empty() && query.Get() == "" && digits.Get() > 0 && !sh.CommandFilesOnly.Get() && !sh.CommandComposerOnly.Get() && !sh.CommandWorkspacesOnly.Get()
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				for n := 1; n <= digits.Get(); n++ {
					cx.OnKeyWith(strconv.Itoa(n), core.KeyOptions{When: core.KeyAlways}, func() {
						ids := make([]string, 0, paletteDigitKeys)
						for _, r := range needs.GetUntracked() {
							ids = append(ids, rankedKey(r))
						}
						if id := digitTarget(query.GetUntracked(), ids, n); id != "" {
							openAttention(id)
						}
					})
				}
				return nil
			})
		},
	}

	// The attention slot's verbs take their keys from the palette while their rows show on the empty query, as the slot does while it has the focus; once the query holds text they are typed.
	slotKeys := core.Show{
		When: func() bool {
			return scope.Get().Empty() && query.Get() == "" && !sh.CommandFilesOnly.Get() && !sh.CommandComposerOnly.Get() && !sh.CommandWorkspacesOnly.Get()
		},
		Then: func(cx *core.Scope) core.Node {
			return paletteSlotKeys(app, func(id string) {
				app.CommandOpen.Set(false)
				app.Cloudflare.Leave(func() { run(id) })
			})
		},
	}

	// The key that opened the palette closes it again (command-center.toggle): the app-wide binding rests while the palette's modal covers the window, so the palette binds the key itself.
	toggleKey := core.Dynamic(func(cx *core.Scope) core.Node {
		if combo := sh.ShortcutCombo("command-center.toggle"); combo != "" {
			cx.OnKeyWith(combo, core.KeyOptions{When: core.KeyAlways}, func() { app.CommandOpen.Set(false) })
		}
		return core.Group{}
	})

	pick := func(id string) {
		wsID := app.SelectedWorkspaceID.GetUntracked()
		switch {
		case id == "action:new-workspace":
			app.Home.Show(true)
		case id == "action:add-project":
			sh.AddProjectTab.Set(state.AddProjectFolder)
			sh.AddProjectOpen.Set(true)
		case id == "action:new-window":
			if sh.OpenWindowWithWS != nil {
				sh.OpenWindowWithWS("")
			}
		case strings.HasPrefix(id, "needs:"):
			openAttention(strings.TrimPrefix(id, "needs:"))
		case strings.HasPrefix(id, "recent:"):
			app.OpenSession(strings.TrimPrefix(id, "recent:"))
		case id == "verb:snooze":
			sh.SnoozeCustomWS.Set(wsID)
		case strings.HasPrefix(id, "verb:"):
			run(strings.TrimPrefix(id, "verb:"))
		case strings.HasPrefix(id, "setting:"):
			app.OpenSetting(strings.TrimPrefix(id, "setting:"))
		case strings.HasPrefix(id, "tasks:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.OpenTaskDrawer(strings.TrimPrefix(id, "tasks:"))
		case strings.HasPrefix(id, "forge:"):
			for _, it := range app.ForgeComposer.Items.GetUntracked() {
				if forgeItemID(it) == id {
					app.AttachForgeItem(it)
					app.ActiveNav.Set(state.NavWorkspace)
					app.ActivePane.Set(state.PaneChat)
					sh.FocusComposer.Set(true)
					break
				}
			}
		case strings.HasPrefix(id, "hostws:"):
			for _, hw := range app.RemoteWorkspaces.GetUntracked() {
				if hostWorkspaceID(hw) == id {
					app.OpenHostWorkspace(hw)
					break
				}
			}
		case id == "action:voice-dictate":
			app.ToggleVoiceDictation(cx)
		case id == "action:post-pr-review":
			if pr := core.Untracked(cx, app.ReviewNotes.PR); pr != nil {
				app.ReviewNotes.PostAsPRReview(pr.Number, func() {})
			}
		case id == "action:launch-arena":
			app.ArenaLauncherOpen.Set(true)
		case id == "action:open-fleet":
			app.ActiveNav.Set(state.NavFleet)
		case id == "action:new-bot":
			app.Bots.OpenNewBot("templates")
		case id == "nav:bots":
			app.ActiveNav.Set(state.NavBotHub)
		case strings.HasPrefix(id, "bot:"):
			app.Bots.SelectBot(strings.TrimPrefix(id, "bot:"))
		case id == "action:demo-workspace":
			app.CreateDemoWorkspace()
		case id == "action:search-chats":
			app.ChatSearchOpen.Set(true)
		case id == "action:search-content":
			app.ContentSearch.Open.Set(true)
		case id == "action:model-browser":
			app.ModelBrowserOpen.Set(true)
		case id == "action:import-session", id == "action:resume-session":
			app.ImportSessionOpen.Set(true)
		case id == "action:voice-overlay":
			app.VoiceOverlayOpen.Set(true)
		case id == "action:manage-labels":
			app.LabelManagerOpen.Set(true)
		case id == "action:context-window":
			app.ContextWindowOpen.Set(true)
		case id == "action:split-pane":
			app.ToggleReviewSplit()
		case id == "action:session-split":
			app.ActiveNav.Set(state.NavWorkspace)
			app.ToggleSessionSplit()
		case id == "action:diagnostics":
			app.DiagnosticsOpen.Set(true)
		case id == "action:shortcuts":
			app.ShortcutsDialogOpen.Set(true)
		case id == "action:pair-device":
			app.PairDialogOpen.Set(true)
		case id == "action:connect-mcp-client":
			app.MCPClientDialogOpen.Set(true)
		case id == "action:add-host":
			app.OpenAddHost()
		case id == "action:toggle-explorer":
			app.ExplorerOpen.Update(func(v bool) bool { return !v })
		case id == "action:focus-mode":
			sh.ToggleFocusMode()
		case id == "action:cycle-theme":
			sh.CycleTheme()
		case id == "action:whats-new":
			sh.ChangelogOpen.Set(true)
		case id == "action:onboarding":
			sh.OnboardingStep.Set(state.OnboardingAppearance)
			sh.OnboardingOpen.Set(true)
		case strings.HasPrefix(id, "shortcut:"):
			run(strings.TrimPrefix(id, "shortcut:"))
		case strings.HasPrefix(id, "review:"):
			run(strings.TrimPrefix(id, "review:"))
		case id == "action:archive-selected":
			sh.RequestArchiveWorkspaces(sh.SelectedWorkspaceIDs.GetUntracked())
		case strings.HasPrefix(id, "group:"):
			_ = sh.SidebarGrouping.Set(strings.TrimPrefix(id, "group:"))
		case id == "sidebar:active-first":
			app.SidebarActiveFirst.Update(func(v bool) bool { return !v })
		case id == "sidebar:archived":
			app.ShowArchived.Update(func(v bool) bool { return !v })
		case id == "nav:projects":
			app.ActiveNav.Set(state.NavProjects)
		case id == "nav:automations":
			app.ActiveNav.Set(state.NavAutomations)
		case id == "nav:schedules":
			app.OpenAutomations(state.AutomationsSchedules)
		case id == "nav:workflows":
			app.OpenAutomations(state.AutomationsWorkflows)
		case id == "nav:usage":
			app.UsageOpen.Set(true)
		case id == "nav:remote-desktop":
			app.RemoteDesktop.Show()
		case id == "nav:cloudflare":
			app.Cloudflare.Show()
		case id == "nav:plugins":
			app.OpenSetting(state.SettingsPlugins)
		case id == "nav:settings":
			app.ActiveNav.Set(state.NavSettings)
		case id == "action:copy-browser-host":
			cx.SetClipboard(app.Browser.HostLabel)
		case strings.HasPrefix(id, "script:"):
			for _, st := range app.ScriptRuns.GetUntracked() {
				if st.ScriptID == strings.TrimPrefix(id, "script:") {
					app.ToggleScript(st)
				}
			}
		case strings.HasPrefix(id, "pane:"):
			app.OpenPane(state.PaneKind(strings.TrimPrefix(id, "pane:")))
		case id == "tab:prev":
			sh.NavigateWorkspaceTab(-1)
		case id == "tab:next":
			sh.NavigateWorkspaceTab(1)
		case id == "tab:close":
			app.CloseWorkspaceTab(wsID)
		case id == "tab:close-others":
			sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(wsID, "others"))
		case id == "tab:close-left":
			sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(wsID, "left"))
		case id == "tab:close-right":
			sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(wsID, "right"))
		case id == "tab:rename":
			app.RenameWorkspaceID.Set(wsID)
		case id == "tab:new-window":
			if sh.OpenWindowWithWS != nil {
				sh.OpenWindowWithWS(wsID)
			}
		case id == "tab:archive":
			sh.RequestArchiveWorkspaces([]string{wsID})
		case id == "tab:reload-session":
			app.LoadTimeline(app.SelectedSessionID.GetUntracked())
		case id == "tab:copy-resume":
			if a := app.SelectedSession(); a != nil {
				if cmd := state.ResumeCommand(*a); cmd != "" {
					cx.SetClipboard(cmd)
					app.NotifyInfo(locales.ShellCopied(cx, cmd))
				} else {
					app.NotifyError(locales.ShellResumeUnavailable(cx))
				}
			}
		case id == "tab:copy-path":
			if ws := app.SelectedWorkspace(); ws != nil {
				p := filepath.Join(ws.Cwd, filepath.FromSlash(app.OpenFilePath.GetUntracked()))
				cx.SetClipboard(p)
				app.NotifyInfo(locales.ShellCopied(cx, p))
			}
		case id == "tab:reveal":
			app.ExplorerTab.Set("files")
			app.ExplorerOpen.Set(true)
		case id == "session-move":
			app.SessionMove.Open(app.SelectedSessionID.GetUntracked(), "", "")
		case id == "session-side-chat":
			app.AskInSideChat()
		case id == "session-fork":
			app.ForkSession(app.SelectedSessionID.GetUntracked(), 0)
		case id == "session-rewind":
			if !app.RewindLastPrompt() {
				app.NotifyError(locales.PaletteNothingToRewind(cx))
			}
		case id == "session-regenerate-title":
			app.Titles.RegenerateSession(app.SelectedSessionID.GetUntracked())
		case id == "session-files":
			app.SessionFiles.Open(app.SelectedSessionID.GetUntracked())
		case id == "session-export":
			app.CopyActiveConversation()
		case id == "session-save":
			app.SaveActiveConversation()
		case id == "session-copy-link":
			app.CopySessionLink(app.SelectedSessionID.GetUntracked())
		case id == "session-archive":
			app.ArchiveSession(app.SelectedSessionID.GetUntracked())
		case strings.HasPrefix(id, "session-model:"):
			app.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: app.SelectedSessionID.GetUntracked(), Model: strings.TrimPrefix(id, "session-model:")})
		case strings.HasPrefix(id, "session-mode:"):
			app.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: app.SelectedSessionID.GetUntracked(), Mode: strings.TrimPrefix(id, "session-mode:")})
		case strings.HasPrefix(id, "session-thinking:"):
			app.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: app.SelectedSessionID.GetUntracked(), ThinkingOption: strings.TrimPrefix(id, "session-thinking:")})
		case strings.HasPrefix(id, "session-profile:"):
			pid := strings.TrimPrefix(id, "session-profile:")
			for _, p := range app.Profiles.GetUntracked() {
				if p.ID == pid {
					app.ApplyProfile(p)
					app.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: app.SelectedSessionID.GetUntracked(), Model: p.Model, Mode: p.Mode})
				}
			}
		case id == "composer:stash":
			app.Chat.StashComposer()
		case id == "composer:improve":
			app.Improver.Improve()
			app.Shell.FocusComposer.Set(true)
		case id == "composer:copy-prompt-link":
			if link := app.ComposerPromptLink(); link != "" {
				cx.SetClipboard(link)
				app.NotifyInfo(locales.ComposerPromptLinkCopied(cx))
			}
		case strings.HasPrefix(id, "stash:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.ActivePane.Set(state.PaneChat)
			app.Chat.RestoreStash(strings.TrimPrefix(id, "stash:"))
		case strings.HasPrefix(id, "prompt:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.ActivePane.Set(state.PaneChat)
			app.Prompts.Start(strings.TrimPrefix(id, "prompt:"), state.PromptRun, nil)
		case strings.HasPrefix(id, "file:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.OpenFile(strings.TrimPrefix(id, "file:"))
		case strings.HasPrefix(id, "archived:"):
			archivedID := strings.TrimPrefix(id, "archived:")
			app.UnarchiveWorkspace(archivedID)
			app.SelectWorkspace(archivedID)
		case strings.HasPrefix(id, "ws:"):
			app.SelectWorkspace(strings.TrimPrefix(id, "ws:"))
		case strings.HasPrefix(id, "session:"):
			app.OpenSession(strings.TrimPrefix(id, "session:"))
		}
	}
	onSelect := func(id string) {
		app.CommandOpen.Set(false)
		if id == "nav:cloudflare" {
			pick(id)
			return
		}
		// What the palette does shows under the page.
		app.Cloudflare.Leave(func() { pick(id) })
	}

	// narrowed is whether the palette opened on the files, the composer's commands or the workspaces. The modes are read only while it is open, so resetting them as it closes builds no new dialog in the middle of its closing motion.
	wasNarrowed := false
	narrowed := core.NewMemo(cx, func() bool {
		if app.CommandOpen.Get() {
			wasNarrowed = sh.CommandFilesOnly.Get() || sh.CommandComposerOnly.Get() || sh.CommandWorkspacesOnly.Get()
		}
		return wasNarrowed
	})
	ref := &base.CommandRef{}
	tabs := core.Show{When: func() bool { return !narrowed.Get() && !app.CompactLayout.Get() }, Then: func(cx *core.Scope) core.Node {
		return searchTabs(cx, app, func() paletteScope { return scope.Get().Scope }, func(next paletteScope) {
			raw := query.GetUntracked()
			if pq := parsePaletteQuery(raw); pq.Scope != scopeAll && pq.Scope != next {
				raw = pq.Text
			}
			cx.Batch(func() {
				selected.Set(next)
				onQuery(raw)
			})
			ref.Focus()
		})
	}}
	// The placeholder names the prefixes where they work, so it follows the palette's mode, which is set as it opens.
	return core.Dynamic(func(cx *core.Scope) core.Node {
		placeholder := locales.CommandSearchPrefixes(cx)
		if narrowed.Get() {
			placeholder = locales.CommandSearchPlaceholder(cx)
		}
		return motion.CommandDialog{
			TestID: "command-center-dialog",
			Open:   app.CommandOpen.Get,
			OnOpenChange: func(open bool, _ base.Reason) {
				app.CommandOpen.Set(open)
			},
			OnClose: func() {
				if slotFocus {
					slotFocus = false
					sh.FocusAttentionSlot.Set(true)
				}
			},
			Command: ui.Command{
				TestID:        "command-center-palette",
				Ref:           ref,
				Items:         items,
				Query:         func() *string { q := query.Get(); return &q },
				OnQueryChange: onQuery,
				Filter:        filter,
				Header:        core.Group{tabs, digitKeys, slotKeys, toggleKey},
				Row:           commandRow,
				Placeholder:   placeholder,
				EmptyText:     locales.CommandNoResults(cx),
				LoadingText:   locales.ShellSearchingFiles(cx),
				Loading:       func() bool { return (sh.CommandFilesOnly.Get() || scope.Get().Scope == scopeFiles) && searching.Get() },
				AutoFocus:     true,
				OnSelect:      onSelect,
				OnCancel:      func() { app.CommandOpen.Set(false) },
			},
		}
	})
}

// searchTabs keeps the search field and its results mounted as the user changes the scope.
func searchTabs(cx *core.Scope, app *state.AppState, current func() paletteScope, selectScope func(paletteScope)) core.Node {
	colors := ui.ColorsOf(cx)
	cycle := func(delta int) {
		scopes := []paletteScope{scopeAll, scopeWorkspaces, scopeSessions, scopeActions}
		if app.SelectedWorkspaceID.GetUntracked() != "" {
			scopes = append(scopes, scopeFiles)
		}
		scopes = append(scopes, scopeSettings)
		i := slices.Index(scopes, core.Untracked(cx, current))
		if i < 0 {
			selectScope(scopeAll)
			return
		}
		selectScope(scopes[(i+delta+len(scopes))%len(scopes)])
	}
	cx.OnKeyWith("ctrl+tab", core.KeyOptions{When: core.KeyAlways}, func() { cycle(1) })
	cx.OnKeyWith("ctrl+shift+tab", core.KeyOptions{When: core.KeyAlways}, func() { cycle(-1) })
	tab := func(scope paletteScope, id string, name func(*core.Scope) string) core.Node {
		selected := func() bool { return current() == scope }
		label := func() string { return name(cx) }
		return motion.Button{
			TestID: "scope-" + id, LabelFunc: label, Selected: selected, OnPress: func(core.PressEvent) { selectScope(scope) },
			Style: core.Style{Padding: core.Symmetric(6, 9), CornerRadius: 6},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
				}
				return core.Style{Color: colors.Muted()}
			},
			Children: []core.Node{core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium}}},
		}
	}
	return core.View{Style: core.Style{Direction: core.Row, Gap: 2, Padding: core.Edges{Left: 10, Top: 9, Right: 10, Bottom: 3}}, Children: []core.Node{
		tab(scopeAll, "all", locales.SearchScopeAll),
		tab(scopeWorkspaces, "workspaces", locales.NavWorkspaces),
		tab(scopeSessions, "sessions", locales.SettingsGroupSessions),
		tab(scopeActions, "actions", locales.ShellGroupActions),
		core.Show{When: func() bool { return app.SelectedWorkspaceID.Get() != "" }, Then: func(*core.Scope) core.Node { return tab(scopeFiles, "files", locales.ShellGroupFiles) }},
		tab(scopeSettings, "settings", locales.NavSettings),
	}}
}

type commandLeadingSlot struct {
	icon core.Icon
	ok   bool
}

type commandTrailingSlot struct {
	text core.Text
	ok   bool
}

// commandRow draws a recycled palette row matching ui.CommandRow; a Needs you row leads with the digit that opens it.
func commandRow(cx *core.Scope, row base.CommandRow) core.Node {
	colors := ui.ColorsOf(cx)
	isNeeds := core.NewMemo(cx, func() bool { return strings.HasPrefix(row.Entry().ID, "needs:") })
	testID := core.NewMemo(cx, func() string {
		e := row.Entry()
		if !strings.HasPrefix(e.ID, "needs:") {
			return ""
		}
		return "cc-needs-" + e.Shortcut
	})
	digit := core.NewMemo(cx, func() string {
		e := row.Entry()
		if !strings.HasPrefix(e.ID, "needs:") {
			return ""
		}
		return e.ShortcutLabel
	})
	label := core.NewMemo(cx, func() string { return row.Entry().Label })
	desc := core.NewMemo(cx, func() string { return row.Entry().Description })
	hasDesc := core.NewMemo(cx, func() bool { return desc.Get() != "" })
	leadingSlot := core.NewMemoFunc(cx, func() commandLeadingSlot {
		switch v := row.Entry().Leading.(type) {
		case core.Icon:
			return commandLeadingSlot{icon: v, ok: true}
		case *core.Icon:
			if v != nil {
				return commandLeadingSlot{icon: *v, ok: true}
			}
		}
		return commandLeadingSlot{}
	}, func(a, b commandLeadingSlot) bool {
		return !a.ok && !b.ok
	})
	hasLeading := core.NewMemo(cx, func() bool { return leadingSlot.Get().ok })
	icon := core.NewMemo(cx, func() *core.SVG {
		e := row.Entry()
		if e.Leading != nil {
			return nil
		}
		return e.Icon
	})
	hasIcon := core.NewMemo(cx, func() bool { return icon.Get() != nil })
	trailingSlot := core.NewMemoFunc(cx, func() commandTrailingSlot {
		switch v := row.Entry().Trailing.(type) {
		case core.Text:
			return commandTrailingSlot{text: v, ok: true}
		case *core.Text:
			if v != nil {
				return commandTrailingSlot{text: *v, ok: true}
			}
		}
		return commandTrailingSlot{}
	}, func(a, b commandTrailingSlot) bool {
		return !a.ok && !b.ok
	})
	shortcut := core.NewMemo(cx, func() string {
		e := row.Entry()
		if strings.HasPrefix(e.ID, "needs:") {
			return ""
		}
		return e.ShortcutLabel
	})
	hasShortcut := core.NewMemo(cx, func() bool { return shortcut.Get() != "" })

	digitBadge := core.View{
		Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 4, BorderWidth: 1},
		StyleFunc: func() core.Style {
			if !isNeeds.Get() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.Text{ContentFunc: digit.Get, Style: ui.TypeCaption.Merge(core.Style{FontWeight: core.FontWeightMedium}), StyleFunc: theme.Colored(colors.Muted)},
		},
	}
	leading := core.View{
		Style: core.Style{Width: core.Pt(20), Height: core.Pt(20), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		StyleFunc: func() core.Style {
			if !hasLeading.Get() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					s := leadingSlot.Get()
					if !s.ok {
						return nil
					}
					if s.icon.SVGFunc != nil {
						return s.icon.SVGFunc()
					}
					return s.icon.SVG
				},
				LabelFunc: func() string {
					s := leadingSlot.Get()
					if !s.ok {
						return ""
					}
					if s.icon.LabelFunc != nil {
						return s.icon.LabelFunc()
					}
					return s.icon.Label
				},
				StyleFunc: func() core.Style {
					s := leadingSlot.Get()
					if !s.ok {
						return core.Style{Display: core.DisplayNone}
					}
					st := s.icon.Style
					if s.icon.StyleFunc != nil {
						st = st.Merge(s.icon.StyleFunc())
					}
					return st
				},
			},
		},
	}
	glyph := core.Icon{
		SVGFunc: icon.Get,
		Style:   core.Style{Width: core.Pt(20), Height: core.Pt(20), FlexShrink: core.NoShrink, Color: core.ColorText},
		StyleFunc: func() core.Style {
			if !hasIcon.Get() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		},
	}
	text := core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Text{ContentFunc: label.Get, MaxLines: 1, Style: ui.TypeBody.Merge(core.Style{Color: core.ColorText})},
			core.Text{
				ContentFunc: desc.Get,
				MaxLines:    1,
				Style:       ui.TypeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
				StyleFunc: func() core.Style {
					if !hasDesc.Get() {
						return core.Style{Display: core.DisplayNone}
					}
					return core.Style{}
				},
			},
		},
	}
	trailing := core.Text{
		ContentFunc: func() string {
			s := trailingSlot.Get()
			if !s.ok {
				return ""
			}
			if s.text.ContentFunc != nil {
				return s.text.ContentFunc()
			}
			return s.text.Content
		},
		MaxLines: 1,
		StyleFunc: func() core.Style {
			s := trailingSlot.Get()
			if !s.ok {
				return core.Style{Display: core.DisplayNone}
			}
			st := s.text.Style
			if s.text.StyleFunc != nil {
				st = st.Merge(s.text.StyleFunc())
			}
			return st
		},
	}
	shortcutText := core.Text{
		ContentFunc: shortcut.Get,
		MaxLines:    1,
		Style:       ui.TypeCaption.Merge(core.Style{FlexShrink: core.NoShrink, Color: core.ColorTextMuted}),
		StyleFunc: func() core.Style {
			if !hasShortcut.Get() || !cx.Env().HardwareKeyboard() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		},
	}
	return core.View{
		TestIDFunc: testID.Get,
		Style:      core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children:   []core.Node{digitBadge, leading, glyph, text, trailing, shortcutText},
	}
}

// activeWorkspaceItems lists only workspaces that can be opened without restoring them.
func activeWorkspaceItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	workspaces := app.Workspaces.Get()
	group := locales.NavWorkspaces(cx)
	icon := lucide.Folder()
	out := make([]base.CommandItem, 0, len(workspaces))
	for _, w := range workspaces {
		if w.Archived {
			continue
		}
		out = append(out, base.CommandItem{
			ID:          "ws:" + w.ID,
			Label:       w.Title,
			Description: w.Branch,
			Group:       group,
			Icon:        icon,
		})
	}
	return out
}

// workspaceItems are the palette's workspace rows: the active workspaces, then the archived ones, found by title, branch or session title (Paseo use-archived-workspace-search), which their row brings back.
func workspaceItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	workspaces := app.Workspaces.Get()
	return appendWorkspaceItems(cx, app, workspaces, nil, make([]base.CommandItem, 0, len(workspaces)))
}

var (
	kwBotNew          = []string{"bot", "orca", "template"}
	kwSearchContent   = []string{"grep", "find in files"}
	kwConnectMCP      = []string{"mcp", "claude code", "codex", "outside agent"}
	kwWhatsNew        = []string{"changelog", "release notes"}
	kwOnboarding      = []string{"onboarding", "setup"}
	kwSplitSideBySide = []string{"split", "side by side"}
	kwVoiceDictate    = []string{"voice", "dictation", "microphone"}
	kwNavBots         = []string{"bot", "orca"}
	kwRepoPane        = []string{"git", "rebase", "bisect", "blame"}
	kwDeployPane      = []string{"release", "rollback", "kubernetes", "docker", "fly", "railway", "argo cd"}
	kwSessionMove     = []string{"move", "copy", "host", "another machine"}
	kwSessionFork     = []string{"fork session", "fork session"}
	kwSessionFiles    = []string{"changed files", "written files", "output"}
	kwSessionRewind   = []string{"rewind", "undo turn"}
	kwSessionArchive  = []string{"archive session", "archive session"}

	paneItemIDs = func() map[state.PaneKind]string {
		m := make(map[state.PaneKind]string, len(shellkit.WorkspacePanes)+3)
		for _, k := range shellkit.WorkspacePanes {
			m[k] = "pane:" + string(k)
		}
		m[state.PaneRepository] = "pane:" + string(state.PaneRepository)
		m[state.PaneDeploy] = "pane:" + string(state.PaneDeploy)
		m[state.PaneCanvas] = "pane:" + string(state.PaneCanvas)
		return m
	}()

	shortcutItemIDs = func() []string {
		out := make([]string, len(state.ShortcutActions))
		for i, a := range state.ShortcutActions {
			out[i] = "shortcut:" + a.ID
		}
		return out
	}()

	reviewItemIDs = func() []string {
		out := make([]string, len(state.ShortcutActions))
		for i, a := range state.ShortcutActions {
			if a.Scope == state.ScopeReview {
				out[i] = "review:" + a.ID
			}
		}
		return out
	}()
)

func appendWorkspaceItems(cx *core.Scope, app *state.AppState, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, out []base.CommandItem) []base.CommandItem {
	if len(workspaces) == 0 {
		return out
	}
	activeGroup := locales.NavWorkspaces(cx)
	folderIcon := lucide.Folder()

	// Pack all "ws:" and "archived:" IDs into a single backing string slab.
	archivedCount := 0
	idBytes := 0
	for i := range workspaces {
		w := &workspaces[i]
		if w.Archived {
			archivedCount++
			idBytes += len("archived:") + len(w.ID)
		} else {
			idBytes += len("ws:") + len(w.ID)
		}
	}
	var idBuf strings.Builder
	idBuf.Grow(idBytes)
	for i := range workspaces {
		w := &workspaces[i]
		if !w.Archived {
			idBuf.WriteString("ws:")
			idBuf.WriteString(w.ID)
		}
	}
	if archivedCount > 0 {
		for i := range workspaces {
			w := &workspaces[i]
			if w.Archived {
				idBuf.WriteString("archived:")
				idBuf.WriteString(w.ID)
			}
		}
	}
	allIDs := idBuf.String()
	idOff := 0
	for i := range workspaces {
		w := &workspaces[i]
		if w.Archived {
			continue
		}
		end := idOff + len("ws:") + len(w.ID)
		out = append(out, base.CommandItem{
			ID:          allIDs[idOff:end],
			Label:       w.Title,
			Description: w.Branch,
			Group:       activeGroup,
			Icon:        folderIcon,
		})
		idOff = end
	}
	if archivedCount == 0 {
		return out
	}
	if sessions == nil {
		sessions = app.Sessions.Get()
	}
	archivedGroup := locales.ShellGroupArchived(cx)
	restoreIcon := lucide.ArchiveRestore()
	archIdx := make(map[string]int, archivedCount)
	counts := make([]int, archivedCount)
	idx := 0
	for i := range workspaces {
		if workspaces[i].Archived {
			archIdx[workspaces[i].ID] = idx
			counts[idx] = 1
			idx++
		}
	}
	totalKW := archivedCount
	for i := range sessions {
		if j, ok := archIdx[sessions[i].WorkspaceID]; ok {
			counts[j]++
			totalKW++
		}
	}
	slab := make([]string, totalKW)
	kwSlices := make([][]string, archivedCount)
	pos := 0
	idx = 0
	for i := range workspaces {
		w := &workspaces[i]
		if !w.Archived {
			continue
		}
		c := counts[idx]
		s := slab[pos : pos+1 : pos+c]
		s[0] = w.Branch
		kwSlices[idx] = s
		pos += c
		idx++
	}
	for i := range sessions {
		if j, ok := archIdx[sessions[i].WorkspaceID]; ok {
			kwSlices[j] = append(kwSlices[j], sessions[i].Title)
		}
	}
	idx = 0
	for i := range workspaces {
		w := &workspaces[i]
		if !w.Archived {
			continue
		}
		end := idOff + len("archived:") + len(w.ID)
		out = append(out, base.CommandItem{
			ID:          allIDs[idOff:end],
			Label:       w.Title,
			Description: w.Branch,
			Keywords:    kwSlices[idx],
			Group:       archivedGroup,
			Icon:        restoreIcon,
		})
		idOff = end
		idx++
	}
	return out
}

// buildBaseCommandItems lists the palette's non-entity action, navigation, pane, tab, agent-control and composer rows before shortcuts are attached.
func buildBaseCommandItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	return appendBaseCommandItems(cx, app, make([]base.CommandItem, 0, 128))
}

func appendBaseCommandItems(cx *core.Scope, app *state.AppState, out []base.CommandItem) []base.CommandItem {
	sh := app.Shell
	actions := locales.ShellGroupActions(cx)

	// Pack the 5 localized keyword slices into one slab to avoid 5 separate small slice allocations.
	kwSlab := []string{
		locales.ArenaTitle(cx),
		locales.FleetLaunchArena(cx),
		locales.WelcomeStartDemo(cx),
		locales.NavSessions(cx),
		locales.NavAutomations(cx),
	}
	kwArena := kwSlab[0:2:2]
	kwDemo := kwSlab[2:3:3]
	kwResume := kwSlab[3:4:4]
	navAutoKW := kwSlab[4:5:5]

	// Quick Actions
	out = append(out,
		base.CommandItem{ID: "action:new-workspace", Label: locales.NewWorkspace(cx), Group: actions, Icon: lucide.Plus()},
		base.CommandItem{ID: "action:add-project", Label: locales.ShellAddProject(cx), Group: actions, Icon: lucide.FolderPlus()},
		base.CommandItem{ID: "action:new-window", Label: locales.ShellNewWindow(cx), Group: actions, Icon: lucide.AppWindow()},
		base.CommandItem{ID: "action:launch-arena", Label: locales.PaletteArena(cx), Keywords: kwArena, Group: actions, Icon: lucide.GitFork()},
		base.CommandItem{ID: "action:open-fleet", Label: locales.NavFleet(cx), Group: actions, Icon: lucide.LayoutGrid()},
		base.CommandItem{ID: "action:new-bot", Label: locales.BotsNewBot(cx), Keywords: kwBotNew, Group: actions, Icon: lucide.Bot()},
		base.CommandItem{ID: "action:demo-workspace", Label: locales.PaletteStartDemo(cx), Keywords: kwDemo, Group: actions, Icon: lucide.Sparkles()},
		base.CommandItem{ID: "action:search-chats", Label: locales.SearchChatsTitle(cx), Group: actions, Icon: lucide.Search()},
		base.CommandItem{ID: "action:search-content", Label: locales.ContentSearchTitle(cx), Keywords: kwSearchContent, Group: actions, Icon: lucide.TextSearch()},
		base.CommandItem{ID: "action:model-browser", Label: locales.ModelBrowserTitle(cx), Group: actions, Icon: lucide.Cpu()},
		base.CommandItem{ID: "action:import-session", Label: locales.ImportSessionTitle(cx), Group: actions, Icon: lucide.ClockFading()},
		base.CommandItem{ID: "action:resume-session", Label: locales.PaletteResumeSession(cx), Keywords: kwResume, Group: actions, Icon: lucide.RotateCcwClock()},
		base.CommandItem{ID: "action:voice-overlay", Label: locales.VoiceOverlayTitle(cx), Group: actions, Icon: lucide.AudioLines()},
		base.CommandItem{ID: "action:manage-labels", Label: locales.LabelsTitle(cx), Group: actions, Icon: lucide.Tag()},
		base.CommandItem{ID: "action:context-window", Label: locales.ContextWindowTitle(cx), Group: actions, Icon: lucide.Gauge()},
		base.CommandItem{ID: "action:diagnostics", Label: locales.DiagnosticsTitle(cx), Group: actions, Icon: lucide.Activity()},
		base.CommandItem{ID: "action:shortcuts", Label: locales.ShortcutsModalTitle(cx), Group: actions, Icon: lucide.Keyboard()},
		base.CommandItem{ID: "action:pair-device", Label: locales.HostPair(cx), Group: actions, Icon: lucide.QrCode()},
		base.CommandItem{ID: "action:connect-mcp-client", Label: locales.AccessMCPConnect(cx), Keywords: kwConnectMCP, Group: actions, Icon: lucide.Plug()},
		base.CommandItem{ID: "action:add-host", Label: locales.HostAdd(cx), Group: actions, Icon: lucide.Server()},
		base.CommandItem{ID: "action:toggle-explorer", Label: locales.ExplorerToggle(cx), Group: actions, Icon: lucide.PanelRight()},
		base.CommandItem{ID: "action:focus-mode", Label: locales.ShellFocusMode(cx), Group: actions, Icon: lucide.Maximize(), Checked: sh.FocusMode.Get()},
		base.CommandItem{ID: "action:cycle-theme", Label: locales.ShellCycleTheme(cx), Group: actions, Icon: lucide.Palette()},
		base.CommandItem{ID: "action:whats-new", Label: locales.ShellWhatsNew(cx), Keywords: kwWhatsNew, Group: actions, Icon: lucide.Gift()},
		base.CommandItem{ID: "action:onboarding", Label: locales.ShellOnboardWelcome(cx), Keywords: kwOnboarding, Group: actions, Icon: lucide.Compass()},
	)
	if app.SelectedWorkspaceID.Get() != "" {
		splitPane := app.SplitPane.Get()
		out = append(out, base.CommandItem{ID: "action:split-pane", Label: locales.PaneSplitReview(cx), Keywords: kwSplitSideBySide, Group: actions, Icon: lucide.Columns2(), Checked: splitPane == state.PaneDiff})
		out = append(out, base.CommandItem{ID: "action:session-split", Label: locales.SessionSplitToggle(cx), Keywords: kwSplitSideBySide, Group: actions, Icon: lucide.Columns2(), Checked: splitPane == state.PaneSessionChat})
		dictate, dictateIcon := locales.ComposerVoice(cx), lucide.Mic()
		if app.VoiceRecording.Get() {
			dictate, dictateIcon = locales.ComposerVoiceStop(cx), lucide.MicOff()
		}
		out = append(out, base.CommandItem{ID: "action:voice-dictate", Label: dictate, Keywords: kwVoiceDictate, Group: actions, Icon: dictateIcon})
		out = appendTaskItems(cx, out)
		for _, st := range app.ScriptRuns.Get() {
			item := base.CommandItem{ID: "script:" + st.ScriptID, Label: locales.ScriptsRunNamed(cx, st.Name), Description: st.Command, Group: locales.PaneScripts(cx), Icon: lucide.Play()}
			if st.Running {
				item.Label, item.Icon = locales.ScriptsStopNamed(cx, st.Name), lucide.Square()
			}
			out = append(out, item)
		}
	}
	if selWS := sh.SelectedWorkspaceIDs.Get(); len(selWS) > 0 {
		out = append(out, base.CommandItem{ID: "action:archive-selected", Label: locales.ShellArchiveSelected(cx, len(selWS)), Group: actions, Icon: lucide.Archive()})
	}

	// Sidebar grouping (Paseo root-contributions)
	mode := sh.GroupingNow()
	sidebarGroup := locales.ShellGroupSidebar(cx)
	out = append(out,
		base.CommandItem{ID: "group:status", Label: locales.ShellGroupByStatus(cx), Group: sidebarGroup, Icon: lucide.Activity(), Checked: mode == state.SidebarGroupStatus},
		base.CommandItem{ID: "group:project", Label: locales.ShellGroupByProject(cx), Group: sidebarGroup, Icon: lucide.FolderGit2(), Checked: mode == state.SidebarGroupProject},
		base.CommandItem{ID: "group:timeline", Label: locales.ShellGroupByTime(cx), Group: sidebarGroup, Icon: lucide.CalendarDays(), Checked: mode == state.SidebarGroupTimeline},
		base.CommandItem{ID: "sidebar:active-first", Label: locales.SidebarActiveFirst(cx), Group: sidebarGroup, Icon: lucide.Zap(), Checked: app.SidebarActiveFirst.Get()},
		base.CommandItem{ID: "sidebar:archived", Label: locales.SidebarArchived(cx), Group: sidebarGroup, Icon: lucide.Archive(), Checked: app.ShowArchived.Get()},
	)

	// Navigation
	navGroup := locales.ShellGroupNavigate(cx)
	out = append(out,
		base.CommandItem{ID: "nav:projects", Label: locales.NavProjects(cx), Group: navGroup, Icon: lucide.FolderGit2()},
		base.CommandItem{ID: "nav:bots", Label: locales.BotsSectionTitle(cx), Keywords: kwNavBots, Group: navGroup, Icon: lucide.Bot()},
		base.CommandItem{ID: "nav:automations", Label: navAutoKW[0], Group: navGroup, Icon: lucide.Timer()},
		base.CommandItem{ID: "nav:schedules", Label: locales.NavSchedules(cx), Keywords: navAutoKW, Group: navGroup, Icon: lucide.Clock()},
		base.CommandItem{ID: "nav:workflows", Label: locales.NavWorkflows(cx), Keywords: navAutoKW, Group: navGroup, Icon: lucide.Workflow()},
		base.CommandItem{ID: "nav:usage", Label: locales.NavUsage(cx), Group: navGroup, Icon: lucide.Gauge()},
		base.CommandItem{ID: "nav:remote-desktop", Label: locales.NavRemoteDesktop(cx), Group: navGroup, Icon: lucide.Monitor()},
		base.CommandItem{ID: "nav:plugins", Label: locales.NavPlugins(cx), Group: navGroup, Icon: lucide.Puzzle()},
		base.CommandItem{ID: "nav:settings", Label: locales.NavSettings(cx), Group: navGroup, Icon: lucide.Settings()},
	)
	if app.Cloudflare != nil {
		out = append(out, base.CommandItem{ID: "nav:cloudflare", Label: "Cloudflare", Group: navGroup, Icon: lucide.Cloud()})
	}

	// Panes
	panes := locales.ShellGroupPanes(cx)
	for _, k := range shellkit.WorkspacePanes {
		icon, label := shellkit.PaneIconAndLabel(cx, k)
		out = append(out, base.CommandItem{ID: paneItemIDs[k], Label: label, Group: panes, Icon: icon})
	}
	if app.RepositoryPaneAvailable() {
		icon, label := shellkit.PaneIconAndLabel(cx, state.PaneRepository)
		out = append(out, base.CommandItem{ID: paneItemIDs[state.PaneRepository], Label: label, Keywords: kwRepoPane, Group: panes, Icon: icon})
	}
	if app.DeployPaneAvailable() {
		icon, label := shellkit.PaneIconAndLabel(cx, state.PaneDeploy)
		out = append(out, base.CommandItem{ID: paneItemIDs[state.PaneDeploy], Label: label, Keywords: kwDeployPane, Group: panes, Icon: icon})
	}
	if app.CanvasSession() != "" {
		icon, label := shellkit.PaneIconAndLabel(cx, state.PaneCanvas)
		out = append(out, base.CommandItem{ID: paneItemIDs[state.PaneCanvas], Label: label, Group: panes, Icon: icon})
	}
	// The Review pane's keys work only while it shows; their rows run them there, opening it first.
	if app.SelectedWorkspaceID.Get() != "" {
		review := locales.PaneDiff(cx)
		diffIcon := lucide.GitCompare()
		for i, a := range state.ShortcutActions {
			if a.Scope == state.ScopeReview {
				out = append(out, base.CommandItem{ID: reviewItemIDs[i], Label: shortcuts.Label(cx, a.ID), Group: review, Icon: diffIcon, Shortcut: app.Shell.ShortcutCombo(a.ID)})
			}
		}
		// The comment column's Send to menu posts the notes as a review of the open change request when their lines are its lines.
		if pr := app.ReviewNotes.PR(); pr != nil && pr.State == "open" {
			out = append(out, base.CommandItem{ID: "action:post-pr-review", Label: locales.DiffPostPRReview(cx), Group: review, Icon: lucide.GitPullRequest(), Disabled: !app.ReviewNotes.CanPostPRReview()})
		}
	}
	out = append(out, base.CommandItem{ID: "action:copy-browser-host", Label: locales.BrowserCopyHostName(cx), Description: app.Browser.HostLabel, Group: panes, Icon: lucide.Copy()})

	// Tab commands for the open workspace (Paseo workspace-contributions)
	if ws := app.SelectedWorkspace(); ws != nil && app.ActiveNav.Get() == state.NavWorkspace {
		tabs := locales.ShellGroupTabs(cx)
		out = append(out,
			base.CommandItem{ID: "tab:prev", Label: locales.ShellPrevTab(cx), Group: tabs, Icon: lucide.ChevronLeft()},
			base.CommandItem{ID: "tab:next", Label: locales.ShellNextTab(cx), Group: tabs, Icon: lucide.ChevronRight()},
			base.CommandItem{ID: "tab:close", Label: locales.ShellCloseTab(cx), Group: tabs, Icon: lucide.X()},
			base.CommandItem{ID: "tab:close-others", Label: locales.ShellCloseOthers(cx), Group: tabs, Icon: lucide.X()},
			base.CommandItem{ID: "tab:close-left", Label: locales.ShellCloseLeft(cx), Group: tabs, Icon: lucide.ArrowLeftToLine()},
			base.CommandItem{ID: "tab:close-right", Label: locales.ShellCloseRight(cx), Group: tabs, Icon: lucide.ArrowRightToLine()},
			base.CommandItem{ID: "tab:rename", Label: locales.ShellRename(cx), Group: tabs, Icon: lucide.Pencil()},
			base.CommandItem{ID: "tab:new-window", Label: locales.ShellOpenInNewWindow(cx), Group: tabs, Icon: lucide.AppWindow()},
			base.CommandItem{ID: "tab:archive", Label: locales.ShellArchiveWorkspace(cx), Group: tabs, Icon: lucide.Archive()},
		)
		if app.SelectedSessionID.Get() != "" {
			out = append(out,
				base.CommandItem{ID: "tab:reload-session", Label: locales.ShellReloadSession(cx), Group: tabs, Icon: lucide.RefreshCw()},
				base.CommandItem{ID: "tab:copy-resume", Label: locales.ShellCopyResume(cx), Group: tabs, Icon: lucide.Copy()},
			)
		}
		if app.OpenFilePath.Get() != "" {
			out = append(out,
				base.CommandItem{ID: "tab:copy-path", Label: locales.ShellCopyFilePath(cx), Group: tabs, Icon: lucide.Copy()},
				base.CommandItem{ID: "tab:reveal", Label: locales.ShellRevealInFiles(cx), Group: tabs, Icon: lucide.FolderOpen()},
			)
		}
	}

	// Session controls for the focused session (Paseo agent-control-contributions)
	out = appendSessionControlItems(cx, app, out)

	// Composer stash and prompt links (T3 Code composer.stash, "Copy prompt link")
	out = appendComposerItems(cx, app, out)
	return out
}

// commandItems lists the palette's rows, with files among them. A row that performs a keyboard action shows the key bound to it now, and every action that works outside a focused list, slot or Review pane has a row.
func commandItems(cx *core.Scope, app *state.AppState, files []base.CommandItem) []base.CommandItem {
	workspaces := app.Workspaces.Get()
	sessions := app.Sessions.Get()
	out := make([]base.CommandItem, 0, 128+len(files)+len(workspaces)+len(sessions)+len(state.ShortcutActions))
	out = appendBaseCommandItems(cx, app, out)
	baseEnd := len(out)

	// Workspace files
	out = append(out, files...)

	out = appendWorkspaceItems(cx, app, workspaces, sessions, out)
	out = appendSessionItems(cx, app, sessions, out)

	return withShortcutsRange(cx, app, out, baseEnd)
}

// paletteItems are the rows a query that is not empty searches in q's scope, the workspace files among them for a search of every row.
func paletteItems(cx *core.Scope, app *state.AppState, q paletteQuery, files func() []base.CommandItem) []base.CommandItem {
	switch q.Scope {
	case scopeActions:
		return actionItems(cx, app)
	case scopeSessions:
		return sessionItems(cx, app)
	case scopeForge:
		return forgeItems(cx, app)
	case scopeSettings:
		return settingItems(cx, app.HasSetting)
	case scopeWorkspaces:
		if !q.Archived && len(q.Hosts) == 0 && len(q.Labels) == 0 {
			return workspaceItems(cx, app)
		}
		return filteredWorkspaceItems(cx, app, q)
	}
	return commandItems(cx, app, files())
}

type sessionDescKey struct {
	provider string
	status   protocol.SessionStatus
}

var (
	sessionDescMu    sync.Mutex
	sessionDescTable atomic.Pointer[map[sessionDescKey]string]
)

func internSessionDescription(k sessionDescKey) (string, *map[sessionDescKey]string) {
	sessionDescMu.Lock()
	defer sessionDescMu.Unlock()
	cur := sessionDescTable.Load()
	if cur != nil {
		if s, ok := (*cur)[k]; ok {
			return s, cur
		}
	}
	s := k.provider + " · " + string(k.status)
	size := 32
	if cur != nil && len(*cur) < 512 {
		size = len(*cur) + 1
	}
	next := make(map[sessionDescKey]string, size)
	if cur != nil && len(*cur) < 512 {
		for ek, ev := range *cur {
			next[ek] = ev
		}
	}
	next[k] = s
	sessionDescTable.Store(&next)
	return s, &next
}

// sessionItems are the palette's session rows, the live sessions of the active host, which "@" searches alone.
func sessionItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	sessions := app.Sessions.Get()
	if len(sessions) == 0 {
		return nil
	}
	return appendSessionItems(cx, app, sessions, make([]base.CommandItem, 0, len(sessions)))
}

func appendSessionItems(cx *core.Scope, app *state.AppState, sessions []protocol.SessionSnapshot, out []base.CommandItem) []base.CommandItem {
	if len(sessions) == 0 {
		return out
	}
	// Pack all "session:" + a.ID strings into a single contiguous slab.
	idBytes := 0
	for i := range sessions {
		if !sessions[i].Archived {
			idBytes += len("session:") + len(sessions[i].ID)
		}
	}
	if idBytes == 0 {
		return out
	}
	var idBuf strings.Builder
	idBuf.Grow(idBytes)
	for i := range sessions {
		if !sessions[i].Archived {
			idBuf.WriteString("session:")
			idBuf.WriteString(sessions[i].ID)
		}
	}
	allIDs := idBuf.String()

	dark := cx.Dark()
	group := locales.PaneChat(cx)
	providers := app.Providers.Get()
	type iconEntry struct {
		provider string
		icon     *core.SVG
	}
	var stackIcons [16]iconEntry
	nIcons := 0
	var iconMap map[string]*core.SVG
	lookupIcon := func(prov string) *core.SVG {
		if iconMap != nil {
			if ic, ok := iconMap[prov]; ok {
				return ic
			}
		} else {
			for i := range nIcons {
				if stackIcons[i].provider == prov {
					return stackIcons[i].icon
				}
			}
		}
		ext := ""
		for i := range providers {
			if providers[i].Provider == prov {
				ext = providers[i].Extends
				break
			}
		}
		ic := theme.ProviderIconSVG(prov, ext, dark)
		if iconMap != nil {
			iconMap[prov] = ic
		} else if nIcons < len(stackIcons) {
			stackIcons[nIcons] = iconEntry{provider: prov, icon: ic}
			nIcons++
		} else {
			iconMap = make(map[string]*core.SVG, nIcons+4)
			for i := range nIcons {
				iconMap[stackIcons[i].provider] = stackIcons[i].icon
			}
			iconMap[prov] = ic
		}
		return ic
	}

	descMap := sessionDescTable.Load()
	idOff := 0
	for i := range sessions {
		a := &sessions[i]
		if a.Archived {
			continue
		}
		icon := lookupIcon(a.Provider)
		dk := sessionDescKey{provider: a.Provider, status: a.Status}
		var desc string
		var ok bool
		if descMap != nil {
			desc, ok = (*descMap)[dk]
		}
		if !ok {
			desc, descMap = internSessionDescription(dk)
		}
		end := idOff + len("session:") + len(a.ID)
		out = append(out, base.CommandItem{
			ID:          allIDs[idOff:end],
			Label:       a.Title,
			Description: desc,
			Group:       group,
			Icon:        icon,
		})
		idOff = end
	}
	return out
}

// isEntityRow reports whether a palette row stands for a workspace, a session or a file rather than an action.
func isEntityRow(id string) bool {
	return strings.HasPrefix(id, "ws:") || strings.HasPrefix(id, "archived:") || strings.HasPrefix(id, "session:") || strings.HasPrefix(id, "file:")
}

// actionItems are the rows ">" searches: every row of commandItems that acts rather than opens a workspace, a session or a file.
func actionItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	out := make([]base.CommandItem, 0, 128+len(state.ShortcutActions))
	out = appendBaseCommandItems(cx, app, out)
	return withShortcuts(cx, app, out)
}

// paletteNeeds are the workspaces of the empty query's Needs you rows: the first paletteDigitKeys of those that wait on the user to act on any host, as the Dock badge counts them (state.HomeState.Waiting).
func paletteNeeds(app *state.AppState) []state.RankedWorkspace {
	needs := app.Home.Waiting()
	return needs[:min(len(needs), paletteDigitKeys)]
}

// rankedKey is the key of a ranked workspace among the palette's Needs you rows: its ID, a remote host's under its state.RemoteHostKey.
func rankedKey(r state.RankedWorkspace) string {
	if r.HostID != "" {
		return state.RemoteHostKey(r.HostID, r.Workspace.ID)
	}
	return r.Workspace.ID
}

// paletteRecentMax bounds the empty query's Recent rows.
const paletteRecentMax = 5

// triageItems are the rows of the empty query: Needs you, numbered for the digits that open them, Recent and the actions that apply now.
func triageItems(cx *core.Scope, app *state.AppState, needs []state.RankedWorkspace) []base.CommandItem {
	group := locales.InboxNeedsYou(cx)
	var out []base.CommandItem
	waiting := make(map[string]bool, len(needs))
	for i, r := range needs {
		host := app.ActiveHostName()
		where := ""
		if r.HostID == "" {
			waiting[r.Workspace.ID] = true
			where = projectName(app, r.Workspace)
		} else if h, ok := app.RemoteHost(r.HostID); ok {
			host = h.Name
		}
		if where != "" {
			where += " · "
		}
		out = append(out, base.CommandItem{
			ID:          "needs:" + rankedKey(r),
			Label:       cmp.Or(r.Workspace.Title, r.Workspace.ID),
			Description: state.WaitSummary(cx, r, app.HostSessions(r.HostID)),
			Group:       group,
			Leading:     attentionGlyph(cx, r.Kind),
			Trailing:    core.Text{Content: where + host, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: core.Shrink(1)}), StyleFunc: theme.Colored(ui.ColorsOf(cx).Faint)},
			Shortcut:    strconv.Itoa(i + 1),
		})
	}
	out = append(out, recentItems(cx, app, waiting)...)
	return append(out, verbItems(cx, app, len(needs) > 0)...)
}

// recentItems are the empty query's Recent rows: the sessions last shown in the main view, one per workspace, without the session on screen and the workspaces Needs you lists. A row shows the key that opens its workspace by its place in the sidebar.
func recentItems(cx *core.Scope, app *state.AppState, waiting map[string]bool) []base.CommandItem {
	sh := app.Shell
	recentIDs := app.RecentSessionIDs()
	if len(recentIDs) == 0 {
		return nil
	}
	onScreen := ""
	if app.ActiveNav.Get() == state.NavWorkspace {
		onScreen = app.SelectedSessionID.Get()
	}
	hasCandidate := false
	for _, id := range recentIDs {
		if id != onScreen {
			hasCandidate = true
			break
		}
	}
	if !hasCandidate {
		return nil
	}
	sessions, workspaces := app.Sessions.Get(), app.Workspaces.Get()
	if len(sessions) == 0 || len(workspaces) == 0 {
		return nil
	}

	// Avoid building O(N) lookup maps when recentIDs is small.
	var sessionByID map[string]int
	var wsByID map[string]int
	if len(recentIDs) > 8 {
		sessionByID = make(map[string]int, len(sessions))
		for i := range sessions {
			sessionByID[sessions[i].ID] = i
		}
		wsByID = make(map[string]int, len(workspaces))
		for i := range workspaces {
			wsByID[workspaces[i].ID] = i
		}
	}
	findSession := func(id string) int {
		if sessionByID != nil {
			if i, ok := sessionByID[id]; ok {
				return i
			}
			return -1
		}
		for i := range sessions {
			if sessions[i].ID == id {
				return i
			}
		}
		return -1
	}
	findWorkspace := func(id string) int {
		if wsByID != nil {
			if i, ok := wsByID[id]; ok {
				return i
			}
			return -1
		}
		for i := range workspaces {
			if workspaces[i].ID == id {
				return i
			}
		}
		return -1
	}

	var order []string
	orderLoaded := false
	var now time.Time
	group := locales.PaletteRecent(cx)
	var seenWS [paletteRecentMax]string
	seenCount := 0
	var out []base.CommandItem
	for _, id := range recentIDs {
		if len(out) == paletteRecentMax {
			break
		}
		if id == onScreen {
			continue
		}
		i := findSession(id)
		if i < 0 || sessions[i].Archived {
			continue
		}
		a := sessions[i]
		if waiting[a.WorkspaceID] {
			continue
		}
		dup := false
		for k := range seenCount {
			if seenWS[k] == a.WorkspaceID {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		w := findWorkspace(a.WorkspaceID)
		if w < 0 || workspaces[w].Archived {
			continue
		}
		ws := workspaces[w]
		seenWS[seenCount] = ws.ID
		seenCount++
		if !orderLoaded {
			order = sh.VisibleWorkspaceOrder()
			now = time.Now()
			out = make([]base.CommandItem, 0, paletteRecentMax)
			orderLoaded = true
		}
		key := ""
		if n := sh.JumpHint(order, ws.ID); n > 0 {
			key = sh.ShortcutCombo(state.WorkspaceJumpAction(n))
		}
		sessionTitle := ""
		if a.Title != ws.Title {
			sessionTitle = a.Title
		}
		out = append(out, base.CommandItem{
			ID:          "recent:" + a.ID,
			Label:       cmp.Or(ws.Title, ws.ID),
			Description: sessionTitle,
			Group:       group,
			Leading:     attentionGlyph(cx, state.RankWorkspace(ws, sessions, now).Kind),
			Shortcut:    key,
		})
	}
	return out
}

// verbItems are the empty query's actions: the verbs that apply now, approve and deny on the attention slot's card, the next workspace that needs the user, Ship with the delivery step its button shows, sending review comments, stopping the session, Done, Snooze, opening Review and a new task.
func verbItems(cx *core.Scope, app *state.AppState, needsUser bool) []base.CommandItem {
	sh := app.Shell
	inWorkspace := app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspace() != nil
	running := false
	if a := app.SelectedSession(); inWorkspace && a != nil {
		running = a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing
	}
	ship := false
	if inWorkspace && !app.CompactLayout.Get() {
		primary, _ := app.Ship.Action()
		ship = primary.Kind != state.ShipNone && !primary.Disabled() && !primary.AboutSession()
	}
	verbs := []struct {
		id    string
		label func() string
		icon  func() *core.SVG
		shown bool
	}{
		{"attention.approve", nil, lucide.ShieldCheck, app.Slot.Offers("attention.approve")},
		{"attention.deny", nil, lucide.ShieldX, app.Slot.Offers("attention.deny")},
		{"workspace.navigate.next_attention", nil, lucide.ArrowRight, needsUser},
		{"ship.primary", func() string { return workspace.ShipPrimaryLabel(cx, app) }, lucide.GitPullRequest, ship},
		{"review.sendNotes", nil, lucide.MessageSquareText, inWorkspace && len(app.ReviewNotes.Sendable()) > 0},
		{"session.interrupt", nil, lucide.Square, running},
		{"workspace.done_next", nil, lucide.CircleCheck, inWorkspace},
		{"snooze", func() string { return locales.PaletteSnooze(cx) }, lucide.Moon, inWorkspace},
		{"pane.review.toggle", nil, lucide.FileDiff, inWorkspace && app.ActivePane.Get() != state.PaneDiff},
		{"workspace.new", nil, lucide.Plus, true},
	}
	group := locales.ShellGroupActions(cx)
	var out []base.CommandItem
	for _, v := range verbs {
		if !v.shown {
			continue
		}
		label, key := "", ""
		if v.label != nil {
			label = v.label()
		} else {
			label = shortcuts.Label(cx, v.id)
		}
		// A key that works only where the palette took the focus from shows on no row, but for the attention slot's verbs the palette binds itself (paletteSlotKeys).
		if slices.Contains(paletteSlotVerbs, v.id) {
			key = paletteSlotCombo(sh, v.id)
		} else if a, ok := state.ShortcutActionByID(v.id); ok && !a.Scope.Focused() {
			key = sh.ShortcutCombo(v.id)
		}
		out = append(out, base.CommandItem{ID: "verb:" + v.id, Label: label, Group: group, Icon: v.icon(), Shortcut: key})
	}
	return out
}

// paletteSlotVerbs are the attention slot's actions among the empty query's verbs (verbItems) whose keys the palette binds (paletteSlotKeys).
var paletteSlotVerbs = []string{"attention.approve", "attention.deny"}

// paletteSlotKeys binds the current key of each of paletteSlotVerbs while the attention slot offers it, and again as a rebind or the slot's card changes. The palette's search field has the focus, so the keys bind even while editing. run performs an action by id.
func paletteSlotKeys(app *state.AppState, run func(id string)) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		for _, id := range paletteSlotVerbs {
			if !app.Slot.Offers(id) {
				continue
			}
			if combo := paletteSlotCombo(app.Shell, id); combo != "" {
				cx.OnKeyWith(combo, core.KeyOptions{When: core.KeyAlways}, func() { run(id) })
			}
		}
		return core.Group{}
	})
}

// paletteOwnKeys are the keys without a modifier that the palette's list takes from its search field (base.CommandPalette): moving the highlight, choosing the row and closing.
var paletteOwnKeys = []string{"up", "down", "pageup", "pagedown", "enter", "escape", "tab"}

// paletteSlotCombo is the key the palette binds for the attention slot's action id (paletteSlotKeys), or "" when id's key is one the palette keeps for itself on the empty query: a key of paletteOwnKeys, or a character that starts a scoped search (palettePrefixes), with or without Shift. A slot key may be any key, as the slot alone has the focus while it works.
func paletteSlotCombo(sh *state.ShellUIState, id string) string {
	combo := sh.ShortcutCombo(id)
	parts := strings.Split(strings.ToLower(combo), "+")
	key, mods := parts[len(parts)-1], parts[:len(parts)-1]
	if len(mods) == 0 && slices.Contains(paletteOwnKeys, key) {
		return ""
	}
	if len(key) == 1 && (len(mods) == 0 || len(mods) == 1 && mods[0] == "shift") {
		if _, ok := palettePrefixes[key[0]]; ok {
			return ""
		}
	}
	return combo
}

// attentionGlyph is a row's status glyph for attention kind k, in its color.
func attentionGlyph(cx *core.Scope, k state.AttentionKind) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Icon{
		SVG:       theme.AttentionGlyph(k)(),
		Label:     theme.AttentionLabel(cx, k),
		Style:     core.Style{Width: core.Pt(16), Height: core.Pt(16)},
		StyleFunc: func() core.Style { return core.Style{Color: theme.AttentionColor(k, cx.Dark(), colors.Faint())} },
	}
}

// projectName is the name of workspace w's project, "" when it has none the host lists.
func projectName(app *state.AppState, w protocol.Workspace) string {
	for _, p := range app.Projects.Get() {
		if p.ID == w.ProjectID {
			return p.Name
		}
	}
	return ""
}

// taskItems open the open workspace's task drawer on each issue tracker, as the workspace header's ⋯ Tasks does.
func taskItems(cx *core.Scope) []base.CommandItem {
	return appendTaskItems(cx, make([]base.CommandItem, 0, 3))
}

func appendTaskItems(cx *core.Scope, out []base.CommandItem) []base.CommandItem {
	group := locales.PaletteForgeGroup(cx)
	kw := []string{locales.WorkspaceTasks(cx)}
	todoIcon := lucide.ListTodo()
	return append(out,
		base.CommandItem{ID: "tasks:" + state.TaskSourceForge, Label: locales.GitIssuesTitle(cx), Keywords: kw, Group: group, Icon: lucide.CircleDot()},
		base.CommandItem{ID: "tasks:" + state.TaskSourceLinear, Label: "Linear", Keywords: kw, Group: group, Icon: todoIcon},
		base.CommandItem{ID: "tasks:" + state.TaskSourceJira, Label: "Jira", Keywords: kw, Group: group, Icon: todoIcon},
	)
}

// forgeItemID is the palette row of a forge issue or change request.
func forgeItemID(it protocol.ForgeItem) string {
	return "forge:" + it.Kind + ":" + strconv.Itoa(it.Number)
}

// forgeItems are the rows "#" searches: the active host's workspaces with a change request, which open the workspace; the open issues and change requests of the open workspace's repository, which attach to its prompt as the composer's "#" does; and the task drawer's trackers.
func forgeItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	group := locales.PaletteForgeGroup(cx)
	var out []base.CommandItem
	for _, w := range app.Workspaces.Get() {
		if w.Archived || w.CheckoutStatus == nil || w.CheckoutStatus.PullRequest == nil {
			continue
		}
		pr := w.CheckoutStatus.PullRequest
		def := protocol.LookupForgeDefinition(cmp.Or(pr.Forge, "github"))
		number := def.ChangeRequestPrefix + strconv.Itoa(pr.Number)
		out = append(out, base.CommandItem{
			ID:          "ws:" + w.ID,
			Label:       number + " " + pr.Title,
			Description: w.Title,
			Keywords:    []string{w.Title, w.Branch},
			Group:       group,
			Icon:        lucide.GitPullRequest(),
		})
	}
	if app.SelectedWorkspace() == nil {
		return out
	}
	for _, it := range app.ForgeComposer.Items.Get() {
		icon := lucide.CircleDot()
		if it.Kind == protocol.ForgeItemChangeRequest {
			icon = lucide.GitPullRequest()
		}
		out = append(out, base.CommandItem{
			ID:          forgeItemID(it),
			Label:       state.ForgeItemLabel(it),
			Description: strings.Join(it.Labels, ", "),
			Keywords:    it.Labels,
			Group:       group,
			Icon:        icon,
		})
	}
	return append(out, taskItems(cx)...)
}

// settingItems are the rows "," searches: Settings' sections, then every setting of state.SettingsIndex under the group and section that show it, each of which opens Settings on it.
func settingItems(cx *core.Scope, has func(id string) bool) []base.CommandItem {
	group := locales.NavSettings(cx)
	type where struct {
		path string
		icon func() *core.SVG
	}
	sections := make(map[string]where, len(state.SettingsSections))
	var out []base.CommandItem
	for _, sec := range state.SettingsSections {
		label, sectionGroup, icon := screens.SettingsSectionInfo(cx, sec)
		path := label
		if sectionGroup != "" && sectionGroup != label {
			path = sectionGroup + " › " + label
		}
		sections[sec.ID] = where{path, icon}
		description := sectionGroup
		if sectionGroup == label {
			description = ""
		}
		out = append(out, base.CommandItem{ID: "setting:" + sec.ID, Label: label, Description: description, Group: group, Icon: icon()})
	}
	msgs := locales.For(cx)
	for _, e := range state.SettingsIndex {
		if !has(e.ID) {
			continue
		}
		sec := sections[e.Section]
		out = append(out, base.CommandItem{ID: "setting:" + e.ID, Label: e.Title(msgs), Description: sec.path, Keywords: e.Keywords, Group: group, Icon: sec.icon()})
	}
	return out
}

// hostWorkspaceID is the palette row of another host's workspace.
func hostWorkspaceID(hw state.HostWorkspace) string {
	return "hostws:" + hw.HostID + "/" + hw.Workspace.ID
}

type filteredLabelInfo struct {
	name string
	mask uint64
}

// matchesAllLabelIDsInfo reports whether every filter in values matches at least one label name resolved from labelIDs via labels.
func matchesAllLabelIDsInfo(values, labelIDs []string, labels map[string]filteredLabelInfo) bool {
	for _, v := range values {
		found := false
		for _, id := range labelIDs {
			if info, ok := labels[id]; ok && formdata.ContainsFoldLower(info.name, v) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// filteredWorkspaceItems are the workspaces q's filters keep: with is:archived the archived ones, which their row brings back, else the active ones; with label: those with a label of that name; with host: those of a host of that name, other saved hosts' among them, which their row switches to.
func filteredWorkspaceItems(cx *core.Scope, app *state.AppState, q paletteQuery) []base.CommandItem {
	host := app.ActiveHostName()
	var localHostBuf [1]string
	localHostBuf[0] = host
	localHostMatches := matchesAll(q.Hosts, localHostBuf[:])
	var out []base.CommandItem
	if localHostMatches {
		allLabels := app.Labels.Get()
		labels := make(map[string]filteredLabelInfo, len(allLabels))
		useMask := len(q.Labels) > 0 && len(q.Labels) <= 64
		var wantMask, unionMask uint64
		if useMask {
			if len(q.Labels) == 64 {
				wantMask = ^uint64(0)
			} else {
				wantMask = (uint64(1) << len(q.Labels)) - 1
			}
		}
		for i := range allLabels {
			l := &allLabels[i]
			var m uint64
			if useMask {
				for j, f := range q.Labels {
					if formdata.ContainsFoldLower(l.Name, f) {
						m |= uint64(1) << j
					}
				}
				unionMask |= m
			}
			labels[l.ID] = filteredLabelInfo{name: l.Name, mask: m}
		}
		workspaces := app.Workspaces.Get()
		if !useMask || unionMask == wantMask {
			wsGroup := locales.NavWorkspaces(cx)
			wsIcon := lucide.Folder()
			idPrefix := "ws:"
			if q.Archived {
				wsGroup = locales.ShellGroupArchived(cx)
				wsIcon = lucide.ArchiveRestore()
				idPrefix = "archived:"
			}
			var stackMatched [64]int
			matched := stackMatched[:0]
			idBytes := 0
			kwTotal := 0
			for i := range workspaces {
				w := &workspaces[i]
				if w.Archived != q.Archived {
					continue
				}
				if len(q.Labels) > 0 {
					if len(w.LabelIDs) == 0 {
						continue
					}
					if useMask {
						var got uint64
						for _, id := range w.LabelIDs {
							got |= labels[id].mask
						}
						if got != wantMask {
							continue
						}
					} else if !matchesAllLabelIDsInfo(q.Labels, w.LabelIDs, labels) {
						continue
					}
				}
				matched = append(matched, i)
				idBytes += len(idPrefix) + len(w.ID)
				kwTotal += len(w.LabelIDs)
			}
			if len(matched) > 0 {
				var idBuf strings.Builder
				idBuf.Grow(idBytes)
				for _, wi := range matched {
					idBuf.WriteString(idPrefix)
					idBuf.WriteString(workspaces[wi].ID)
				}
				allIDs := idBuf.String()
				var kwSlab []string
				if kwTotal > 0 {
					kwSlab = make([]string, 0, kwTotal)
				}
				out = make([]base.CommandItem, len(matched))
				idOff := 0
				for idx, wi := range matched {
					w := &workspaces[wi]
					end := idOff + len(idPrefix) + len(w.ID)
					var names []string
					if len(w.LabelIDs) > 0 {
						start := len(kwSlab)
						for _, id := range w.LabelIDs {
							if info, ok := labels[id]; ok {
								kwSlab = append(kwSlab, info.name)
							}
						}
						if len(kwSlab) > start {
							names = kwSlab[start:len(kwSlab):len(kwSlab)]
						}
					}
					out[idx] = base.CommandItem{
						ID:          allIDs[idOff:end],
						Label:       w.Title,
						Description: w.Branch,
						Keywords:    names,
						Group:       wsGroup,
						Icon:        wsIcon,
					}
					idOff = end
				}
			}
		}
	}
	// Other hosts list their active workspaces without the labels, which are each host's own.
	if q.Archived || len(q.Labels) > 0 {
		return out
	}
	remotes := app.RemoteWorkspaces.Get()
	if len(remotes) == 0 {
		return out
	}
	remoteGroup := locales.HostOtherHosts(cx)
	remoteIcon := lucide.Server()
	var hostBuf [1]string
	for _, hw := range remotes {
		hostBuf[0] = hw.HostName
		if !matchesAll(q.Hosts, hostBuf[:]) {
			continue
		}
		out = append(out, base.CommandItem{ID: hostWorkspaceID(hw), Label: hw.Workspace.Title, Description: hw.HostName, Keywords: []string{hw.Workspace.Branch}, Group: remoteGroup, Icon: remoteIcon})
	}
	return out
}

// commandShortcuts maps the palette's rows to the keyboard actions they perform.
var commandShortcuts = map[string]string{
	"action:new-workspace":   "workspace.new",
	"action:new-window":      "window.new",
	"action:open-fleet":      "nav.fleet",
	"action:search-chats":    "search.chats",
	"action:search-content":  "search.content",
	"action:shortcuts":       "shortcuts.dialog.toggle",
	"action:toggle-explorer": "sidebar.toggle.right",
	"action:focus-mode":      "view.toggle.focus",
	"action:cycle-theme":     "theme.cycle",
	"action:session-split":   "session.split.toggle",
	"action:split-pane":      "split.review",
	"nav:settings":           "settings.open",
	"pane:chat":              "pane.chat",
	"pane:terminal":          "pane.terminal",
	"pane:repository":        "pane.repository",
	"pane:deploy":            "pane.deploy",
	"pane:editor":            "pane.editor",
	"pane:diff":              "pane.diff",
	"pane:git":               "pane.git",
	"pane:browser":           "pane.browser",
	"pane:design":            "pane.design",
	"pane:scripts":           "pane.scripts",
	"tab:prev":               "workspace.tab.previous",
	"tab:next":               "workspace.tab.next",
	"tab:archive":            "workspace.archive",
	"composer:stash":         "composer.stash",
}

// focusedOffers reports whether action a of a focused scope gets a palette row (tracked): the attention slot's actions that apply to its card on show, and Home's list actions that apply to its selected row; the Review pane's actions have rows of their own verbs.
func focusedOffers(app *state.AppState, a state.ShortcutAction) bool {
	switch a.Scope {
	case state.ScopeSlot:
		return app.Slot.Offers(a.ID)
	case state.ScopeList:
		return app.Home.Offers(a.ID)
	}
	return false
}

var coveredCommandShortcuts = func() map[string]bool {
	m := make(map[string]bool, len(commandShortcuts))
	for _, id := range commandShortcuts {
		m[id] = true
	}
	return m
}()

// withShortcuts sets the key of each row that performs a keyboard action, and adds a row for every other action that works outside a focused list, slot or Review pane, and for the actions of the attention slot and Home's list that apply now (focusedOffers).
func withShortcuts(cx *core.Scope, app *state.AppState, items []base.CommandItem) []base.CommandItem {
	return withShortcutsRange(cx, app, items, len(items))
}

func withShortcutsRange(cx *core.Scope, app *state.AppState, items []base.CommandItem, scanLimit int) []base.CommandItem {
	for i := range scanLimit {
		if id, ok := commandShortcuts[items[i].ID]; ok {
			items[i].Shortcut = app.Shell.ShortcutCombo(id)
		}
	}
	kbIcon := lucide.Keyboard()
	for i, a := range state.ShortcutActions {
		if coveredCommandShortcuts[a.ID] || (a.Scope.Focused() && !focusedOffers(app, a)) {
			continue
		}
		// A slot key works only while the slot has the focus, which the palette takes, so the slot's rows show no key.
		key := ""
		if !a.Scope.Focused() {
			key = app.Shell.ShortcutCombo(a.ID)
		}
		items = append(items, base.CommandItem{
			ID:       shortcutItemIDs[i],
			Disabled: a.Live != nil && !a.Live(app),
			Label:    shortcuts.Label(cx, a.ID),
			Group:    shortcuts.GroupLabel(cx, a.Group),
			Icon:     kbIcon,
			Shortcut: key,
		})
	}
	return items
}

// sessionControlItems switches the focused session's profile, model, mode and thinking effort from the palette.
func sessionControlItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	return appendSessionControlItems(cx, app, nil)
}

func appendSessionControlItems(cx *core.Scope, app *state.AppState, out []base.CommandItem) []base.CommandItem {
	a := app.SelectedSession()
	if a == nil || app.ActiveNav.Get() != state.NavWorkspace {
		return out
	}
	var prov *protocol.ProviderSnapshotEntry
	for _, p := range app.Providers.Get() {
		if p.Provider == a.Provider {
			cp := p
			prov = &cp
		}
	}
	group := locales.ShellGroupSession(cx)
	if !app.SelectedSessionMoved() {
		out = append(out, base.CommandItem{ID: "session-move", Label: locales.SessionMoveAction(cx), Keywords: kwSessionMove, Group: group, Icon: lucide.ArrowRightLeft()})
	}
	if app.SessionFiles.Available() {
		out = append(out, base.CommandItem{ID: "session-files", Label: locales.SessionFilesTitle(cx), Keywords: kwSessionFiles, Group: group, Icon: lucide.Files()})
	}
	// The chat header's ⋯ (session_menu.go)
	out = append(out,
		base.CommandItem{ID: "session-side-chat", Label: locales.SideChatAsk(cx), Group: group, Icon: lucide.MessageSquarePlus()},
		base.CommandItem{ID: "session-fork", Label: locales.SessionFork(cx), Keywords: kwSessionFork, Group: group, Icon: lucide.GitFork()},
		base.CommandItem{ID: "session-rewind", Label: locales.SessionRewind(cx), Keywords: kwSessionRewind, Group: group, Icon: lucide.RotateCcw()},
		base.CommandItem{ID: "session-regenerate-title", Label: locales.TitleRegenerate(cx), Group: group, Icon: lucide.Sparkles()},
		base.CommandItem{ID: "session-export", Label: locales.ChatExportMarkdown(cx), Group: group, Icon: lucide.Copy()},
		base.CommandItem{ID: "session-save", Label: locales.ChatSaveFile(cx), Group: group, Icon: lucide.Download()},
		base.CommandItem{ID: "session-copy-link", Label: locales.ComposerCopySessionLink(cx), Group: group, Icon: lucide.Link()},
		base.CommandItem{ID: "session-archive", Label: locales.SessionArchive(cx), Keywords: kwSessionArchive, Group: group, Icon: lucide.Archive()},
	)
	for _, p := range app.Profiles.Get() {
		out = append(out, base.CommandItem{ID: "session-profile:" + p.ID, Label: locales.ShellUseProfile(cx, p.Name), Description: p.Description, Group: group, Icon: lucide.UserCheck(), Checked: app.UsesProfile(p)})
	}
	if prov == nil {
		return out
	}
	var current *protocol.AgentModelDefinition
	for i, m := range prov.Models {
		if m.ID == a.Model {
			current = &prov.Models[i]
		}
		label := m.Label
		if label == "" {
			label = m.ID
		}
		out = append(out, base.CommandItem{ID: "session-model:" + m.ID, Label: locales.ShellSwitchModel(cx, label), Description: m.Description, Group: group, Icon: lucide.Cpu(), Checked: m.ID == a.Model})
	}
	for _, m := range prov.Modes {
		label := m.Label
		if label == "" {
			label = m.ID
		}
		out = append(out, base.CommandItem{ID: "session-mode:" + m.ID, Label: locales.ShellSwitchMode(cx, label), Description: m.Description, Group: group, Icon: lucide.Shield(), Checked: m.ID == a.Mode})
	}
	if current != nil {
		for _, t := range current.ThinkingOptions {
			label := t.Label
			if label == "" {
				label = t.ID
			}
			out = append(out, base.CommandItem{ID: "session-thinking:" + t.ID, Label: locales.ShellSwitchThinking(cx, label), Group: group, Icon: lucide.Brain(), Checked: t.ID == a.ThinkingOption})
		}
	}
	return out
}

// paneWorkspacePicker resolves a global pane action without implicitly reopening an archived workspace.
func paneWorkspacePicker(cx *core.Scope, app *state.AppState) core.Node {
	target := app.Shell.PanePicker
	title := func() string {
		_, label := shellkit.PaneMeta(cx, target.Get())
		return label() + " · " + locales.NavWorkspaces(cx)
	}
	return motion.CommandDialog{
		TestID: "pane-workspace-dialog",
		Open:   func() bool { return target.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				target.Set("")
			}
		},
		Command: ui.Command{
			TestID:          "pane-workspaces",
			PlaceholderFunc: title,
			SearchLabelFunc: title,
			EmptyTextFunc:   func() string { return locales.CommandNoResults(cx) },
			Items:           func() []base.CommandItem { return activeWorkspaceItems(cx, app) },
			OnSelect: func(id string) {
				k := target.GetUntracked()
				target.Set("")
				app.OpenWorkspacePane(strings.TrimPrefix(id, "ws:"), k)
			},
		},
	}
}
