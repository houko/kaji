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

func TestWriteTableMatchesTabwriter(t *testing.T) {
	cases := []struct {
		name      string
		noHeaders bool
		headers   []string
		rows      [][]string
	}{
		{"basic", false, []string{"ID", "STATUS", "TITLE"}, [][]string{{"ag-1", "idle", "Hello"}, {"ag-1000", "running", "Longer title"}}},
		{"noHeaders", true, []string{"ID", "NAME"}, [][]string{{"a", "1"}, {"longer", "22"}}},
		{"unicode", false, []string{"ID", "名前", "NOTE"}, [][]string{{"1", "日本語", "ok"}, {"22", "ab", "test"}}},
		{"emptyRows", false, []string{"A", "B"}, nil},
		{"singleCol", false, []string{"ONLY"}, [][]string{{"x"}, {"yyyy"}}},
		{"raggedFallback", false, []string{"A", "B", "C"}, [][]string{{"1", "2"}, {"3", "4", "5"}}},
		{"tabInCellFallback", false, []string{"A", "B"}, [][]string{{"x\ty", "z"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			FlagNoHeaders = tc.noHeaders
			defer func() { FlagNoHeaders = false }()
			var got, want bytes.Buffer
			writeTable(&got, tc.headers, tc.rows)
			writeTableTabwriter(&want, tc.headers, tc.rows)
			if got.String() != want.String() {
				t.Fatalf("mismatch:\ngot:\n%q\nwant:\n%q", got.String(), want.String())
			}
		})
	}
}

func TestQuietIDs(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    any
		want string
	}{
		{"scripts", []protocol.ScriptStatus{{ScriptID: "dev", WorkspaceID: "ws-1"}, {ScriptID: "build", WorkspaceID: "ws-1"}}, "dev,build"},
		{"files", []protocol.FileEntry{{Name: "a.txt", Path: "dir/a.txt"}}, "dir/a.txt"},
		{"push devices", []protocol.PushDevice{{Token: "tok-1", DeviceName: "Phone"}}, "tok-1"},
		{"prompts", []map[string]any{{"seq": 1234567890, "preview": "hi"}}, "1234567890"},
		{"group files", []protocol.BotGroupFile{{Name: "notes.md"}}, "notes.md"},
		{"arenas", []map[string]any{{"groupId": "arena-1", "prompt": "p"}}, "arena-1"},
		{"arena winner", protocol.ArenaAdoptResponse{WinnerWorkspaceID: "ws-9", Message: "Merged"}, "ws-9"},
		{"plugin settings", map[string]any{"pluginId": "acme", "values": map[string]any{"name": "x"}}, "acme"},
		{"tracker issues", []protocol.ForgeIssue{{Identifier: "KAJI-7"}}, "KAJI-7"},
		{"forge issues", []protocol.ForgeIssue{{Number: 42}}, "42"},
		{"removed", map[string]any{"removed": "acme"}, "acme"},
		{"a count", map[string]any{"removed": 3, "deleted": true}, ""},
		// What was asked for is the text itself.
		{"a file", protocol.FileReadResponse{Path: "a.txt", Content: "hello"}, ""},
		{"terminal output", map[string]any{"terminalId": "t-1", "lines": []string{"$ ls"}}, ""},
	} {
		if got := strings.Join(quietIDs(tc.v), ","); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestQuietEmptyListPrintsNothing(t *testing.T) {
	FlagQuiet = true
	defer func() { FlagQuiet = false }()
	var buf bytes.Buffer
	writeOutput(&buf, []protocol.FileEntry{}, func() { t.Error("--quiet printed the table of an empty list") })
	if buf.Len() != 0 {
		t.Fatalf("printed %q", buf.String())
	}
}
