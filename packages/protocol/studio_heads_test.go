package protocol

import "testing"

func TestParseStudioHeads(t *testing.T) {
	heads, err := ParseStudioHeads("engineering=codex/gpt-5.5， design = claude ")
	if err != nil || heads["engineering"] != (StudioModel{Provider: "codex", Model: "gpt-5.5"}) || heads["design"] != (StudioModel{Provider: "claude"}) {
		t.Fatal(heads, err)
	}
	for _, bad := range []string{"engineering", "=codex/gpt", "design=/opus", "ops=codex,ops=claude"} {
		if _, err := ParseStudioHeads(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if heads, err := ParseStudioHeads(" "); heads != nil || err != nil {
		t.Fatal("empty heads")
	}
}
