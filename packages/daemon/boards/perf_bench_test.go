//go:build !js

package boards

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchCards(n int) []protocol.BoardCard {
	statuses := []protocol.WorkspaceBoardStatus{
		protocol.BoardDone,
		protocol.BoardInReview,
		protocol.BoardTodo,
		protocol.BoardInProgress,
	}
	base := time.Unix(1_800_000_000, 0).UTC()
	cards := make([]protocol.BoardCard, n)
	for i := range n {
		st := statuses[i%len(statuses)]
		// Make most cards unstarted Todo for PickAutoRun.
		if i%2 == 0 {
			st = protocol.BoardTodo
		}
		c := protocol.BoardCard{
			ID:        fmt.Sprintf("card-%04d", i),
			BoardID:   "brd-bench",
			Title:     fmt.Sprintf("Task %d", i),
			Status:    st,
			Order:     float64(n-i) * 100,
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		}
		if st == protocol.BoardInProgress {
			ts := base
			c.StartedAt = &ts
		}
		cards[i] = c
	}
	return cards
}

func BenchmarkPickAutoRun_500Cards(b *testing.B) {
	cards := makeBenchCards(500)
	// Ensure fewer in-progress than concurrency.
	for i := range cards {
		if cards[i].Status == protocol.BoardInProgress {
			cards[i].Status = protocol.BoardDone
			cards[i].StartedAt = nil
		}
	}
	cards[0].Status = protocol.BoardInProgress
	ts := time.Unix(1_800_000_000, 0)
	cards[0].StartedAt = &ts

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c, ok := PickAutoRun(cards, 3)
		if !ok || c.ID == "" {
			b.Fatal("expected card")
		}
	}
}

func BenchmarkSortCards_500Cards(b *testing.B) {
	orig := makeBenchCards(500)
	buf := make([]protocol.BoardCard, len(orig))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		copy(buf, orig)
		SortCards(buf)
	}
}

func BenchmarkSortCards_500Cards_AlreadySorted(b *testing.B) {
	cards := makeBenchCards(500)
	SortCards(cards)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		SortCards(cards)
	}
}

func BenchmarkShortIssuePrompt(b *testing.B) {
	issue := protocol.ForgeIssue{
		Number: 568,
		Title:  "Put an issue on the board",
		URL:    "https://github.com/yldm-ai/kaji/issues/568",
	}
	shortPrompt := strings.Repeat("Reproduce the issue and add a regression test for the dispatcher.\n", 40)
	longASCII := strings.Repeat("Detailed stack trace and reproduction notes for the board issue card.\n", 500)
	longUTF8 := strings.Repeat("这是一个包含中文描述和复现步骤的详细工单内容，用于测试超长截断性能。\n", 600)

	b.Run("under_limit", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got := shortIssuePrompt(shortPrompt, issue)
			if len(got) != len(shortPrompt) {
				b.Fatal("unexpected truncation")
			}
		}
	})
	b.Run("over_limit_ascii", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got := shortIssuePrompt(longASCII, issue)
			if len(got) == 0 {
				b.Fatal("empty")
			}
		}
	})
	b.Run("over_limit_utf8", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got := shortIssuePrompt(longUTF8, issue)
			if len(got) == 0 {
				b.Fatal("empty")
			}
		}
	})
}

func TestSortCardsParityAndEdgeCases(t *testing.T) {
	base := time.Unix(1_800_000_000, 0).UTC()
	refSort := func(in []protocol.BoardCard) []protocol.BoardCard {
		out := slices.Clone(in)
		slices.SortStableFunc(out, func(a, b protocol.BoardCard) int {
			if c := cmp.Compare(boardColumnRank(a.Status), boardColumnRank(b.Status)); c != 0 {
				return c
			}
			if c := cmp.Compare(a.Order, b.Order); c != 0 {
				return c
			}
			return a.CreatedAt.Compare(b.CreatedAt)
		})
		return out
	}
	assertSameOrder := func(name string, cards []protocol.BoardCard) {
		t.Helper()
		want := refSort(cards)
		got := slices.Clone(cards)
		SortCards(got)
		for i := range want {
			if got[i].ID != want[i].ID {
				t.Fatalf("%s: index %d got %s (status=%s order=%v), want %s (status=%s order=%v)",
					name, i, got[i].ID, got[i].Status, got[i].Order, want[i].ID, want[i].Status, want[i].Order)
			}
		}
		// Sorting an already-sorted slice must remain identical.
		SortCards(got)
		for i := range want {
			if got[i].ID != want[i].ID {
				t.Fatalf("%s (already sorted): index %d got %s, want %s", name, i, got[i].ID, want[i].ID)
			}
		}
	}

	// Small, medium (<=512), and large (>512, exercises non-stack rank path).
	assertSameOrder("bench500", makeBenchCards(500))
	assertSameOrder("large700", makeBenchCards(700))

	// Ties on Order + CreatedAt stability + NaN ordering.
	nan := math.NaN()
	edge := []protocol.BoardCard{
		{ID: "c1", Status: protocol.BoardTodo, Order: 10, CreatedAt: base.Add(2 * time.Second)},
		{ID: "c2", Status: protocol.BoardTodo, Order: 10, CreatedAt: base.Add(1 * time.Second)},
		{ID: "c3", Status: protocol.BoardTodo, Order: nan, CreatedAt: base.Add(3 * time.Second)},
		{ID: "c4", Status: protocol.BoardTodo, Order: nan, CreatedAt: base.Add(1 * time.Second)},
		{ID: "c5", Status: protocol.BoardDone, Order: 5, CreatedAt: base},
		{ID: "c6", Status: protocol.BoardInProgress, Order: 1, CreatedAt: base},
		{ID: "c7", Status: protocol.BoardTodo, Order: 10, CreatedAt: base.Add(1 * time.Second)},
		{ID: "c8", Status: protocol.BoardInReview, Order: -2, CreatedAt: base},
	}
	assertSameOrder("edge-ties-nan", edge)
	// Also test reverse-sorted with equal orders (must NOT blindly reverse equal items).
	tiesDesc := make([]protocol.BoardCard, 25)
	for i := range tiesDesc {
		tiesDesc[i] = protocol.BoardCard{
			ID:        fmt.Sprintf("t-%02d", i),
			Status:    protocol.BoardTodo,
			Order:     float64((25 - i) / 2),
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		}
	}
	assertSameOrder("ties-desc", tiesDesc)
}

func TestShortIssuePromptParity(t *testing.T) {
	ref := func(prompt string, issue protocol.ForgeIssue) string {
		r := []rune(prompt)
		if len(r) <= protocol.MaxBoardCardPromptRunes {
			return prompt
		}
		note := "\n\n[Shortened. Read the whole issue: " + cmp.Or(issue.URL, protocol.BoardCardIssueOf(issue).Ref()) + "]"
		return strings.TrimSpace(string(r[:max(0, protocol.MaxBoardCardPromptRunes-len([]rune(note)))])) + note
	}
	issueURL := protocol.ForgeIssue{Number: 568, URL: "https://github.com/yldm-ai/kaji/issues/568"}
	issueNoURL := protocol.ForgeIssue{Identifier: "ENG-42"}
	cases := []struct {
		name   string
		prompt string
		issue  protocol.ForgeIssue
	}{
		{"empty", "", issueURL},
		{"short_ascii", "Fix bug", issueURL},
		{"exact_ascii", strings.Repeat("a", protocol.MaxBoardCardPromptRunes), issueURL},
		{"over_by_1_ascii", strings.Repeat("a", protocol.MaxBoardCardPromptRunes+1), issueURL},
		{"short_utf8_bytes_over", strings.Repeat("中", protocol.MaxBoardCardPromptRunes), issueURL},
		{"over_utf8", strings.Repeat("中a", protocol.MaxBoardCardPromptRunes), issueNoURL},
		{"trailing_space_before_cut", strings.Repeat("x", protocol.MaxBoardCardPromptRunes-100) + strings.Repeat(" ", 200), issueURL},
	}
	for _, tc := range cases {
		got := shortIssuePrompt(tc.prompt, tc.issue)
		want := ref(tc.prompt, tc.issue)
		if got != want {
			t.Fatalf("%s mismatch: len(got)=%d len(want)=%d", tc.name, len(got), len(want))
		}
	}
}

func BenchmarkStatusesOf(b *testing.B) {
	options := []git.GitHubProjectOption{
		{ID: "o0", Name: "Backlog"},
		{ID: "o1", Name: "To_Do"},
		{ID: "o2", Name: "In-Progress"},
		{ID: "o3", Name: "In Review"},
		{ID: "o4", Name: "Done"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s, err := statusesOf(options, nil)
		if err != nil || len(s) != 4 {
			b.Fatalf("err=%v len=%d", err, len(s))
		}
	}
}

func BenchmarkProjectStatusesColumnAndWhoMoved(b *testing.B) {
	options := []git.GitHubProjectOption{
		{ID: "o0", Name: "Backlog"},
		{ID: "o1", Name: "Todo"},
		{ID: "o2", Name: "In Progress"},
		{ID: "o3", Name: "In Review"},
		{ID: "o4", Name: "Done"},
	}
	statuses, err := statusesOf(options, nil)
	if err != nil {
		b.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0).UTC()
	card := protocol.BoardCard{
		ID:        "card-1",
		Status:    protocol.BoardInProgress,
		UpdatedAt: now,
		Item:      &protocol.BoardCardItem{ID: "item-1", Status: "In Progress", Column: protocol.BoardInProgress},
	}
	item := git.GitHubProjectItem{ID: "item-1", Status: "In-Review", StatusAt: now.Add(time.Minute)}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		col := statuses.column(item.Status)
		mv := statuses.whoMoved(card, item)
		if col != protocol.BoardInReview || mv != moveCard {
			b.Fatalf("col=%q mv=%v", col, mv)
		}
	}
}

func BenchmarkApplyProject_200Items_Unchanged(b *testing.B) {
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	ops := &recordingOps{sessions: map[string]protocol.SessionSnapshot{}, replies: map[string]string{}, st: st}
	d := New(st, ops)
	boards, err := d.ListBoards("proj-1")
	if err != nil {
		b.Fatal(err)
	}
	board := boards[0]
	opts := []git.GitHubProjectOption{
		{ID: "o0", Name: "Backlog"},
		{ID: "o1", Name: "Todo"},
		{ID: "o2", Name: "In Progress"},
		{ID: "o3", Name: "In Review"},
		{ID: "o4", Name: "Done"},
	}
	items := make([]git.GitHubProjectItem, 200)
	colStatuses := []string{"Todo", "In Progress", "In Review", "Backlog", "Done"}
	for i := range items {
		items[i] = git.GitHubProjectItem{
			ID:     fmt.Sprintf("item-%03d", i),
			Status: colStatuses[i%len(colStatuses)],
			Title:  fmt.Sprintf("Issue %d", i+1),
			Issue:  githubIssue(i+1, fmt.Sprintf("Issue %d", i+1)),
		}
	}
	ops.project.GitHubProject = git.GitHubProject{
		ID: "P", Title: "Roadmap", URL: "https://github.com/orgs/acme/projects/7",
		FieldID: "F", Complete: true, Options: opts, Items: items,
	}
	ctx := context.Background()
	board, err = d.SetProject(ctx, protocol.BoardProjectSetRequest{BoardID: board.ID, Project: "acme/7"})
	if err != nil {
		b.Fatal(err)
	}
	proj := ops.project.GitHubProject
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := d.applyProject(ctx, board, proj); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkApplyProject_200Items_IssueMatch(b *testing.B) {
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	ops := &recordingOps{sessions: map[string]protocol.SessionSnapshot{}, replies: map[string]string{}, st: st}
	d := New(st, ops)
	boards, err := d.ListBoards("proj-1")
	if err != nil {
		b.Fatal(err)
	}
	board := boards[0]
	// Seed 200 unmatched cards with issues and 200 project items with non-matching skipped issues to exercise issue matching.
	for i := range 200 {
		ref := protocol.BoardCardIssueOf(*githubIssue(i+1, fmt.Sprintf("Card %d", i+1)))
		if _, err := d.saveCard(protocol.BoardCard{BoardID: board.ID, Title: fmt.Sprintf("Card %d", i+1), Issue: &ref}, board.ProjectID); err != nil {
			b.Fatal(err)
		}
	}
	skip := make([]string, 200)
	items := make([]git.GitHubProjectItem, 200)
	for i := range items {
		id := fmt.Sprintf("unmatched-%03d", i)
		skip[i] = id
		items[i] = git.GitHubProjectItem{
			ID:     id,
			Status: "Todo",
			Title:  fmt.Sprintf("Other %d", i+1000),
			Issue:  githubIssue(i+1000, fmt.Sprintf("Other %d", i+1000)),
		}
	}
	board.Project = &protocol.BoardProject{Host: "github.com", Owner: "acme", Number: 7, Skip: skip}
	proj := git.GitHubProject{
		ID: "P", Title: "Roadmap", URL: "https://github.com/orgs/acme/projects/7",
		FieldID: "F", Complete: true,
		Options: []git.GitHubProjectOption{
			{ID: "o1", Name: "Todo"},
			{ID: "o2", Name: "In Progress"},
			{ID: "o3", Name: "In Review"},
			{ID: "o4", Name: "Done"},
		},
		Items: items,
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := d.applyProject(ctx, board, proj); err != nil {
			b.Fatal(err)
		}
	}
}

func TestEqualStatusNameAndUnmatchedIssueIndexParity(t *testing.T) {
	refStatusName := func(s string) string {
		return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == '-' || r == '_' }), " ")
	}
	samples := []string{
		"", " ", "---", "Todo", "To Do", "to_do", "to-do", "  IN__PROGRESS  ",
		"In-Review", "In review", "Done", "Done ", " Done", "a - b", "a_b", "a--b",
		"Café-Done", "café done", "進行中", "進行-中",
	}
	for _, a := range samples {
		if got, want := statusName(a), refStatusName(a); got != want {
			t.Fatalf("statusName(%q) = %q, want %q", a, got, want)
		}
		for _, b := range samples {
			want := refStatusName(a) == refStatusName(b)
			if got := equalStatusName(a, b); got != want {
				t.Fatalf("equalStatusName(%q, %q) = %v, want %v", a, b, got, want)
			}
		}
	}

	cards := []protocol.BoardCard{
		{ID: "c0", Item: &protocol.BoardCardItem{ID: "taken"}, Issue: &protocol.BoardCardIssue{Provider: "github", Number: 1, URL: "https://github.com/acme/repo/issues/1"}},
		{ID: "c1", Issue: &protocol.BoardCardIssue{Provider: "github", Number: 1, URL: "https://github.com/Acme/Repo/issues/1/"}},
		{ID: "c2", Issue: &protocol.BoardCardIssue{Provider: "github", Number: 2}},
		{ID: "c3", Issue: &protocol.BoardCardIssue{Provider: "github", Number: 2, URL: "https://github.com/acme/repo/issues/2"}},
		{ID: "c4", Issue: &protocol.BoardCardIssue{Provider: "linear", Identifier: "ENG-42"}},
	}
	var idx unmatchedIssueIndex
	queries := []protocol.ForgeIssue{
		{Provider: "github", Number: 1, URL: "https://github.com/acme/repo/issues/1"},
		{Provider: "github", Number: 1},
		{Provider: "github", Number: 2, URL: "https://github.com/acme/repo/issues/2"},
		{Provider: "github", Number: 2, URL: "https://github.com/acme/other/issues/2"},
		{Provider: "linear", Identifier: "eng-42"},
		{Provider: "github", Number: 99, URL: "https://github.com/acme/repo/issues/99"},
	}
	for _, q := range queries {
		want := slices.IndexFunc(cards, func(c protocol.BoardCard) bool {
			return c.Item == nil && c.Issue != nil && c.Issue.Same(protocol.BoardCardIssueOf(q))
		})
		got, ok := idx.find(cards, q)
		if ok != (want >= 0) || (ok && got != want) {
			t.Fatalf("find(%+v) = (%d, %v), want %d", q, got, ok, want)
		}
	}
}
