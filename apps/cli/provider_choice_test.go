//go:build !js

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// tunableProvider has provider options and a model list that is not complete.
type tunableProvider struct{ checkedProvider }

func (tunableProvider) ID() string { return "tunable" }
func (tunableProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "tunable", Label: "Tunable", Status: protocol.ProviderStatusReady, Enabled: true, DefaultModeID: "default",
		Modes: []protocol.SessionMode{{ID: "default", Label: "Default"}, {ID: "yolo", Label: "YOLO"}},
		Models: []protocol.AgentModelDefinition{
			{Provider: "tunable", ID: "big", Label: "Big", IsDefault: true, DefaultThinkingOptionID: "high", ThinkingOptions: []protocol.AgentSelectOption{{ID: "low", Label: "Low"}, {ID: "high", Label: "High"}}},
			{Provider: "tunable", ID: "small", Label: "Small", DefaultThinkingOptionID: "none", ThinkingOptions: []protocol.AgentSelectOption{{ID: "none", Label: "None"}}},
		},
		Controls: []protocol.AgentOptionControl{
			{Type: "toggle", Key: "fast", Label: "Fast", Models: []string{"big"}},
			{Type: "select", Key: "speed", Label: "Speed", Choices: []protocol.AgentOptionChoice{{Value: "default", Label: "Normal"}, {Value: "quick", Label: "Quick"}}},
		},
	}
}
func (tunableProvider) RunTurn(_ context.Context, _ providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	sink.OnAssistantDelta("Done.")
	return providers.TurnResult{LastText: "Done."}, nil
}

func TestCLIProviderOptions(t *testing.T) {
	f := newConversationFixture(t, tunableProvider{})
	dir := t.TempDir()
	before := f.workspaces()
	for want, args := range map[string][]string{
		"has no option \"nope\" (available: fast, speed)": {"--provider", "tunable", "--option", "nope=1"},
		"must be on or off":                    {"--provider", "tunable", "--option", "fast=maybe"},
		"must be one of default, quick":        {"--provider", "tunable", "--option", "speed=slow"},
		"needs a value":                        {"--provider", "tunable", "--option", "fast="},
		"must be key=value":                    {"--provider", "tunable", "--option", "fast"},
		"model small of tunable has no option": {"--provider", "tunable/small", "--option", "fast=on"},
		"has no options":                       {"--provider", "demo", "--option", "fast=on"},
	} {
		f.fails(want, append([]string{"run", "--cwd", dir, "hello"}, args...)...)
	}
	if n := f.workspaces(); n != before {
		t.Fatalf("refused runs left %d workspaces", n-before)
	}

	var ran struct {
		SessionID string `json:"sessionId"`
	}
	f.ok(&ran, "run", "--provider", "tunable", "--cwd", dir, "--option", "fast=on", "--option", "speed=quick", "hello")
	id := ran.SessionID
	if o := f.session(id).ProviderOptions; len(o) != 2 || o["fast"] != true || o["speed"] != "quick" {
		t.Fatalf("options of the run = %v", o)
	}
	f.fails("must be one of", "session", "update", id, "--option", "speed=slow")
	f.ok(nil, "session", "update", id, "--option", "fast=off", "--option", "speed=")
	if o := f.session(id).ProviderOptions; len(o) != 1 || o["fast"] != false {
		t.Fatalf("options after the update = %v", o)
	}
	var shown struct {
		ProviderOptions map[string]any `json:"providerOptions"`
	}
	f.ok(&shown, "session", "inspect", id)
	if shown.ProviderOptions["fast"] != false {
		t.Fatalf("inspect shows the options %v", shown.ProviderOptions)
	}

	var p protocol.SessionProfile
	f.fails("has no option", "profile", "create", "Quick", "--provider", "tunable", "--option", "nope=1")
	f.fails("needs a value", "profile", "create", "Quick", "--provider", "tunable", "--option", "fast=")
	f.ok(&p, "profile", "create", "Quick", "--provider", "tunable", "--option", "fast=on", "--option", "speed=quick")
	f.ok(&p, "profile", "update", "Quick", "--option", "speed=")
	if len(p.ProviderOptions) != 1 || p.ProviderOptions["fast"] != true {
		t.Fatalf("options of the profile = %v", p.ProviderOptions)
	}
	f.ok(&ran, "run", "--profile", "Quick", "--cwd", dir, "--option", "speed=quick", "hello")
	if o := f.session(ran.SessionID).ProviderOptions; o["fast"] != true || o["speed"] != "quick" {
		t.Fatalf("options of a run with the profile = %v", o)
	}

	var controls []protocol.AgentOptionControl
	f.ok(&controls, "provider", "models", "tunable", "--options")
	if len(controls) != 2 || controls[0].Key != "fast" {
		t.Fatalf("provider models --options = %+v", controls)
	}
	table, err := runCLI(t, "--host", f.d.Addr(), "-o", "table", "provider", "models", "tunable", "--options")
	if err != nil || !strings.Contains(table, "on, off") || !strings.Contains(table, "default, quick") {
		t.Fatalf("provider models --options printed %q, %v", table, err)
	}
	var models []protocol.AgentModelDefinition
	f.ok(&models, "provider", "models", "tunable")
	if len(models) != 2 {
		t.Fatalf("provider models = %+v", models)
	}
}

func TestCLIAgentUpdateChangesProviderAndModel(t *testing.T) {
	f := newConversationFixture(t, tunableProvider{})
	id := f.run("--cwd", t.TempDir(), "--mode", "plan", "--thinking", "low", "hello")
	f.fails("unknown provider", "session", "update", id, "--provider", "nope")
	f.fails("has no model", "session", "update", id, "--model", "nope")
	f.fails("has no model", "session", "update", id, "--provider", "demo/nope", "--name", "Renamed")
	f.fails("has no thinking option", "session", "update", id, "--provider", "tunable", "--thinking", "medium")
	f.fails("--model cannot be empty", "session", "update", id, "--model", "")
	f.fails("--provider cannot be empty", "session", "update", id, "--provider", "")
	if a := f.session(id); a.Provider != "demo" || a.Mode != "plan" || a.ThinkingOption != "low" || a.Title == "Renamed" {
		t.Fatalf("refused updates changed the session: %+v", a)
	}

	// The new provider starts on its default model, keeps the thinking level it has too and has no plan mode.
	f.ok(nil, "session", "update", id, "--provider", "tunable")
	if a := f.session(id); a.Provider != "tunable" || a.Model != "big" || a.ThinkingOption != "low" || a.Mode != "default" {
		t.Fatalf("on the new provider: %s/%s, thinking %q, mode %q", a.Provider, a.Model, a.ThinkingOption, a.Mode)
	}
	f.ok(nil, "session", "update", id, "--model", "small")
	if a := f.session(id); a.Model != "small" || a.ThinkingOption != "none" {
		t.Fatalf("on the new model: %s, thinking %q", a.Model, a.ThinkingOption)
	}
	// This provider does not say that its list is complete, so a newer model is let through.
	f.ok(nil, "session", "update", id, "--model", "big-next")
	if a := f.session(id); a.Model != "big-next" {
		t.Fatalf("the unlisted model became %q", a.Model)
	}
	f.ok(nil, "send", id, "go on")
	f.ok(nil, "session", "update", id, "--provider", "demo/kaji-fast", "--thinking", "high")
	if a := f.session(id); a.Provider != "demo" || a.Model != "kaji-fast" || a.ThinkingOption != "high" {
		t.Fatalf("back on the first provider: %s/%s, thinking %q", a.Provider, a.Model, a.ThinkingOption)
	}
}

// acpScript is an ACP agent that offers one model and the modes build and yolo, and in a directory with a file named project-catalog another model and mode.
const acpScript = `#!/bin/sh
[ "$1" = "--version" ] && exit 0
model= mode=
if [ -f project-catalog ]; then
  model=',{"modelId":"m2","name":"Two"}'
  mode=',{"id":"ship","name":"Ship"}'
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\("\{0,1\}[0-9][0-9]*"\{0,1\}\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id" ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s1","modes":{"currentModeId":"build","availableModes":[{"id":"build","name":"Build"},{"id":"yolo","name":"YOLO"}%s]},"models":{"currentModelId":"m1","availableModels":[{"modelId":"m1","name":"One"}%s]}}}\n' "$id" "$mode" "$model"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"available_commands_update","availableCommands":[]}}}\n' ;;
  esac
done
`

// addACPAgents registers shell scripts as ACP providers under their names and returns the directory they are in.
func (f *conversationFixture) addACPAgents(scripts map[string]string) string {
	t := f.t
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake session is a shell script")
	}
	dir := t.TempDir()
	cfg, err := f.cl.GetDaemonConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]protocol.ProviderUserConf{}
	}
	for name, text := range scripts {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg.Providers[name] = protocol.ProviderUserConf{Extends: "acp", Label: name, Command: []string{path}}
	}
	if _, err := f.cl.SetDaemonConfig(f.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Until a provider reported its own models and modes, a choice is checked against what it reports when asked, not against the stand-in list.
func TestCLIAsksAProviderForItsModelsBeforeRefusingOne(t *testing.T) {
	f := newConversationFixture(t)
	dir := f.addACPAgents(map[string]string{"answers": acpScript, "silent": "#!/bin/sh\nexit 1\n"})
	create := func(provider string, args ...string) []string {
		return append([]string{"schedule", "create", "hello", "--every", "1h", "--cwd", dir, "--provider", provider}, args...)
	}
	f.fails("has no model", create("answers/nope")...)
	f.fails("has no mode \"bogus\" (available: build, auto, yolo)", create("answers", "--mode", "bogus")...)
	var sc protocol.Schedule
	f.ok(&sc, create("answers/m1", "--mode", "full-access")...)
	if sc.Model != "m1" || sc.Mode != "full-access" {
		t.Fatalf("schedule = %+v", sc)
	}
	// Nobody can tell what this one offers, so it is left to the daemon.
	f.ok(nil, create("silent/anything", "--mode", "whatever")...)
}

func TestCLIChecksAChoiceInItsProject(t *testing.T) {
	f := newConversationFixture(t)
	dir := f.addACPAgents(map[string]string{"answers": acpScript})
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "project-catalog"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	create := func(cwd, provider string, args ...string) []string {
		return append([]string{"schedule", "create", "hello", "--every", "1h", "--cwd", cwd, "--provider", provider}, args...)
	}
	var sc protocol.Schedule
	f.ok(&sc, create(project, "answers/m2", "--mode", "ship")...)
	if sc.Model != "m2" || sc.Mode != "ship" {
		t.Fatalf("schedule = %+v", sc)
	}
	f.ok(nil, "schedule", "update", sc.ID, "--mode", "ship")
	f.fails("has no model", "schedule", "update", sc.ID, "--model", "m2", "--cwd", dir)
	f.fails("has no model", create(dir, "answers/m2")...)
	f.fails("has no mode", create(dir, "answers", "--mode", "ship")...)
	f.fails("has no model", create(project, "answers/m3")...)
	before := f.workspaces()
	f.fails("has no model", "run", "--provider", "answers/m3", "--cwd", project, "hello")
	if n := f.workspaces(); n != before {
		t.Fatalf("the refused run left %d workspaces", n-before)
	}
	id := f.run("--cwd", project, "hello")
	f.fails("has no model", "session", "update", id, "--provider", "answers/m3")
	f.ok(nil, "session", "update", id, "--provider", "answers/m2")
	if a := f.session(id); a.Provider != "answers" || a.Model != "m2" {
		t.Fatalf("the session runs %s/%s", a.Provider, a.Model)
	}

	// The session's own model has a name that no list needs to have.
	f.ok(nil, create(dir, "answers/default")...)
	// A profile belongs to no project, so nobody can tell where its model has to be.
	var p protocol.SessionProfile
	if f.ok(&p, "profile", "create", "Shipper", "--provider", "answers/m2", "--mode", "ship"); p.Model != "m2" || p.Mode != "ship" {
		t.Fatalf("profile = %+v", p)
	}
}

// A provider that does not report its models is asked once, and the command goes on in the time that is left.
func TestCLIGoesOnWithoutTheModelsOfAProvider(t *testing.T) {
	f := newConversationFixture(t)
	dir := f.addACPAgents(map[string]string{
		"silent": "#!/bin/sh\n[ \"$1\" = \"--version\" ] && exit 0\necho asked >> \"$0.asked\"\nexit 1\n",
		"hangs":  "#!/bin/sh\n[ \"$1\" = \"--version\" ] && exit 0\nwhile read -r line; do :; done\n",
	})
	id := f.run("--cwd", dir, "hello")
	f.ok(nil, "session", "update", id, "--provider", "silent", "--model", "a/b")
	if a := f.session(id); a.Provider != "silent" || a.Model != "a/b" {
		t.Fatalf("the session runs %s/%s", a.Provider, a.Model)
	}
	asked, err := os.ReadFile(filepath.Join(dir, "silent.asked"))
	if err != nil || strings.Count(string(asked), "asked") != 1 {
		t.Fatalf("the provider was asked for its models %d times, %v", strings.Count(string(asked), "asked"), err)
	}

	p, err := cmdutil.FindProvider(f.ctx, f.cl, "hangs")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, cmdutil.RequestTimeout+300*time.Millisecond)
	defer cancel()
	if _, err := cmdutil.CheckProviderChoice(ctx, f.cl, p, cmdutil.ProviderChoice{Model: "a/b", Dir: dir}); err != nil || ctx.Err() != nil {
		t.Fatalf("the check of a provider that hangs = %v, and the command has no time left: %v", err, ctx.Err())
	}
}

func TestCLISubagentModelKeepsSettingsChangedMeanwhile(t *testing.T) {
	f := newConversationFixture(t)
	dir := f.addACPAgents(map[string]string{
		"slow": "#!/bin/sh\n[ \"$1\" = \"--version\" ] && exit 0\ntouch \"$0.asked\"\nwhile read -r line; do :; done\n",
	})
	before, err := f.cl.GetDaemonConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := client.New(client.Options{URL: f.d.WSURL()}, client.EventHandlers{})
	if err := other.Connect(f.ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	changed := make(chan error, 1)
	go func() {
		for f.ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(dir, "slow.asked")); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		// New settings also end the question to the provider.
		cfg, err := other.GetDaemonConfig(f.ctx)
		if err == nil {
			cfg.HostPressureWarnings = !cfg.HostPressureWarnings
			_, err = other.SetDaemonConfig(f.ctx, cfg)
		}
		changed <- err
	}()
	f.ok(nil, "session", "subagents", "model", "slow/a")
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	after, err := f.cl.GetDaemonConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.HostPressureWarnings == before.HostPressureWarnings || after.ChildSessionModel.Provider != "slow" || after.ChildSessionModel.Model != "a" {
		t.Fatalf("host pressure warnings %v, was %v; subagent model %+v", after.HostPressureWarnings, before.HostPressureWarnings, after.ChildSessionModel)
	}
}

func TestCLIHeldPromptIsReportedAsQueued(t *testing.T) {
	f := newConversationFixture(t)
	dir := t.TempDir()
	parent := f.run("--cwd", dir, "hello")
	if res, err := f.cl.PrepareRestart(f.ctx, time.Now().Add(time.Minute)); err != nil || !res.Ready {
		t.Fatalf("hold = %+v, %v", res, err)
	}
	var res struct {
		SessionID string `json:"sessionId"`
		Status    string `json:"status"`
	}
	var held []string
	f.failsWith(&res, "still in its queue", "run", "--provider", "demo", "--cwd", dir, "one")
	if res.Status != "queued" {
		t.Fatalf("run during a restart hold = %+v", res)
	}
	held = append(held, res.SessionID)
	f.failsWith(&res, "still in its queue", "session", "side-chat", parent, "two")
	if res.Status != "queued" {
		t.Fatalf("side chat during a restart hold = %+v", res)
	}
	held = append(held, res.SessionID)
	f.failsWith(&res, "still in its queue", "run", "--provider", "demo", "--cwd", dir, "--idempotency-key", "k1", "four")
	if res.Status != "queued" {
		t.Fatalf("keyed run during a restart hold = %+v", res)
	}
	held = append(held, res.SessionID)
	f.fails("still in its queue", "run", "--provider", "demo", "--cwd", dir, "--output-schema", `{"type":"object"}`, "three")
	f.fails("still in its queue", "run", "--provider", "demo", "--cwd", dir, "--output-schema", `{"type":"object"}`, "--idempotency-key", "k2", "five")
	note := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(note, []byte("look at this\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.fails("still in its queue", "run", "--provider", "demo", "--cwd", dir, "--idempotency-key", "k3", "--file", note)
	if _, err := f.cl.CancelPrepareRestart(f.ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range held {
		f.until("the held prompt to run", func() bool {
			a := f.session(id)
			return a.Status == protocol.SessionStatusIdle && len(a.QueuedMessages) == 0 && len(f.prompts(id)) == 1
		})
	}
}

// failingProvider fails its turns once release is closed.
type failingProvider struct {
	checkedProvider
	release chan struct{}
}

func (failingProvider) ID() string { return "failing" }
func (failingProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "failing", Label: "Failing", Status: protocol.ProviderStatusReady, Enabled: true}
}
func (p failingProvider) RunTurn(ctx context.Context, _ providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	select {
	case <-p.release:
	case <-ctx.Done():
		return providers.TurnResult{}, ctx.Err()
	}
	return providers.TurnResult{}, errors.New("the service is down")
}

func TestCLISendBehindAFailingTurn(t *testing.T) {
	release := make(chan struct{})
	f := newConversationFixture(t, failingProvider{release: release})
	var res struct {
		SessionID string `json:"sessionId"`
		Status    string `json:"status"`
		Message   string `json:"message"`
	}
	f.ok(&res, "run", "--provider", "failing", "--cwd", t.TempDir(), "--no-wait", "first")
	id := res.SessionID
	f.until("the turn to start", func() bool { return f.session(id).Status == protocol.SessionStatusRunning })

	// An older message stays queued, so only this one's ID tells which of them was sent.
	f.ok(&res, "send", id, "--no-wait", "second")
	if res.Status != "queued" {
		t.Fatalf("send --no-wait to a busy session = %+v", res)
	}
	go func() {
		defer close(release)
		for f.ctx.Err() == nil {
			if a, err := f.cl.GetSession(f.ctx, id); err != nil || len(a.QueuedMessages) == 2 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	f.failsWith(&res, "still in its queue", "send", id, "third")
	queue := f.session(id).QueuedMessages
	i := slices.IndexFunc(queue, func(q protocol.QueuedMessage) bool { return q.Text == "third" })
	if i < 0 || res.Status != "queued" || !strings.Contains(res.Message, "the service is down") || !strings.Contains(res.Message, "send-now "+id+" "+queue[i].ID) {
		t.Fatalf("send behind a failing turn = %+v, queue %+v", res, queue)
	}
}

// A message that interrupts goes ahead of the ones that waited, which must not be taken for it.
func TestCLISendReportsItsOwnQueueEntry(t *testing.T) {
	f := newConversationFixture(t)
	probe := f.run("--cwd", t.TempDir(), "hello")
	id := f.run("--cwd", t.TempDir(), "hello")
	f.ok(nil, "send", id, "--no-wait", "please hang forever")
	f.until("the turn to start", func() bool { return f.session(id).Status == protocol.SessionStatusRunning })
	f.ok(nil, "send", id, "--no-wait", "the patient one")

	// Under a restart hold the stopped turn starts nothing, so both messages stay in the queue.
	other := client.New(client.Options{URL: f.d.WSURL()}, client.EventHandlers{})
	if err := other.Connect(f.ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	go func() { _, _ = other.PrepareRestart(f.ctx, time.Now().Add(time.Minute)) }()
	f.until("the restart hold", func() bool {
		a, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: probe, Text: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		return a.Status == protocol.SessionStatusIdle && len(a.QueuedMessages) > 0
	})
	var res struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	f.failsWith(&res, "still in its queue", "send", id, "--behavior", "interrupt", "the urgent one")
	queue := f.session(id).QueuedMessages
	if len(queue) != 2 || queue[0].Text != "the urgent one" || res.Status != "queued" || !strings.Contains(res.Message, "send-now "+id+" "+queue[0].ID) {
		t.Fatalf("send --behavior interrupt = %+v, queue %+v", res, queue)
	}
	if _, err := f.cl.CancelPrepareRestart(f.ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCLIAgentGoalShowAndInspect(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "hello")
	type goal struct {
		Goal *protocol.SessionGoal `json:"goal"`
	}
	var none goal
	f.ok(&none, "session", "goal", "show", id)
	if none.Goal != nil {
		t.Fatalf("goal of a session without one = %+v", none.Goal)
	}
	f.fails("not found", "session", "goal", "show", "nosuch")
	if _, err := f.cl.SetSessionGoal(f.ctx, protocol.SessionGoalSetRequest{SessionID: id, Objective: "please hang forever", MaxTurns: 3}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"session", "goal", "show", id}, {"session", "inspect", id}} {
		var got goal
		f.ok(&got, args...)
		if got.Goal == nil || got.Goal.Objective != "please hang forever" || got.Goal.MaxTurns != 3 {
			t.Fatalf("%v shows the goal %+v", args, got.Goal)
		}
	}
	table, err := runCLI(t, "--host", f.d.Addr(), "-o", "table", "session", "inspect", id)
	if err != nil || !strings.Contains(table, "please hang forever") {
		t.Fatalf("inspect printed %q, %v", table, err)
	}
	f.ok(nil, "session", "goal", "clear", id)
	f.until("the goal turn to end", func() bool { return f.session(id).Status != protocol.SessionStatusRunning })

	limited := f.run("--cwd", t.TempDir(), "--no-wait", "usage limit")
	f.until("the limit", func() bool { return f.session(limited).UsageLimit != nil })
	var inspected struct {
		UsageLimit *protocol.SessionUsageLimit `json:"usageLimit"`
	}
	f.ok(&inspected, "session", "inspect", limited)
	if inspected.UsageLimit == nil {
		t.Fatal("inspect does not show the usage limit")
	}
	busy := f.run("--cwd", t.TempDir(), "--no-wait", "background")
	f.until("the background work", func() bool { return len(f.session(busy).BackgroundWork) > 0 })
	var working struct {
		BackgroundWork []protocol.BackgroundWorkItem `json:"backgroundWork"`
	}
	f.ok(&working, "session", "inspect", busy)
	if len(working.BackgroundWork) == 0 {
		t.Fatal("inspect does not show the background work")
	}
}

func TestCLIScheduleRunNowReportsScheduleAndRun(t *testing.T) {
	f := newConversationFixture(t)
	dir := t.TempDir()
	var created struct {
		protocol.Schedule
		Run *protocol.ScheduleRun `json:"run"`
	}
	f.ok(&created, "schedule", "create", "hello", "--every", "1h", "--provider", "demo", "--cwd", dir, "--run-now")
	if created.ID == "" || created.Run == nil || created.Run.ScheduleID != created.ID {
		t.Fatalf("created = %+v, run %+v", created.Schedule, created.Run)
	}

	// A worktree cannot be made outside a Git repository, so this run fails; the schedule is kept and named.
	created.Run = nil
	args := []string{"schedule", "create", "hello", "--every", "1h", "--provider", "demo", "--cwd", dir, "--isolation", "worktree", "--run-now"}
	f.failsWith(&created, "was created, but its first run failed", args...)
	if created.ID == "" {
		t.Fatal("the schedule of the failed run is not reported")
	}
	cmdutil.FlagHome, cmdutil.FlagToken, cmdutil.FlagJSONOut, cmdutil.FlagNoHeaders = "", "", false, false
	out, err := runCLI(t, append([]string{"--host", f.d.Addr(), "-o", "table", "-q"}, args...)...)
	cmdutil.FlagQuiet = false
	list, lerr := f.cl.ListSchedules(f.ctx)
	if lerr != nil {
		t.Fatal(lerr)
	}
	id := strings.TrimSpace(out)
	if err == nil || !slices.ContainsFunc(list, func(sc protocol.Schedule) bool { return sc.ID == id && strings.Contains(err.Error(), id) }) {
		t.Fatalf("create -q printed %q with the error %v", out, err)
	}
}

func TestCLICreationStatusKeepsStdoutForTheResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	f := newConversationFixture(t)
	repo, hooks := areaRepo(t), t.TempDir()
	testGit(t, repo, "config", "core.hooksPath", hooks)
	for i, args := range [][]string{{"-o", "json"}, {"-o", "yaml"}, {"-o", "table", "-q"}} {
		key := "k" + strconv.Itoa(i)
		started := filepath.Join(hooks, key)
		// The worktree takes a second, so that the command finds it under way.
		if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\ntouch '"+started+"'\nsleep 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		created := make(chan error, 1)
		go func() {
			_, err := f.cl.CreateWorkspace(f.ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: key, CreateWorktree: true, BranchName: "feat/" + key, IdempotencyKey: key})
			created <- err
		}()
		f.until("the worktree", func() bool { _, err := os.Stat(started); return err == nil })
		out, err := runCLI(t, append([]string{"--host", f.d.Addr()}, append(args, "creation", "status", "workspace", key, "--follow")...)...)
		cmdutil.FlagQuiet = false
		if err != nil || strings.Contains(out, "[workspace "+key+"]") {
			t.Errorf("creation status %v printed %q, %v", args, out, err)
		}
		if err := <-created; err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIPluginUpdatePrintsYAML(t *testing.T) {
	f := newConversationFixture(t)
	out, err := runCLI(t, "--host", f.d.Addr(), "-o", "yaml", "plugin", "update", "--all", "--check")
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Fatalf("plugin update -o yaml without plugins printed %q, %v", out, err)
	}
}

func TestCLIBoardProviderChangeDropsTheOldModel(t *testing.T) {
	c, cl := startAreaDaemon(t, "", tunableProvider{})
	var projects []protocol.Project
	c.run(&projects, "project", "create", areaRepo(t))
	var b protocol.Board
	c.run(&b, "board", "create", "Backlog", "--project", projects[0].ID, "--provider", "demo", "--model", "kaji-fast", "--thinking", "low", "--mode", "plan")
	var cards []protocol.BoardCard
	c.run(&cards, "board", "add", "one", "--board", b.ID, "--prompt", "do one")
	card := func() protocol.BoardCard {
		t.Helper()
		res, err := cl.ListBoardCards(t.Context(), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return res.Cards[0]
	}

	for _, args := range [][]string{
		{"board", "create", "Other", "--project", projects[0].ID, "--provider", "demo", "--model", "none"},
		{"board", "set", "--board", b.ID, "--model", "none"},
		{"board", "add", "two", "--board", b.ID, "--model", "none"},
		{"board", "edit", cards[0].ID, "--board", b.ID, "--model", "none"},
	} {
		c.refused("has no model", args...)
	}
	c.refused("has no mode", "board", "add", "two", "--board", b.ID, "--mode", "bogus")
	c.refused("has no thinking option", "board", "set", "--board", b.ID, "--thinking", "bogus")
	c.refused("unknown provider", "board", "add", "two", "--board", b.ID, "--provider", "nope", "--model", "none")
	c.refused("unknown provider", "board", "add", "two", "--board", b.ID, "--provider", "nope")
	c.refused("unknown provider", "board", "create", "Other", "--project", projects[0].ID, "--provider", "demo/kaji-fast")
	c.refused("unknown provider", "board", "set", "--board", b.ID, "--provider", "nope")
	c.refused("unknown provider", "board", "edit", cards[0].ID, "--board", b.ID, "--provider", "nope")
	if n := len(cards); n != 1 || card().Title != "one" {
		t.Fatalf("refused changes left %d cards", n)
	}

	c.run(&cards, "board", "edit", cards[0].ID, "--board", b.ID, "--model", "kaji-fast", "--mode", "plan")
	c.run(&b, "board", "set", "--board", b.ID, "--provider", "demo")
	if got := card(); got.Model != "kaji-fast" || got.ModeID != "plan" {
		t.Fatalf("naming the same provider changed the card: %+v", got)
	}
	if b.Model != "kaji-fast" || b.ThinkingOptionID != "low" || b.ModeID != "plan" {
		t.Fatalf("naming the same provider changed the board: %+v", b)
	}
	c.run(&b, "board", "set", "--board", b.ID, "--provider", "Tunable")
	if b.Provider != "tunable" || b.Model != "" || b.ThinkingOptionID != "" || b.ModeID != "" {
		t.Fatalf("the board kept the old provider's settings: %+v", b)
	}
	if got := card(); got.Provider != "" || got.Model != "" || got.ModeID != "" {
		t.Fatalf("the card kept the old provider's settings: %+v", got)
	}
	c.run(&b, "board", "set", "--board", b.ID, "--provider", "demo", "--model", "kaji-fast", "--mode", "default")
	if b.Model != "kaji-fast" || b.ModeID != "default" {
		t.Fatalf("settings given with the provider were dropped: %+v", b)
	}

	c.run(&cards, "board", "edit", cards[0].ID, "--board", b.ID, "--model", "kaji-fast", "--mode", "default")
	// The board runs on demo, so this names the provider the card has already.
	c.run(&cards, "board", "edit", cards[0].ID, "--board", b.ID, "--provider", "demo")
	if got := card(); got.Provider != "demo" || got.Model != "kaji-fast" {
		t.Fatalf("naming the board's provider changed the card: %+v", got)
	}
	c.run(&cards, "board", "edit", cards[0].ID, "--board", b.ID, "--provider", "tunable")
	if got := card(); got.Provider != "tunable" || got.Model != "" || got.ModeID != "default" {
		t.Fatalf("the card on another provider: %+v", got)
	}
}
