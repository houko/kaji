package state

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func prTimelineFixture() *protocol.PRTimeline {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	return &protocol.PRTimeline{Number: 42, Items: []protocol.PRTimelineItem{
		{ID: "IC_1", Kind: "comment", Author: "design-lead", Body: "Screenshot?", CreatedAt: at},
		{ID: "PRRC_1", Kind: "review_comment", Author: "reviewer-a", Body: "Use the spacing token.", CreatedAt: at, ThreadID: "PRRT_1", Path: "ui/welcome.go", Line: 48, URL: "https://github.com/acme/widgets/pull/42#discussion_r1"},
		{ID: "PRRC_2", Kind: "review_comment", Author: "reviewer-b", Body: "Extract\nthis.", CreatedAt: at, ThreadID: "PRRT_2", Path: "ui/footer.go", Line: 3},
	}}
}

func TestPRTimelineOptimisticUpdates(t *testing.T) {
	tl := prTimelineFixture()
	resolved := WithPRThreadResolved(tl, "PRRT_1", true)
	if !resolved.Items[1].IsResolved || resolved.Items[2].IsResolved || tl.Items[1].IsResolved {
		t.Fatalf("resolve must only mark the thread, on a copy: %+v", resolved.Items)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	replied := WithPRThreadReply(resolved, "PRRT_1", "Done.", at)
	if len(replied.Items) != 4 || len(resolved.Items) != 3 {
		t.Fatalf("reply must append to a copy: %d / %d", len(replied.Items), len(resolved.Items))
	}
	entries := protocol.BuildPRTimeline(replied.Items)
	var thread *protocol.PRThread
	for _, e := range entries {
		if e.Thread != nil && e.Thread.ID == "PRRT_1" {
			thread = e.Thread
		}
	}
	if thread == nil || len(thread.Comments) != 2 || thread.Comments[1].Body != "Done." || !strings.HasPrefix(thread.Comments[1].ID, "pending:") || !thread.IsResolved {
		t.Fatalf("pending reply must join its thread: %+v", thread)
	}
	if WithPRThreadReply(tl, "missing", "x", at) == nil || WithPRThreadResolved(nil, "PRRT_1", true) != nil {
		t.Fatal("unknown threads and missing timelines pass through")
	}
}

func TestReviewCommentsPromptAndThreadBatch(t *testing.T) {
	contents := map[string]string{"ui/welcome.go": strings.Repeat("line\n", 47) + "pad := 18\nnext\n"}
	got := protocol.ReviewCommentsPrompt("Please address these inline code review comments:", []protocol.ReviewNote{{File: "ui/welcome.go", StartLine: 47, EndLine: 47, Body: "token"}}, contents)
	want := "Please address these inline code review comments:\n\n- `ui/welcome.go:48`: token\n  ```\n  47 | line\n  48 | pad := 18\n  49 | next\n  ```\n"
	if got != want {
		t.Fatalf("prompt:\n%q\nwant\n%q", got, want)
	}

	pr := protocol.PullRequestInfo{Number: 42, Title: "Polish onboarding flow", URL: "https://github.com/acme/widgets/pull/42", Forge: "github"}
	var threads []protocol.PRThread
	for _, e := range protocol.BuildPRTimeline(prTimelineFixture().Items) {
		if e.Thread != nil {
			threads = append(threads, *e.Thread)
		}
	}
	batch := PRThreadsPrompt(pr, threads, contents)
	for _, want := range []string{
		"Please address these review threads on GitHub PR #42 Polish onboarding flow (https://github.com/acme/widgets/pull/42):",
		"- `ui/welcome.go:48`: reviewer-a: Use the spacing token. (https://github.com/acme/widgets/pull/42#discussion_r1)\n  ```\n  47 | line\n  48 | pad := 18",
		"- `ui/footer.go:3`: reviewer-b: Extract this.\n",
	} {
		if !strings.Contains(batch, want) {
			t.Fatalf("batch prompt missing %q:\n%s", want, batch)
		}
	}
}
