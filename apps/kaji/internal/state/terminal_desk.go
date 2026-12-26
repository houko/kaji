package state

import (
	"context"
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// terminalSplitKeys are the terminal pane's own keys, which work while it has the keyboard focus. mod+d and mod+w, usual in terminals, already show Review and close the split.
var terminalSplitKeys = map[workspace.Action]string{
	workspace.SplitRight:    "mod+shift+r",
	workspace.SplitDown:     "mod+shift+d",
	workspace.ClosePane:     "mod+shift+w",
	workspace.FocusNext:     "mod+alt+]",
	workspace.FocusPrevious: "mod+alt+[",
	workspace.Zoom:          "mod+alt+enter",
}

// TerminalSplitKey is the key of a terminal pane action.
func TerminalSplitKey(a workspace.Action) string { return terminalSplitKeys[a] }

var errTerminalOffline = errors.New("the daemon is not connected")

// deskKey tells what a desk is for. A desk is made again when it changes.
type deskKey struct {
	host, workspace string
	// dockKey is set while the terminal dock keeps its default key, which then also works inside a terminal.
	dockKey bool
}

// deskPlan is what a new desk starts with.
type deskPlan struct {
	key    deskKey
	cwd    string
	layout *workspace.Layout
}

// TerminalDesk shows the selected workspace's terminals in tabs of nested splits, on every layout but the compact one, whose page shows one LiveTerminal at a time.
//
// The daemon owns the terminals and AppState.Terminals lists them. The desk gives each of them a pane, whoever started it, and lets go of a pane whose terminal is gone. Closing a pane ends its terminal; the desk itself going away only detaches.
type TerminalDesk struct {
	app   *AppState
	key   deskKey
	cwd   string
	panes *workspace.Workspace
	// changed runs follow again after something it does not read changed.
	changed *core.Signal[int]
	// seen are the terminals that were listed, closing those whose pane was closed and which the daemon has not ended yet.
	seen, closing map[string]bool
	// named are the names the panes were given, by pane ID.
	named map[string]string
	// active and focused are what follow last made of AppState.ActiveTerminalID and of the focused pane, to tell which of the two moved.
	active, focused string

	mu sync.Mutex
	// creating counts the terminals panes are starting, and claimed are those started, until their pane knows.
	creating int
	claimed  map[string]bool
}

// TerminalTab is a tab of the desk with the terminals in it.
type TerminalTab struct {
	ID        string
	Active    bool
	Title     string
	Terminals []protocol.TerminalInfo
}

// ShowTerminals asks for the desk of the selected workspace, which stays while the workspace is selected even if its view goes.
func (s *AppState) ShowTerminals() { s.deskWanted.Set(s.SelectedWorkspaceID.GetUntracked()) }

// watchTerminalDesk makes the desk of the selected workspace once its terminals are to be shown, from the layout it was left with.
func (s *AppState) watchTerminalDesk(cx *core.Scope) {
	key := core.NewMemo(cx, func() deskKey {
		ws := s.SelectedWorkspaceID.Get()
		if ws == "" || s.CompactLayout.Get() || s.deskWanted.Get() != ws {
			return deskKey{}
		}
		dock, _ := ShortcutActionByID("terminal.dock")
		return deskKey{host: s.ActiveHostID.Get(), workspace: ws, dockKey: s.Shell.ShortcutCombo(dock.ID) == dock.Default}
	})
	plan := core.NewSignalFunc(cx, (*deskPlan)(nil), nil)
	cx.Effect(func() {
		k := key.Get()
		if k.workspace == "" {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		cx.Cleanup(func() {
			cancel()
			plan.Set(nil)
		})
		go s.planTerminalDesk(ctx, k, plan)
	})
	cx.Effect(func() {
		p := plan.Get()
		if p == nil {
			return
		}
		cx.Untrack(func() { s.TerminalDesk.Set(s.newTerminalDesk(cx, p)) })
		cx.Cleanup(func() {
			s.TerminalDesk.Set(nil)
			s.TerminalClose.Set(nil)
			s.TerminalTab.Set("")
			s.FocusedTerminalID.Set("")
		})
	})
}

// planTerminalDesk lists the workspace's terminals, trying again until the daemon answers, and leaves out of the saved layout those that are gone.
func (s *AppState) planTerminalDesk(ctx context.Context, k deskKey, plan *core.Signal[*deskPlan]) {
	for ctx.Err() == nil {
		if cl := s.clientOf(k.host); cl != nil {
			callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			terms, err := cl.ListTerminals(callCtx, k.workspace)
			cancel()
			if err == nil {
				s.Scope.Post(func() {
					if ctx.Err() != nil {
						return
					}
					live := map[string]protocol.TerminalInfo{}
					for _, t := range terms {
						live[t.ID] = t
						if !slices.ContainsFunc(s.Terminals.GetUntracked(), func(l protocol.TerminalInfo) bool { return l.ID == t.ID }) {
							s.upsertTerminal(t)
						}
					}
					var cwd string
					if ws := s.workspaceByID(k.workspace); ws != nil {
						cwd = ws.Cwd
					}
					plan.Set(&deskPlan{key: k, cwd: cwd, layout: liveTerminalLayout(s.TerminalLayout.GetUntracked(), live)})
				})
				return
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// clientOf is the connection to host, nil while there is none.
func (s *AppState) clientOf(host string) *client.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clientHostID != host {
		return nil
	}
	return s.client
}

func (s *AppState) newTerminalDesk(cx *core.Scope, p *deskPlan) *TerminalDesk {
	d := &TerminalDesk{app: s, key: p.key, cwd: p.cwd, changed: core.NewSignal(cx, 0), seen: map[string]bool{}, closing: map[string]bool{}, named: map[string]string{}, claimed: map[string]bool{}}
	// A window that was compact until now has the terminals attached for its page.
	s.releaseLiveTerminals()
	opts := workspace.Options{
		Open:               d.open,
		Layout:             p.layout,
		Settings:           func() workspace.Settings { return terminalSettings(cx, s) },
		Disable:            workspace.FeatureTabBar | workspace.FeatureFloating | workspace.FeatureCopyMode | workspace.FeatureQuickSelect | workspace.FeatureBroadcast | workspace.FeatureReadOnly,
		Shortcuts:          terminalSplitKeys,
		NoDefaultShortcuts: true,
		AutoFocus:          true,
		OnLayout:           func(l workspace.Layout) { s.TerminalLayout.Set(bareTerminalLayout(l)) },
		OnKeyboardFocus: func(p workspace.Pane) {
			id := p.SessionID
			if id == "" {
				id = p.ID
			}
			s.FocusedTerminalID.Set(id)
		},
		BeforeClose: d.beforeClose,
		OnClose:     d.closed,
		OnOrphan:    d.orphaned,
		// The pane offers to start a terminal instead.
		OnEmpty: func() {},
		OnOpenLink: func(l terminal.Link) bool {
			if !s.ServedElsewhere(l.URL) {
				return false
			}
			s.OpenWebLink(l.URL)
			return true
		},
	}
	opts.Commands = []workspace.Command{{
		ID: "quote", Title: func() string { return locales.ComposerQuote(cx) },
		Disabled: func(p workspace.Pane) bool { return d.panes.SelectedText(p.ID) == "" },
		Run:      func(workspace.Pane) { d.Quote() },
	}}
	if p.key.dockKey {
		dock, _ := ShortcutActionByID("terminal.dock")
		opts.Commands = append(opts.Commands, workspace.Command{
			ID: "dock", Title: func() string { return locales.TerminalToolWindow(cx) }, Shortcut: dock.Default,
			Run: func(workspace.Pane) { s.Shell.ToggleTerminalDock() },
		})
	}
	d.panes = workspace.New(cx, opts)
	cx.Effect(d.follow)
	cx.Effect(func() {
		s.ConnGen.Get()
		cx.Untrack(d.panes.Reconnect)
	})
	return d
}

// terminalSettings are Kaji's look and language (tracked).
func terminalSettings(cx *core.Scope, s *AppState) workspace.Settings {
	st := workspace.Settings{
		AppColors:  true,
		FontFamily: s.CodeFamily(),
		FontSize:   float64(s.CodeSize.Get()),
		Strings: workspace.Strings{
			CatTerminal: locales.PaneTerminal(cx), NewTab: locales.TerminalNew(cx), Close: locales.TerminalClosePane(cx),
			SplitRight: locales.TerminalSplitRight(cx), SplitDown: locales.TerminalSplitDown(cx), SwapNextPane: locales.TerminalSwapNext(cx), BalanceSplits: locales.TerminalBalance(cx),
			ZoomPane: locales.TerminalZoom(cx), Zoomed: locales.TerminalZoomed(cx),
			MenuCopy: locales.ActionCopy(cx), MenuPaste: locales.MenuPaste(cx), MenuSelectAll: locales.ShellSelectAll(cx), MenuFind: locales.TerminalFind(cx), MenuClear: locales.TerminalClear(cx), MenuReset: locales.TerminalReset(cx),
			CopyScrollback: locales.TerminalCopyScrollback(cx), CopiedText: locales.TerminalCopied(cx), DropToInsertPath: locales.TerminalDropPath(cx),
			FindPlaceholder: locales.TerminalFindPlaceholder(cx), FindNext: locales.TerminalFindNext(cx), FindPrev: locales.TerminalFindPrevious(cx), FindNoMatches: locales.TerminalFindNoMatches(cx),
			Exited: locales.TerminalExited(cx), Restart: locales.TerminalRestart(cx), ConnectionLost: locales.TerminalConnectionLost(cx), Reconnecting: locales.TimelineReconnecting(cx), Reconnect: locales.PhoneReconnect(cx),
		},
	}
	s.TerminalLook.Get().apply(&st)
	return st
}

// View is the panes of the active tab.
func (d *TerminalDesk) View() core.Node { return d.panes.View() }

// Do runs one of the pane's actions on the active pane.
func (d *TerminalDesk) Do(a workspace.Action) { d.panes.Do(a) }

// Focused is the terminal in the focused pane, none while the pane connects to it for the first time.
func (d *TerminalDesk) Focused() (protocol.TerminalInfo, bool) {
	var p workspace.Pane
	d.app.Scope.Untrack(func() { p, _ = d.panes.Focused() })
	for _, t := range d.app.Terminals.GetUntracked() {
		if t.ID == p.SessionID {
			return t, true
		}
	}
	return protocol.TerminalInfo{}, false
}

// Selected reports whether text is selected in the focused pane (tracked). A pane takes the keyboard as the user selects in it, which is what makes this look at a pane that was not on screen before.
func (d *TerminalDesk) Selected() bool {
	d.app.FocusedTerminalID.Get()
	p, ok := d.panes.Focused()
	return ok && d.panes.Selected(p.ID)
}

// Quote adds what is selected in the focused pane to the message.
func (d *TerminalDesk) Quote() {
	var p workspace.Pane
	d.app.Scope.Untrack(func() { p, _ = d.panes.Focused() })
	if t, ok := d.Focused(); ok {
		d.app.QuoteTerminal(t, d.panes.SelectedText(p.ID))
	}
}

// SelectTab shows a tab.
func (d *TerminalDesk) SelectTab(id string) { d.panes.SelectTab(id) }

// Tabs are the tabs in order (tracked). A tab is named after its focused terminal.
func (d *TerminalDesk) Tabs() []TerminalTab {
	infos := map[string]protocol.TerminalInfo{}
	for _, t := range d.app.Terminals.Get() {
		infos[t.ID] = t
	}
	layout := d.panes.Layout()
	var tabs []TerminalTab
	for _, l := range layout.Tabs {
		tab := TerminalTab{ID: l.ID, Active: l.ID == layout.Active}
		for _, p := range terminalPanes(l.Root) {
			info, ok := infos[p.SessionID]
			if ok {
				tab.Terminals = append(tab.Terminals, info)
			}
			if p.ID == l.Focused {
				tab.Title = p.Title
				if ok {
					tab.Title = info.Title
				}
			}
		}
		tabs = append(tabs, tab)
	}
	return tabs
}

// showing reports whether terminal id is in the tab on screen.
func (d *TerminalDesk) showing(id string) bool {
	layout := core.Untracked(d.app.Scope, d.panes.Layout)
	for _, l := range layout.Tabs {
		if l.ID == layout.Active {
			return slices.ContainsFunc(terminalPanes(l.Root), func(p *workspace.PaneLayout) bool { return p.SessionID == id })
		}
	}
	return false
}

// open attaches a pane to its terminal, or starts one for it in the workspace. It runs on a goroutine of its own.
func (d *TerminalDesk) open(ctx context.Context, req workspace.OpenRequest) (workspace.Session, error) {
	cl := d.app.clientOf(d.key.host)
	if cl == nil {
		return workspace.Session{}, errTerminalOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	id := req.SessionID
	if id == "" {
		// The daemon announces the terminal before it answers, so follow waits rather than giving it a tab of its own.
		d.mu.Lock()
		d.creating++
		d.mu.Unlock()
		create := protocol.CreateTerminalRequest{WorkspaceID: d.key.workspace, Cwd: d.cwd, Rows: 24, Cols: 80}
		if req.Dir != "" {
			create.Cwd = req.Dir
		}
		if req.Rows > 0 && req.Cols > 0 {
			create.Rows, create.Cols = req.Rows, req.Cols
		}
		info, err := cl.CreateTerminal(ctx, create)
		d.mu.Lock()
		d.creating--
		if err == nil {
			d.claimed[info.ID] = true
		}
		d.mu.Unlock()
		d.app.Scope.Post(d.again)
		if err != nil {
			return workspace.Session{}, err
		}
		id = info.ID
	}
	conn, err := cl.OpenTerminalConn(ctx, id)
	if err != nil {
		if terms, listErr := cl.ListTerminals(ctx, d.key.workspace); listErr == nil && !slices.ContainsFunc(terms, func(t protocol.TerminalInfo) bool { return t.ID == id }) {
			return workspace.Session{}, workspace.ErrSessionGone
		}
		return workspace.Session{ID: id}, err
	}
	return workspace.Session{ID: id, Conn: deskConn{conn}}, nil
}

// deskConn is a terminal's connection for the desk, to which an end of the output means that the program ended. A TerminalConn ends when the daemon's connection does, after which the pane is to connect again.
type deskConn struct{ *client.TerminalConn }

func (c deskConn) Read(p []byte) (int, error) {
	n, err := c.TerminalConn.Read(p)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (d *TerminalDesk) again() { d.changed.Update(func(n int) int { return n + 1 }) }

// closed ends the terminal of a pane the user closed. A pane closed because its terminal is gone has nothing left to end.
func (d *TerminalDesk) closed(p workspace.Pane) {
	id := p.SessionID
	if id == "" || d.closing[id] {
		return
	}
	d.mu.Lock()
	claimed := d.claimed[id]
	d.mu.Unlock()
	if !claimed && !d.listed(id) {
		return
	}
	d.closing[id] = true
	d.app.killTerminal(id, func() {
		delete(d.closing, id)
		d.mu.Lock()
		delete(d.claimed, id)
		d.mu.Unlock()
		d.again()
	})
}

func (d *TerminalDesk) listed(id string) bool {
	return slices.ContainsFunc(d.app.Terminals.GetUntracked(), func(t protocol.TerminalInfo) bool { return t.ID == id })
}

// orphaned ends a terminal that was started for a pane as the desk went away.
func (d *TerminalDesk) orphaned(id string) {
	if cl := d.app.clientOf(d.key.host); cl != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = cl.KillTerminal(ctx, id)
		}()
	}
}

// follow keeps the panes and the app's terminals alike.
func (d *TerminalDesk) follow() {
	d.changed.Get()
	terms, panes := d.app.Terminals.Get(), d.panes.Panes()
	active := d.app.ActiveTerminalID.Get()
	focused, _ := d.panes.Focused()
	layout := d.panes.Layout()
	d.app.Scope.Untrack(func() {
		if d.app.SelectedWorkspaceID.GetUntracked() != d.key.workspace || d.app.ActiveHostID.GetUntracked() != d.key.host {
			return // The desk is about to go.
		}
		d.app.TerminalTab.Set(layout.Active)
		if !d.settle(terms, panes) {
			d.point(terms, panes, active, focused.SessionID)
		}
	})
}

// settle opens a tab for each terminal that has no pane and closes the panes whose terminal is gone. It reports whether it changed the panes, which runs follow again.
func (d *TerminalDesk) settle(terms []protocol.TerminalInfo, panes []workspace.Pane) (changed bool) {
	infos, shown := map[string]protocol.TerminalInfo{}, map[string]bool{}
	for _, t := range terms {
		infos[t.ID] = t
		d.seen[t.ID] = true
	}
	d.mu.Lock()
	for _, p := range panes {
		if p.SessionID != "" {
			shown[p.SessionID] = true
			delete(d.claimed, p.SessionID)
		}
	}
	creating, claimed := d.creating > 0, maps.Clone(d.claimed)
	d.mu.Unlock()

	for _, p := range panes {
		info, ok := infos[p.SessionID]
		switch {
		case ok && info.Named && d.named[p.ID] != info.Title:
			// Only a given title is a name. The panes follow the program's titles by themselves.
			d.named[p.ID] = info.Title
			d.panes.RenamePane(p.ID, info.Title)
		case !ok && d.seen[p.SessionID]:
			d.panes.ClosePane(p.ID)
			changed = true
		}
	}
	if creating {
		return changed
	}
	byAge := slices.Clone(terms)
	slices.SortStableFunc(byAge, func(a, b protocol.TerminalInfo) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, t := range byAge {
		if shown[t.ID] || claimed[t.ID] || d.closing[t.ID] {
			continue
		}
		d.panes.NewTab(workspace.OpenOptions{SessionID: t.ID, Title: t.Title, Dir: t.Cwd, Background: true})
		changed = true
	}
	return changed
}

// point moves the focus to the active terminal when the app chose another one, and otherwise makes the focused pane's terminal the active one.
func (d *TerminalDesk) point(terms []protocol.TerminalInfo, panes []workspace.Pane, active, focused string) {
	if active != "" && active != d.active {
		for _, p := range panes {
			if p.SessionID == active {
				d.active, d.focused = active, active
				if focused != active {
					d.panes.FocusPane(p.ID)
				}
				return
			}
		}
		if slices.ContainsFunc(terms, func(t protocol.TerminalInfo) bool { return t.ID == active }) {
			return // Its pane is on the way.
		}
	}
	if focused == active || (focused == "" && len(panes) > 0) {
		d.active, d.focused = active, focused
		return
	}
	d.active, d.focused = focused, focused
	d.app.ActiveTerminalID.Set(focused)
}

// terminalPanes are the panes under n, first to last.
func terminalPanes(n *workspace.Node) []*workspace.PaneLayout {
	switch {
	case n == nil:
		return nil
	case n.Pane != nil:
		return []*workspace.PaneLayout{n.Pane}
	}
	return append(terminalPanes(n.First), terminalPanes(n.Second)...)
}

// liveTerminalLayout is l with only the panes of the terminals in live, each once, with their titles and directories. It is never nil, so a workspace without any starts empty.
func liveTerminalLayout(l *workspace.Layout, live map[string]protocol.TerminalInfo) *workspace.Layout {
	out := &workspace.Layout{}
	if l == nil {
		return out
	}
	out.Active = l.Active
	left := maps.Clone(live)
	var keep func(n *workspace.Node) *workspace.Node
	keep = func(n *workspace.Node) *workspace.Node {
		if n == nil {
			return nil
		}
		if n.Pane != nil {
			info, ok := left[n.Pane.SessionID]
			if !ok {
				return nil
			}
			delete(left, info.ID)
			pane := *n.Pane
			pane.Title, pane.Named, pane.Dir = info.Title, false, info.Cwd
			return &workspace.Node{Pane: &pane}
		}
		first, second := keep(n.First), keep(n.Second)
		if first == nil {
			return second
		}
		if second == nil {
			return first
		}
		return &workspace.Node{Vertical: n.Vertical, Ratio: n.Ratio, First: first, Second: second}
	}
	for _, tab := range l.Tabs {
		if tab.Root = keep(tab.Root); tab.Root != nil {
			out.Tabs = append(out.Tabs, tab)
		}
	}
	return out
}

// bareTerminalLayout is a copy of l without the panes' titles and directories, which the daemon knows and programs change all the time. l itself stays as it is: the component compares its next layout with it.
func bareTerminalLayout(l workspace.Layout) *workspace.Layout {
	l.Tabs = slices.Clone(l.Tabs)
	for i := range l.Tabs {
		l.Tabs[i].Root = bareTerminalNode(l.Tabs[i].Root)
	}
	return &l
}

func bareTerminalNode(n *workspace.Node) *workspace.Node {
	if n == nil {
		return nil
	}
	c := *n
	if n.Pane != nil {
		p := *n.Pane
		p.Title, p.Named, p.Dir = "", false, ""
		c.Pane = &p
	}
	c.First, c.Second = bareTerminalNode(n.First), bareTerminalNode(n.Second)
	return &c
}

func sameTerminalLayout(a, b *workspace.Layout) bool { return a == b || reflect.DeepEqual(a, b) }
