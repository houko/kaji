package chatview

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Recall walks the messages already sent to a session from an empty composer, like a shell's Up/Down history (Paseo composer/recall.ts). A message stays recalled only while the composer still holds its exact text; the first edit hands the arrows back to the caret.
type Recall struct {
	recalled bool
	index    int
	text     string
}

// IsShowing reports whether the composer shows a recalled message the user has not edited.
func (r *Recall) IsShowing(draft string) bool {
	return r.recalled && r.text == draft
}

// Active reports whether Up or Down would act on draft: it is empty, or it is the recalled message.
func (r *Recall) Active(draft string) bool {
	return draft == "" || r.IsShowing(draft)
}

// Reset forgets the recalled message, as switching sessions does.
func (r *Recall) Reset() { *r = Recall{} }

// Key returns the text the composer should show for Up (up) or Down, and false to leave the key to the input. sent is newest first and only read for keys recall acts on.
func (r *Recall) Key(up bool, draft string, sent func() []string) (string, bool) {
	if !r.IsShowing(draft) {
		r.Reset()
		if !up || draft != "" {
			return "", false
		}
		return r.show(sent(), 0)
	}
	if up {
		return r.show(sent(), r.index+1)
	}
	if r.index == 0 {
		r.Reset()
		return "", true
	}
	return r.show(sent(), r.index-1)
}

func (r *Recall) show(messages []string, index int) (string, bool) {
	if index < 0 || index >= len(messages) {
		return "", false
	}
	r.recalled, r.index, r.text = true, index, messages[index]
	return r.text, true
}

// SentMessages returns the prompts sent in a timeline, newest first.
func SentMessages(rows []protocol.TimelineRow) []string {
	var out []string
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type != protocol.TimelineUserMessage {
			continue
		}
		if t := rows[i].Item.Text; strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out
}
