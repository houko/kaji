//go:build !js

package session

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCommandActivity(t *testing.T) {
	for want, commands := range map[protocol.ActivityKind][]string{
		protocol.ActivityTesting: {
			"go test ./...",
			"cd packages/daemon && go test -race ./session 2>&1 | tail -40",
			"CGO_ENABLED=0 timeout 60 go test ./...",
			"env GOFLAGS=-mod=mod go test ./...",
			"go build ./... && go test ./...",
			"go tool nsgo test -timeout 30m apps/kaji",
			"mise exec go@1.27 -- go test ./...",
			"cargo +nightly test -p engine",
			"cargo --manifest-path core/Cargo.toml nextest run",
			"python3 -m pytest -q",
			"uv run pytest tests/",
			"npm test",
			"npm run test:unit -- --watch=false",
			"pnpm --dir apps/site test",
			"npx vitest run",
			"make test",
			"./gradlew :app:testDebugUnitTest",
			`bash -lc "cd web && yarn test"`,
			"for i in 1 2 3; do go test ./session || break; done",
			"node --test",
		},
		protocol.ActivityBuilding: {
			"go build -o bin/kaji ./apps/cli",
			"go vet ./...",
			"cargo clippy --all-targets",
			"make",
			"make -j8 build",
			"./gradlew assembleDebug",
			"pnpm --filter site run build",
			"npx tsc --noEmit",
			"cmake --build build",
			"xcodebuild -scheme App build",
			"docker build -t app .",
		},
		protocol.ActivityWriting: {
			"cat > main.go <<'EOF'\npackage main // go test\nEOF",
			"sed -i '' 's/a/b/' main.go",
			"perl -pi -e 's/a/b/' main.go",
			"git apply fix.patch",
		},
		protocol.ActivityReading: {
			"rg -n 'go test' .",
			"cd apps && ls -la",
			"git -C apps log --oneline | head",
			"sed -n 1,40p main.go",
			`echo "== go test ==" && cat go.mod`,
		},
		protocol.ActivityWaiting: {
			"sleep 60",
			"tail -f build.log",
			"until curl -s localhost:8080 | grep -q ok; do sleep 1; done",
			"gh pr checks 12 --watch",
			"gh run watch 99",
		},
		protocol.ActivityCommand: {
			"",
			"echo hi",
			"git commit -m 'go test'",
			"git push",
			"npm install jest@latest",
			"npm run dev",
			"go run ./cmd/tool",
			"make deploy",
			"if then (",
			"$TOOL test",
			"curl https://example.com",
			strings.Repeat("go test ./...;", maxActivityCommand),
		},
	} {
		for _, command := range commands {
			if got := commandActivity(command); got != want {
				t.Errorf("%.80q: got %q, want %q", command, got, want)
			}
		}
	}
}

func TestCallActivity(t *testing.T) {
	for _, tc := range []struct {
		tool   string
		detail *protocol.ToolCallDetail
		want   protocol.ActivityKind
	}{
		{"Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}, protocol.ActivityTesting},
		{"Edit", &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit}, protocol.ActivityWriting},
		{"Write", &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite}, protocol.ActivityWriting},
		{"Grep", &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch}, protocol.ActivityReading},
		{"Task", &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent}, protocol.ActivityWaiting},
		{"mcp__kaji__wait_for_session", &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}, protocol.ActivityWaiting},
		{"mcp__kaji__list_sessions", &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}, ""},
		{"Odd", nil, ""},
	} {
		if got := callActivity(tc.tool, tc.detail); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.tool, got, tc.want)
		}
	}
}
