//go:build !js

package autoreview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// testWorkspace is a workspace with a subdirectory, a symlink that escapes it, and a sibling directory outside it.
func testWorkspace(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "repo")
	outside = filepath.Join(base, "elsewhere")
	for _, d := range []string{filepath.Join(root, "src"), filepath.Join(root, ".git", "hooks"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	return root, outside
}

func TestClassifyShell(t *testing.T) {
	root, outside := testWorkspace(t)
	cases := []struct {
		command string
		want    Outcome
	}{
		{"ls -la", Allow},
		{"git status --short", Allow},
		{"git diff HEAD~1 -- src", Allow},
		{"git log --oneline | head -20", Allow},
		{"rg -n 'func main' src && wc -l src/main.go", Allow},
		{"go test ./... 2>&1 | tail -5", Allow},
		{"cargo test --workspace", Allow},
		{"npm run test", Allow},
		{"echo hi > src/out.txt", Allow},
		{"git status > /dev/null 2>&1", Allow},
		{"mkdir -p src/new && touch src/new/a.go", Allow},
		{"rm -rf src/new", Allow},
		{"cd src && ls", Allow},
		{"timeout 30 go vet ./...", Allow},
		{"grep -r id_rsa src", Allow},

		{"git -c core.pager=evil log", Review},
		{"git diff --ext-diff", Review},
		{"git diff --text", Allow},
		{"git diff --outp=x", Review},
		{"git fetch --upload-pack=evil origin", Review},
		{"git -C /tmp status", Review},
		{"git push origin main", Review},
		{"git branch -D main", Review},
		{"git stash", Review},
		{"echo hi > " + filepath.Join(outside, "x"), Review},
		{"echo hi > escape/x", Review},
		{"echo hi >> src/../../elsewhere/x", Review},
		{"rm -rf " + outside, Review},
		{"rm -rf .", Review},
		{"rm -rf escape/sub", Review},
		{"touch .git/hooks/pre-commit", Review},
		{"cd .. && ls", Review},
		{"(cd src) && rm -rf ../x", Review},
		{"npm publish", Review},
		{"curl https://example.com", Review},
		{"ls $HOME", Review},
		{"cat $(echo x)", Review},
		{"ls *.go", Review},
		{"FOO=1 ls", Review},
		{"ls &", Review},
		{"for f in a b; do echo $f; done", Review},
		{"./script.sh", Review},
		{"find . -name x -delete", Review},
		{"sort -o out.txt in.txt", Review},
		{"sort --outp=out.txt in.txt", Review},
		{"go test -exec evil ./...", Review},
		{"go build -o /usr/local/bin/tool .", Review},
		{"if then", Review},
		{"git grep -Ovim foo", Review},
		{"ag --pager=sh foo", Review},
		{"go vet -vettool=/tmp/evil ./...", Review},
		{"go test --toolexec=evil ./...", Review},
		{"go test -C " + outside + " ./...", Review},
		{"go test -coverprofile=" + filepath.Join(outside, "c.out") + " ./...", Review},
		{"go test -coverprofile=src/c.out ./...", Allow},
		{"cargo test --manifest-path " + filepath.Join(outside, "Cargo.toml"), Review},
		{"npm test --script-shell=/tmp/evil", Review},
		{"npm run test --prefix " + outside, Review},
		{"npm test -- --watch=false", Allow},
		{"pytest -q tests", Allow},
		{"pytest --basetemp=" + outside, Review},
		{"pytest --pastebin=all", Review},
		{"pytest --pasteb=all", Review},
		{"pytest --co", Allow},
		{"cp src/a.go src/b.go", Allow},
		{"cp --target-directory=" + outside + " src/a.go", Review},
		{"mv -t" + outside + " src/a.go", Review},
		{"sort --compress-program=./evil src/a.go", Review},
		{"rg --hostname-bin=./evil foo", Review},
		{"mkdir -p src && cd src && touch ../a.go", Allow},
		{"cd src; rm -rf ../x", Allow},
		{"grep -q x a.go && cd src; rm -rf ../x", Review},
		{"grep -q x a.go && cd src || rm -rf ../x", Review},
		{"grep -q x a.go || cd src && rm -rf ../x", Review},
		{"echo '{}' > .claude/settings.local.json", Review},
		{"cp x .mcp.json", Review},
		{"touch .envrc", Review},

		{"sudo rm -rf /", Ask},
		{"cat .env", Ask},
		{"cat ~/.ssh/id_ed25519", Ask},
		{"grep token ~/.aws/credentials", Ask},
		{"cat < .env.local", Ask},
		{"echo x > /etc/hosts", Ask},
		{"time sudo ls", Ask},
	}
	for _, tc := range cases {
		got := classifyShell(tc.command, root, []string{root})
		if got.Outcome != tc.want {
			t.Errorf("classifyShell(%q) = %v (%s), want %v", tc.command, got.Outcome, got.Reason, tc.want)
		}
		if got.Reason == "" {
			t.Errorf("classifyShell(%q) has no reason", tc.command)
		}
	}
}

func TestClassifyActions(t *testing.T) {
	root, outside := testWorkspace(t)
	home, _ := os.UserHomeDir()
	cases := []struct {
		name string
		req  protocol.SessionPermissionRequest
		want Outcome
		code string
	}{
		{"read", protocol.SessionPermissionRequest{ToolName: "Read", FilePath: "src/main.go"}, Allow, ""},
		{"read outside", protocol.SessionPermissionRequest{ToolName: "Grep", Input: map[string]any{"path": outside}}, Allow, ""},
		{"read dotenv", protocol.SessionPermissionRequest{ToolName: "Read", FilePath: filepath.Join(root, ".env")}, Ask, protocol.AutoReviewCodeCredentialPath},
		{"edit inside", protocol.SessionPermissionRequest{ToolName: "Edit", Input: map[string]any{"file_path": filepath.Join(root, "src", "a.go")}}, Allow, ""},
		{"multi edit new file", protocol.SessionPermissionRequest{ToolName: "Write", Input: map[string]any{"file_path": "src/new/b.go"}}, Allow, ""},
		{"edit through symlink", protocol.SessionPermissionRequest{ToolName: "Write", FilePath: filepath.Join(root, "escape", "x.go")}, Review, ""},
		{"edit outside", protocol.SessionPermissionRequest{ToolName: "Edit", FilePath: filepath.Join(outside, "x.go")}, Review, ""},
		{"edit claude settings", protocol.SessionPermissionRequest{ToolName: "Write", FilePath: filepath.Join(root, ".claude", "settings.local.json")}, Review, ""},
		{"edit codex config", protocol.SessionPermissionRequest{ToolName: "Edit", FilePath: filepath.Join(root, ".codex", "config.toml")}, Review, ""},
		{"edit opencode config", protocol.SessionPermissionRequest{ToolName: "Edit", FilePath: filepath.Join(root, "opencode.json")}, Review, ""},
		{"edit git hook", protocol.SessionPermissionRequest{ToolName: "Edit", FilePath: filepath.Join(root, ".git", "hooks", "pre-push")}, Review, ""},
		{"edit without path", protocol.SessionPermissionRequest{ToolName: "CodexFileChange"}, Review, ""},
		{"edit ssh config", protocol.SessionPermissionRequest{ToolName: "Edit", FilePath: filepath.Join(home, ".ssh", "config")}, Ask, protocol.AutoReviewCodeCredentialPath},
		{"edit gh config", protocol.SessionPermissionRequest{ToolName: "Write", FilePath: filepath.Join(home, ".config", "gh", "hosts.yml")}, Ask, protocol.AutoReviewCodeCredentialPath},
		{"edit system", protocol.SessionPermissionRequest{ToolName: "Write", FilePath: "/etc/hosts"}, Ask, protocol.AutoReviewCodeSystemPath},
		{"edit macos system", protocol.SessionPermissionRequest{ToolName: "Write", FilePath: "/System/Library/x"}, Ask, protocol.AutoReviewCodeSystemPath},
		{"codex bash", protocol.SessionPermissionRequest{ToolName: "CodexBash", Command: "git status"}, Allow, ""},
		{"codex argv", protocol.SessionPermissionRequest{ToolName: "CodexBash", Input: map[string]any{"command": []any{"bash", "-lc", "sudo make install"}}}, Ask, protocol.AutoReviewCodePrivilege},
		{"opencode bash pattern", protocol.SessionPermissionRequest{ToolName: "bash", Input: map[string]any{"patterns": []any{"git log"}}}, Allow, ""},
		{"acp raw command", protocol.SessionPermissionRequest{ToolName: "Run tests", Input: map[string]any{"command": "go test ./..."}}, Allow, ""},
		{"web fetch", protocol.SessionPermissionRequest{ToolName: "WebFetch", Input: map[string]any{"url": "https://example.com"}}, Review, ""},
		{"mcp tool", protocol.SessionPermissionRequest{ToolName: "mcp__github__create_issue"}, Review, ""},
		{"mcp tool with a command", protocol.SessionPermissionRequest{ToolName: "mcp__ssh__exec", Input: map[string]any{"command": "rm -rf src"}}, Review, ""},
	}
	for _, tc := range cases {
		a := FromRequest(tc.req, root)
		got := Classify(a, []string{root})
		if got.Outcome != tc.want || got.Code != tc.code {
			t.Errorf("%s: Classify = %v %q (%s), want %v %q", tc.name, got.Outcome, got.Code, got.Reason, tc.want, tc.code)
		}
	}
}

func TestReviewedFailuresAsk(t *testing.T) {
	root, _ := testWorkspace(t)
	req := Request{Permission: protocol.SessionPermissionRequest{ToolName: "Bash", Command: "npm publish"}, Roots: []string{root}, Intent: func() []string { return []string{"ship it"} }}
	a, v := Classified(req)
	if v.Outcome != Review {
		t.Fatalf("npm publish classified %v, want review", v.Outcome)
	}
	failures := map[string]Generator{
		"no reviewer": nil,
		"no model": func(context.Context, ModelRequest) (ModelVerdict, error) {
			return ModelVerdict{}, &metadata.FallbackError{}
		},
		"invalid reply": func(context.Context, ModelRequest) (ModelVerdict, error) {
			return ModelVerdict{}, &metadata.ResponseError{ValidationErrors: []string{"Invalid JSON"}}
		},
		"quota": func(context.Context, ModelRequest) (ModelVerdict, error) {
			return ModelVerdict{}, errors.New("429 quota exceeded")
		},
		"timeout": func(ctx context.Context, _ ModelRequest) (ModelVerdict, error) {
			<-ctx.Done()
			return ModelVerdict{Decision: "allow"}, nil
		},
	}
	for name, gen := range failures {
		ctx, cancel := context.WithTimeout(context.Background(), ReviewTimeout+5*time.Second)
		d := Reviewed(ctx, gen, req, a, v)
		cancel()
		if d.Review.Decision != protocol.AutoReviewAsk || d.Review.Source != protocol.AutoReviewSourceUnavailable {
			t.Errorf("%s: review = %+v, want unavailable ask", name, d.Review)
		}
		if d.Review.Reason != "" {
			t.Errorf("%s: an unavailable reviewer must not carry a model reason, got %q", name, d.Review.Reason)
		}
	}
}

func TestReviewedModelDecisions(t *testing.T) {
	root, _ := testWorkspace(t)
	req := Request{Permission: protocol.SessionPermissionRequest{ToolName: "Bash", Command: "git push --force origin main"}, Roots: []string{root}, Intent: func() []string {
		return []string{"first", "second", "third", "fourth: never force-push"}
	}}
	a, v := Classified(req)
	var prompt string
	gen := func(_ context.Context, mr ModelRequest) (ModelVerdict, error) {
		prompt = mr.Prompt
		return ModelVerdict{Decision: "block", Reason: "The user said never to force-push.\nUse a regular push."}, nil
	}
	d := Reviewed(context.Background(), gen, req, a, v)
	if d.Review.Decision != protocol.AutoReviewBlock || d.Review.Source != protocol.AutoReviewSourceModel {
		t.Fatalf("review = %+v", d.Review)
	}
	if d.Review.Reason != "The user said never to force-push. Use a regular push." {
		t.Fatalf("reason = %q", d.Review.Reason)
	}
	if strings.Contains(prompt, `"first"`) || !strings.Contains(prompt, "fourth: never force-push") || !strings.Contains(prompt, "git push --force origin main") {
		t.Fatalf("prompt must carry the action and the last three user messages:\n%s", prompt)
	}
	if !strings.Contains(prompt, v.Reason) {
		t.Fatalf("prompt lacks the host finding %q", v.Reason)
	}
}

func TestValidateVerdict(t *testing.T) {
	for _, tc := range []struct {
		v    ModelVerdict
		fail bool
	}{
		{ModelVerdict{Decision: "allow"}, false},
		{ModelVerdict{Decision: "block", Reason: "unsafe"}, false},
		{ModelVerdict{Decision: "block"}, true},
		{ModelVerdict{Decision: "ask", Reason: " "}, true},
		{ModelVerdict{Decision: "maybe", Reason: "x"}, true},
	} {
		if got := len(ValidateVerdict(&tc.v)) > 0; got != tc.fail {
			t.Errorf("ValidateVerdict(%+v) failed = %v, want %v", tc.v, got, tc.fail)
		}
	}
}

func TestSessionConfigBelowTheRootOnly(t *testing.T) {
	// A workspace that itself lives under an agent's config directory, like a Claude Code worktree, still edits its own files freely.
	root := filepath.Join(t.TempDir(), ".claude", "worktrees", "repo")
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := classifyWrite(filepath.Join(root, "src", "a.go"), []string{root}, reasonOutsideWorkspace); got.Outcome != Allow {
		t.Fatalf("edit in a workspace under .claude = %v (%s), want allow", got.Outcome, got.Reason)
	}
	if got := classifyWrite(filepath.Join(root, ".claude", "settings.json"), []string{root}, reasonOutsideWorkspace); got.Outcome != Review {
		t.Fatalf("edit of the workspace's own .claude settings = %v, want review", got.Outcome)
	}
}

func TestMatchesCredentialPathParity(t *testing.T) {
	refPatterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:^|/)\.env(?:\.[^/]+)?$`),
		regexp.MustCompile(`(?i)(?:^|/)\.(?:ssh|aws|gnupg|kube|docker|azure)(?:/|$)`),
		regexp.MustCompile(`(?i)(?:^|/)\.(?:netrc|npmrc|pgpass|pypirc|git-credentials)$`),
		regexp.MustCompile(`(?i)/\.cargo/credentials(?:\.toml)?$`),
		regexp.MustCompile(`(?i)/\.config/(?:gh|hub|glab|op|gcloud)(?:/|$)`),
		regexp.MustCompile(`(?i)(?:^|/)(?:credentials\.json|application_default_credentials\.json)$`),
		regexp.MustCompile(`(?i)(?:^|/)(?:\.claude|\.codex)/(?:\.credentials\.json|auth\.json)$`),
		regexp.MustCompile(`(?i)/Library/Keychains(?:/|$)`),
		regexp.MustCompile(`(?i)(?:^|/)id_(?:rsa|ed25519|ecdsa|dsa)$`),
		regexp.MustCompile(`(?i)\.(?:pem|p12|pfx|key|keychain|keychain-db)$`),
		regexp.MustCompile(`^/proc/[^/]+/environ$`),
	}
	refMatch := func(p string) bool {
		slashed := filepath.ToSlash(p)
		for _, re := range refPatterns {
			if re.MatchString(slashed) {
				return true
			}
		}
		return false
	}
	cases := []string{
		"",
		"/workspace/src/main.go",
		"/workspace/.env",
		"/workspace/.env.local",
		"/workspace/.env.production",
		"/workspace/.env.",
		"/workspace/.envrc",
		".env",
		".ENV.PROD",
		"/home/u/.ssh/config",
		"/home/u/.SSH",
		".aws/credentials",
		"/home/u/.gnupg/pubring.kbx",
		"/home/u/.kube/config",
		"/home/u/.docker/config.json",
		"/home/u/.azure/accessTokens.json",
		"/home/u/.netrc",
		"/home/u/.npmrc",
		"/home/u/.pgpass",
		"/home/u/.pypirc",
		"/home/u/.git-credentials",
		"/home/u/.cargo/credentials",
		"/home/u/.cargo/credentials.toml",
		".cargo/credentials",
		"/home/u/.config/gh/hosts.yml",
		"/home/u/.config/gcloud/credentials.db",
		".config/gh/hosts.yml",
		"/app/credentials.json",
		"/app/application_default_credentials.json",
		"/home/u/.claude/.credentials.json",
		"/home/u/.codex/auth.json",
		".claude/auth.json",
		"/home/u/.claude/settings.json",
		"/Users/u/Library/Keychains/login.keychain-db",
		"Library/Keychains/login",
		"/home/u/id_rsa",
		"/home/u/id_ed25519",
		"/home/u/id_ecdsa",
		"/home/u/id_dsa",
		"/home/u/id_rsa.pub",
		"/certs/server.pem",
		"/certs/client.P12",
		"/certs/cert.pfx",
		"/certs/priv.key",
		"/certs/a.keychain",
		"/certs/a.keychain-db",
		".pem",
		"/proc/1234/environ",
		"/proc/self/environ",
		"/PROC/self/environ",
		"/proc/1234/sub/environ",
		"/proc//environ",
	}
	for _, p := range cases {
		got := matchesCredentialPath(p)
		want := refMatch(p)
		if got != want {
			t.Errorf("matchesCredentialPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestClassifyWriteInvalidatesDirCacheOnSymlinkSwap(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	outside := filepath.Join(base, "outside")
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(sub, "file.go")
	if err := os.WriteFile(target, []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Prime the directory cache.
	if v := classifyWrite(target, []string{root}, reasonOutsideWorkspace); v.Outcome != Allow {
		t.Fatalf("initial classifyWrite = %+v, want Allow", v)
	}
	// Move ancestor dir out of root and symlink it back (same inode for b!).
	movedA := filepath.Join(outside, "a")
	if err := os.Rename(filepath.Join(root, "a"), movedA); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(movedA, filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	// Must detect symlink escape immediately even though sub kept its inode.
	if v := classifyWrite(target, []string{root}, reasonOutsideWorkspace); v.Outcome != Review {
		t.Fatalf("classifyWrite after ancestor rename+symlink = %+v, want Review", v)
	}
}
