package state

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	leftConversationKey = "kaji.leftConversation"
	// returnWithin is how long after it was left a start still leads back to the conversation. Later, what waits for the user is the better page to begin with.
	returnWithin = time.Hour
	// returnWait is how long a start waits for the computer to know the session. A page that changes later than that takes the user by surprise.
	returnWait = 5 * time.Second
)

// leftConversation is the conversation a phone showed as the app went to the background, zero while it is in front or showed something else.
type leftConversation struct {
	Server  string `json:"server,omitempty"`
	Session string `json:"session,omitempty"`
	At      int64  `json:"at,omitempty"`
}

// WatchReturn leads the compact layout of a phone or tablet back to the conversation it showed when the system ended the app in the background, as phones do for want of memory. An app that ended in front starts on its first page, so that a page which breaks it is not opened again. Whatever else brought the app up, and whatever the user does first, wins.
func (s *AppState) WatchReturn(cx *core.Scope) {
	if idiom := cx.Env().Idiom(); idiom != core.IdiomPhone && idiom != core.IdiomTablet {
		return
	}
	place := core.NewPersisted(cx, leftConversationKey, leftConversation{}, core.PersistOptions{})
	left := place.GetUntracked()
	cx.Effect(func() {
		away := cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() {
			switch {
			case !away:
				if place.Get() != (leftConversation{}) {
					_ = place.Set(leftConversation{})
				}
			case s.CompactLayout.Get() && s.Shell.PhoneTop().Page == PhoneThread && s.SelectedSessionID.Get() != "":
				_ = place.Set(leftConversation{Server: s.ServerInfo.Get().ServerID, Session: s.SelectedSessionID.Get(), At: cx.WallTime().Unix()})
			}
		})
	})
	if age := cx.WallTime().Sub(time.Unix(left.At, 0)); left.Session == "" || age < 0 || age > returnWithin || s.opts.LaunchSession != nil {
		return
	}
	target, tab := SessionDeepLink{ServerID: left.Server, SessionID: left.Session}, s.Shell.phoneTab.GetUntracked()
	waiting := true
	cx.AfterFunc(returnWait, func() { waiting = false })
	cx.Effect(func() {
		if !waiting || !s.CompactLayout.Get() {
			return
		}
		if s.Shell.PhoneTop().Page != "" || s.Shell.phoneTab.Get() != tab || s.Lifecycle.pendingSessionLink.Get() != nil || s.Lifecycle.pressed.Get() != nil || len(s.Shares.Pending.Get()) > 0 {
			waiting = false
			return
		}
		if s.ServerInfo.Get().ServerID != target.ServerID {
			return
		}
		a := s.Session(target.SessionID)
		if a == nil || a.Archived {
			return
		}
		for _, w := range s.Workspaces.Get() {
			if w.ID == a.WorkspaceID && !w.Archived {
				waiting = false
				cx.Untrack(func() { s.OpenSessionDeepLink(target) })
				return
			}
		}
	})
}
