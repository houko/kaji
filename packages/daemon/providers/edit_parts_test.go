//go:build !js

package providers

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCodexFileChangesShowWhatChanged(t *testing.T) {
	update := "@@ -1,3 +1,3 @@ func a() {\n one\n-two\n+TWO\n three\n@@ -20 +20,2 @@\n-old\n+new\n+newer\n\\ No newline at end of file\n\nMoved to: /w/c.go"
	for name, c := range map[string]struct {
		item          map[string]any
		before, after string
	}{
		"app-server": {map[string]any{"type": "fileChange", "changes": []any{map[string]any{"path": "/w/a.go", "kind": map[string]any{"type": "update"}, "diff": update}}}, "one\ntwo\nthree\n⋯\nold", "one\nTWO\nthree\n⋯\nnew\nnewer"},
		"new file":   {map[string]any{"type": "fileChange", "changes": []any{map[string]any{"path": "/w/a.go", "kind": map[string]any{"type": "add"}, "diff": "x\ny\n"}}}, "", "x\ny"},
		"rollout":    {map[string]any{"type": "file_change", "changes": map[string]any{"/w/a.go": map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-a\n+b\n"}, "/w/b.go": map[string]any{"type": "delete", "content": "gone\n"}}}, "/w/a.go\na\n/w/b.go\ngone", "/w/a.go\nb\n/w/b.go"},
		"no diff":    {map[string]any{"type": "file_change", "changes": []any{map[string]any{"path": "/w/a.go", "kind": "update"}}}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, d, ok := codexToolItem(c.item)
			if !ok || d.OldString != c.before || d.NewString != c.after || d.FilePath != "/w/a.go" {
				t.Fatalf("got %+v", d)
			}
		})
	}
}

func TestACPDiffsShowWhatChanged(t *testing.T) {
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = "line " + string(rune('a'+i%26))
	}
	before := strings.Join(lines, "\n") + "\n"
	lines[20] = "changed"
	after := strings.Join(lines, "\n") + "\n"
	d := acpToolDetail(ACPToolCall{Title: "main.go", Kind: "other", Content: []any{map[string]any{"type": "diff", "path": "/w/main.go", "oldText": before, "newText": after}}})
	if d.Type != protocol.ToolDetailEdit || d.FilePath != "/w/main.go" || strings.Count(d.OldString, "\n") != 2*editContext || !strings.Contains(d.NewString, "changed") {
		t.Fatalf("got %+v", d)
	}
	created := acpToolDetail(ACPToolCall{Title: "Write", Kind: "edit", Content: []any{map[string]any{"type": "diff", "path": "/w/new.go", "oldText": nil, "newText": "package w\n"}}})
	if created.OldString != "" || created.NewString != "package w" {
		t.Fatalf("got %+v", created)
	}
	// What the call says about its edit itself stays.
	own := acpToolDetail(ACPToolCall{Title: "edit", Kind: "edit", Input: map[string]any{"path": "/w/a.go", "old_string": "a", "new_string": "b"}, Content: []any{map[string]any{"type": "diff", "path": "/w/a.go", "oldText": before, "newText": after}}})
	if own.OldString != "a" || own.NewString != "b" {
		t.Fatalf("got %+v", own)
	}
}

func TestEditPartsStayWithinTheBudget(t *testing.T) {
	big := editPart{file: "b.txt", after: []string{strings.Repeat("x", editPartBytes)}}
	before, after := joinEditParts([]editPart{{file: "a.txt", before: []string{"a"}, after: []string{"b"}}, big})
	if before != "a.txt\na\n"+editGap || after != "a.txt\nb\n"+editGap {
		t.Fatalf("before %q after %.60q", before, after)
	}
}
