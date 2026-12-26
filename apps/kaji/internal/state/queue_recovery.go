package state

import (
	"maps"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (u *ChatUXState) Recovered(key string) []ComposerDraftEntry { return u.recovered.Get()[key] }

func (u *ChatUXState) recoverQueued(key string, msg protocol.QueuedMessage) {
	e := ComposerDraftEntry{Text: msg.Text, Attachments: slices.Clone(msg.Attachments)}
	if draft, _ := u.live(key); draft != nil && u.Draft(key).empty() {
		u.applyReplacement(DraftReplacement{Key: key, Entry: e})
		return
	}
	book := maps.Clone(u.recovered.GetUntracked())
	if book == nil {
		book = map[string][]ComposerDraftEntry{}
	}
	book[key] = append(slices.Clone(book[key]), e)
	if err := u.recovered.Set(book); err != nil {
		u.app.NotifyError(err.Error())
		u.PendingReplacement.Set(&DraftReplacement{Key: key, Entry: e})
	}
}

// editQueued puts a withdrawn message ahead of the draft in key's composer and gives that the focus. When the composer is no longer on screen the message waits there to be recovered.
func (u *ChatUXState) editQueued(key string, msg protocol.QueuedMessage) {
	pane := ChatPaneMain
	switch {
	case key == u.activeKey:
		// Dictation writes into this draft.
		u.app.EndDictation()
	case key == u.splitKey:
		pane = ChatPaneSplit
	default:
		u.recoverQueued(key, msg)
		return
	}
	u.RestoreDraft(key, msg.Text, msg.Attachments)
	u.QueueJoined.Set(pane)
}

func (u *ChatUXState) RestoreQueued(key string, index int) bool {
	draft, _ := u.live(key)
	if draft == nil || !u.Draft(key).empty() {
		return false
	}
	book := maps.Clone(u.recovered.GetUntracked())
	rows := slices.Clone(book[key])
	if index < 0 || index >= len(rows) {
		return false
	}
	entry := rows[index]
	book[key] = slices.Delete(rows, index, index+1)
	u.applyReplacement(DraftReplacement{Key: key, Entry: entry})
	if err := u.recovered.Set(book); err != nil {
		u.app.NotifyError(err.Error())
		return false
	}
	return true
}
