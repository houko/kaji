package workspace

import "testing"

func TestQuoteTerminalPath(t *testing.T) {
	cases := map[string]string{
		"/tmp/demo dir/notes.md": "'/tmp/demo dir/notes.md'",
		"/tmp/it's.txt":          `'/tmp/it'\''s.txt'`,
		"/tmp/$(rm -rf).txt":     "'/tmp/$(rm -rf).txt'",
		`C:\Users\demo\a b.txt`:  `"C:\Users\demo\a b.txt"`,
		`C:\Users\demo\ab.txt`:   `C:\Users\demo\ab.txt`,
		`\\server\share\x`:       `\\server\share\x`,
	}
	for in, want := range cases {
		if got := quoteTerminalPath(in); got != want {
			t.Errorf("quoteTerminalPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDroppedPathsText(t *testing.T) {
	got := droppedPathsText([]string{"file:///tmp/demo%20dir/notes.md", "blob:https://x#a.txt", "file:///C:/work/a.txt"})
	if want := "'/tmp/demo dir/notes.md' C:/work/a.txt "; got != want {
		t.Fatalf("droppedPathsText = %q, want %q", got, want)
	}
	if droppedPathsText([]string{"https://example.com"}) != "" {
		t.Fatal("non-file URLs type nothing")
	}
}
