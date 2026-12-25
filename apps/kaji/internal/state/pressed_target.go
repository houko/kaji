package state

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pressedTarget is what a notification or a link opens. The app may have been started by it, so it waits until a host lists it.
type pressedTarget struct {
	// session is the session to open, or workspace and terminal the terminal.
	session, workspace, terminal string
	opened                       func()
	from                         whereabouts
	// lists is sessionLists when it was pressed, and elsewhere whether only the other hosts can still have it.
	lists     int
	elsewhere bool
}

// otherHostsWait is how long a pressed target waits for the other hosts once the active one has listed its sessions without it. A computer that wakes up later must not pull the app over to itself.
const otherHostsWait = 15 * time.Second

// whereabouts is what the user sees and writes, which changes when they go somewhere themselves.
type whereabouts struct {
	host, workspace, session, draft string
	compact                         bool
	// The compact layout's tab and page, or the wide one's section and Home's interactions.
	tab         MobileTab
	page        PhoneRoute
	nav         NavSection
	interaction uint64
}

func (s *AppState) whereabouts() whereabouts {
	w := whereabouts{host: s.ActiveHostID.Get(), workspace: s.SelectedWorkspaceID.Get(), session: s.SelectedSessionID.Get(), draft: s.ComposerDraft.Get(), compact: s.CompactLayout.Get()}
	if w.compact {
		w.tab, w.page = s.Shell.phoneTab.Get(), s.Shell.PhoneTop()
	} else {
		w.nav, w.interaction = s.ActiveNav.Get(), s.Home.interaction
	}
	return w
}

// openPressed opens p, now or once a host lists it, and gives it up when the user goes somewhere else first.
func (s *AppState) openPressed(p *pressedTarget) {
	p.from, p.lists = core.Untracked(s.Scope, s.whereabouts), s.sessionLists
	s.Lifecycle.pendingSessionLink.Set(nil)
	s.Lifecycle.pressed.Set(p)
	s.resolvePressed()
	if s.Lifecycle.pressed.GetUntracked() == p {
		// The lists of a connected host may be older than what was pressed.
		s.RefreshAll()
	}
}

func (s *AppState) resolvePressed() {
	p := s.Lifecycle.pressed.GetUntracked()
	if p == nil {
		return
	}
	settle := func() { s.Lifecycle.pressed.Set(nil) }
	if core.Untracked(s.Scope, s.whereabouts) != p.from {
		settle()
		return
	}
	listed, ws := s.sessionLists != p.lists, p.workspace
	a := s.sessionUntracked(p.session)
	if a != nil {
		ws = a.WorkspaceID
	}
	if ws != "" && s.workspaceByID(ws) != nil || a != nil && listed {
		settle()
		if a != nil {
			s.OpenSession(a.ID)
		} else {
			s.SelectWorkspace(ws)
			s.ActivePane.Set(PaneTerminal)
			s.ActiveTerminalID.Set(p.terminal)
			s.RecordUserActivity()
		}
		p.opened()
		return
	}
	if p.session != "" {
		if h, ok := s.remoteHostOf(p.session); ok {
			settle()
			at := slices.IndexFunc(h.Sessions, func(a protocol.SessionSnapshot) bool { return a.ID == p.session })
			s.OpenPetSession(PetSession{HostID: h.ID, WorkspaceID: h.Sessions[at].WorkspaceID, SessionID: p.session}, p.opened)
			return
		}
	}
	if !listed {
		return
	}
	giveUp := func() {
		settle()
		s.NotifyInfo(locales.NotifyTargetNotFound(s.Scope, core.Untracked(s.Scope, s.ActiveHostName)))
	}
	if p.session == "" || !s.awaitsBackgroundHosts() {
		giveUp()
		return
	}
	if p.elsewhere {
		return
	}
	p.elsewhere = true
	// The timer must outlive the effect that runs this.
	s.Scope.Run(func() {
		s.Scope.AfterFunc(otherHostsWait, func() {
			if s.Lifecycle.pressed.GetUntracked() == p {
				giveUp()
			}
		})
	})
}

// awaitsBackgroundHosts reports whether a saved computer beside the active one has not listed its sessions yet.
func (s *AppState) awaitsBackgroundHosts() bool {
	heard := s.RemoteSessions.GetUntracked()
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	for id := range s.hostExt.bg {
		if _, ok := heard[id]; !ok {
			return true
		}
	}
	return false
}
