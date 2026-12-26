package sessioncmd

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// setNonZero gives v a value that encoding/json does not omit.
func setNonZero(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Interface:
		v.Set(reflect.ValueOf("x"))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		setNonZero(t, v.Elem())
	case reflect.Slice:
		if v.Type() == reflect.TypeFor[json.RawMessage]() {
			v.SetBytes([]byte(`{"x":1}`))
			return
		}
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		setNonZero(t, v.Index(0))
	case reflect.Map:
		value := reflect.New(v.Type().Elem()).Elem()
		setNonZero(t, value)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.ValueOf("x").Convert(v.Type().Key()), value)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				setNonZero(t, v.Field(i))
				return
			}
		}
	default:
		t.Fatalf("no value for the kind %s", v.Kind())
	}
}

// TestTimelineItemJSONKeepsEveryField sets each field of an item, and of the details of its tool call, alone. A field that the direct encoder neither writes nor hands to encoding/json would be missing from the output of --json.
func TestTimelineItemJSONKeepsEveryField(t *testing.T) {
	check := func(name string, item protocol.TimelineItem) {
		t.Helper()
		for _, strip := range []bool{false, true} {
			got, ok := appendTimelineItemJSON(nil, &item, strip)
			if !ok {
				continue
			}
			kept := item
			if strip {
				kept.CheckpointRef, kept.EndCheckpointRef, kept.TurnDiff = "", "", nil
			}
			want, err := json.Marshal(kept)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s (strip=%v):\ngot:  %s\nwant: %s", name, strip, got, want)
			}
		}
	}
	for i := range reflect.TypeFor[protocol.TimelineItem]().NumField() {
		var item protocol.TimelineItem
		setNonZero(t, reflect.ValueOf(&item).Elem().Field(i))
		check(reflect.TypeFor[protocol.TimelineItem]().Field(i).Name, item)
	}
	for i := range reflect.TypeFor[protocol.ToolCallDetail]().NumField() {
		item := protocol.TimelineItem{Detail: &protocol.ToolCallDetail{}}
		setNonZero(t, reflect.ValueOf(item.Detail).Elem().Field(i))
		check("Detail."+reflect.TypeFor[protocol.ToolCallDetail]().Field(i).Name, item)
	}
}
