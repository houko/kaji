package protocol

import "testing"

func TestExtractForgeRefs(t *testing.T) {
	gitlab := &ForgeInfo{ID: "gitlab", Host: "gitlab.com", RepoPath: "acme/rocket"}
	text := "Fix https://gitlab.com/acme/rocket/-/merge_requests/12/diffs, see https://gitlab.com/acme/rocket/-/issues/4. Not https://gitlab.com/other/repo/-/issues/9 or #5; again https://gitlab.com/acme/rocket/-/issues/4"
	refs := ExtractForgeRefs(text, gitlab)
	if len(refs) != 2 || refs[0] != (ForgeRef{Kind: ForgeItemChangeRequest, Number: 12}) || refs[1] != (ForgeRef{Kind: ForgeItemIssue, Number: 4}) {
		t.Fatalf("gitlab refs = %+v", refs)
	}
	github := &ForgeInfo{ID: "github", Host: "github.com", RepoPath: "acme/rocket"}
	refs = ExtractForgeRefs("(https://github.com/Acme/Rocket/pull/7) https://www.example.com/acme/rocket/pull/8", github)
	if len(refs) != 1 || refs[0].Number != 7 || refs[0].Kind != ForgeItemChangeRequest {
		t.Fatalf("github refs = %+v", refs)
	}
	if refs := ExtractForgeRefs("https://codeberg.org/acme/rocket/pulls/3", nil); refs != nil {
		t.Fatalf("nil forge refs = %+v", refs)
	}
}

func TestForgeDefinitionsAndLabels(t *testing.T) {
	if ForgeForCloudHost("SSH.GitHub.com.") != "github" || ForgeForCloudHost("git.example") != "" {
		t.Fatal("cloud host matching")
	}
	if ForgeWebHost("github", "ssh.github.com") != "github.com" || ForgeWebHost("gitea", "git.example") != "git.example" {
		t.Fatal("web host mapping")
	}
	if got := ForgeItemLabel("gitlab", ForgeItemChangeRequest, 3); got != "GitLab MR !3" {
		t.Fatalf("label = %q", got)
	}
	if got := ForgeItemLabel("acme", ForgeItemIssue, 3); got != "acme Issue #3" {
		t.Fatalf("neutral label = %q", got)
	}
	info := ForgeInfo{ID: "codeberg", Host: "codeberg.org", RepoPath: "acme/rocket"}
	if info.ChangeRequestURL(5) != "https://codeberg.org/acme/rocket/pulls/5" || info.IssueURL(6) != "https://codeberg.org/acme/rocket/issues/6" {
		t.Fatal("item URLs")
	}
	att := ForgeItem{Kind: ForgeItemChangeRequest, Forge: "github", Number: 2, Title: "T", URL: "u", BaseBranch: "main", HeadBranch: "f"}.Attachment()
	if att.Type != AttachmentForgeChangeRequest || !IsForgeAttachment(att) {
		t.Fatalf("attachment = %+v", att)
	}
	if got := RenderForgeAttachment(att); got != "GitHub PR #2: T\nu\nBase: main\nHead: f" {
		t.Fatalf("render = %q", got)
	}
}
