//go:build !js

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDoingOfShell(t *testing.T) {
	const (
		testing_  = protocol.DoingTesting
		compiling = protocol.DoingCompiling
		coding    = protocol.DoingCoding
		reading   = protocol.DoingReading
		command   = protocol.DoingCommand
	)
	for _, tc := range []struct {
		script string
		kind   protocol.AgentDoingKind
		detail string
	}{
		{"go test ./...", testing_, "go test ./..."},
		{"cd app && CGO_ENABLED=0 go test ./... 2>&1 | tail -20", testing_, "go test ./..."},
		{"go build ./... && go test ./agent", testing_, "go test ./agent"},
		{`bash -lc "cd web && npm run test:unit"`, testing_, "npm run test:unit"},
		{`"C:\\Windows\\powershell.exe" -Command 'dotnet test'`, testing_, "dotnet test"},
		{"env CI=1 timeout -s KILL 60 npx jest src", testing_, "jest src"},
		{"uv run pytest -q", testing_, "pytest -q"},
		{"python3 -m unittest discover", testing_, "unittest discover"},
		{"cargo +nightly test -p core", testing_, "cargo +nightly test -p core"},
		{"./gradlew :app:connectedAndroidTest", testing_, "./gradlew :app:connectedAndroidTest"},
		{"./scripts/run_tests.sh --fast", testing_, "./scripts/run_tests.sh --fast"},
		{"make -j 8 test", testing_, "make -j 8 test"},
		{"for p in a b; do go test ./$p; done", testing_, "go test ./$p"},
		{"pnpm --filter web test", testing_, "pnpm --filter web test"},
		{"xcodebuild -scheme AppTests build", compiling, "xcodebuild -scheme AppTests build"},
		{"go vet ./...", compiling, "go vet ./..."},
		{"make -j 8", compiling, "make -j 8"},
		{"npx tsc --noEmit", compiling, "tsc --noEmit"},
		{"npm run build", compiling, "npm run build"},
		{"mvn -q package", compiling, "mvn -q package"},
		{"cat > main.go <<'EOF'\npackage main\nEOF", coding, "main.go"},
		{"apply_patch <<'EOF'\n*** Begin Patch\nEOF", coding, "apply_patch"},
		{"sed -i 's/a/b/' x.go", coding, "sed -i s/a/b/ x.go"},
		{"rg -n test src | head -5", reading, "rg -n test src"},
		{"cd repo && git diff --stat", reading, "git diff --stat"},
		{"sed -n 1,20p test.go", reading, "sed -n 1,20p test.go"},
		{"echo $(go test ./...)", command, "echo $(go test ./...)"},
		{"npm install jest", command, "npm install jest"},
		{"go run . > build.log", command, "go run ."},
		{"git push origin test", command, "git push origin test"},
		{"make clean", command, "make clean"},
		{"if then", command, "if then"},
		{"", command, ""},
	} {
		if kind, detail := doingOfShell(tc.script); kind != tc.kind || detail != tc.detail {
			t.Errorf("%q is %s %q, want %s %q", tc.script, kind, detail, tc.kind, tc.detail)
		}
	}
}

func TestDoingOfTool(t *testing.T) {
	for _, tc := range []struct {
		name   string
		detail *protocol.ToolCallDetail
		kind   protocol.AgentDoingKind
		says   string
	}{
		{"Edit", &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: `C:\src\app\main.go`}, protocol.DoingCoding, "main.go"},
		{"edit", &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a/x.go, b/y.go"}, protocol.DoingCoding, "x.go, y.go"},
		{"edit", &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit}, protocol.DoingCoding, ""},
		{"TaskCreate", &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite}, protocol.DoingTool, "TaskCreate"},
		{"mcp__kaji__create_agent", &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "x"}, protocol.DoingTool, "mcp__kaji__create_agent"},
		{"Task", &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent, Description: "Look around"}, protocol.DoingWaiting, "Look around"},
		{"Other", nil, protocol.DoingTool, "Other"},
	} {
		if kind, says := doingOfTool(protocol.TimelineItem{ToolName: tc.name, Detail: tc.detail}); kind != tc.kind || says != tc.says {
			t.Errorf("%s is %s %q, want %s %q", tc.name, kind, says, tc.kind, tc.says)
		}
	}
}

func TestTurnDoingLingersOnEdits(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	call := func(id, command string, status protocol.ToolCallStatus) *protocol.TimelineRow {
		d := &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command}
		if command == "" {
			d = &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "main.go"}
		}
		return &protocol.TimelineRow{Timestamp: t0, Item: protocol.TimelineItem{CallID: id, ToolStatus: status, Detail: d}}
	}
	var d turnDoing
	expect := func(sec int, want protocol.AgentDoingKind, wantLeft time.Duration) {
		t.Helper()
		if got, left := d.at(at(sec), 10*time.Second); got.Kind != want || left != wantLeft {
			t.Fatalf("at %ds the turn is %s for %v, want %s for %v", sec, got.Kind, left, want, wantLeft)
		}
	}
	expect(0, protocol.DoingThinking, 0)
	d.note(call("edit", "", protocol.ToolCallRunning), at(1))
	d.note(call("edit", "", protocol.ToolCallCompleted), at(1))
	expect(4, protocol.DoingCoding, 7*time.Second)
	expect(11, protocol.DoingThinking, 0)
	// Of two calls at once the later one counts, then the one that still runs.
	d.note(call("test", "go test ./...", protocol.ToolCallRunning), at(12))
	d.note(call("build", "go build ./...", protocol.ToolCallRunning), at(13))
	expect(14, protocol.DoingCompiling, 0)
	d.note(call("build", "go build ./...", protocol.ToolCallFailed), at(15))
	expect(16, protocol.DoingTesting, 0)
	// Tests that ended do not linger.
	d.note(call("test", "go test ./...", protocol.ToolCallCompleted), at(17))
	expect(17, protocol.DoingThinking, 0)
}

// stepProvider runs its turn one step at a time.
type stepProvider struct {
	stallProvider
	steps chan func(context.Context, providers.TurnRequest, providers.EventSink)
}

func (p *stepProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	for {
		select {
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		case step, more := <-p.steps:
			if !more {
				return providers.TurnResult{}, nil
			}
			step(ctx, req, sink)
		}
	}
}

func TestDoingIsPushedWhileATurnRuns(t *testing.T) {
	prov := &stepProvider{steps: make(chan func(context.Context, providers.TurnRequest, providers.EventSink))}
	mgr, _ := newRewindTestManager(t, prov)
	mgr.doingPace = doingPace{delay: 5 * time.Millisecond, linger: 30 * time.Millisecond}
	updates := make(chan protocol.AgentSnapshot, 1000)
	defer mgr.Subscribe("doing-test", Listener{OnAgentUpdate: func(a protocol.AgentSnapshot) { updates <- a }})()
	next := func(want protocol.AgentDoingKind) protocol.AgentSnapshot {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case a := <-updates:
				if protocol.DoingOf(a) == want {
					return a
				}
			case <-deadline:
				t.Fatalf("no update says %s", want)
			}
		}
	}

	ag, err := mgr.Create(protocol.CreateAgentRequest{Config: protocol.AgentConfig{Provider: prov.ID()}, Prompt: "go", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	started := next(protocol.DoingThinking)
	if started.Doing == nil || !started.Doing.Since.Equal(*started.TurnStartedAt) {
		t.Fatalf("a new turn does %+v", started.Doing)
	}
	tool := func(id string, d protocol.ToolCallDetail) {
		prov.steps <- func(_ context.Context, _ providers.TurnRequest, s providers.EventSink) {
			s.OnToolCallStart(id, "t", &d)
		}
	}
	end := func(id string) {
		prov.steps <- func(_ context.Context, _ providers.TurnRequest, s providers.EventSink) {
			s.OnToolCallUpdate(id, protocol.ToolCallCompleted, nil)
		}
	}
	tool("1", protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/src/main.go"})
	end("1")
	coding := next(protocol.DoingCoding)
	if coding.Doing.Detail != "main.go" {
		t.Fatalf("the edit is of %q", coding.Doing.Detail)
	}
	thinking := next(protocol.DoingThinking)
	if thinking.Sequence != coding.Sequence || !thinking.UpdatedAt.Equal(coding.UpdatedAt) {
		t.Fatal("what a turn does counts as a change of the agent")
	}
	tool("2", protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "cd x && go test ./..."})
	if a := next(protocol.DoingTesting); a.Doing.Detail != "go test ./..." {
		t.Fatalf("the tests are %q", a.Doing.Detail)
	}
	end("2")
	next(protocol.DoingThinking)

	asked := make(chan struct{})
	prov.steps <- func(ctx context.Context, req providers.TurnRequest, _ providers.EventSink) {
		_, _ = req.AskPermission(ctx, protocol.AgentPermissionRequest{ID: "perm", ToolName: "Bash"})
		close(asked)
	}
	next(protocol.DoingWaiting)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{AgentID: ag.ID, PermissionID: "perm", Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	<-asked
	next(protocol.DoingThinking)

	// A push that was due as the turn ended must not bring the turn back.
	tool("3", protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "make"})
	close(prov.steps)
	next(protocol.DoingIdle)
	time.Sleep(60 * time.Millisecond)
	for len(updates) > 0 {
		if a := <-updates; protocol.DoingOf(a) != protocol.DoingIdle || a.Doing != nil {
			t.Fatalf("after its turn the agent does %+v", a.Doing)
		}
	}
}
