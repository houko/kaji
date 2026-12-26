package state

import (
	"net/url"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// The links of the app icon's menu.
const (
	composeLink = "kaji://compose"
	dictateLink = composeLink + "?dictate=1"
)

// appShortcutSessions is how many sessions the app icon's menu names. iOS shows four entries.
const appShortcutSessions = 2

// ParseComposeLink reads a link that opens the page of a new conversation, and whether the page starts listening; ok is false for any other link.
func ParseComposeLink(raw string) (dictate, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "kaji" || u.Host != "compose" || strings.Trim(u.Path, "/") != "" {
		return false, false
	}
	return u.Query().Get("dictate") == "1", true
}

// OpenComposeLink opens the page of a new conversation, which starts listening with dictate. A wide window has Home's composer instead.
func (s *AppState) OpenComposeLink(dictate bool) {
	if s.CompactLayout.GetUntracked() {
		s.Scope.Batch(func() {
			s.Shell.OpenCompose(ComposeTarget{})
			s.Shell.ComposeDictate.Set(dictate)
		})
		return
	}
	s.ActiveNav.Set(NavHome)
	s.Home.FocusDispatch.Set(true)
}

// publishShortcuts keeps the menu the app icon opens on a long press: a new conversation, one that is dictated where the system recognizes speech, and the sessions that press most. The system keeps it while the app does not run, so it names no state, which would soon be wrong.
func (l *LiveState) publishShortcuts(v liveView) {
	if !l.app.Scope.Env().CanSetShortcuts() || !v.none && !v.ready {
		return
	}
	var menu []core.Shortcut
	if !v.none {
		menu = append(menu, core.Shortcut{ID: "compose", Title: v.words.PhoneNewConversation(), Icon: l.shortcutIcon("square.and.pencil"), Link: composeLink})
		if l.app.Scope.Env().CanRecognizeSpeech() {
			menu = append(menu, core.Shortcut{ID: "dictate", Title: v.words.ComposerVoice(), Icon: l.shortcutIcon("mic"), Link: dictateLink})
		}
		for _, a := range v.sessions[:min(len(v.sessions), appShortcutSessions)] {
			if strings.TrimSpace(a.Title) != "" {
				menu = append(menu, core.Shortcut{ID: "session:" + a.key(), Title: a.Title, Icon: l.shortcutIcon("bubble.left"), Link: BuildSessionDeepLink(a.ServerID, a.ID)})
			}
		}
	}
	if l.hasShortcuts && slices.Equal(menu, l.shortcuts) {
		return
	}
	if core.SetShortcuts(menu...) == nil {
		l.shortcuts, l.hasShortcuts = menu, true
	}
}

// shortcutIcon is an SF Symbol. Android looks for a picture of that name in the app and shows the app's icon without one.
func (l *LiveState) shortcutIcon(name string) string {
	if l.android {
		return ""
	}
	return name
}
