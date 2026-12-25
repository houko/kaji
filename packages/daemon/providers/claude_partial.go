//go:build !js

package providers

import (
	"log"
	"slices"
	"strings"
)

// claudePartialFlag makes Claude Code send a reply while the model writes it, as stream_event frames, ahead of the complete assistant frame of each block.
const claudePartialFlag = "--include-partial-messages"

func claudeCommand(bin string, prefix []string) string {
	return strings.Join(append([]string{bin}, prefix...), "\x00")
}

// refusedPartial reports whether the exited process is a release that does not know claudePartialFlag, and remembers it for the next sessions. Such a release exits before it says anything; one that worked may have carried out the prompt, so its turn must not be started again whatever its last words are.
func (s *claudeSession) refusedPartial() bool {
	if s.spoke || !strings.Contains(s.stderr.String(), claudePartialFlag) {
		return false
	}
	store := &s.provider.sessions
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.noPartial == nil {
		store.noPartial = make(map[string]bool)
	}
	store.noPartial[s.command] = true
	return true
}

// claudeLiveMessage is the main thread's message as far as its stream_event frames told it.
type claudeLiveMessage struct {
	id string
	// blocks are the text and thinking blocks whose complete frame has not come, oldest first.
	blocks []*claudeLiveBlock
	// cutOff is set when text that is already shown broke off, as when Claude Code asks the model again.
	cutOff bool
}

type claudeLiveBlock struct {
	index int
	kind  string // "text" or "thinking"
	text  strings.Builder
}

// handlePartial shows what the model adds to the main thread's reply. A subagent's timeline takes complete frames only, and the summary a compaction writes is no reply.
func (s *claudeSession) handlePartial(ev map[string]any) {
	if parent, _ := ev["parent_tool_use_id"].(string); parent != "" {
		return
	}
	event, _ := ev["event"].(map[string]any)
	index, _ := event["index"].(float64)
	switch event["type"] {
	case "message_start":
		msg, _ := event["message"].(map[string]any)
		id, _ := msg["id"].(string)
		s.live.start(id)
	case "content_block_start":
		block, _ := event["content_block"].(map[string]any)
		kind, _ := block["type"].(string)
		if kind != "text" && kind != "thinking" {
			return
		}
		// Without a turn to show it, the block is left to its complete frame.
		if turn := s.activeTurn(); turn == nil || turn.compacting {
			return
		}
		s.live.blocks = append(s.live.blocks, &claudeLiveBlock{index: int(index), kind: kind})
	case "content_block_delta":
		delta, _ := event["delta"].(map[string]any)
		b := s.live.block(int(index))
		turn := s.currentTurn()
		if b == nil || turn == nil {
			return
		}
		text, _ := delta[b.kind].(string)
		if text == "" {
			return
		}
		b.text.WriteString(text)
		if b.kind == "thinking" {
			turn.sink.OnReasoningDelta(text)
			return
		}
		turn.sink.OnAssistantDelta(s.live.separate(text))
	}
}

func (l *claudeLiveMessage) start(id string) {
	l.breakOff()
	l.id, l.blocks = id, nil
}

// breakOff notes the shown text that never got its complete frame.
func (l *claudeLiveMessage) breakOff() {
	if slices.ContainsFunc(l.blocks, func(b *claudeLiveBlock) bool { return b.shown("text") }) {
		l.cutOff = true
	}
}

// separate keeps text apart from a reply that broke off before it.
func (l *claudeLiveMessage) separate(text string) string {
	if l.cutOff {
		l.cutOff = false
		return "\n\n" + text
	}
	return text
}

func (l *claudeLiveMessage) block(index int) *claudeLiveBlock {
	for _, b := range l.blocks {
		if b.index == index {
			return b
		}
	}
	return nil
}

// rest returns what is still to be shown of a complete block of message id. The frame does not say which block it is, so it goes to the oldest one it continues; one that continues none replaces the oldest of its message.
func (l *claudeLiveMessage) rest(id, kind, full string) string {
	for i, b := range l.blocks {
		if more, ok := b.missing(kind, full); ok {
			l.blocks = slices.Delete(l.blocks, i, i+1)
			return more
		}
	}
	if id != l.id {
		l.breakOff()
	} else if i := slices.IndexFunc(l.blocks, func(b *claudeLiveBlock) bool { return b.shown(kind) }); i >= 0 {
		l.blocks = slices.Delete(l.blocks, i, i+1)
		log.Printf("claude: a %s block of message %s differs from what was streamed; showing the complete one", kind, id)
		return "\n\n" + full
	}
	if kind == "text" {
		return l.separate(full)
	}
	return full
}

func (b *claudeLiveBlock) shown(kind string) bool {
	return b.kind == kind && b.text.Len() > 0 && strings.TrimSpace(b.text.String()) != ""
}

// missing returns the end of full that was not streamed, and whether full is this block at all. Claude Code can trim a complete block, and a stopped one can be shorter than what was streamed.
func (b *claudeLiveBlock) missing(kind, full string) (string, bool) {
	if !b.shown(kind) {
		return "", false
	}
	streamed := b.text.String()
	if more, ok := strings.CutPrefix(full, streamed); ok {
		return more, true
	}
	return "", strings.HasPrefix(strings.TrimSpace(streamed), strings.TrimSpace(full))
}
