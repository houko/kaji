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

// quietAsk is how long an automatic translation runs before the conversation says so: the host answers sooner when a reply needs none.
const quietAsk = 600 * time.Millisecond

type translationKey struct {
	sessionID string
	itemID    string
}

// TranslationsState gives replies in the language of the app, on request or, with AppState.TranslateReplies, as they arrive. A translation belongs to this window: the conversation, the session and other devices keep the original.
type TranslationsState struct {
	app *AppState
	// replies is keyed by session and item.
	replies *core.Signal[map[translationKey]translation]
	seq     int
	// tried is the text and language each reply was last translated from and to without a press, so that one that failed, was stopped or needed no translation is not asked for again.
	tried map[translationKey]string
	// failure is the last reason an automatic translation gave, which is not repeated for every reply after it.
	failure string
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
	// quiet is a request the reader does not see, as it has just begun without a press.
	quiet bool
}

func newTranslationsState(cx *core.Scope, s *AppState) *TranslationsState {
	t := &TranslationsState{app: s, replies: core.NewSignalFunc(cx, map[translationKey]translation{}, nil), tried: map[translationKey]string{}}
	cx.Cleanup(func() {
		for _, r := range t.replies.GetUntracked() {
			if r.cancel != nil {
				r.cancel()
			}
		}
	})
	return t
}

// Empty reports whether no reply has an active or cached translation (tracked).
func (t *TranslationsState) Empty() bool {
	return len(t.replies.Get()) == 0
}

// Available reports whether the host translates replies for this client (tracked).
func (t *TranslationsState) Available() bool {
	info := t.app.ServerInfo.Get()
	return info.Features.TranslateReplies && info.Access.Allows(protocol.PermWorkspaceWrite)
}

// of is the translation of source, a zero one when there is none in the language of the app (tracked).
func (t *TranslationsState) of(sessionID, itemID, source string) translation {
	replies := t.replies.Get()
	if len(replies) == 0 {
		return translation{}
	}
	r, ok := replies[translationKey{sessionID: sessionID, itemID: itemID}]
	if !ok || r.source != source || r.language != i18n.Language(t.app.Scope) {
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
	r := t.of(sessionID, itemID, source)
	return r.asked != 0 && !r.quiet
}

// Label names what Toggle does next (tracked).
func (t *TranslationsState) Label(cx *core.Scope, sessionID, itemID, source string) string {
	switch r := t.of(sessionID, itemID, source); {
	case r.asked != 0 && !r.quiet:
		return locales.TranslateStop(cx)
	case r.shown:
		return locales.TranslateShowOriginal(cx)
	}
	return locales.TranslateReply(cx)
}

func (t *TranslationsState) set(key translationKey, r translation) {
	next := maps.Clone(t.replies.GetUntracked())
	next[key] = r
	t.replies.Set(next)
}

func (t *TranslationsState) drop(key translationKey) {
	next := maps.Clone(t.replies.GetUntracked())
	delete(next, key)
	t.replies.Set(next)
}

// Toggle translates a reply, goes back to the original, or stops a translation that is on its way. A reply translated before shows it again at once.
func (t *TranslationsState) Toggle(sessionID, itemID, source string) {
	r := core.Untracked(t.app.Scope, func() translation { return t.of(sessionID, itemID, source) })
	key := translationKey{sessionID: sessionID, itemID: itemID}
	switch {
	case r.asked != 0 && !r.quiet:
		r.cancel()
		t.drop(key)
		return
	case r.text != "":
		r.shown = !r.shown
		t.set(key, r)
		return
	}
	t.ask(sessionID, itemID, source, false)
}

// Arrived translates a reply that ended its turn, once and without a press. One that shows its translation, or whose reader went back to the original, stays as it is.
func (t *TranslationsState) Arrived(sessionID, itemID, source string) {
	r := core.Untracked(t.app.Scope, func() translation { return t.of(sessionID, itemID, source) })
	key, what := translationKey{sessionID: sessionID, itemID: itemID}, i18n.Language(t.app.Scope)+"\x00"+source
	if r.asked != 0 || r.text != "" || t.tried[key] == what || !t.ask(sessionID, itemID, source, true) {
		return
	}
	t.tried[key] = what
}

// ask requests a translation and reports whether there was a host and a text to ask about. An automatic one says nothing when there was nothing to translate, and a reason for failing only once.
func (t *TranslationsState) ask(sessionID, itemID, source string, automatic bool) bool {
	key, cl := translationKey{sessionID: sessionID, itemID: itemID}, t.app.Client()
	if cl == nil || strings.TrimSpace(source) == "" {
		return false
	}
	// A request for what the reply said before, or for another language, has nothing to answer any more.
	if old := t.replies.GetUntracked()[key]; old.cancel != nil {
		old.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), translateTimeout)
	t.seq++
	asked := translation{source: source, language: i18n.Language(t.app.Scope), asked: t.seq, cancel: cancel, quiet: automatic}
	t.set(key, asked)
	if automatic {
		t.app.Scope.Run(func() {
			t.app.Scope.AfterFunc(quietAsk, func() {
				if r := t.replies.GetUntracked()[key]; r.asked == asked.asked {
					r.quiet = false
					t.set(key, r)
				}
			})
		})
	}
	go func() {
		defer cancel()
		text, err := cl.TranslateReply(ctx, protocol.MetadataTranslateRequest{SessionID: sessionID, Text: source, Language: asked.language, Automatic: automatic})
		t.app.Scope.Post(func() {
			if t.replies.GetUntracked()[key].asked != asked.asked {
				return
			}
			switch {
			case err != nil:
				t.drop(key)
				if !errors.Is(err, context.Canceled) && !(automatic && err.Error() == t.failure) {
					t.failure = err.Error()
					t.app.NotifyError(locales.TranslateFailed(t.app.Scope, err.Error()))
				}
			case strings.TrimSpace(text) == strings.TrimSpace(source):
				t.drop(key)
				if !automatic {
					t.app.NotifyInfo(locales.TranslateNothing(t.app.Scope))
				}
			default:
				t.failure = ""
				t.set(key, translation{source: source, language: asked.language, text: text, shown: true})
			}
		})
	}()
	return true
}
