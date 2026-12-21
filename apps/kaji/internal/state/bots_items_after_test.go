package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot load that read its items before an item was created and another deleted lands with both changes applied over it.
func TestBotItemsAfterKeepsChangesNewerThanTheLoad(t *testing.T) {
	b := &BotsState{}
	b.noteItem(protocol.BotItem{ID: "old", BotID: "bot"}, false)
	since := b.writes.Load()
	b.noteItem(protocol.BotItem{ID: "new", BotID: "bot"}, false)
	b.noteItem(protocol.BotItem{ID: "gone"}, true)
	b.noteItem(protocol.BotItem{ID: "other", BotID: "another-bot"}, false)

	loaded := []protocol.BotItem{{ID: "old", BotID: "bot"}, {ID: "gone", BotID: "bot"}}
	got := b.itemsAfter(loaded, since, func(it protocol.BotItem) bool { return it.BotID == "bot" })
	ids := map[string]bool{}
	for _, it := range got {
		ids[it.ID] = true
	}
	if len(got) != 2 || !ids["old"] || !ids["new"] {
		t.Fatalf("items = %+v, want old and new", got)
	}
}
