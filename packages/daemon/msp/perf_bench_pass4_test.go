//go:build !js

package msp

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func TestMSPParseArgsFastPathParity(t *testing.T) {
	cases := []string{
		`{}`,
		`{"command":"go test ./...","path":"/tmp/repo","pattern":"Test.*"}`,
		`{"command":"echo \"hello\"\nworld","path":"a\\b/c","extra":true,"count":42,"empty":null}`,
		`{"Command":"fallback","command":"exact"}`,
		`{"command":"exact","Command":"fallback"}`,
		`{"command":"unicode \u0041 ok","nested":{"a":1}}`,
		`{"command":123}`,
		`{"command":true}`,
		`{"command":false}`,
		`{"command":"ok"} trailing`,
		`{"unterminated": "abc`,
		`[1,2,3]`,
	}
	for _, rawJSON := range cases {
		gotArgs, gotRaw, gotOK := (Item{Args: rawJSON}).ParseArgs()

		var wantRaw map[string]any
		var wantArgs ToolArgs
		wantOK := json.Unmarshal([]byte(rawJSON), &wantRaw) == nil && extractToolArgs(wantRaw, &wantArgs)
		if !wantOK {
			wantArgs = ToolArgs{}
			wantRaw = nil
		}
		if gotOK != wantOK || gotArgs != wantArgs || !reflect.DeepEqual(gotRaw, wantRaw) {
			t.Fatalf("ParseArgs(%q):\n  got  = %+v, %#v, %v\n  want = %+v, %#v, %v",
				rawJSON, gotArgs, gotRaw, gotOK, wantArgs, wantRaw, wantOK)
		}
	}
}

func TestMSPStderrTailSlidingWindow(t *testing.T) {
	c := &Conn{}
	w := stderrTail{c}
	var expected []byte
	for i := range 30 {
		chunk := bytes.Repeat([]byte{byte('a' + i%26)}, 777)
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
		expected = append(expected, chunk...)
		if len(expected) > 8192 {
			expected = expected[len(expected)-8192:]
		}
		if !bytes.Equal(c.stderrBuf, expected) {
			t.Fatalf("step %d: stderrBuf mismatch (got len %d, want %d)", i, len(c.stderrBuf), len(expected))
		}
	}
	big := bytes.Repeat([]byte("Z"), 10000)
	_, _ = w.Write(big)
	if len(c.stderrBuf) != 8192 || !bytes.Equal(c.stderrBuf, big[len(big)-8192:]) {
		t.Fatalf("large write mismatch: len=%d", len(c.stderrBuf))
	}
}
