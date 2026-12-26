//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCommandRules(t *testing.T) {
	root, outside := testWorkspace(t)
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	const exact = "="
	for _, tc := range []struct{ command, want string }{
		{"go test ./...", "go test"},
		{"cd sub && go test ./... 2>&1 | tail -20", "go test"},
		{"go vet ./... && go test ./...", "go vet, go test"},
		{"timeout 60 go test ./...", "go test"},
		{"npm test -- --watch=false", "npm test"},
		{"npm run test:unit", "npm run test:unit"},
		{"pytest -q tests", "pytest"},
		{"git commit -m 'fix: a thing'", "git commit"},
		{"git add . && git commit -m x", "git add, git commit"},
		{"gh pr create --fill", "gh pr create"},
		{"make -j4 lint test", "make lint, make test"},
		{"npm ci", "npm ci"},
		{"pytest --co -q", "pytest"},
		{"git diff --text --stat", "git diff"},
		{"git switch -c topic", "git switch"},
		{"git fetch origin && git rebase origin/main", "git fetch, git rebase"},
		{"cat README.md | head", "cat, head"},

		{"go run ./cmd/x", exact},
		{"go -C ../other test", exact},
		{"go test -exec=./run ./...", exact},
		{"go test -o " + filepath.Join(outside, "bin") + " ./...", exact},
		{"cargo +nightly test", exact},
		{"make -f " + filepath.Join(outside, "Makefile") + " test", exact},
		{"make test CC=./evil", exact},
		{"eslint -c ../../evil.js .", exact},
		{"git push origin main", exact},
		{"git checkout -- .", exact},
		{"git branch -D main", exact},
		{"git -c core.pager=x log", exact},
		{"git rebase --exec ./x main", exact},
		{"git difftool --extcmd=x", exact},
		{"git clone -c a=b x", exact},
		{"git archive HEAD", exact},
		{"git rebase --exe x", exact},
		{"git fetch --upload-pac=x origin", exact},
		{"git fetch ext::x", exact},
		{"git fetch origin main:other", exact},
		{"git diff --outp=x", exact},
		{"git branch --del x", exact},
		{"git branch -M main", exact},
		{"git switch --for x", exact},
		{"git switch --disc x", exact},
		{"git merge -s x topic", exact},
		{"git merge --strategy=x topic", exact},
		{"pytest --rootd=x", exact},
		{"pytest --confcutd x", exact},
		{"go build -ldflags=-extld=x ./...", exact},
		{"swift build -Xswiftc -load", exact},
		{"dotnet build -p:PreBuildEvent=x", exact},
		{"ctest --build-and-test . b --test-command x", exact},
		{"cargo run", exact},
		{"cargo xtask", exact},
		{"npm install x", exact},
		{"npm run", exact},
		{"yarn x", exact},
		{"gh api repos/a/b -X DELETE", exact},
		{"gh repo delete a/b", exact},
		{"npm publish", exact},
		{"npm exec evil", exact},
		{"bun evil.ts", exact},
		{"python3 script.py", exact},
		{"bash -c 'go test'", exact},
		{"rm -rf build", exact},
		{"curl https://example.com", exact},
		{"docker run -v /:/x alpine", exact},
		{"./run.sh", exact},
		{"X=1 go test ./...", exact},
		{"go test $(cat x)", exact},
		{"go test ./... > /tmp/kaji-grants-elsewhere", exact},
		{"go test ./... &", exact},
		{"for i in 1 2; do go test; done", exact},
		{"cat .env", exact},
		{"find . -delete", exact},
	} {
		got := CommandRules(protocol.SessionPermissionRequest{ToolName: "Bash", Command: tc.command}, root)
		if tc.want == exact {
			if len(got) != 1 || !got[0].Exact || got[0].Command != tc.command {
				t.Errorf("CommandRules(%q) = %+v, want only the exact command", tc.command, got)
			}
			continue
		}
		if len(got) == 0 || got[0].Exact || protocol.PermissionRulesText(got) != tc.want {
			t.Errorf("CommandRules(%q) = %+v, want %s", tc.command, got, tc.want)
		}
	}
	for name, req := range map[string]protocol.SessionPermissionRequest{
		"a file edit":           {ToolName: "Edit", FilePath: "main.go"},
		"an MCP tool":           {ToolName: "mcp__db__query", Input: map[string]any{"command": "go test"}},
		"a command elsewhere":   {ToolName: "Bash", Command: "go test", Input: map[string]any{"cwd": outside}},
		"a shell without input": {ToolName: "Bash"},
	} {
		if got := CommandRules(req, root); got != nil {
			t.Errorf("%s offers %+v, want nothing", name, got)
		}
	}
}
