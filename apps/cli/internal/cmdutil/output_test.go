//go:build !js

package cmdutil

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestQuietIDsAndYAML(t *testing.T) {
	list := []protocol.SessionSnapshot{{ID: "se-1"}, {ID: "se-2"}}
	if got := quietIDs(list); strings.Join(got, ",") != "se-1,se-2" {
		t.Fatalf("quietIDs(list) = %v", got)
	}
	if got := quietIDs(map[string]any{"sessionId": "se-9", "status": "reloaded"}); len(got) != 1 || got[0] != "se-9" {
		t.Fatalf("quietIDs(map) = %v", got)
	}
	if got := quietIDs(protocol.SessionReloadResponse{Session: protocol.SessionSnapshot{ID: "se-3"}}); len(got) != 1 || got[0] != "se-3" {
		t.Fatalf("quietIDs(nested) = %v", got)
	}
	b, err := ToYAML(protocol.SessionSnapshot{ID: "se-1", ThinkingOption: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "thinkingOption: high") {
		t.Fatalf("yaml should use json tag names:\n%s", b)
	}
}

func TestWriteTableHeaders(t *testing.T) {
	var buf bytes.Buffer
	writeTable(&buf, []string{"ID", "NAME"}, [][]string{{"p-1", "demo"}})
	if !strings.HasPrefix(buf.String(), "ID") {
		t.Fatalf("missing header: %q", buf.String())
	}
	FlagNoHeaders = true
	defer func() { FlagNoHeaders = false }()
	buf.Reset()
	writeTable(&buf, []string{"ID", "NAME"}, [][]string{{"p-1", "demo"}})
	if strings.Contains(buf.String(), "ID") {
		t.Fatalf("--no-headers still printed header: %q", buf.String())
	}
}
