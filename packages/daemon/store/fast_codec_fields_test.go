//go:build !js

package store

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/fieldtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFastCodecsKnowEveryField sets one field after another, so that a new field of a type that a codec writes by hand cannot stay out of the database.
func TestFastCodecsKnowEveryField(t *testing.T) {
	decodeItem := func(data string, dst *protocol.TimelineItem) error {
		var slab detailSlab
		return unmarshalTimelineItemFast(data, dst, &slab)
	}
	fieldtest.Each(t, func(t *testing.T, v *protocol.TimelineItem) { sameCodec(t, v, marshalTimelineItemBuf, decodeItem) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.ToolCallDetail) {
		sameCodec(t, &protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: v}, marshalTimelineItemBuf, decodeItem)
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.Workspace) {
		sameCodec(t, v, marshalWorkspaceBuf, unmarshalWorkspaceFast)
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.SessionSnapshot) {
		sameCodec(t, v, marshalSessionSnapshotBuf, unmarshalSessionSnapshotFast)
	})
}

func sameCodec[T any](t *testing.T, v *T, encode func([]byte, *T) ([]byte, error), decode func(string, *T) error) {
	t.Helper()
	want, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	got, err := encode(nil, v)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the codec writes %s, encoding/json %s", got, want)
	}
	var wantRead, gotRead T
	if err := json.Unmarshal(want, &wantRead); err != nil {
		t.Fatal(err)
	}
	if err := decode(string(want), &gotRead); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotRead, wantRead) {
		t.Errorf("the codec reads %+v, encoding/json %+v", gotRead, wantRead)
	}
}
