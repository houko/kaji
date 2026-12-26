//go:build !js

package server

import (
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/fieldtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFastEncodersKnowEveryField sets one field after another, so that a new field of a type that an encoder writes by hand cannot stay out of what clients get.
func TestFastEncodersKnowEveryField(t *testing.T) {
	fieldtest.Each(t, func(t *testing.T, v *protocol.TimelineItem) { sameJSON(t, v, appendTimelineItemJSONFast) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.ToolCallDetail) {
		sameJSON(t, &protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: v}, appendTimelineItemJSONFast)
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.TimelineRow) { sameJSON(t, v, appendTimelineRowJSONFast) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.SessionStreamEvent) { sameJSON(t, v, appendSessionStreamEventJSONFast) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.FetchTimelineResponse) {
		sameJSON(t, v, appendFetchTimelineResponseJSONFast)
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.SessionSnapshot) { sameJSON(t, v, appendSessionSnapshotJSONFast) })
}

func sameJSON[T any](t *testing.T, v *T, fast func([]byte, *T) ([]byte, bool)) {
	t.Helper()
	got, ok := fast(nil, v)
	if !ok {
		return
	}
	want, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the fast encoder writes %s, encoding/json %s", got, want)
	}
}
