package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReviewCommentsPromptRangesAndMarks(t *testing.T) {
	contents := map[string]string{"app.go": "a\nb\nc\nd\ne\n"}
	got := protocol.ReviewCommentsPrompt("Review:", []protocol.ReviewNote{
		{File: "app.go", StartLine: 1, EndLine: 2, Body: "Merge these"},
		{File: "app.go", StartLine: 0, EndLine: 0, Side: protocol.ReviewNoteSideOld, Body: "Keep the old check"},
		{File: "app.go", StartLine: 3, EndLine: 3, Outdated: true, Body: "Was here"},
	}, contents)
	want := "Review:\n\n" +
		"- `app.go:2-3`: Merge these\n  ```\n  1 | a\n  2 | b\n  3 | c\n  4 | d\n  ```\n" +
		"- `app.go:1 (removed lines)`: Keep the old check\n" +
		"- `app.go:4 (outdated)`: Was here\n"
	if got != want {
		t.Fatalf("prompt:\n%q\nwant\n%q", got, want)
	}
}

func TestAnchorReviewNotesFollowsShownDiff(t *testing.T) {
	notes := []protocol.ReviewNote{
		{ID: "new", File: "app.go", StartLine: 0, EndLine: 0, AnchorText: "func run() {"},
		{ID: "old", File: "app.go", StartLine: 0, EndLine: 0, Side: protocol.ReviewNoteSideOld, AnchorText: "func legacy() {"},
		{ID: "gone", File: "app.go", StartLine: 1, EndLine: 1, AnchorText: "missing"},
		{ID: "other", File: "other.go", StartLine: 5, EndLine: 5, AnchorText: "x"},
		{ID: "deferred", File: "api.pb.go", StartLine: 7, EndLine: 7, AnchorText: "y"},
	}
	files := []protocol.CheckoutDiffFile{{Path: "app.go", OldContent: "package app\nfunc legacy() {\n", NewContent: "package app\n\nfunc run() {\n"}, {Path: "api.pb.go", Generated: true, Deferred: true, Additions: 400}}
	got := AnchorReviewNotes(notes, files)
	if got[0].StartLine != 2 || got[0].Outdated {
		t.Fatalf("new side: %+v", got[0])
	}
	if got[1].StartLine != 1 || got[1].Outdated {
		t.Fatalf("old side: %+v", got[1])
	}
	if !got[2].Outdated || got[2].StartLine != 1 {
		t.Fatalf("gone: %+v", got[2])
	}
	if got[3].StartLine != 5 || got[3].Outdated {
		t.Fatalf("file not in the diff: %+v", got[3])
	}
	if got[4].StartLine != 7 || got[4].Outdated {
		t.Fatalf("generated file without contents: %+v", got[4])
	}
	if notes[0].StartLine != 0 || notes[2].Outdated {
		t.Fatal("input notes changed")
	}
}
