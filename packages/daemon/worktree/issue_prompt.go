//go:build !js

package worktree

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Starting a workspace from an issue briefs its first session with a per-repository prompt, ported from Orca's issueCommand (src/main/workspace-hooks/issue-command-file.ts): worktree.issuePrompt in kaji.yaml or paseo.json is the shared default, and an untracked, git-ignored .kaji/issue-prompt file is a personal override.

// DefaultIssuePrompt is the issue prompt of a repository that sets none.
const DefaultIssuePrompt = "Resolve {{provider}} issue {{ref}}: {{title}}\n\n{{body}}"

// IssuePromptLocalFile is the personal override, relative to the checkout root.
const IssuePromptLocalFile = ".kaji/issue-prompt"

// maxIssuePromptBytes caps the local override read.
const maxIssuePromptBytes = 64 * 1024

// Sources of a resolved issue prompt template.
const (
	IssuePromptSourceLocal   = "local"
	IssuePromptSourceShared  = "shared"
	IssuePromptSourceDefault = "default"
)

// LoadIssuePrompt resolves the issue prompt template of the checkout at dir and reports its source: the local override, then worktree.issuePrompt, then DefaultIssuePrompt. private reports whether a checkout-relative path is a git-ignored file no commit tracks; the override is only honored then, so a file shipped by the repository cannot pose as the user's own. A config that fails to parse is returned as an error together with the default template.
func LoadIssuePrompt(dir string, private func(rel string) bool) (string, string, error) {
	if tmpl, ok := readLocalIssuePrompt(dir, private); ok {
		return tmpl, IssuePromptSourceLocal, nil
	}
	cfg, err := Load(dir)
	if err != nil {
		return DefaultIssuePrompt, IssuePromptSourceDefault, err
	}
	if cfg.IssuePrompt != "" {
		return cfg.IssuePrompt, IssuePromptSourceShared, nil
	}
	return DefaultIssuePrompt, IssuePromptSourceDefault, nil
}

// readLocalIssuePrompt reads .kaji/issue-prompt when neither it nor .kaji is a symlink, it is a regular file within maxIssuePromptBytes, private accepts it, and it is not blank.
func readLocalIssuePrompt(dir string, private func(rel string) bool) (string, bool) {
	if dir == "" || private == nil {
		return "", false
	}
	kajiDir := filepath.Join(dir, filepath.Dir(IssuePromptLocalFile))
	if info, err := os.Lstat(kajiDir); err != nil || !info.IsDir() {
		return "", false
	}
	file := filepath.Join(dir, filepath.FromSlash(IssuePromptLocalFile))
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxIssuePromptBytes {
		return "", false
	}
	if !private(IssuePromptLocalFile) {
		return "", false
	}
	f, err := os.Open(file)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxIssuePromptBytes))
	if err != nil {
		return "", false
	}
	tmpl := strings.TrimSpace(string(b))
	return tmpl, tmpl != ""
}

// IssueRef is how an issue is referred to: its tracker identifier (ENG-42) or #number.
func IssueRef(issue protocol.ForgeIssue) string {
	if issue.Identifier != "" {
		return issue.Identifier
	}
	return fmt.Sprintf("#%d", issue.Number)
}

// RenderIssuePrompt fills the {{provider}} {{ref}} {{title}} {{body}} {{url}} placeholders of tmpl in one pass, so placeholder text inside the issue is left as written.
func RenderIssuePrompt(tmpl string, issue protocol.ForgeIssue) string {
	r := strings.NewReplacer(
		"{{provider}}", issue.Provider,
		"{{ref}}", IssueRef(issue),
		"{{title}}", issue.Title,
		"{{body}}", strings.TrimSpace(issue.Body),
		"{{url}}", issue.URL,
	)
	return strings.TrimSpace(r.Replace(tmpl))
}

// IssueBranchName names the worktree branch of a workspace started from an issue: issue-<number>, or linear-<identifier> for Linear.
func IssueBranchName(issue protocol.ForgeIssue) string {
	ref := strings.TrimPrefix(IssueRef(issue), "#")
	if issue.Provider == "linear" {
		return "linear-" + strings.ToLower(strings.ReplaceAll(ref, " ", "-"))
	}
	return "issue-" + ref
}

// IssueWorkspaceTitle titles a workspace started from an issue with its reference and title.
func IssueWorkspaceTitle(issue protocol.ForgeIssue) string {
	return IssueRef(issue) + " " + issue.Title
}
