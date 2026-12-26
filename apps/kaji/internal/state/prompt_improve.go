package state

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// improveTimeout is a little longer than the daemon tries, so that its reason arrives.
const improveTimeout = 6 * time.Minute

// PromptImprovement is what goes on with the draft in a composer.
type PromptImprovement int

const (
	PromptAsWritten PromptImprovement = iota
	// PromptImproving means that the model writes; the draft stays as it is until the answer is there.
	PromptImproving
	// PromptImproved means that the draft is the model's wording, and that the user's is one press away.
	PromptImproved
)

// PromptImprover has the metadata model write a draft anew, on request. The answer only ever replaces the draft it was asked for: a draft that changed meanwhile, or was sent, is the user's.
type PromptImprover struct {
	app *AppState
	// runs is keyed by composer.
	runs *core.Signal[map[string]promptRun]
	seq  int
}

type promptRun struct {
	// original is the draft as the user wrote it, and improved the model's wording once it is there.
	original, improved string
	// asked is the number of the request that runs, 0 for none, and cancel ends it.
	asked  int
	cancel context.CancelFunc
}

// draft is the text a composer has to hold for the run to mean anything.
func (r promptRun) draft() string {
	if r.asked != 0 {
		return r.original
	}
	return r.improved
}

func newPromptImprover(cx *core.Scope, s *AppState) *PromptImprover {
	p := &PromptImprover{app: s, runs: core.NewSignalFunc(cx, map[string]promptRun{}, nil)}
	// The first change of the text ends the run. A composer that goes to another session has its new key by the time its text changes.
	cx.Effect(func() {
		text := s.ComposerDraft.Get()
		cx.Untrack(func() { p.typed(s.Chat.activeKey, text) })
	})
	cx.Effect(func() {
		text := s.SplitDraft.Get()
		cx.Untrack(func() { p.typed(s.Chat.splitKey, text) })
	})
	cx.Cleanup(func() {
		for _, r := range p.runs.GetUntracked() {
			if r.cancel != nil {
				r.cancel()
			}
		}
	})
	return p
}

func (p *PromptImprover) typed(key, text string) {
	if r, ok := p.runs.GetUntracked()[key]; ok && r.draft() != text {
		p.drop(key)
	}
}

func (p *PromptImprover) set(key string, r promptRun) {
	next := maps.Clone(p.runs.GetUntracked())
	next[key] = r
	p.runs.Set(next)
}

// drop forgets the run of a composer, and ends its request.
func (p *PromptImprover) drop(key string) {
	next := maps.Clone(p.runs.GetUntracked())
	if r := next[key]; r.cancel != nil {
		r.cancel()
	}
	delete(next, key)
	p.runs.Set(next)
}

// composer is the key and the text of the composer in pane (tracked).
func (p *PromptImprover) composer(pane string) (key, text string) {
	if pane == ChatPaneSplit {
		return hostDraftKey(p.app.ActiveHostID.Get(), "session:"+p.app.SplitSessionID.Get()), p.app.SplitDraft.Get()
	}
	return p.app.Chat.draftKey(), p.app.ComposerDraft.Get()
}

// State is what goes on with the draft in pane, ChatPaneMain or ChatPaneSplit (tracked).
func (p *PromptImprover) State(pane string) PromptImprovement {
	key, text := p.composer(pane)
	switch r, ok := p.runs.Get()[key]; {
	case !ok || r.draft() != text:
		return PromptAsWritten
	case r.asked != 0:
		return PromptImproving
	}
	return PromptImproved
}

// Available reports whether the host improves prompts for this client (tracked).
func (p *PromptImprover) Available() bool {
	info := p.app.ServerInfo.Get()
	return info.Features.ImprovePrompts && info.Access.Allows(protocol.PermWorkspaceWrite) && p.cwd() != ""
}

// Offered reports whether there is a draft in the main composer to improve now (tracked).
func (p *PromptImprover) Offered() bool {
	return p.Available() && strings.TrimSpace(p.app.ComposerDraft.Get()) != "" && p.State(ChatPaneMain) != PromptImproving
}

// cwd is where the message would be worked on (tracked).
func (p *PromptImprover) cwd() string {
	if ag := p.app.SelectedSession(); ag != nil && ag.Cwd != "" {
		return ag.Cwd
	}
	if ws := p.app.SelectedWorkspace(); ws != nil {
		return ws.Cwd
	}
	return ""
}

// Improve asks for a better wording of the draft in the main composer. Nothing is sent to the session.
func (p *PromptImprover) Improve() {
	s := p.app
	cl := s.Client()
	if cl == nil || !core.Untracked(s.Scope, p.Offered) {
		return
	}
	key, original, cwd := s.Chat.activeKey, s.ComposerDraft.GetUntracked(), core.Untracked(s.Scope, p.cwd)
	ctx, cancel := context.WithTimeout(context.Background(), improveTimeout)
	p.seq++
	asked := p.seq
	p.set(key, promptRun{original: original, asked: asked, cancel: cancel})
	go func() {
		defer cancel()
		improved, err := cl.ImprovePrompt(ctx, cwd, original)
		s.Scope.Post(func() {
			if p.runs.GetUntracked()[key].asked != asked {
				return
			}
			switch {
			case s.Chat.Draft(key).Text != original:
				// The draft of a composer that is not on screen changes without a word to typed.
				p.drop(key)
			case err != nil:
				p.drop(key)
				if !errors.Is(err, context.Canceled) {
					s.NotifyError(locales.ImprovePromptFailed(s.Scope, err.Error()))
				}
			case strings.TrimSpace(improved) == strings.TrimSpace(original):
				p.drop(key)
				s.NotifyInfo(locales.ImprovePromptNothing(s.Scope))
			default:
				p.replace(key, promptRun{original: original, improved: improved}, improved)
			}
		})
	}()
}

// replace puts text into a composer, whose attachments stay.
func (p *PromptImprover) replace(key string, r promptRun, text string) {
	chat := p.app.Chat
	p.app.Scope.Batch(func() {
		p.set(key, r)
		chat.applyReplacement(DraftReplacement{Key: key, Entry: ComposerDraftEntry{Text: text, Attachments: chat.Draft(key).Attachments}})
	})
}

// Leave stops the request for the draft in pane, or gives the user's own wording back.
func (p *PromptImprover) Leave(pane string) {
	key := core.Untracked(p.app.Scope, func() string {
		key, _ := p.composer(pane)
		return key
	})
	r, ok := p.runs.GetUntracked()[key]
	if !ok {
		return
	}
	if r.asked == 0 && p.app.Chat.Draft(key).Text == r.improved {
		p.app.Chat.applyReplacement(DraftReplacement{Key: key, Entry: ComposerDraftEntry{Text: r.original, Attachments: p.app.Chat.Draft(key).Attachments}})
	}
	p.drop(key)
}
