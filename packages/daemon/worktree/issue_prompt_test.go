//go:build !js

package worktree

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRenderIssuePrompt(t *testing.T) {
	issue := protocol.ForgeIssue{Provider: "github", Number: 12, Title: "Crash on {{body}}", Body: "  Steps: {{title}}\n", URL: "https://github.com/acme/shop/issues/12"}
	if got := RenderIssuePrompt(DefaultIssuePrompt, issue); got != "Resolve github issue #12: Crash on {{body}}\n\nSteps: {{title}}" {
		t.Fatalf("default prompt = %q (placeholders inside the issue stay as written)", got)
	}
	if got := RenderIssuePrompt("{{ref}} {{url}}", protocol.ForgeIssue{Provider: "linear", Identifier: "ENG-42"}); got != "ENG-42" {
		t.Fatalf("identifier ref = %q", got)
	}
	if IssueBranchName(issue) != "issue-12" || IssueBranchName(protocol.ForgeIssue{Provider: "linear", Identifier: "ENG 42"}) != "linear-eng-42" {
		t.Fatal("issue branch names changed")
	}
	if IssueWorkspaceTitle(issue) != "#12 Crash on {{body}}" {
		t.Fatalf("title = %q", IssueWorkspaceTitle(issue))
	}
}

func TestLoadIssuePromptPrecedence(t *testing.T) {
	dir := t.TempDir()
	private := true
	isPrivate := func(rel string) bool { return private && rel == IssuePromptLocalFile }

	if tmpl, src, err := LoadIssuePrompt(dir, isPrivate); err != nil || tmpl != DefaultIssuePrompt || src != IssuePromptSourceDefault {
		t.Fatalf("no config: %q %q %v", tmpl, src, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("worktree:\n  issuePrompt: \"Fix {{ref}}\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tmpl, src, _ := LoadIssuePrompt(dir, isPrivate); tmpl != "Fix {{ref}}" || src != IssuePromptSourceShared {
		t.Fatalf("shared: %q %q", tmpl, src)
	}
	if cfg, _ := Load(dir); cfg.Hash() != "" {
		t.Fatal("the issue prompt is not a repository command and needs no approval")
	}

	local := filepath.Join(dir, ".kaji", "issue-prompt")
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("Mine: {{title}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tmpl, src, _ := LoadIssuePrompt(dir, isPrivate); tmpl != "Mine: {{title}}" || src != IssuePromptSourceLocal {
		t.Fatalf("local: %q %q", tmpl, src)
	}
	private = false
	if _, src, _ := LoadIssuePrompt(dir, isPrivate); src != IssuePromptSourceShared {
		t.Fatalf("a file git tracks or does not ignore is not an override: %q", src)
	}

	// A linked override is never honored, even when git reports it private.
	private = true
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "issue-prompt"), []byte("Planted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "issue-prompt"), local); err != nil {
		t.Fatal(err)
	}
	if _, src, _ := LoadIssuePrompt(dir, isPrivate); src != IssuePromptSourceShared {
		t.Fatalf("symlinked override: %q", src)
	}

	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("worktree: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tmpl, _, err := LoadIssuePrompt(dir, isPrivate); err == nil || tmpl != DefaultIssuePrompt {
		t.Fatalf("a broken config reports its error with the default: %q %v", tmpl, err)
	}
}
