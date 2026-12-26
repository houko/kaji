//go:build !js

package session

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// suggestRows is how far back the reply of the last turn and the message it answers are looked for.
	suggestRows = 80
	// suggestReplyRunes and suggestPromptRunes bound what the model reads of both, from their ends, where a reply says what comes next.
	suggestReplyRunes  = 4000
	suggestPromptRunes = 1500
	// suggestMaxAge is how old a turn may be: a user who looks through old sessions does not reply to each.
	suggestMaxAge = 12 * time.Hour
	// suggestTimeout bounds one generation; later the user has replied on their own.
	suggestTimeout = time.Minute
)

// SuggestRequest is what a ReplySuggester gets: the end of the last turn's reply and of the message before it, the session's directory and the model it runs on.
type SuggestRequest struct {
	Cwd            string
	Prompt         string
	Reply          string
	Provider       string
	Model          string
	ThinkingOption string
}

// ReplySuggester writes what the user may want to say next, the likeliest first, or nothing.
type ReplySuggester func(ctx context.Context, req SuggestRequest) ([]string, error)

// suggestedReplies are the replies to the reply at the timeline position at, once done is closed.
type suggestedReplies struct {
	at      timelineEnd
	done    chan struct{}
	replies []string
}

// SetReplySuggester registers the model that suggests replies. Without one, sessions get none.
func (m *Manager) SetReplySuggester(gen ReplySuggester) { m.suggestReplies.Store(&gen) }

// SuggestReplies returns what the user may want to say after the last turn of a session at rest. The model is asked once for each turn, whoever asks and however often, also when it fails.
func (m *Manager) SuggestReplies(ctx context.Context, sessionID string) ([]string, error) {
	gen := m.suggestReplies.Load()
	la, ok := m.lookup(sessionID)
	if !ok {
		return nil, fmt.Errorf("session %s not found", sessionID)
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	if gen == nil || !repliesFit(snap) {
		return nil, nil
	}
	rows, _, err := m.store.FetchTimelineBefore(sessionID, math.MaxInt64, suggestRows, false)
	if err != nil {
		return nil, err
	}
	prompt, reply := lastExchange(rows)
	if reply == nil || time.Since(reply.Timestamp) > suggestMaxAge {
		return nil, nil
	}
	at := timelineEnd{reply.Epoch, reply.Sequence}
	la.mu.Lock()
	s := la.suggested
	if s == nil || s.at != at {
		s = &suggestedReplies{at: at, done: make(chan struct{})}
		la.suggested = s
		req := SuggestRequest{Cwd: snap.Cwd, Prompt: lastRunes(prompt, suggestPromptRunes), Reply: lastRunes(reply.Item.Text, suggestReplyRunes), Provider: snap.Provider, Model: snap.Model, ThinkingOption: snap.ThinkingOption}
		// It outlives the client that asked first, as the next one waits for the same answer.
		go func() {
			defer close(s.done)
			ctx, cancel := context.WithTimeout(context.Background(), suggestTimeout)
			defer cancel()
			replies, err := (*gen)(ctx, req)
			if err != nil {
				log.Printf("session %s: no suggested replies: %v", sessionID, err)
				return
			}
			s.replies = replies[:min(len(replies), protocol.MaxSuggestedReplies)]
		}()
	}
	la.mu.Unlock()
	select {
	case <-s.done:
		return s.replies, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// repliesFit reports whether a session waits for nothing but its user's next message.
func repliesFit(a protocol.SessionSnapshot) bool {
	return !a.Archived && a.SideChatOf == "" && a.Provider != demoProviderID && a.ActiveTurnID == "" && a.Status == protocol.SessionStatusIdle &&
		len(a.PendingPermissions) == 0 && len(a.PendingQuestions) == 0 && len(a.QueuedMessages) == 0 && a.WaitingOn == nil
}

// lastExchange is the reply that ends a timeline and the user's message before it, nil when the user or a tool had the last word.
func lastExchange(rows []protocol.TimelineRow) (prompt string, reply *protocol.TimelineRow) {
	for i := len(rows) - 1; i >= 0; i-- {
		switch item := rows[i].Item; item.Type {
		case protocol.TimelineUserMessage:
			return item.Text, reply
		case protocol.TimelineAssistantMessage:
			if reply == nil && strings.TrimSpace(item.Text) != "" {
				reply = &rows[i]
			}
		case protocol.TimelineToolCall:
			if reply == nil {
				return "", nil
			}
		}
	}
	return "", reply
}

// lastRunes is the end of s, with a mark in place of what is left out.
func lastRunes(s string, limit int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return "…" + string(r[len(r)-limit:])
}
