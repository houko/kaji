// Package shortcuts binds the app's rebindable keyboard actions and names them for menus and settings.
package shortcuts

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Label names action id in the app's language.
func Label(cx *core.Scope, id string) string {
	switch id {
	case "command-center.toggle":
		return locales.CommandCenter(cx)
	case "command-center.files":
		return locales.ShellSearchFiles(cx)
	case "sidebar.toggle.left":
		return locales.SidebarToggle(cx)
	case "sidebar.toggle.right":
		return locales.ExplorerToggle(cx)
	case "view.toggle.focus":
		return locales.ShellFocusMode(cx)
	case "theme.cycle":
		return locales.ShellCycleTheme(cx)
	case "settings.open":
		return locales.NavSettings(cx)
	case "shortcuts.dialog.toggle":
		return locales.ShortcutsModalTitle(cx)
	case "window.new":
		return locales.ShellNewWindow(cx)
	case "search.chats":
		return locales.SearchChatsTitle(cx)
	case "search.content":
		return locales.ContentSearchTitle(cx)
	case "pane.find":
		return locales.ShellFindInPane(cx)
	case "workspace.new":
		return locales.NewWorkspace(cx)
	case "workspace.navigate.previous":
		return locales.ShellPrevWorkspace(cx)
	case "workspace.navigate.next":
		return locales.ShellNextWorkspace(cx)
	case "workspace.navigate.next_attention":
		return locales.ShellNextAttention(cx)
	case "workspace.tab.previous":
		return locales.ShellPrevTab(cx)
	case "workspace.tab.next":
		return locales.ShellNextTab(cx)
	case "workspace.archive":
		return locales.ShellArchiveWorkspace(cx)
	case "workspace.archive.undo":
		return locales.ShellUndoArchive(cx)
	case "workspace.pin":
		return locales.ShellPinWorkspace(cx)
	case "workspace.terminal.new":
		return locales.ShellNewTerminal(cx)
	case "file.save":
		return locales.EditorSave(cx)
	case "review.file.next":
		return locales.ReviewNextFile(cx)
	case "review.file.prev":
		return locales.ReviewPrevFile(cx)
	case "review.hunk.next":
		return locales.ReviewNextHunk(cx)
	case "review.hunk.prev":
		return locales.ReviewPrevHunk(cx)
	case "review.comment":
		return locales.DiffReviewComment(cx)
	case "review.sendNotes":
		return locales.DiffSendNotesShortcut(cx)
	case "review.sendNotesTo":
		return locales.DiffSendToChoose(cx)
	case "nav.fleet":
		return locales.NavFleet(cx)
	case "nav.back":
		return locales.NavigationBack(cx)
	case "nav.forward":
		return locales.NavigationForward(cx)
	case "terminal.dock":
		return locales.TerminalToolWindow(cx)
	case "nav.home":
		return locales.NavHome(cx)
	case "workspace.done_next":
		return locales.ShortcutDoneNext(cx)
	case "list.down":
		return locales.ShortcutListDown(cx)
	case "list.up":
		return locales.ShortcutListUp(cx)
	case "list.open":
		return locales.ShortcutListOpen(cx)
	case "list.approve":
		return locales.AttentionApprove(cx)
	case "list.approve_always":
		return locales.PermissionAllowAlways(cx)
	case "list.deny":
		return locales.PermissionDeny(cx)
	case "list.reply":
		return locales.HomeReply(cx)
	case "list.done":
		return locales.InboxMarkDone(cx)
	case "list.snooze":
		return locales.InboxSnooze(cx)
	case "list.unread":
		return locales.WorkspaceMarkUnread(cx)
	case "list.select":
		return locales.ShortcutListSelect(cx)
	case "list.dispatch":
		return locales.ShortcutListDispatch(cx)
	case "list.pin":
		return locales.ActionPin(cx)
	case "list.mute":
		return locales.ShortcutListMute(cx)
	case "list.rename":
		return locales.ShellRename(cx)
	case "list.archive":
		return locales.SessionArchive(cx)
	case "dispatch.send":
		return locales.HomeDispatch(cx)
	case "dispatch.send.stay":
		return locales.HomeDispatchStay(cx)
	case state.ActionQuickTask:
		return locales.QuickTask(cx)
	case state.ActionWindowPicture:
		return locales.WindowPicture(cx)
	case "pane.chat":
		return locales.PaneChat(cx)
	case "pane.terminal":
		return locales.PaneTerminal(cx)
	case "pane.editor":
		return locales.PaneEditor(cx)
	case "pane.diff":
		return locales.PaneDiff(cx)
	case "pane.git":
		return locales.PaneGit(cx)
	case "pane.browser":
		return locales.PaneBrowser(cx)
	case "pane.design":
		return locales.PaneDesign(cx)
	case "pane.repository":
		return locales.PaneRepository(cx)
	case "pane.deploy":
		return locales.PaneDeploy(cx)
	case "pane.canvas":
		return locales.PaneCanvas(cx)
	case "pane.scripts":
		return locales.PaneScripts(cx)
	case "pane.review.toggle":
		return locales.ShellToggleReview(cx)
	case "pane.terminal.toggle":
		return locales.ShellToggleTerminal(cx)
	case "script.main.toggle":
		return locales.ScriptsToggleMain(cx)
	case "browser.address":
		return locales.BrowserEditAddress(cx)
	case "browser.reload":
		return locales.BrowserReloadPage(cx)
	case "browser.tab.reopen":
		return locales.BrowserReopenTab(cx)
	case "chat.prompt.previous":
		return locales.ShortcutPromptPrevious(cx)
	case "chat.prompt.next":
		return locales.ShortcutPromptNext(cx)
	case "split.review":
		return locales.PaneSplitReview(cx)
	case "split.close":
		return locales.PaneSplitClose(cx)
	case "ship.primary":
		return locales.ShipPrimaryShortcut(cx)
	case "session.new":
		return locales.SessionNew(cx)
	case "session.interrupt":
		return locales.ShellInterruptSession(cx)
	case "session.split.toggle":
		return locales.SessionSplitToggle(cx)
	case "attention.focus":
		return locales.AttentionFocus(cx)
	case "attention.primary":
		return locales.AttentionPrimary(cx)
	case "attention.approve":
		return locales.AttentionApprove(cx)
	case "attention.approve_always":
		return locales.PermissionAllowAlways(cx)
	case "attention.deny":
		return locales.PermissionDeny(cx)
	case "attention.next":
		return locales.AttentionNextCard(cx)
	case "attention.prev":
		return locales.AttentionPrevCard(cx)
	case "attention.composer":
		return locales.AttentionComposer(cx)
	case "composer.stash":
		return locales.ComposerStash(cx)
	case "composer.send.background":
		return locales.ComposerSendBackground(cx) + " / " + locales.ComposerSendAndNew(cx)
	case "composer.send.alternate":
		return locales.ComposerSendSteer(cx)
	case "composer.paste.text":
		return locales.ComposerPasteAsText(cx)
	case "session.config":
		return locales.ComposerSessionConfig(cx)
	}
	if n, ok := strings.CutPrefix(id, "attention.option."); ok {
		return locales.AttentionOption(cx, n)
	}
	if n, ok := strings.CutPrefix(id, "list.option."); ok {
		return locales.AttentionOption(cx, n)
	}
	if n, ok := strings.CutPrefix(id, "workspace.jump."); ok {
		return locales.ShortcutJumpWorkspace(cx, n)
	}
	return id
}

// GroupLabel names a shortcut group.
func GroupLabel(cx *core.Scope, group string) string {
	switch group {
	case state.ShortcutGroupWorkspace:
		return locales.NavWorkspaces(cx)
	case state.ShortcutGroupPanes:
		return locales.ShellPanes(cx)
	case state.ShortcutGroupSession:
		return locales.ShellSession(cx)
	case state.ShortcutGroupComposer:
		return locales.ShortcutGroupComposer(cx)
	}
	return locales.SettingsGeneral(cx)
}

// ScopeLabel names where a scope's keys work.
func ScopeLabel(cx *core.Scope, scope state.ShortcutScope) string {
	switch scope {
	case state.ScopeNotEditing:
		return locales.ShortcutScopeNotEditing(cx)
	case state.ScopeList:
		return locales.ShortcutScopeList(cx)
	case state.ScopeSlot:
		return locales.ShortcutScopeSlot(cx)
	case state.ScopeReview:
		return locales.ShortcutScopeReview(cx)
	case state.ScopeComposer:
		return locales.ShortcutGroupComposer(cx)
	case state.ScopeDispatch:
		return locales.ShortcutScopeDispatch(cx)
	case state.ScopeSystem:
		return locales.ShortcutScopeSystem(cx)
	}
	return locales.ShortcutScopeGlobal(cx)
}

// Tooltip is an icon button's tooltip for action id: its name with the key bound to it now, or the name alone while it is unassigned (tracked).
func Tooltip(cx *core.Scope, app *state.AppState, id string) func() string {
	return func() string {
		if key := Display(cx, app.Shell.ShortcutCombo(id)); key != "" {
			return locales.ShortcutTooltip(cx, Label(cx, id), key)
		}
		return Label(cx, id)
	}
}

// Display shows combo as the platform does, or "" when unassigned.
func Display(cx *core.Scope, combo string) string {
	if combo == "" {
		return ""
	}
	return cx.KeyLabel(combo)
}

var (
	windowActions = sync.OnceValue(func() []state.ShortcutAction {
		out := make([]state.ShortcutAction, 0, len(state.ShortcutActions))
		for _, a := range state.ShortcutActions {
			if a.Scope == state.ScopeGlobal || a.Scope == state.ScopeNotEditing {
				out = append(out, a)
			}
		}
		return out
	})
	actionsByScope = sync.OnceValue(func() map[state.ShortcutScope][]state.ShortcutAction {
		m := make(map[state.ShortcutScope][]state.ShortcutAction, 8)
		for _, a := range state.ShortcutActions {
			m[a.Scope] = append(m[a.Scope], a)
		}
		return m
	})
)

// Bindings registers the current key of every global action, and of every action that works outside text inputs, while it is live (ShortcutAction.Live), and binds them again whenever an override or a liveness changes, so a rebind takes effect at once. While a terminal has the keyboard focus it leaves it the keys the terminal takes, so Control+D, Control+J or Control+W reach the shell where mod is Control. run performs an action by id and reports whether it applied. The other scopes are bound by the views they belong to (ComposerBindings, ScopedBindings).
func Bindings(app *state.AppState, run func(id string) bool) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.Shell.ShortcutsRebind.Get()
		var terminal map[string]bool
		var envOS core.OS
		var apple bool
		if app.FocusedTerminalID != nil && app.FocusedTerminalID.Get() != "" {
			env := cx.Env()
			envOS, apple = env.OS(), env.AppleKeys()
			terminal = terminalKeys(envOS, apple)
		}
		for _, a := range windowActions() {
			var opts core.KeyOptions
			if a.Scope == state.ScopeNotEditing {
				opts.When = core.KeyNotEditing
			}
			if a.Live != nil && !a.Live(app) {
				continue
			}
			if a.InText {
				opts.When = core.KeyAlways
			}
			id := a.ID
			combo := app.Shell.ShortcutCombo(id)
			if combo == "" {
				continue
			}
			// The dock owns its default toggle even when its PTY has focus. Custom bindings still yield to terminal input.
			dockToggle := id == "terminal.dock" && combo == a.Default && app.DockVisible()
			if !dockToggle && terminal != nil && terminal[core.KeyLabel(combo, envOS, apple, "")] {
				continue
			}
			if combo == "escape" {
				if id == "session.interrupt" && backOnlyNavigates(cx, app) {
					// On phones, tablets and compact windows back is the navigation gesture, Android's back button and the browser's back, which only go back and never stop the session; the composer's Stop does.
					continue
				}
				// A plain Escape goes through the back chain, so open menus, popovers and dialogs close first; it takes the press only when the action applied, leaving back to the navigation stacks otherwise.
				cx.OnBackPress(func() bool { return run(id) })
				continue
			}
			cx.OnKeyWith(combo, opts, func() { run(id) })
		}
		return core.Group{}
	})
}

type terminalKeysCacheKey struct {
	os    core.OS
	apple bool
}

type terminalKeysEntry struct {
	key  terminalKeysCacheKey
	keys map[string]bool
}

var (
	hotTermKeys0      atomic.Pointer[terminalKeysEntry]
	hotTermKeys1      atomic.Pointer[terminalKeysEntry]
	terminalKeysCache sync.Map // map[terminalKeysCacheKey]map[string]bool
)

// terminalKeys is the set of keys, as core.KeyLabel names them for os, that a focused terminal view binds itself, as base/terminal's view does while it has the focus: the named keys with any of Control, Alt and Shift, Control's chords of the text keys and, but where Option types characters (apple), Alt's, and its font size keys. NSGo neither exports them nor lets a focused view's own keys win over app-wide keys bound after them, so Kaji copies the list: https://github.com/nsgo-dev/nsgo/issues/3230
// The returned map is cached and shared; callers must treat it as read-only.
func terminalKeys(os core.OS, apple bool) map[string]bool {
	cacheKey := terminalKeysCacheKey{os: os, apple: apple}
	if e := hotTermKeys0.Load(); e != nil && e.key == cacheKey {
		return e.keys
	}
	if e := hotTermKeys1.Load(); e != nil && e.key == cacheKey {
		return e.keys
	}
	if cached, ok := terminalKeysCache.Load(cacheKey); ok {
		keys := cached.(map[string]bool)
		entry := &terminalKeysEntry{key: cacheKey, keys: keys}
		if e0 := hotTermKeys0.Load(); e0 == nil || e0.key == cacheKey {
			hotTermKeys0.Store(entry)
		} else {
			hotTermKeys1.Store(entry)
		}
		return keys
	}
	keys := make(map[string]bool, 420)
	add := func(key string) { keys[core.KeyLabel(key, os, apple, "")] = true }
	for _, k := range []string{"enter", "escape", "backspace", "tab", "delete", "home", "end", "pageup", "pagedown", "left", "right", "up", "down", "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12"} {
		for m := range 8 {
			key := k
			if m&4 != 0 {
				key = "alt+" + key
			}
			if m&2 != 0 {
				key = "ctrl+" + key
			}
			if m&1 != 0 {
				key = "shift+" + key
			}
			add(key)
		}
	}
	text := strings.Split("space - = , . / ; ' [ ] \\ `", " ")
	for c := '0'; c <= '9'; c++ {
		text = append(text, string(c))
	}
	for c := 'a'; c <= 'z'; c++ {
		text = append(text, string(c))
	}
	for _, k := range text {
		add("ctrl+" + k)
		add("ctrl+shift+" + k)
		if !apple {
			add("alt+" + k)
			add("alt+shift+" + k)
		}
	}
	for _, k := range []string{"mod+=", "mod+shift+=", "mod+-", "mod+0"} {
		add(k)
	}
	if apple {
		for _, k := range []string{"meta+c", "meta+a", "meta+v"} {
			add(k)
		}
	}
	actual, _ := terminalKeysCache.LoadOrStore(cacheKey, keys)
	resolved := actual.(map[string]bool)
	entry := &terminalKeysEntry{key: cacheKey, keys: resolved}
	if e0 := hotTermKeys0.Load(); e0 == nil || e0.key == cacheKey {
		hotTermKeys0.Store(entry)
	} else {
		hotTermKeys1.Store(entry)
	}
	return resolved
}

// backOnlyNavigates reports whether back only navigates where cx shows: on a phone or tablet, or in a compact window (tracked).
func backOnlyNavigates(cx *core.Scope, app *state.AppState) bool {
	switch cx.Env().Idiom() {
	case core.IdiomPhone, core.IdiomTablet:
		return true
	}
	return app.CompactLayout.Get()
}

// ComposerBindings binds the composer actions' current keys for as long as cx lives, which the composer keeps while it has the keyboard focus. They fire even though the composer's editor has the focus, ahead of its own keys. run performs an action by id.
func ComposerBindings(app *state.AppState, run func(id string)) core.Node {
	return ScopedBindings(app, state.ScopeComposer, run)
}

// ScopedBindings binds the current keys of scope's actions for as long as the returned node lives, and again whenever an override changes. The view a scope belongs to renders it in its own subtree while it has the keyboard focus: the composer and the dispatch bar take their keys even from their own editor, while a list, an attention slot or the Review pane leaves them to a text input inside it. run performs an action by id.
func ScopedBindings(app *state.AppState, scope state.ShortcutScope, run func(id string)) core.Node {
	return bindScope(app, scope, func(state.ShortcutAction) bool { return true }, run)
}

// ListBindings is ScopedBindings for the list actions list binds (ShortcutAction.Lists): Home's list and the sidebar's share some keys and use others for different actions.
func ListBindings(app *state.AppState, list state.ListKind, run func(id string)) core.Node {
	return bindScope(app, state.ScopeList, func(a state.ShortcutAction) bool { return a.Lists&list != 0 }, run)
}

// bindScope binds the current keys of scope's actions that keep accepts.
func bindScope(app *state.AppState, scope state.ShortcutScope, keep func(state.ShortcutAction) bool, run func(id string)) core.Node {
	opts := core.KeyOptions{When: core.KeyNotEditing}
	if scope == state.ScopeComposer || scope == state.ScopeDispatch {
		opts.When = core.KeyAlways
	}
	scoped := actionsByScope()[scope]
	return core.Dynamic(func(cx *core.Scope) core.Node {
		for _, a := range scoped {
			if !keep(a) {
				continue
			}
			id := a.ID
			if combo := app.Shell.ShortcutCombo(id); combo != "" {
				cx.OnKeyWith(combo, opts, func() { run(id) })
			}
		}
		return core.Group{}
	})
}
