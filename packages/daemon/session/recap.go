//go:build !js

package session

import (
	"context"
	"log"
	"math"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RecapIdle is how long a session has to have been quiet before its user gets a recap on coming back.
const RecapIdle = 5 * time.Minute

const (
	// recapRows and recapHistoryTokens bound the end of the conversation a recap is written from.
	recapRows          = 160
	recapHistoryTokens = 3000
	// openingRows, openingPrompts and openingChars bound the beginning of the conversation, which says what the session is for. A first message can be a picture alone, so the ones after it and the first replies count too.
	openingRows    = 40
	openingPrompts = 3
	openingChars   = 4000
	// recapTimeout bounds one generation; a recap that takes longer comes too late to help.
	recapTimeout = 2 * time.Minute
)

// RecapRequest is what a recap generator gets: the beginning and the end of the conversation, the session's directory and the model it runs on.
type RecapRequest struct {
	Cwd            string
	Opening        string
	History        string
	Provider       string
	Model          string
	ThinkingOption string
}

// RecapGenerator writes a recap with the metadata generation model: what the user wanted from the session, empty when nothing says it, and where the session stands.
type RecapGenerator func(ctx context.Context, req RecapRequest) (ask, text string, err error)

type recapWriter struct {
	generate RecapGenerator
	idle     time.Duration
}

// timelineEnd is a position in a session's timeline.
type timelineEnd struct {
	epoch    int
	sequence int64
}

// SetRecapGenerator registers the model that writes recaps, for sessions that were quiet for at least idle. Without one, sessions get none.
func (m *Manager) SetRecapGenerator(gen RecapGenerator, idle time.Duration) {
	m.recaps.Store(&recapWriter{generate: gen, idle: idle})
}

// WriteRecap gives a session its user came back to a recap, when it has been quiet for a while and has something to sum up. It tries once for each end of the timeline, so opening the session again costs nothing, and drops the recap when the session went on meanwhile.
func (m *Manager) WriteRecap(ctx context.Context, sessionID string) {
	w := m.recaps.Load()
	la, ok := m.lookup(sessionID)
	if w == nil || !ok {
		return
	}
	la.mu.Lock()
	snap, tried := la.snap, la.recapTried
	la.mu.Unlock()
	end := timelineEnd{snap.Epoch, snap.LastSequence}
	if !recapFits(snap) || tried == end {
		return
	}
	rows, _, err := m.store.FetchTimelineBefore(sessionID, math.MaxInt64, recapRows, false)
	if err != nil {
		log.Printf("session %s: read its timeline for a recap: %v", sessionID, err)
		return
	}
	if !worthRecap(rows, snap.Recap) || time.Since(rows[len(rows)-1].Timestamp) < w.idle {
		return
	}
	first, _, _, err := m.store.FetchTimeline(sessionID, 0, openingRows, false)
	if err != nil {
		log.Printf("session %s: read the beginning of its timeline for a recap: %v", sessionID, err)
		return
	}
	la.mu.Lock()
	// Two clients that open the session at once get the same recap.
	if la.recapTried == end {
		la.mu.Unlock()
		return
	}
	la.recapTried = end
	la.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, recapTimeout)
	defer cancel()
	history := BuildContextHandoff(rows, ContextHandoffOptions{SessionID: sessionID, BudgetTokens: recapHistoryTokens, Header: "The end of the conversation, oldest first."})
	ask, text, err := w.generate(ctx, RecapRequest{Cwd: snap.Cwd, Opening: conversationOpening(first), History: history, Provider: snap.Provider, Model: snap.Model, ThinkingOption: snap.ThinkingOption})
	if text = strings.TrimSpace(text); err != nil || text == "" {
		log.Printf("session %s: no recap: %v", sessionID, err)
		return
	}

	la.mu.Lock()
	if la.deleted || !recapFits(la.snap) || (timelineEnd{la.snap.Epoch, la.snap.LastSequence}) != end {
		la.mu.Unlock()
		return
	}
	la.snap.Recap = &protocol.SessionRecap{Text: text, Ask: strings.TrimSpace(ask), Epoch: end.epoch, Sequence: end.sequence, CreatedAt: time.Now().UTC()}
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		log.Printf("session %s: save its recap: %v", sessionID, err)
		return
	}
	m.broadcastUpdate(saved)
}

// conversationOpening is what the user asked for first and what the agent replied to it, from the first rows of a timeline.
func conversationOpening(rows []protocol.TimelineRow) string {
	var b strings.Builder
	prompts := 0
	for _, r := range rows {
		switch r.Item.Type {
		case protocol.TimelineUserMessage:
			if prompts++; prompts > openingPrompts {
				return b.String()
			}
		case protocol.TimelineAssistantMessage:
			if prompts == 0 {
				continue
			}
		default:
			continue
		}
		entry := clipMiddle(handoffEntryText(r.Item), openingChars/4)
		if entry == "" {
			continue
		}
		if b.Len()+len(entry) > openingChars {
			break
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(entry)
	}
	return b.String()
}

// recapFits reports whether a session is at rest and has no recap of what it did last. What waits for the user, such as a permission, is on screen already.
func recapFits(a protocol.SessionSnapshot) bool {
	return !a.Archived && a.SideChatOf == "" && a.Provider != demoProviderID && a.ActiveTurnID == "" &&
		(a.Status == protocol.SessionStatusIdle || a.Status == protocol.SessionStatusError) &&
		len(a.PendingPermissions) == 0 && len(a.PendingQuestions) == 0 && len(a.QueuedMessages) == 0 && a.WaitingOn == nil && a.CurrentRecap() == nil
}

// worthRecap reports whether the end of a timeline has something to sum up: work of the agent since the last recap, and more than one question with its answer, which is all on screen.
func worthRecap(rows []protocol.TimelineRow, last *protocol.SessionRecap) bool {
	prompts, tools, fresh := 0, 0, false
	for _, r := range rows {
		switch r.Item.Type {
		case protocol.TimelineUserMessage:
			prompts++
			continue
		case protocol.TimelineToolCall:
			tools++
		case protocol.TimelineAssistantMessage:
		default:
			continue
		}
		fresh = fresh || last == nil || last.Epoch != r.Epoch || r.Sequence > last.Sequence
	}
	return fresh && (prompts > 1 || tools > 0)
}
