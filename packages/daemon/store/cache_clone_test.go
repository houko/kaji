package store

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCloneTimelineRowsSharesNothing sets each field of an item that refers to other memory alone. A field that the clone only copies as a pointer would let a caller change the cached page.
func TestCloneTimelineRowsSharesNothing(t *testing.T) {
	check := func(name string, item protocol.TimelineItem, field func(*protocol.TimelineItem) reflect.Value) {
		t.Helper()
		v := field(&item)
		switch v.Kind() {
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		case reflect.Map:
			v.Set(reflect.MakeMap(v.Type()))
		default:
			return
		}
		rows := []protocol.TimelineRow{{Sequence: 1, Item: item}}
		if !timelineRowsCacheable(rows) {
			return
		}
		cloned := cloneTimelineRows(rows)
		if !reflect.DeepEqual(cloned, rows) {
			t.Errorf("%s: the clone differs", name)
		}
		if field(&cloned[0].Item).Pointer() == v.Pointer() {
			t.Errorf("%s: the clone shares its value with the original", name)
		}
	}
	for i := range reflect.TypeFor[protocol.TimelineItem]().NumField() {
		check(reflect.TypeFor[protocol.TimelineItem]().Field(i).Name, protocol.TimelineItem{}, func(item *protocol.TimelineItem) reflect.Value {
			return reflect.ValueOf(item).Elem().Field(i)
		})
	}
	for i := range reflect.TypeFor[protocol.ToolCallDetail]().NumField() {
		check("Detail."+reflect.TypeFor[protocol.ToolCallDetail]().Field(i).Name, protocol.TimelineItem{Detail: &protocol.ToolCallDetail{}}, func(item *protocol.TimelineItem) reflect.Value {
			return reflect.ValueOf(item.Detail).Elem().Field(i)
		})
	}
}
