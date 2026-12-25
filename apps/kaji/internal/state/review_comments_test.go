package state

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func commentIDs(cs []ReviewComment) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID()
	}
	return out
}

func TestMergeReviewCommentsByFileAndLine(t *testing.T) {
	notes := []protocol.ReviewNote{
		{ID: "n-b20", File: "b.go", StartLine: 19, EndLine: 19},
		{ID: "n-a5", File: "a.go", StartLine: 4, EndLine: 6},
		{ID: "n-b3", File: "b.go", StartLine: 2, EndLine: 2},
		{ID: "n-a12", File: "a.go", StartLine: 11, EndLine: 11},
	}
	threads := []protocol.PRThread{
		{ID: "t-b10", Path: "b.go", Line: 10},
		{ID: "t-a5", Path: "a.go", Line: 5},
		{ID: "t-a8", Path: "a.go", StartLine: 7, Line: 8},
		{ID: "t-c", Path: "c.go"},
	}
	got := commentIDs(MergeReviewComments(notes, threads))
	// a.go:5 has a note and a thread: the note comes first; b.go's thread at line 10 falls between its notes.
	want := []string{"n-a5", "t-a5", "t-a8", "n-a12", "n-b3", "t-b10", "n-b20", "t-c"}
	if !slices.Equal(got, want) {
		t.Fatalf("merged order\n got %v\nwant %v", got, want)
	}
}

func TestReviewCommentPlaces(t *testing.T) {
	cases := []struct {
		c    ReviewComment
		want string
	}{
		{ReviewComment{Note: &protocol.ReviewNote{File: "a.go", StartLine: 4, EndLine: 4}}, "a.go:5"},
		{ReviewComment{Note: &protocol.ReviewNote{File: "a.go", StartLine: 4, EndLine: 6}}, "a.go:5-7"},
		{ReviewComment{Thread: &protocol.PRThread{Path: "b.go", Line: 12}}, "b.go:12"},
		{ReviewComment{Thread: &protocol.PRThread{Path: "b.go", StartLine: 10, Line: 12}}, "b.go:10-12"},
		{ReviewComment{Thread: &protocol.PRThread{Path: "b.go"}}, "b.go"},
	}
	for _, tc := range cases {
		if got := tc.c.Location(); got != tc.want {
			t.Errorf("Location() = %q, want %q", got, tc.want)
		}
	}
}

func TestFilterReviewComments(t *testing.T) {
	all := MergeReviewComments(
		[]protocol.ReviewNote{{ID: "n1", File: "a.go"}, {ID: "n2", File: "c.go"}},
		[]protocol.PRThread{{ID: "t1", Path: "b.go", Line: 1}},
	)
	cases := []struct {
		filter ReviewCommentFilter
		want   []string
	}{
		{ReviewCommentsAll, []string{"n1", "t1", "n2"}},
		{ReviewCommentsLocal, []string{"n1", "n2"}},
		{ReviewCommentsPR, []string{"t1"}},
		{"", []string{"n1", "t1", "n2"}},
	}
	for _, tc := range cases {
		if got := commentIDs(FilterReviewComments(all, tc.filter)); !slices.Equal(got, tc.want) {
			t.Errorf("filter %q: got %v, want %v", tc.filter, got, tc.want)
		}
	}
}

func TestReviewCommentAttachment(t *testing.T) {
	note := ReviewComment{Note: &protocol.ReviewNote{ID: "n1", File: "beta.go", StartLine: 0, EndLine: 0, Body: "Name the factor.\nIt doubles."}}
	want := protocol.SessionAttachment{Type: protocol.AttachmentReviewComment, Name: "beta.go:1", Path: "n1", MimeType: "application/kaji-review-comment", Data: "Name the factor.\nIt doubles."}
	if got := note.Attachment(); got != want {
		t.Errorf("note attachment\n got %+v\nwant %+v", got, want)
	}
	thread := ReviewComment{Thread: &protocol.PRThread{ID: "t1", Path: "x.go", StartLine: 3, Line: 5, Comments: []protocol.PRTimelineItem{
		{Author: "ann", Body: "Why?"},
		{Author: "cy", Body: "  "},
		{Author: "bo", Body: "Speed."},
	}}}
	got := thread.Attachment()
	if got.Name != "x.go:3-5" || got.Path != "t1" || got.Data != "ann: Why?\n\nbo: Speed." {
		t.Errorf("thread attachment %+v", got)
	}
	if ContextAttachmentLabel(got) != "x.go:3-5" || AttachmentKey(got) != AttachmentKey(thread.Attachment()) || AttachmentKey(got) == AttachmentKey(note.Attachment()) {
		t.Errorf("thread chip %q, key %q", ContextAttachmentLabel(got), AttachmentKey(got))
	}
	nested := ReviewComment{Note: &protocol.ReviewNote{ID: "n2", File: "pkg/auth/chain.go", StartLine: 41, Body: "Skew."}}
	if label := ContextAttachmentLabel(nested.Attachment()); label != "chain.go:42" {
		t.Errorf("nested note chip %q, want the file's name and line", label)
	}
}

func TestPRThreadsCollectsNestedAndStandalone(t *testing.T) {
	tl := &protocol.PRTimeline{Items: []protocol.PRTimelineItem{
		{ID: "R1", Kind: "review"},
		{ID: "c1", Kind: "review_comment", ThreadID: "T1", Path: "a.go", Line: 2, ReviewID: "R1"},
		{ID: "c2", Kind: "review_comment", ThreadID: "T2", Path: "b.go", Line: 4},
		{ID: "c3", Kind: "review_comment", ThreadID: "T1", Path: "a.go", Line: 2, ReviewID: "R1"},
		{ID: "i1", Kind: "comment"},
	}}
	got := PRThreads(tl)
	if len(got) != 2 || got[0].ID != "T1" || len(got[0].Comments) != 2 || got[1].ID != "T2" {
		t.Fatalf("threads: %+v", got)
	}
	if PRThreads(nil) != nil {
		t.Fatal("a missing timeline has threads")
	}
}

func TestRememberedDiffMode(t *testing.T) {
	modes := map[string]protocol.CheckoutDiffMode{
		"picked-uncommitted": protocol.DiffModeWorkingTree,
		"picked-turn":        protocol.DiffModeTurn,
		"from-a-newer-build": "stash",
	}
	cases := []struct {
		wsID string
		want protocol.CheckoutDiffMode
	}{
		// A workspace from before the choice was remembered opens on Branch vs base, where the pane used to open on the working tree.
		{"never-picked", protocol.DiffModeAll},
		{"", protocol.DiffModeAll},
		{"picked-uncommitted", protocol.DiffModeWorkingTree},
		{"picked-turn", protocol.DiffModeTurn},
		{"from-a-newer-build", protocol.DiffModeAll},
	}
	for _, tc := range cases {
		if got := RememberedDiffMode(modes, tc.wsID); got != tc.want {
			t.Errorf("RememberedDiffMode(%q) = %q, want %q", tc.wsID, got, tc.want)
		}
	}
	if got := RememberedDiffMode(nil, "any"); got != protocol.DiffModeAll {
		t.Errorf("no remembered modes: %q", got)
	}
}

func TestReviewShortcutsBindInTheReviewScope(t *testing.T) {
	want := map[string]string{
		"review.file.next":   "j",
		"review.file.prev":   "k",
		"review.hunk.next":   "n",
		"review.hunk.prev":   "p",
		"review.comment":     "c",
		"review.sendNotes":   "mod+enter",
		"review.sendNotesTo": "mod+shift+enter",
	}
	for id, key := range want {
		a, ok := ShortcutActionByID(id)
		if !ok {
			t.Fatalf("%s is not registered", id)
		}
		if a.Default != key || a.Scope != ScopeReview || a.Run == nil {
			t.Errorf("%s: default %q scope %v run %v; want %q in the Review scope with a Run", id, a.Default, a.Scope, a.Run != nil, key)
		}
	}
}
