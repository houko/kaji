//go:build !js

package bots

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func setupBenchBotDir(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	soul := "# Scout (@scout)\n\n" + strings.Repeat("Review pull requests, triage failures, and keep docs clean.\n", 30)
	mem := "# Memory\n\n" + strings.Repeat("- Owner prefers concise bullets and concrete diffs.\n", 40)
	if err := EnsureBotFiles(dir, soul, mem); err != nil {
		b.Fatal(err)
	}
	for i := range 15 {
		body := fmt.Sprintf("# Topic %d\n\n%s", i, strings.Repeat("Relevant engineering notes and architectural decisions.\n", 20))
		if _, err := WriteMemoryTopic(dir, fmt.Sprintf("topic-%02d", i), body); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 8 {
		body := fmt.Sprintf("# Skill %d\n\n%s", i, strings.Repeat("Step by step workflow instructions for quality checks.\n", 20))
		if _, err := WriteSkill(dir, fmt.Sprintf("skill-%02d", i), body); err != nil {
			b.Fatal(err)
		}
	}
	return dir
}

func BenchmarkReadMemorySnapshot(b *testing.B) {
	dir := setupBenchBotDir(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		snap, err := ReadMemorySnapshot("bot-bench", dir)
		if err != nil || len(snap.Topics) != 15 || len(snap.Skills) != 8 {
			b.Fatalf("topics=%d skills=%d err=%v", len(snap.Topics), len(snap.Skills), err)
		}
	}
}

func BenchmarkReadGroupMemorySnapshot(b *testing.B) {
	dir := b.TempDir()
	_ = os.WriteFile(filepath.Join(dir, groupMemoryFileName), []byte(strings.Repeat("- Shared decision line\n", 50)), 0o644)
	for i := range 15 {
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("note-%02d.md", i)), []byte(strings.Repeat("Shared spec content.\n", 40)), 0o644)
	}
	g := protocol.BotGroup{ID: "grp-bench", Dir: dir}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		snap := readGroupMemorySnapshot(g)
		if len(snap.Files) != 15 {
			b.Fatalf("files=%d", len(snap.Files))
		}
	}
}

func BenchmarkFindTemplate(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := FindTemplate("pr-review"); !ok {
			b.Fatal("expected pr-review")
		}
		if _, ok := FindTemplate("nonexistent-template"); ok {
			b.Fatal("unexpected hit")
		}
	}
}

func BenchmarkBuildBotSystemPrompt(b *testing.B) {
	dir := setupBenchBotDir(b)
	snap, err := ReadMemorySnapshot("bot-bench", dir)
	if err != nil {
		b.Fatal(err)
	}
	bot := protocol.Bot{
		ID:             "bot-bench",
		Name:           "Chief",
		Handle:         "chief",
		PermissionMode: protocol.BotPermAuto,
		IsPrimary:      true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s := BuildBotSystemPrompt(bot, snap)
		if len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkBuildBotGroupPrompts(b *testing.B) {
	g := protocol.BotGroup{
		ID:          "grp-1",
		Name:        "Core Engineering",
		Description: "Coordinate architecture, reviews, and releases",
		Dir:         "/tmp/group",
		LeadBotID:   "bot-1",
		RoutingMode: protocol.BotGroupRoutingAuto,
		MaxAutoHops: 4,
	}
	members := make([]protocol.Bot, 6)
	for i := range members {
		members[i] = protocol.Bot{
			ID:      fmt.Sprintf("bot-%d", i+1),
			Name:    fmt.Sprintf("Specialist %d", i+1),
			Handle:  fmt.Sprintf("spec%d", i+1),
			Purpose: "Review PRs, debug flaky CI tests, and maintain release pipelines",
		}
	}
	files := make([]protocol.BotGroupFile, 10)
	for i := range files {
		files[i] = protocol.BotGroupFile{Name: fmt.Sprintf("plan-%d.md", i), SizeBytes: 2048}
	}
	recent := make([]protocol.BotGroupMessage, 20)
	for i := range recent {
		recent[i] = protocol.BotGroupMessage{
			ID:           fmt.Sprintf("gmsg-%d", i),
			SenderName:   members[i%len(members)].Name,
			SenderHandle: members[i%len(members)].Handle,
			Content:      "Checked the CI pipeline and isolated the regression in packages/daemon/workflows.",
		}
	}
	trigger := recent[len(recent)-1]
	sharedMem := strings.Repeat("- Agreed on release checklist item\n", 20)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s1 := BuildBotGroupSystemPrompt(g, members[0], members, sharedMem, files)
		s2 := BuildBotGroupTurnPrompt(g, members[0], recent, trigger, 1, 4, true)
		if len(s1) == 0 || len(s2) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkRedactSecretLinesClean(b *testing.B) {
	text := strings.Repeat("## Section\n- Normal engineering notes about Go performance, SQLite indexing, and benchmark methodology.\n- No credentials or keys appear anywhere in this paragraph.\n\n", 80)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cleaned, n := RedactSecretLines(text)
		if n != 0 || len(cleaned) == 0 {
			b.Fatalf("n=%d len=%d", n, len(cleaned))
		}
	}
}

func BenchmarkRedactSecretLinesWithSecrets(b *testing.B) {
	var sb strings.Builder
	for i := range 60 {
		sb.WriteString("- Normal engineering note about builds, testing, and deployment.\n")
		if i == 15 {
			sb.WriteString("api_key = sk-ant-1234567890abcdef1234567890\n")
		}
		if i == 30 {
			sb.WriteString("-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAtestkeydata\n-----END RSA PRIVATE KEY-----\n")
		}
		if i == 45 {
			sb.WriteString("token: ghp_0123456789abcdef0123456789abcdef\n")
		}
	}
	text := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, n := RedactSecretLines(text)
		if n < 5 {
			b.Fatalf("redacted=%d", n)
		}
	}
}

func makeBenchStudioItems(n int) []protocol.BotItem {
	now := time.Now().UTC()
	items := make([]protocol.BotItem, n)
	rooms := []string{"product", "design", "engineering", "launch"}
	for i := range n {
		status := protocol.BotItemClosed
		phase := "review"
		if i%5 == 0 {
			status = protocol.BotItemInProgress
			phase = "working"
		} else if i%7 == 0 {
			status = protocol.BotItemNeedsYou
			phase = "review"
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("studio-%04d", i),
			Number:    i + 1,
			BotID:     fmt.Sprintf("bot-%d", i%4),
			Title:     fmt.Sprintf("Improve workflow scheduler latency and webhook throughput #%d", i),
			Summary:   strings.Repeat("Optimized cron reconciliation, cached AST evaluation, and validated SQLite queries. ", 12),
			Status:    status,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
			Studio: &protocol.StudioMission{
				ProjectID: "proj-1",
				Room:      rooms[i%len(rooms)],
				Lead:      "Lead Bot",
				Phase:     phase,
				Cycle:     fmt.Sprintf("cycle-%d", i/4),
				Stage:     i % 4,
				ManagerID: "mgr-1",
				Minutes:   "Decision: ship incremental optimizations with benchmark coverage.",
				Charges: []protocol.StudioCharge{
					{At: now.Add(-time.Hour), Provider: "claude", USD: 0.12},
				},
			},
		}
	}
	return items
}

func BenchmarkProjectLessons_200Items(b *testing.B) {
	items := makeBenchStudioItems(200)
	m := &protocol.StudioMission{
		ProjectID: "proj-1",
		Criteria:  "Reduce scheduler latency and SQLite overhead under load",
	}
	brief := "Optimize cron reconciliation and workflow expression caching for high throughput"

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		notes := projectLessons(items, m, brief)
		if len(notes) == 0 {
			b.Fatal("expected notes")
		}
	}
}

func BenchmarkStudioFindingsAndReport_200Items(b *testing.B) {
	items := makeBenchStudioItems(200)
	now := time.Now().UTC()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var op protocol.StudioOperations
		studioFindings(&op, items)
		rep := studioReport(now, "live", items)
		if len(op.Minutes) == 0 || len(rep.Jobs) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPickBestFitMember(b *testing.B) {
	active := make([]protocol.Bot, 10)
	for i := range active {
		active[i] = protocol.Bot{
			ID:      fmt.Sprintf("bot-%d", i),
			Name:    fmt.Sprintf("Engineer %d", i),
			Handle:  fmt.Sprintf("eng%d", i),
			Purpose: "Review pull requests, diagnose CI failures, optimize database queries, and track release blockers",
		}
	}
	active[7].Purpose = "Security auditing, vulnerability scanning, dependency CVEs, and credential hygiene"
	content := "Can someone run a security audit on our latest dependency CVEs before release?"

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, ok := pickBestFitMember(content, active)
		if !ok || got.ID != "bot-7" {
			b.Fatalf("got=%s ok=%v", got.ID, ok)
		}
	}
}

func BenchmarkRunLookAroundDedup(b *testing.B) {
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	svc := NewService(Deps{HomeDir: b.TempDir(), Store: st})
	bot, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Scout", Handle: "scout"})
	if err != nil {
		b.Fatal(err)
	}
	for i := range 50 {
		it, err := svc.UpsertItem(protocol.BotItem{
			BotID:  bot.ID,
			Title:  fmt.Sprintf("Planned task %02d", i),
			Status: protocol.BotItemPlanned,
		})
		if err != nil {
			b.Fatal(err)
		}
		_, _, err = svc.AddSuggestion(protocol.BotSuggestion{
			BotID:  bot.ID,
			ItemID: it.ID,
			Title:  fmt.Sprintf("Start planned item #%d: %s", it.Number, it.Title),
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	now := time.Now().UTC()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := svc.runLookAround(context.Background(), bot.ID, now)
		if err != nil || res.NewSuggestions != 0 {
			b.Fatalf("res=%+v err=%v", res, err)
		}
	}
}

func BenchmarkComputeLineDiffSummary(b *testing.B) {
	before := strings.Repeat("- Owner prefers concise bullets and verifiable diffs.\n", 80) +
		"- Old rule line 1\n- Old rule line 2\n"
	after := strings.Repeat("- Owner prefers concise bullets and verifiable diffs.\n", 80) +
		"- New rule line 1\n- New rule line 2\n- New rule line 3\n"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		diff := computeLineDiffSummary(before, after)
		if len(diff) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkSanitizeSlug(b *testing.B) {
	inputs := []string{"pr-review-checklist", "Flaky Checks.md", "  Release_Notes 2026! ", "topic-01"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, in := range inputs {
			s, err := SanitizeSlug(in)
			if err != nil || s == "" {
				b.Fatalf("in=%q err=%v", in, err)
			}
		}
	}
}

func BenchmarkBuildPrimaryBotLiveRoster(b *testing.B) {
	bots := make([]protocol.Bot, 12)
	for i := range bots {
		bots[i] = protocol.Bot{
			ID:      fmt.Sprintf("bot-%02d", i),
			Name:    fmt.Sprintf("Specialist %d", i),
			Handle:  fmt.Sprintf("spec%d", i),
			Purpose: "Review PRs, triage CI failures, and draft specs",
			Paused:  i%5 == 0,
		}
	}
	groups := make([]protocol.BotGroup, 6)
	for i := range groups {
		groups[i] = protocol.BotGroup{
			ID:           fmt.Sprintf("grp-%02d", i),
			Name:         fmt.Sprintf("Squad %d", i),
			RoutingMode:  protocol.BotGroupRoutingAuto,
			MemberBotIDs: []string{"bot-00", "bot-01", "bot-02"},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := BuildPrimaryBotLiveRoster(bots[0], bots, groups)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func TestReadMemorySnapshotUnixStatInvalidation(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureBotFiles(dir, "# Soul v1\n", "# Mem v1\n"); err != nil {
		t.Fatal(err)
	}
	// Create an empty skill directory with no SKILL.md yet.
	emptySkillDir := filepath.Join(dir, "skills", "pending-skill")
	if err := os.MkdirAll(emptySkillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	snap1, err := ReadMemorySnapshot("b1", dir)
	if err != nil || snap1.Soul != "# Soul v1\n" || len(snap1.Skills) != 0 {
		t.Fatalf("initial snap=%+v err=%v", snap1, err)
	}
	// External edit to SOUL.md (bypassing WriteSoul) must invalidate immediately.
	if err := os.WriteFile(filepath.Join(dir, soulFileName), []byte("# Soul v2 updated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap2, err := ReadMemorySnapshot("b1", dir)
	if err != nil || snap2.Soul != "# Soul v2 updated\n" {
		t.Fatalf("after soul edit: %q err=%v", snap2.Soul, err)
	}
	// Creating SKILL.md inside previously empty skill subdir must invalidate immediately.
	if err := os.WriteFile(filepath.Join(emptySkillDir, "SKILL.md"), []byte("# New Skill\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap3, err := ReadMemorySnapshot("b1", dir)
	if err != nil || len(snap3.Skills) != 1 || snap3.Skills[0].Slug != "pending-skill" {
		t.Fatalf("after skill create: %+v err=%v", snap3.Skills, err)
	}
	// Deleting SKILL.md must invalidate immediately.
	if err := os.Remove(filepath.Join(emptySkillDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	snap4, err := ReadMemorySnapshot("b1", dir)
	if err != nil || len(snap4.Skills) != 0 {
		t.Fatalf("after skill remove: %+v err=%v", snap4.Skills, err)
	}
}

func TestRedactSecretLinesFastPathParity(t *testing.T) {
	clean := "Note: step 1 = build\n- Normal engineering text with dashes-and_underscores and keywords like kayak.\n"
	got, n := RedactSecretLines(clean)
	if n != 0 || got != strings.TrimSpace(clean) {
		t.Fatalf("clean text unexpectedly modified: n=%d got=%q", n, got)
	}
	secrets := []string{
		"sk-ant-1234567890abcdef1234567890",
		"SK-1234567890abcdef1234567890",
		"xoxb-123456789012-abcdef",
		"ghp_0123456789abcdef0123456789",
		"gho_0123456789abcdef0123456789",
		"github_pat_0123456789abcdef0123456789",
		"lin_api_0123456789abcdef0123456789",
		"AKIAIOSFODNN7EXAMPLE",
		"akiaiosfodnn7example",
		"api_key = supersecretvalue123",
		"access-token: supersecretvalue123",
		"client_secret: supersecretvalue123",
		"password = mylongpassword123",
		"Bearer : eyJhbGciOiJIUzI1NiJ9",
		"-----BEGIN EC PRIVATE KEY-----\nabc\n-----END EC PRIVATE KEY-----",
	}
	for _, s := range secrets {
		_, redacted := RedactSecretLines("ok line\n" + s + "\nok line 2")
		if redacted == 0 {
			t.Fatalf("secret was not redacted: %q", s)
		}
	}
}

func TestSanitizeSlugAndLineDiffParity(t *testing.T) {
	refSlug := func(raw string) (string, bool) {
		s := strings.ToLower(strings.TrimSpace(raw))
		s = strings.TrimSuffix(s, ".md")
		s = strings.ReplaceAll(s, " ", "-")
		var b strings.Builder
		for _, r := range s {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				b.WriteRune(r)
			}
		}
		out := strings.Trim(b.String(), "-_")
		if len(out) == 0 || len(out) > 64 {
			return "", false
		}
		if !((out[0] >= 'a' && out[0] <= 'z') || (out[0] >= '0' && out[0] <= '9')) {
			return "", false
		}
		return out, true
	}
	for _, raw := range []string{
		"pr-review-checklist",
		"Flaky Checks.MD",
		"  --Release_Notes 2026!--  ",
		"café-note.md",
		"Kelvin.md",
		"___",
		"",
		strings.Repeat("a", 64),
		strings.Repeat("a", 65),
		strings.Repeat("a", 64) + "---",
		"../etc/passwd",
	} {
		want, wantOK := refSlug(raw)
		got, err := SanitizeSlug(raw)
		if (err == nil) != wantOK || (wantOK && got != want) {
			t.Fatalf("SanitizeSlug(%q) = (%q, %v), want (%q, %v)", raw, got, err, want, wantOK)
		}
	}

	diffCases := [][2]string{
		{"a\nb\n", "a\nb\n"},
		{"a\r\nb\r\n", "a\nb\n"},
		{"a\nb\na\n", "a\n"},
		{"a\na\nb\na\n", "a\nc\n"},
		{"", "x\ny\n"},
		{"x\ny\n", ""},
	}
	for _, tc := range diffCases {
		got := computeLineDiffSummary(tc[0], tc[1])
		// Verify exact match against reference implementation.
		split := func(s string) []string {
			raw := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
			var out []string
			for _, l := range raw {
				if t := strings.TrimSpace(l); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
		oldL, newL := split(tc[0]), split(tc[1])
		oldSet, newSet := map[string]int{}, map[string]int{}
		for _, l := range oldL {
			oldSet[l]++
		}
		for _, l := range newL {
			newSet[l]++
		}
		var added, removed []string
		for _, l := range newL {
			if oldSet[l] > 0 {
				oldSet[l]--
			} else {
				added = append(added, "+ "+l)
			}
		}
		for _, l := range oldL {
			if newSet[l] > 0 {
				newSet[l]--
			} else {
				removed = append(removed, "- "+l)
			}
		}
		want := "No changes."
		if len(added) > 0 || len(removed) > 0 {
			var b strings.Builder
			fmt.Fprintf(&b, "+%d / -%d lines\n", len(added), len(removed))
			for _, l := range removed {
				b.WriteString(l + "\n")
			}
			for _, l := range added {
				b.WriteString(l + "\n")
			}
			want = strings.TrimSpace(b.String())
		}
		if got != want {
			t.Fatalf("computeLineDiffSummary(%q, %q):\ngot:\n%s\nwant:\n%s", tc[0], tc[1], got, want)
		}
	}
}
