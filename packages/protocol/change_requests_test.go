package protocol

import "testing"

func TestBuildPRTimelineNestsThreadsUnderReviews(t *testing.T) {
	items := []PRTimelineItem{
		{ID: "c1", Kind: "comment", Author: "a"},
		{ID: "r1", Kind: "review", Author: "b", ReviewState: "changes_requested"},
		{ID: "t1c1", Kind: "review_comment", ThreadID: "t1", ReviewID: "r1", Path: "a.go", Line: 3},
		{ID: "t2c1", Kind: "review_comment", ThreadID: "t2", ReviewID: "r-missing", Path: "b.go", IsResolved: true},
		{ID: "t1c2", Kind: "review_comment", ThreadID: "t1", ReviewID: "r2"},
		{ID: "c2", Kind: "comment"},
	}
	got := BuildPRTimeline(items)
	if len(got) != 4 {
		t.Fatalf("entries = %+v", got)
	}
	if got[0].Kind != "single" || got[0].Item.ID != "c1" {
		t.Fatalf("entry 0 = %+v", got[0])
	}
	if got[1].Kind != "review" || got[1].Item.ID != "r1" || len(got[1].Threads) != 1 {
		t.Fatalf("entry 1 = %+v", got[1])
	}
	th := got[1].Threads[0]
	if th.ID != "t1" || th.Path != "a.go" || th.Line != 3 || len(th.Comments) != 2 || th.Comments[1].ID != "t1c2" {
		t.Fatalf("nested thread = %+v", th)
	}
	// A thread whose review is not in the timeline stays standalone, at its first comment's position.
	if got[2].Kind != "thread" || got[2].Thread.ID != "t2" || !got[2].Thread.IsResolved {
		t.Fatalf("entry 2 = %+v", got[2])
	}
	if got[3].Kind != "single" || got[3].Item.ID != "c2" {
		t.Fatalf("entry 3 = %+v", got[3])
	}
	if len(BuildPRTimeline(nil)) != 0 {
		t.Fatal("empty timeline")
	}
}
