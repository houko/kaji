//go:build !js

package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// commandProvider asks to run the last line of the prompt with the tool named before the first colon and keeps the answers it gets.
type commandProvider struct {
	providers.Provider
	mu      sync.Mutex
	answers []protocol.PermissionDecision
}

func (p *commandProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	lines := strings.Split(strings.TrimSpace(req.Prompt), "\n")
	tool, command, _ := strings.Cut(lines[len(lines)-1], ":")
	resp, err := req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{ToolName: tool, Command: command})
	if err != nil {
		return providers.TurnResult{}, err
	}
	p.mu.Lock()
	p.answers = append(p.answers, resp.Decision)
	p.mu.Unlock()
	sink.OnAssistantDelta("done")
	return providers.TurnResult{LastText: "done"}, nil
}

type ruleTest struct {
	t     *testing.T
	st    *store.Store
	reg   *providers.Registry
	mgr   *Manager
	prov  *commandProvider
	id    string
	perms chan protocol.SessionPermissionRequest
}

func newRuleTest(t *testing.T, mode string) *ruleTest {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	r := &ruleTest{t: t, st: st, reg: providers.NewRegistry(protocol.DaemonConfig{}), prov: &commandProvider{Provider: providers.NewMockProvider()}}
	r.reg.Register(r.prov)
	r.start()
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap, err := r.mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: cwd, Config: protocol.SessionConfig{Provider: r.prov.ID(), Mode: mode}})
	if err != nil {
		t.Fatal(err)
	}
	r.id = snap.ID
	return r
}

// start opens the session manager on the test's store, as a daemon start does.
func (r *ruleTest) start() {
	r.t.Helper()
	mgr, err := NewManager(r.st, r.reg)
	if err != nil {
		r.t.Fatal(err)
	}
	perms := make(chan protocol.SessionPermissionRequest, 4)
	r.t.Cleanup(mgr.Subscribe("rules", Listener{OnStreamEvent: func(ev protocol.SessionStreamEvent) {
		if ev.Type == protocol.StreamPermissionRequested && ev.Permission != nil {
			perms <- *ev.Permission
		}
	}}))
	r.mgr, r.perms = mgr, perms
}

// run lets the agent ask for a command and reports whether the user was asked. answer is what the user says then.
func (r *ruleTest) run(ask string, answer protocol.PermissionResponseRequest) (req protocol.SessionPermissionRequest, asked bool) {
	r.t.Helper()
	if _, err := r.mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: r.id, Text: ask}); err != nil {
		r.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for {
			select {
			case req = <-r.perms:
				asked = true
				answer.SessionID, answer.PermissionID = r.id, req.ID
				if err := r.mgr.ResolvePermission(answer); err != nil {
					r.t.Error(err)
				}
			case <-ctx.Done():
				r.t.Error("the turn did not end")
				return
			case <-time.After(5 * time.Millisecond):
				if snap, _ := r.mgr.Get(r.id); snap.Status != protocol.SessionStatusRunning && snap.Status != protocol.SessionStatusInitializing && len(r.perms) == 0 {
					return
				}
			}
		}
	}()
	<-done
	return req, asked
}

func (r *ruleTest) wantAsked(ask string, want bool) {
	r.t.Helper()
	if _, asked := r.run(ask, protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny}); asked != want {
		r.t.Errorf("%q asked the user = %v, want %v", ask, asked, want)
	}
}

func (r *ruleTest) rules() []protocol.PermissionRule {
	r.t.Helper()
	snap, ok := r.mgr.Get(r.id)
	if !ok {
		r.t.Fatal("session is gone")
	}
	return snap.PermissionRules
}

var alwaysCommand = protocol.PermissionResponseRequest{Decision: protocol.PermissionAllowAlways, Scope: protocol.PermissionScopeCommand}

func TestAlwaysAllowACommandCoversOnlyThatCommand(t *testing.T) {
	r := newRuleTest(t, "default")
	req, asked := r.run("Bash:go test ./a", alwaysCommand)
	if !asked || protocol.PermissionRulesText(req.AlwaysRules) != "go test" {
		t.Fatalf("the first request offered %+v (asked %v), want go test", req.AlwaysRules, asked)
	}
	for ask, want := range map[string]bool{
		"Bash:go test -run TestX ./b": false,
		// Another tool that runs the same command is covered too: ACP agents put the command into the tool's name.
		"Run go test ./c:go test ./c":        false,
		"Bash:cd sub && go test ./...":       false,
		"Bash:go test ./a | tail -5":         false,
		"Bash:go vet ./a":                    true,
		"Bash:go test ./a && rm -rf .":       true,
		"Bash:go test -exec ./evil ./a":      true,
		"Bash:go test $(cat x)":              true,
		"Bash:go test ./a > /etc/hosts":      true,
		"Bash:go test ./a; curl example.com": true,
	} {
		r.wantAsked(ask, want)
	}
	r.prov.mu.Lock()
	defer r.prov.mu.Unlock()
	for _, d := range r.prov.answers {
		if d == protocol.PermissionAllowAlways {
			t.Error("the agent was told to stop asking although only one command is allowed")
		}
	}
}

func TestAlwaysAllowAnExactCommand(t *testing.T) {
	r := newRuleTest(t, "default")
	req, _ := r.run("Bash:rm -r build", alwaysCommand)
	if len(req.AlwaysRules) != 1 || !req.AlwaysRules[0].Exact || req.AlwaysRules[0].Command != "rm -r build" {
		t.Fatalf("offered %+v, want the exact command", req.AlwaysRules)
	}
	r.wantAsked("Bash:rm -r build", false)
	r.wantAsked("Bash:rm -r src", true)
}

func TestAlwaysAllowWithoutScopeCoversTheTool(t *testing.T) {
	r := newRuleTest(t, "default")
	r.run("Bash:go test ./a", protocol.PermissionResponseRequest{Decision: protocol.PermissionAllowAlways})
	r.wantAsked("Bash:rm -r src", false)
	r.wantAsked("Write:", true)
	if rules := r.rules(); len(rules) != 1 || rules[0].Tool != "Bash" || rules[0].Command != "" || rules[0].ID == "" {
		t.Fatalf("rules = %+v, want one for the tool", rules)
	}
}

func TestPermissionRulesSurviveARestartAndCanBeTakenBack(t *testing.T) {
	r := newRuleTest(t, "default")
	r.run("Bash:go test ./a && go vet ./a", alwaysCommand)
	r.run("Bash:go build ./a && go test ./a", alwaysCommand)
	rules := r.rules()
	if protocol.PermissionRulesText(rules) != "go test, go vet, go build" {
		t.Fatalf("rules = %+v, want each command once", rules)
	}

	r.start()
	r.wantAsked("Bash:go test ./b", false)
	if _, err := r.mgr.RemovePermissionRule(protocol.PermissionRuleRemoveRequest{SessionID: r.id, RuleID: "rule-missing"}); err == nil {
		t.Error("removing an unknown rule succeeded")
	}
	snap, err := r.mgr.RemovePermissionRule(protocol.PermissionRuleRemoveRequest{SessionID: r.id, RuleID: rules[0].ID})
	if err != nil || protocol.PermissionRulesText(snap.PermissionRules) != "go vet, go build" {
		t.Fatalf("after removing go test: %+v, %v", snap.PermissionRules, err)
	}
	r.wantAsked("Bash:go test ./b", true)
	r.wantAsked("Bash:go vet ./b", false)
	if snap, err = r.mgr.RemovePermissionRule(protocol.PermissionRuleRemoveRequest{SessionID: r.id}); err != nil || len(snap.PermissionRules) != 0 {
		t.Fatalf("after removing all: %+v, %v", snap.PermissionRules, err)
	}
	r.wantAsked("Bash:go vet ./b", true)
}

func TestAutoModeSkipsTheReviewForAnAllowedCommand(t *testing.T) {
	r := newRuleTest(t, protocol.SessionModeAuto)
	calls := 0
	r.mgr.SetAutoReviewer(func(context.Context, autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		calls++
		return autoreview.ModelVerdict{Decision: string(protocol.AutoReviewAsk), Reason: "ask"}, nil
	})
	r.run("Bash:git commit -m one", alwaysCommand)
	if calls != 1 {
		t.Fatalf("reviews of the first commit = %d, want 1", calls)
	}
	r.wantAsked("Bash:git commit -m two", false)
	if calls != 1 {
		t.Errorf("the allowed command was reviewed again (%d reviews)", calls)
	}
	r.wantAsked("Bash:git commit -m two && sudo ls", true)
	r.wantAsked("Bash:cat .env", true)
}
