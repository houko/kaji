package state

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// translateTimeout is a little longer than the daemon tries, so that its reason arrives.
const translateTimeout = 6 * time.Minute

// TranslationsState gives replies in the language of the app, each on request. A translation belongs to this window: the conversation, the session and other devices keep the original.
type TranslationsState struct {
	app *AppState
	// replies is keyed by session and item.
	replies *core.Signal[map[string]translation]
	seq     int
}

// translation is what is known of one reply in one language.
type translation struct {
	// source and language are what was asked for. The translation of another text, or in another language, is as good as none.
	source, language string
	text             string
	shown            bool
	// asked is the number of the request that runs, 0 for none, and cancel ends it.
	asked  int
	cancel context.CancelFunc
}

func newTranslationsState(cx *core.Scope, s *AppState) *TranslationsState {
	t := &TranslationsState{app: s, replies: core.NewSignalFunc(cx, map[string]translation{}, nil)}
	cx.Cleanup(func() {
		for _, r := range t.replies.GetUntracked() {
			if r.cancel != nil {
				r.cancel()
			}
		}
	})
	return t
}

func translationKey(sessionID, itemID string) string { return sessionID + "\x00" + itemID }

// Available reports whether the host translates replies for this client (tracked).
func (t *TranslationsState) Available() bool {
	info := t.app.ServerInfo.Get()
	return info.Features.TranslateReplies && info.Access.Allows(protocol.PermWorkspaceWrite)
}

// of is the translation of source, a zero one when there is none in the language of the app (tracked).
func (t *TranslationsState) of(sessionID, itemID, source string) translation {
	r := t.replies.Get()[translationKey(sessionID, itemID)]
	if r.source != source || r.language != i18n.Language(t.app.Scope) {
		return translation{}
	}
	return r
}

// Text is what shows of a reply whose text is source: its translation while that is on, otherwise source (tracked).
func (t *TranslationsState) Text(sessionID, itemID, source string) string {
	if r := t.of(sessionID, itemID, source); r.shown {
		return r.text
	}
	return source
}

// Shown reports whether a reply shows its translation, and Running whether one is on its way (tracked).
func (t *TranslationsState) Shown(sessionID, itemID, source string) bool {
	return t.of(sessionID, itemID, source).shown
}

func (t *TranslationsState) Running(sessionID, itemID, source string) bool {
	return t.of(sessionID, itemID, source).asked != 0
}

// Label names what Toggle does next (tracked).
func (t *TranslationsState) Label(cx *core.Scope, sessionID, itemID, source string) string {
	switch r := t.of(sessionID, itemID, source); {
	case r.asked != 0:
		return locales.TranslateStop(cx)
	case r.shown:
		return locales.TranslateShowOriginal(cx)
	}
	return locales.TranslateReply(cx)
}

func (t *TranslationsState) set(key string, r translation) {
	next := maps.Clone(t.replies.GetUntracked())
	next[key] = r
	t.replies.Set(next)
}

func (t *TranslationsState) drop(key string) {
	next := maps.Clone(t.replies.GetUntracked())
	delete(next, key)
	t.replies.Set(next)
}

// Toggle translates a reply, goes back to the original, or stops a translation that is on its way. A reply translated before shows it again at once.
func (t *TranslationsState) Toggle(sessionID, itemID, source string) {
	r := core.Untracked(t.app.Scope, func() translation { return t.of(sessionID, itemID, source) })
	key := translationKey(sessionID, itemID)
	switch {
	case r.asked != 0:
		r.cancel()
		t.drop(key)
		return
	case r.text != "":
		r.shown = !r.shown
		t.set(key, r)
		return
	}
	cl := t.app.Client()
	if cl == nil || strings.TrimSpace(source) == "" {
		return
	}
	// A request for what the reply said before, or for another language, has nothing to answer any more.
	if old := t.replies.GetUntracked()[key]; old.cancel != nil {
		old.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), translateTimeout)
	t.seq++
	asked := translation{source: source, language: i18n.Language(t.app.Scope), asked: t.seq, cancel: cancel}
	t.set(key, asked)
	go func() {
		defer cancel()
		text, err := cl.TranslateReply(ctx, sessionID, source, asked.language)
		t.app.Scope.Post(func() {
			if t.replies.GetUntracked()[key].asked != asked.asked {
				return
			}
			switch {
			case err != nil:
				t.drop(key)
				if !errors.Is(err, context.Canceled) {
					t.app.NotifyError(locales.TranslateFailed(t.app.Scope, err.Error()))
				}
			case strings.TrimSpace(text) == strings.TrimSpace(source):
				t.drop(key)
				t.app.NotifyInfo(locales.TranslateNothing(t.app.Scope))
			default:
				t.set(key, translation{source: source, language: asked.language, text: text, shown: true})
			}
		})
	}()
}
