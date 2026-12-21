//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBuildProjectSuggestionsGroupsByRoot(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	since := now.Add(-projectSuggestionWindow)
	repo := filepath.FromSlash("/work/repo")
	roots := map[string]string{
		filepath.FromSlash("/work/repo"):          repo,
		filepath.FromSlash("/work/repo/sub"):      repo,
		filepath.FromSlash("/work/repo-wt/feat"):  repo,
		filepath.FromSlash("/work/other"):         filepath.FromSlash("/work/other"),
		filepath.FromSlash("/home/me"):            filepath.FromSlash("/home/me"),
		filepath.FromSlash("/work/added-project"): filepath.FromSlash("/work/added-project"),
	}
	resolveCalls := map[string]int{}
	resolve := func(cwd string) (string, bool) {
		resolveCalls[cwd]++
		r, ok := roots[cwd]
		return r, ok
	}
	s := func(provider, cwd string, at time.Time) protocol.ProviderSessionSummary {
		return protocol.ProviderSessionSummary{Provider: provider, Cwd: filepath.FromSlash(cwd), UpdatedAt: at}
	}
	sessions := []protocol.ProviderSessionSummary{
		s("claude", "/work/repo", now.Add(-time.Hour)),
		s("codex", "/work/repo/sub", now.Add(-2*time.Hour)),
		s("claude", "/work/repo-wt/feat", now.Add(-3*time.Hour)),
		s("claude", "/work/repo", now.Add(-4*time.Hour)),
		s("codex", "/work/other", now.Add(-30*time.Minute)),
		s("claude", "/work/other", now.Add(-40*24*time.Hour)), // outside the window
		s("claude", "/work/gone", now.Add(-time.Hour)),        // folder no longer exists
		s("claude", "/work/gone", now.Add(-time.Hour)),
		s("claude", "/home/me", now.Add(-time.Hour)),
		s("claude", "/work/added-project", now.Add(-time.Hour)),
		s("claude", "", now),
	}
	excluded := map[string]bool{filepath.FromSlash("/home/me"): true, filepath.FromSlash("/work/added-project"): true}

	got := buildProjectSuggestions(sessions, since, 0, excluded, resolve)
	if len(got) != 2 {
		t.Fatalf("want 2 suggestions, got %+v", got)
	}
	if got[0].RootPath != filepath.FromSlash("/work/other") || got[0].SessionCount != 1 {
		t.Fatalf("most recent first: %+v", got[0])
	}
	r := got[1]
	if r.RootPath != repo || r.DisplayName != "repo" || r.SessionCount != 4 {
		t.Fatalf("repo group wrong: %+v", r)
	}
	if len(r.ProviderIDs) != 2 || r.ProviderIDs[0] != "claude" || r.ProviderIDs[1] != "codex" {
		t.Fatalf("providers not merged and sorted: %v", r.ProviderIDs)
	}
	if r.LastActivityAt != now.Add(-time.Hour).Format(time.RFC3339) {
		t.Fatalf("last activity = %s", r.LastActivityAt)
	}
	if resolveCalls[filepath.FromSlash("/work/gone")] != 1 || resolveCalls[filepath.FromSlash("/work/repo")] != 1 {
		t.Fatalf("each cwd must resolve once: %v", resolveCalls)
	}

	if limited := buildProjectSuggestions(sessions, since, 1, excluded, resolve); len(limited) != 1 {
		t.Fatalf("limit not applied: %d", len(limited))
	}
}

func TestSuggestionExclusionsResolveSymlinks(t *testing.T) {
	tmp := t.TempDir()
	realDir := filepath.Join(tmp, "real-repo")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tmp, "linked-repo")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	excluded := suggestionExclusions(filepath.Join(tmp, "home"), []string{link + string(filepath.Separator), ""})
	if !excluded[link] || !excluded[resolved] {
		t.Fatalf("a project added through a symlink must exclude the root git reports: %v", excluded)
	}
	if !excluded[filepath.Join(tmp, "home")] || !excluded[filepath.VolumeName(tmp)+string(filepath.Separator)] {
		t.Fatalf("home and filesystem root must be excluded: %v", excluded)
	}
	if excluded["."] {
		t.Fatal("an empty project path must not exclude the working directory")
	}
}

func TestParseSuggestionSince(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if got, err := parseSuggestionSince("", now); err != nil || !got.Equal(now.Add(-projectSuggestionWindow)) {
		t.Fatalf("default window: %v %v", got, err)
	}
	if _, err := parseSuggestionSince("yesterday", now); err == nil {
		t.Fatal("invalid timestamp accepted")
	}
}

func TestValidateDirectoryName(t *testing.T) {
	for _, bad := range []string{"", "  ", " lead", "trail ", ".", "..", "a/b", `a\b`, "nul\x00", "C:evil"} {
		if validateDirectoryName(bad) == "" {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, good := range []string{"app", "my project", "v1.2", ".config"} {
		if msg := validateDirectoryName(good); msg != "" {
			t.Errorf("%q rejected: %s", good, msg)
		}
	}
}

func TestWorkspaceShellRPCs(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	parent := t.TempDir()
	resp, err := cl.CreateProjectDirectory(ctx, parent, "fresh-app")
	if err != nil {
		t.Fatalf("create directory: %v", err)
	}
	want := filepath.Join(parent, "fresh-app")
	if resp.DirectoryPath != want || resp.Project == nil || resp.Project.Path != want || resp.Project.Name != "fresh-app" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("directory not created: %v", err)
	}

	resp, err = cl.CreateProjectDirectory(ctx, parent, "fresh-app")
	if err == nil || resp.ErrorCode != protocol.CreateDirExists {
		t.Fatalf("duplicate must fail with directory_exists: %+v %v", resp, err)
	}
	resp, err = cl.CreateProjectDirectory(ctx, parent, "../escape")
	if err == nil || resp.ErrorCode != protocol.CreateDirInvalidName {
		t.Fatalf("path separator must fail with invalid_name: %+v %v", resp, err)
	}
	resp, err = cl.CreateProjectDirectory(ctx, filepath.Join(parent, "missing"), "x")
	if err == nil || resp.ErrorCode != protocol.CreateDirParentNotFound {
		t.Fatalf("missing parent must fail: %+v %v", resp, err)
	}

	sugg, err := cl.ListProjectSuggestions(ctx, protocol.ProjectSuggestionsRequest{Limit: 5})
	if err != nil {
		t.Fatalf("suggestions: %v", err)
	}
	if sugg.Suggestions == nil || sugg.ProviderErrors == nil || len(sugg.Suggestions) > 5 {
		t.Fatalf("bad suggestions response: %+v", sugg)
	}
	for _, s := range sugg.Suggestions {
		if s.RootPath == want {
			t.Fatalf("an added project must not be suggested: %+v", s)
		}
	}
	if _, err := cl.ListProjectSuggestions(ctx, protocol.ProjectSuggestionsRequest{Since: "not-a-time"}); err == nil {
		t.Fatal("invalid since must fail")
	}

	dirs, err := cl.SuggestDirectories(ctx, "", parent+string(filepath.Separator), 10)
	if err != nil || len(dirs) == 0 {
		t.Fatalf("directory suggestions still answer: %v %v", dirs, err)
	}
}
