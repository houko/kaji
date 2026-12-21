package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestForgeComposerNeedsLoad(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	items := []protocol.ForgeItem{{Number: 1}}
	for _, tc := range []struct {
		name     string
		itemsCwd string
		items    []protocol.ForgeItem
		loading  bool
		age      time.Duration
		want     bool
	}{
		{name: "never loaded", want: true},
		{name: "other workspace", itemsCwd: "/b", items: items, want: true},
		{name: "fresh", itemsCwd: "/a", items: items, age: 10 * time.Second, want: false},
		{name: "stale", itemsCwd: "/a", items: items, age: forgeItemsMaxAge + time.Second, want: true},
		{name: "stale but loading", itemsCwd: "/a", items: items, loading: true, age: forgeItemsMaxAge + time.Second, want: false},
		{name: "first load under way", itemsCwd: "/a", loading: true, want: false},
		{name: "last load failed", itemsCwd: "/a", age: time.Second, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fc := newForgeComposerState(core.NewRoot(core.RootOptions{Post: func(func()) {}}))
			fc.itemsCwd = tc.itemsCwd
			fc.Items.Set(tc.items)
			fc.Loading.Set(tc.loading)
			fc.itemsAt = now.Add(-tc.age)
			if got := fc.needsLoad("/a", now); got != tc.want {
				t.Fatalf("needsLoad = %v, want %v", got, tc.want)
			}
		})
	}
}
