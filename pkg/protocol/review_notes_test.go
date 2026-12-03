package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReanchorReviewNote(t *testing.T) {
	const content = "package main\n\nfunc a() {}\n\nfunc b() {\n\treturn\n}\n"
	note := ReviewNote{StartLine: 4, EndLine: 5, AnchorText: ReviewNoteAnchor(content, 4, 5)}
	if note.AnchorText != "func b() {\n\treturn" {
		t.Fatalf("anchor %q", note.AnchorText)
	}

	cases := []struct {
		name               string
		content            string
		start, end         int
		outdated           bool
		startLine, endLine int
	}{
		{"unchanged", content, 4, 5, false, 4, 5},
		{"lines inserted above", "// header\n// more\n" + content, 4, 5, false, 6, 7},
		{"lines removed above", "func b() {\n\treturn\n}\n", 4, 5, false, 0, 1},
		{"trailing whitespace ignored", strings.Replace(content, "func b() {", "func b() {  ", 1), 4, 5, false, 4, 5},
		{"text gone", "package main\n\nfunc b() {\n\treturn nil\n}\n", 4, 5, true, 4, 5},
		{"file emptied", "", 4, 5, true, 4, 5},
	}
	for _, tc := range cases {
		got := ReanchorReviewNote(note, tc.content)
		if got.Outdated != tc.outdated || got.StartLine != tc.startLine || got.EndLine != tc.endLine {
			t.Errorf("%s: got start %d end %d outdated %v", tc.name, got.StartLine, got.EndLine, got.Outdated)
		}
	}

	// Of several copies the nearest to the note's lines wins.
	dup := "x\nreturn\ny\nz\nreturn\n"
	single := ReviewNote{StartLine: 3, EndLine: 3, AnchorText: "return"}
	if got := ReanchorReviewNote(single, dup); got.StartLine != 4 || got.EndLine != 4 {
		t.Fatalf("nearest copy: %+v", got)
	}
	single.StartLine, single.EndLine = 0, 0
	if got := ReanchorReviewNote(single, dup); got.StartLine != 1 {
		t.Fatalf("nearest copy above: %+v", got)
	}

	// A note found again drops a stale Outdated mark; one without anchor text never moves.
	stale := note
	stale.Outdated = true
	if got := ReanchorReviewNote(stale, content); got.Outdated {
		t.Fatal("found note still outdated")
	}
	bare := ReviewNote{StartLine: 9, EndLine: 9}
	if got := ReanchorReviewNote(bare, content); got.Outdated || got.StartLine != 9 {
		t.Fatalf("bare note: %+v", got)
	}
}

func TestReviewNoteAnchorBounds(t *testing.T) {
	if got := ReviewNoteAnchor("a\nb\n", 1, 9); got != "b\n" {
		t.Fatalf("clamped anchor %q", got)
	}
	if ReviewNoteAnchor("a", 3, 3) != "" || ReviewNoteAnchor("a", 2, 1) != "" || ReviewNoteAnchor("a", -1, 0) != "" {
		t.Fatal("out-of-range anchors are empty")
	}
}

func TestReviewNoteJSONOmitsUnsent(t *testing.T) {
	b, err := json.Marshal(ReviewNote{ID: "n1", File: "a.go", Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sentAt") || strings.Contains(string(b), "createdAt") {
		t.Fatalf("zero times serialized: %s", b)
	}
}
