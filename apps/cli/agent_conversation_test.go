//go:build !js

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/agentcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// conversationFixture is a daemon with a client that checks what the CLI did to it.
type conversationFixture struct {
	t   *testing.T
	ctx context.Context
	d   *server.Daemon
	cl  *client.Client
}

func newConversationFixture(t *testing.T, extra ...providers.Provider) *conversationFixture {
	t.Helper()
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_AGENT_ID", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: extra})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return &conversationFixture{t: t, ctx: ctx, d: d, cl: cl}
}

// ok runs a command that must succeed and decodes its JSON output into out, when given.
func (f *conversationFixture) ok(out any, args ...string) {
	f.t.Helper()
	text := runCLICapture(f.t, f.d.Addr(), args...)
	if out != nil {
		// Fields left out of the answer must not keep what an earlier one set.
		reflect.ValueOf(out).Elem().SetZero()
		if err := json.Unmarshal([]byte(text), out); err != nil {
			f.t.Fatalf("kaji %v printed %q: %v", args, text, err)
		}
	}
}

// fails runs a command that must fail with an error containing want.
func (f *conversationFixture) fails(want string, args ...string) {
	f.t.Helper()
	if err := runCLIError(f.d.Addr(), args...); err == nil || !strings.Contains(err.Error(), want) {
		f.t.Fatalf("kaji %v: error = %v, want %q", args, err, want)
	}
}

// failsWith runs a command that must fail with an error containing want, but still print its JSON result.
func (f *conversationFixture) failsWith(out any, want string, args ...string) {
	f.t.Helper()
	cmdutil.FlagHome, cmdutil.FlagToken, cmdutil.FlagJSONOut, cmdutil.FlagQuiet, cmdutil.FlagNoHeaders = "", "", false, false, false
	text, err := runCLI(f.t, append([]string{"--host", f.d.Addr(), "-o", "json"}, args...)...)
	if err == nil || !strings.Contains(err.Error(), want) {
		f.t.Fatalf("kaji %v: error = %v, want %q", args, err, want)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		f.t.Fatalf("kaji %v printed %q: %v", args, text, err)
	}
}

func (f *conversationFixture) workspaces() int {
	f.t.Helper()
	list, err := f.cl.ListWorkspaces(f.ctx, true)
	if err != nil {
		f.t.Fatal(err)
	}
	return len(list)
}

func (f *conversationFixture) agent(id string) protocol.AgentSnapshot {
	f.t.Helper()
	a, err := f.cl.GetAgent(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

// run starts a demo agent through the CLI and returns its ID.
func (f *conversationFixture) run(args ...string) string {
	f.t.Helper()
	var res struct {
		AgentID string `json:"agentId"`
	}
	f.ok(&res, append([]string{"run", "--provider", "demo"}, args...)...)
	if res.AgentID == "" {
		f.t.Fatalf("run %v returned no agent", args)
	}
	return res.AgentID
}

// runFrom starts an agent as agent parent would, from its own shell.
func (f *conversationFixture) runFrom(parent string, args ...string) string {
	f.t.Helper()
	f.t.Setenv("KAJI_AGENT_ID", parent)
	f.t.Setenv("KAJI_HOST", f.d.WSURL())
	defer func() {
		f.t.Setenv("KAJI_AGENT_ID", "")
		f.t.Setenv("KAJI_HOST", "")
	}()
	cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.FlagQuiet = "", "", false
	out, err := runCLI(f.t, append([]string{"-o", "json", "run"}, args...)...)
	var res struct {
		AgentID string `json:"agentId"`
	}
	if err != nil || json.Unmarshal([]byte(out), &res) != nil || res.AgentID == "" {
		f.t.Fatalf("run %v from %s: %v %s", args, parent, err, out)
	}
	return res.AgentID
}

func (f *conversationFixture) prompts(id string) []protocol.TimelinePrompt {
	f.t.Helper()
	res, err := f.cl.ListTimelinePrompts(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Prompts
}

func (f *conversationFixture) until(what string, cond func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestCLIAgentRewindForkAndSideChat(t *testing.T) {
	f := newConversationFixture(t)
	repo := filepath.Join(t.TempDir(), "app")
	testGit(t, t.TempDir(), "init", "-q", "-b", "main", repo)
	file := filepath.Join(repo, "a.txt")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	write("one\n")
	id := f.run("--cwd", repo, "first prompt")
	write("two\n")
	f.ok(nil, "send", id, "second prompt")
	write("three\n")
	f.ok(nil, "send", id, "third prompt")

	var listed []protocol.TimelinePrompt
	f.ok(&listed, "agent", "prompts", id)
	if want := f.prompts(id); len(listed) != 3 || len(want) != 3 || listed[1].Seq != want[1].Seq || listed[1].Preview != "second prompt" {
		t.Fatalf("prompts = %+v, daemon has %+v", listed, want)
	}
	at := func(i int) string { return strconv.FormatInt(listed[i].Seq, 10) }

	var fork struct {
		AgentID string `json:"agentId"`
	}
	f.ok(&fork, "agent", "fork", id, "--at", at(0), "--title", "Other way")
	if got := f.prompts(fork.AgentID); len(got) != 1 || got[0].Preview != "first prompt" || f.agent(fork.AgentID).Title != "Other way" {
		t.Fatalf("fork %s has prompts %+v", fork.AgentID, got)
	}
	f.fails("--at must be", "agent", "fork", id, "--at", "0")

	f.fails("unknown --mode", "agent", "rewind", id, "--to", at(1), "--mode", "sideways", "-y")
	f.fails("--to must be", "agent", "rewind", id, "--to", "0", "-y")
	f.fails("--to must be", "agent", "rewind", id, "--to", "99999", "-y")

	// A position between two prompts must not cost the running turn or the prompts after it.
	f.ok(nil, "send", id, "--no-wait", "please hang forever")
	f.until("the turn to start", func() bool { return f.agent(id).Status == protocol.AgentStatusRunning && len(f.prompts(id)) == 4 })
	for _, mode := range []string{"conversation", "files", "both"} {
		f.fails("--to must be", "agent", "rewind", id, "--to", strconv.FormatInt(listed[1].Seq+1, 10), "--mode", mode, "-y")
	}
	if a := f.agent(id); a.Status != protocol.AgentStatusRunning || len(f.prompts(id)) != 4 {
		t.Fatalf("refused rewinds left the agent %s with %d prompts", a.Status, len(f.prompts(id)))
	}
	f.ok(nil, "agent", "rewind", id, "--to", strconv.FormatInt(f.prompts(id)[3].Seq, 10), "-y")

	write("four\n")
	f.ok(nil, "agent", "rewind", id, "--to", at(2), "--mode", "files", "-y")
	if got := read(); got != "three" || len(f.prompts(id)) != 3 {
		t.Fatalf("files rewind left %q and %d prompts", got, len(f.prompts(id)))
	}
	f.ok(nil, "agent", "rewind", id, "--to", at(2), "-y")
	if got := read(); got != "three" || len(f.prompts(id)) != 2 {
		t.Fatalf("conversation rewind left %q and %d prompts", got, len(f.prompts(id)))
	}
	f.ok(nil, "agent", "rewind", id, "--to", at(1), "--mode", "both", "-y")
	if got := read(); got != "two" || len(f.prompts(id)) != 1 {
		t.Fatalf("rewinding both left %q and %d prompts", got, len(f.prompts(id)))
	}

	var side struct {
		AgentID string `json:"agentId"`
		Status  string `json:"status"`
	}
	f.ok(&side, "agent", "side-chat", id, "What did it do?")
	if a := f.agent(side.AgentID); side.Status != "idle" || a.SideChatOf != id {
		t.Fatalf("side chat = %+v, agent = %+v", side, a)
	}
	if len(f.prompts(id)) != 1 {
		t.Fatal("the side chat's question went into its parent's conversation")
	}
	var inspected struct {
		SideChatOf string `json:"sideChatOf"`
	}
	f.ok(&inspected, "agent", "inspect", side.AgentID)
	if inspected.SideChatOf != id {
		t.Fatalf("inspect says the side chat belongs to %q", inspected.SideChatOf)
	}
	f.fails("arg(s)", "agent", "side-chat", id)
}

func TestCLIAgentQueue(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "--no-wait", "please hang forever")
	f.until("the turn to start", func() bool { return f.agent(id).TurnStartedAt != nil })
	for _, text := range []string{"msg one", "msg two", "msg three"} {
		f.ok(nil, "send", id, "--no-wait", text)
	}
	texts := func() []string {
		var out []string
		for _, m := range f.agent(id).QueuedMessages {
			out = append(out, m.Text)
		}
		return out
	}
	var queue []protocol.QueuedMessage
	f.ok(&queue, "agent", "queue", "ls", id)
	if len(queue) != 3 || !slices.Equal(texts(), []string{"msg one", "msg two", "msg three"}) {
		t.Fatalf("queue = %+v, daemon has %v", queue, texts())
	}
	f.ok(nil, "agent", "queue", "reorder", id, queue[2].ID)
	if got := texts(); !slices.Equal(got, []string{"msg three", "msg one", "msg two"}) {
		t.Fatalf("after reorder: %v", got)
	}
	f.ok(nil, "agent", "queue", "rm", id, queue[1].ID)
	if got := texts(); !slices.Equal(got, []string{"msg three", "msg one"}) {
		t.Fatalf("after rm: %v", got)
	}
	f.fails("not found", "agent", "queue", "reorder", id, "nosuch")
	if err := runCLIError(f.d.Addr(), "agent", "queue", "send-now", id, "nosuch"); err == nil {
		t.Fatal("sending an unknown message must fail")
	}
	// Sending one now interrupts the hanging turn, after which the rest of the queue follows.
	f.ok(nil, "agent", "queue", "send-now", id, queue[0].ID)
	f.until("the queue to drain", func() bool { return len(f.prompts(id)) == 3 && len(f.agent(id).QueuedMessages) == 0 })
	if p := f.prompts(id); p[1].Preview != "msg one" || p[2].Preview != "msg three" {
		t.Fatalf("prompts were sent as %+v", p)
	}
}

// The answer to another message is not the answer to a message that was withdrawn from the queue.
func TestCLISendEndsWhenItsMessageIsWithdrawn(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "--no-wait", "please hang forever")
	f.until("the turn to start", func() bool { return f.agent(id).TurnStartedAt != nil })
	withdrawn := make(chan error, 1)
	go func() {
		f.until("the message to be queued", func() bool { return len(f.agent(id).QueuedMessages) == 1 })
		mine := f.agent(id).QueuedMessages[0].ID
		a, err := f.cl.SendMessage(f.ctx, protocol.SendAgentMessageRequest{AgentID: id, Text: "the other message"})
		if err == nil {
			_, err = f.cl.RemoveQueuedMessage(f.ctx, id, mine)
		}
		if err == nil {
			_, err = f.cl.SendQueuedMessageNow(f.ctx, id, a.QueuedMessages[len(a.QueuedMessages)-1].ID)
		}
		withdrawn <- err
	}()
	var res agentcmd.WaitResult
	f.failsWith(&res, "withdrawn", "send", id, "the withdrawn message")
	if err := <-withdrawn; err != nil {
		t.Fatal(err)
	}
	if res.Status != "withdrawn" || res.AgentID != id || strings.Contains(res.Message, "the other message") {
		t.Fatalf("send of a withdrawn message = %+v", res)
	}
	f.ok(&res, "wait", id)
	if !strings.Contains(res.Message, "the other message") {
		t.Fatalf("the agent's last answer = %+v", res)
	}
}

// A run for structured output that ends without it leaves an agent behind, which its error names.
func TestCLIStructuredRunNamesItsAgent(t *testing.T) {
	f := newConversationFixture(t)
	err := runCLIError(f.d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "--output-schema", `{"type":"object"}`, "--wait-timeout", "500ms", "please hang forever")
	agents, listErr := f.cl.ListAgents(f.ctx, "", false)
	if listErr != nil || len(agents) != 1 {
		t.Fatalf("agents = %+v, %v", agents, listErr)
	}
	if err == nil || !strings.Contains(err.Error(), "did not finish within") || !strings.Contains(err.Error(), "kaji wait "+agents[0].ID) {
		t.Fatalf("a structured run that takes too long: %v", err)
	}
}

func TestCLIAgentAutoCompact(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "hello")
	var out struct {
		Enabled          bool   `json:"enabled"`
		ThresholdPercent int    `json:"thresholdPercent"`
		Source           string `json:"source"`
	}
	f.ok(&out, "agent", "auto-compact", id, "on", "--threshold", "70")
	if s := f.agent(id).AutoCompact; s == nil || !s.Enabled || s.ThresholdPercent != 70 || !out.Enabled || out.ThresholdPercent != 70 || out.Source != "agent" {
		t.Fatalf("on: %+v, daemon has %+v", out, s)
	}
	f.ok(nil, "agent", "auto-compact", id, "off")
	if s := f.agent(id).AutoCompact; s == nil || s.Enabled {
		t.Fatalf("off: daemon has %+v", s)
	}
	f.ok(&out, "agent", "auto-compact", id, "default")
	if s := f.agent(id).AutoCompact; s != nil || out.Source != "daemon" {
		t.Fatalf("default: %+v, daemon has %+v", out, s)
	}
	f.fails("must be between 50 and 95", "agent", "auto-compact", id, "on", "--threshold", "10")
	f.fails("unknown setting", "agent", "auto-compact", id, "sometimes")
	f.fails("unknown setting", "agent", "auto-compact", id, "sometimes", "--threshold", "70")
	if s := f.agent(id).AutoCompact; s != nil {
		t.Fatalf("a refused setting was stored: %+v", s)
	}
}

func TestCLIAgentMarkReadAndUnread(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "hello")
	ws := f.agent(id).WorkspaceID
	if !f.agent(id).AttentionRequired {
		t.Fatal("a finished agent should be unread")
	}
	f.ok(nil, "agent", "mark-read", id)
	if f.agent(id).AttentionRequired {
		t.Fatal("mark-read left the agent unread")
	}
	f.ok(nil, "agent", "mark-unread", "--workspace", ws)
	if !f.agent(id).AttentionRequired {
		t.Fatal("mark-unread left the workspace read")
	}
	f.ok(nil, "agent", "mark-read", "--workspace", ws)
	if f.agent(id).AttentionRequired {
		t.Fatal("mark-read --workspace left the agent unread")
	}
	f.ok(nil, "agent", "mark-unread", "--workspace", ws)
	f.ok(nil, "agent", "archive", id)
	var marked []struct {
		Status string `json:"status"`
	}
	f.ok(&marked, "agent", "mark-read", id)
	if !f.agent(id).AttentionRequired || len(marked) != 1 || !strings.Contains(marked[0].Status, "still unread") {
		t.Fatalf("mark-read of an archived agent = %+v", marked)
	}
	f.fails("either agent IDs or --workspace", "agent", "mark-read")
	f.fails("either agent IDs or --workspace", "agent", "mark-read", id, "--workspace", ws)
}

func TestCLIAgentSubagents(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "background survey")
	finished := func() string {
		res, err := f.cl.ListProviderSubagents(f.ctx, id, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range res.Subagents {
			if s.Status == protocol.ProviderSubagentCompleted {
				return s.ID
			}
		}
		return ""
	}
	f.until("the provider subagent to finish", func() bool { return finished() != "" })
	sub := finished()
	f.ok(nil, "agent", "subagents", "dismiss", id, sub)
	res, err := f.cl.ListProviderSubagents(f.ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(res.Subagents, func(s protocol.ProviderSubagent) bool { return s.ID == sub }); i < 0 || !res.Subagents[i].Dismissed {
		t.Fatalf("%s is not dismissed: %+v", sub, res.Subagents)
	}

	model := func() protocol.ChildAgentModel {
		cfg, err := f.cl.GetDaemonConfig(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.ChildAgentModel
	}
	f.ok(nil, "agent", "subagents", "model", "demo/kaji-fast", "--thinking", "high")
	if m := model(); m.Provider != "demo" || m.Model != "kaji-fast" {
		t.Fatalf("subagent model = %+v", m)
	}
	child := f.runFrom(id, "--cwd", f.agent(id).Cwd, "child task")
	if a := f.agent(child); a.ParentAgentID != id || a.Model != "kaji-fast" || a.ThinkingOption != "high" {
		t.Fatalf("the child runs %s with thinking %q", a.Model, a.ThinkingOption)
	}
	f.fails("nosuch", "agent", "subagents", "model", "demo/nosuch")
	f.fails("--thinking needs", "agent", "subagents", "model", "--thinking", "high")
	f.fails("--inherit cannot", "agent", "subagents", "model", "demo", "--inherit")
	if m := model(); m.Model != "kaji-fast" {
		t.Fatalf("a refused model was stored: %+v", m)
	}
	f.ok(nil, "agent", "subagents", "model", "--inherit")
	if m := model(); m.Provider != "" || m.Model != "" {
		t.Fatalf("--inherit left %+v", m)
	}
}

func TestCLIAgentPreferences(t *testing.T) {
	f := newConversationFixture(t)
	dir := t.TempDir()
	f.ok(nil, "project", "create", dir)
	f.ok(nil, "agent", "preferences", "--provider", "demo", "--model", "kaji-fast", "--mode", "plan", "--thinking", "high", "--project", dir, "--worktree", "on")
	prefs, err := f.cl.AgentPreferences(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p := prefs.ProviderPreferences["demo"]; prefs.Provider != "demo" || p.Model != "kaji-fast" || p.Mode != "plan" || p.ThinkingByModel["kaji-fast"] != "high" || len(prefs.WorktreeByProject) != 1 {
		t.Fatalf("preferences = %+v", prefs)
	}
	for _, on := range prefs.WorktreeByProject {
		if !on {
			t.Fatal("--worktree on was not stored")
		}
	}
	f.fails("has no mode", "agent", "preferences", "--provider", "demo", "--mode", "nosuch")
	f.fails("has no thinking option", "agent", "subagents", "model", "demo", "--thinking", "nosuch")
	f.fails("need --provider", "agent", "preferences", "--model", "kaji-fast")
	f.fails("go together", "agent", "preferences", "--worktree", "on")
	var shown protocol.AgentPreferences
	f.ok(&shown, "agent", "prefs")
	if shown.Revision != prefs.Revision || shown.ProviderPreferences["demo"].Mode != "plan" {
		t.Fatalf("shown = %+v, want %+v", shown, prefs)
	}
}

// An agent that ended its turn while an agent it started still works is waiting, not done.
func TestCLIAgentWaitingForChild(t *testing.T) {
	f := newConversationFixture(t)
	dir := t.TempDir()
	parent := f.run("--cwd", dir, "hello")
	child := f.runFrom(parent, "--provider", "demo", "--cwd", dir, "--title", "Child", "--no-wait", "please hang forever")
	f.ok(nil, "send", parent, "--no-wait", "coordinate")
	f.until("the parent to wait", func() bool { return f.agent(parent).WaitingOn != nil })

	out, err := runCLI(t, "--host", f.d.WSURL(), "-q", "ls", "--status", "waiting")
	if err != nil || strings.TrimSpace(out) != parent {
		t.Fatalf("ls --status waiting = %q, %v", out, err)
	}
	var inspected struct {
		Status    string                   `json:"status"`
		WaitingOn *protocol.AgentWaitingOn `json:"waitingOn"`
	}
	f.ok(&inspected, "agent", "inspect", parent)
	if inspected.WaitingOn == nil || !slices.Contains(inspected.WaitingOn.AgentIDs, child) {
		t.Fatalf("inspect = %+v, want it to wait for %s", inspected, child)
	}
	var early struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	f.failsWith(&early, "still waits for 1 agent", "wait", parent, "--timeout", "1s")
	if early.Status != "timeout" || !strings.Contains(early.Message, "still waits for 1 agent") {
		t.Fatalf("wait --timeout 1s = %+v", early)
	}

	waited := make(chan struct{})
	go func() {
		defer close(waited)
		time.Sleep(time.Second)
		_ = f.cl.AbortAgent(f.ctx, child)
	}()
	f.ok(nil, "wait", parent, "--timeout", "60s")
	<-waited
	if a := f.agent(parent); a.WaitingOn != nil || a.Status == protocol.AgentStatusRunning {
		t.Fatalf("wait returned while the agent is %s, waiting on %+v", a.Status, a.WaitingOn)
	}
}

// slowProxy forwards to addr and holds back large writes until release is closed, so a move stays in its sending phase.
func slowProxy(t *testing.T, addr string) (proxyAddr string, release chan struct{}) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	release = make(chan struct{})
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", addr)
			if err != nil {
				_ = in.Close()
				continue
			}
			go func() {
				defer in.Close()
				_, _ = io.Copy(in, out)
			}()
			go func() {
				defer out.Close()
				buf := make([]byte, 32<<10)
				total := 0
				for {
					n, err := in.Read(buf)
					if total += n; total > 512<<10 {
						<-release
					}
					if _, werr := out.Write(buf[:n]); err != nil || werr != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String(), release
}

func TestCLIAgentMoves(t *testing.T) {
	f := newConversationFixture(t)
	origin := filepath.Join(t.TempDir(), "app.git")
	testGit(t, t.TempDir(), "init", "-q", "--bare", "-b", "main", origin)
	src, dst := filepath.Join(t.TempDir(), "app"), filepath.Join(t.TempDir(), "app")
	testGit(t, t.TempDir(), "clone", "-q", origin, src)
	testGit(t, src, "commit", "-q", "--allow-empty", "-m", "Start")
	testGit(t, src, "push", "-q", "origin", "HEAD:main")
	testGit(t, t.TempDir(), "clone", "-q", origin, dst)
	big := make([]byte, 4<<20)
	for i, x := 0, uint32(1); i < len(big); i++ {
		// Noise, so that compression does not make the file small.
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		big[i] = byte(x)
	}
	if err := os.WriteFile(filepath.Join(src, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	other, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	_ = runCLICapture(t, other.Addr(), "project", "create", dst)
	proxy, release := slowProxy(t, other.Addr())
	var once bool
	open := func() {
		if !once {
			once = true
			close(release)
		}
	}
	t.Cleanup(open)
	host, err := f.cl.AddHubHost(f.ctx, protocol.ConnectedHost{Name: "Build Server", URL: strings.Replace(other.WSURL(), other.Addr(), proxy, 1)})
	if err != nil {
		t.Fatal(err)
	}

	id := f.run("--cwd", src, "hello")
	f.until("the agent to ask to move", func() bool {
		f.ok(nil, "send", id, "wrap up and continue on Build Server")
		return f.agent(id).MoveProposal != nil
	})
	f.ok(nil, "agent", "moves", "dismiss", id)
	if p := f.agent(id).MoveProposal; p != nil {
		t.Fatalf("dismiss left %+v", p)
	}
	f.fails("has not asked to move", "agent", "moves", "dismiss", id)

	// A move to a host whose link is not up yet is refused.
	online := func(name string) {
		t.Helper()
		f.until(name+" to be online", func() bool {
			hosts, err := f.cl.ListHubHosts(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			return slices.ContainsFunc(hosts, func(h protocol.ConnectedHost) bool { return h.Name == name && h.Status == "online" })
		})
	}
	online("Build Server")
	mv, err := f.cl.StartAgentMove(f.ctx, protocol.AgentMoveRequest{AgentID: id, HostID: host.ID, Mode: protocol.AgentMoveModeCopy})
	if err != nil {
		t.Fatal(err)
	}
	phase := func() string {
		var list []protocol.AgentMoveSnapshot
		f.ok(&list, "agent", "moves", "ls")
		if len(list) != 1 || list[0].ID != mv.ID {
			t.Fatalf("moves ls = %+v, want %s", list, mv.ID)
		}
		return list[0].Phase
	}
	f.until("the move to send", func() bool { return phase() == protocol.AgentMoveSending })
	f.ok(nil, "agent", "moves", "cancel", mv.ID)
	open()
	f.until("the move to end", func() bool { return phase() == protocol.AgentMoveCanceled })
	f.fails("not running", "agent", "moves", "cancel", mv.ID)
	var there []map[string]any
	if err := json.Unmarshal([]byte(runCLICapture(t, other.Addr(), "ls", "-a")), &there); err != nil || len(there) != 0 {
		t.Fatalf("a canceled copy arrived: %+v, %v", there, err)
	}

	// The command that started a copy must not end as if it had arrived.
	if err := f.cl.RemoveHubHost(f.ctx, host.ID); err != nil {
		t.Fatal(err)
	}
	proxy, release = slowProxy(t, other.Addr())
	var released sync.Once
	reopen := func() { released.Do(func() { close(release) }) }
	defer reopen()
	if _, err = f.cl.AddHubHost(f.ctx, protocol.ConnectedHost{Name: "Second Server", URL: strings.Replace(other.WSURL(), other.Addr(), proxy, 1)}); err != nil {
		t.Fatal(err)
	}
	online("Second Server")
	copied := make(chan error, 1)
	go func() { copied <- runCLIError(f.d.Addr(), "agent", "copy", id, "--to", "Second Server") }()
	f.until("the second copy to send", func() bool {
		select {
		case err := <-copied:
			t.Fatalf("the copy ended before it was sent: %v", err)
		default:
		}
		list, err := f.cl.ListAgentMoves(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list, func(m protocol.AgentMoveSnapshot) bool { return m.ID != mv.ID && m.Phase == protocol.AgentMoveSending })
		return i >= 0 && f.cl.CancelAgentMove(f.ctx, list[i].ID) == nil
	})
	reopen()
	if err := <-copied; err == nil || !strings.Contains(err.Error(), "was canceled") {
		t.Fatalf("a canceled copy ended with %v", err)
	}
}

// A script must be able to tell an answer from a turn that failed, was stopped or is still going on.
func TestCLIFailedTurnsExitWithAnError(t *testing.T) {
	f := newConversationFixture(t)
	dir := t.TempDir()
	var run agentcmd.RunResult
	f.failsWith(&run, "turn failed", "run", "--provider", "demo", "--cwd", dir, "usage limit")
	if run.Status != "error" || run.Error == "" || run.AgentID == "" {
		t.Fatalf("run = %+v", run)
	}
	id := f.run("--cwd", dir, "beta")
	var res agentcmd.WaitResult
	f.failsWith(&res, "turn failed", "send", id, "usage limit")
	if res.Status != "error" || res.Message == "" {
		t.Fatalf("send = %+v", res)
	}
	f.failsWith(&res, "turn failed", "wait", id)
	f.failsWith(&res, "turn failed", "agent", "side-chat", id, "usage limit")

	id = f.run("--cwd", dir, "beta")
	f.ok(nil, "send", id, "--no-wait", "please hang forever")
	f.failsWith(&res, "did not finish within", "wait", id, "--timeout", "1s")
	if res.Status != "timeout" {
		t.Fatalf("wait = %+v", res)
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		time.Sleep(time.Second)
		_ = f.cl.AbortAgent(f.ctx, id)
	}()
	f.failsWith(&res, "was stopped", "wait", id, "--timeout", "60s")
	<-stopped
	if res.Status != "canceled" || strings.Contains(res.Message, "beta") {
		t.Fatalf("wait for a stopped turn = %+v", res)
	}

	// The daemon reads a wait of 0 ms as its own default, so less than one is not cut to that.
	f.ok(nil, "send", id, "--no-wait", "please hang forever")
	f.failsWith(&res, "did not finish within", "wait", id, "--timeout", "900us")
	if res.Status != "timeout" || res.AgentID != id {
		t.Fatalf("a wait of less than a millisecond = %+v", res)
	}
	stopped = make(chan struct{})
	go func() {
		defer close(stopped)
		f.until("the message to be queued", func() bool { return len(f.agent(id).QueuedMessages) == 1 })
		_ = f.cl.AbortAgent(f.ctx, id)
	}()
	f.failsWith(&res, "still in its queue", "send", id, "after the stop")
	<-stopped
	queue := f.agent(id).QueuedMessages
	if res.Status != "queued" || len(queue) != 1 || !strings.Contains(res.Message, "kaji agent queue send-now "+id+" "+queue[0].ID) {
		t.Fatalf("send to an agent that was stopped = %+v, queue %+v", res, queue)
	}
	f.ok(nil, "agent", "queue", "send-now", id, queue[0].ID)
	f.ok(&res, "wait", id)
	if !strings.Contains(res.Message, "after the stop") {
		t.Fatalf("the reply to the queued message = %+v", res)
	}
	f.ok(&res, "send", id, "overflow context")
	if res.Status != "idle" || !strings.Contains(res.Message, "overflow context") {
		t.Fatalf("the reply to a prompt that overflowed = %+v", res)
	}
}

func TestCLIRunIsRefusedBeforeItCreatesAnything(t *testing.T) {
	f := newConversationFixture(t)
	repo := filepath.Join(t.TempDir(), "app")
	testGit(t, t.TempDir(), "init", "-q", "-b", "main", repo)
	testGit(t, repo, "commit", "-q", "--allow-empty", "-m", "Start")
	cfg, err := f.cl.GetDaemonConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]protocol.ProviderUserConf{}
	}
	cfg.Providers["claude"] = protocol.ProviderUserConf{Disabled: true}
	if _, err := f.cl.SetDaemonConfig(f.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	before := f.workspaces()
	for want, args := range map[string][]string{
		"unknown provider":       {"--provider", "nope", "--worktree", "feat/leak"},
		"disabled in settings":   {"--provider", "claude", "--worktree", "feat/leak"},
		"not installed":          {"--provider", "kaji", "--worktree", "feat/leak"},
		"has no model":           {"--provider", "demo/none"},
		"has no mode":            {"--provider", "demo", "--mode", "bogus"},
		"has no thinking option": {"--provider", "demo", "--thinking", "bogus"},
		"unknown agent profile":  {"--profile", "nope"},
		"nosuch":                 {"--provider", "demo", "--new-workspace", "worktree", "--worktree-mode", "checkout-branch", "--branch", "nosuch"},
	} {
		f.fails(want, append([]string{"run", "--cwd", repo, "hello"}, args...)...)
	}
	f.fails("unknown provider", "pr", "checkout", "7", "--cwd", repo, "--prompt", "hello", "--provider", "nope")
	f.fails("disabled in settings", "pr", "checkout", "7", "--cwd", repo, "--prompt", "hello")
	for want, agent := range map[string]string{
		"lane 2: unknown provider":                "nope",
		"lane 2: provider \"claude\" is disabled": "claude",
		"not installed":                           "kaji",
		"has no model":                            "demo/none",
		"has no mode":                             "demo,mode=bogus",
	} {
		f.fails(want, "arena", "launch", "hello", "--cwd", repo, "--agent", "demo", "--agent", agent)
	}
	plain := t.TempDir()
	missing := filepath.Join(plain, "nosuch")
	f.fails("not a Git repository", "worktree", "create", "--cwd", plain, "--branch", "b5")
	f.fails("does not exist", "worktree", "create", "--cwd", missing, "--branch", "b5")
	f.fails("not a Git repository", "run", "--provider", "demo", "--cwd", plain, "--worktree", "feat/zz", "hello")
	f.fails("not a Git repository", "workspace", "create", "--path", plain, "--isolation", "worktree", "--new-branch", "b4")
	f.fails("does not exist", "run", "--provider", "demo", "--cwd", missing, "hello")
	f.fails("does not exist", "run", "--provider", "demo", "--cwd", missing, "--worktree", "feat/zz", "hello")
	f.fails("does not exist", "workspace", "create", "--path", missing)
	if n := f.workspaces(); n != before {
		t.Fatalf("refused runs left %d workspaces", n-before)
	}
	if branches := testGit(t, repo, "branch", "--format", "%(refname:short)"); branches != "main" {
		t.Fatalf("refused runs left the branches %q", branches)
	}
	id := f.run("--cwd", repo, "--worktree", "feat/leak", "hello")
	if a := f.agent(id); a.Cwd == repo {
		t.Fatalf("the corrected run works in %s", a.Cwd)
	}
}

func TestCLIRunDirectoryAndKey(t *testing.T) {
	f := newConversationFixture(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	want, err := filepath.Abs("sub")
	if err != nil {
		t.Fatal(err)
	}
	lead := f.run("--cwd", ".", "hello")
	if child := f.agent(f.runFrom(lead, "--cwd", "sub", "hello")); child.Cwd != want {
		t.Fatalf("the subagent works in %q, want %q", child.Cwd, want)
	}
	ws := f.agent(lead).WorkspaceID
	if a := f.agent(f.run("--workspace", ws, "--cwd", "sub", "hello")); a.WorkspaceID != ws || a.Cwd != want {
		t.Fatalf("run --workspace --cwd works in %q, want %q", a.Cwd, want)
	}
	f.fails("does not exist", "run", "--provider", "demo", "--workspace", ws, "--cwd", "nosuch", "hello")
	if a := f.agent(f.run("--workspace", ws, "hello")); a.Cwd != f.agent(lead).Cwd {
		t.Fatalf("run --workspace works in %q", a.Cwd)
	}

	first := f.run("--cwd", "sub", "--idempotency-key", "k1", "idem")
	if again := f.run("--cwd", "sub", "--idempotency-key", "k1", "idem"); again != first || len(f.prompts(first)) != 1 {
		t.Fatalf("the same key ran %s and %s, with %d prompts", first, again, len(f.prompts(first)))
	}
}

func TestCLIScheduleChecksWhatItRuns(t *testing.T) {
	f := newConversationFixture(t)
	dir := filepath.Join(t.TempDir(), "work")
	create := func(args ...string) []string {
		return append([]string{"schedule", "create", "hello", "--every", "1h", "--cwd", dir}, args...)
	}
	f.fails("does not exist", create("--provider", "demo")...)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f.fails("unknown provider", create("--provider", "nope")...)
	f.fails("has no model", create("--provider", "demo/none")...)
	f.fails("has no mode", create("--provider", "demo", "--mode", "bogus")...)
	f.fails("has no thinking option", create("--provider", "demo", "--thinking", "bogus")...)
	var sc protocol.Schedule
	f.ok(&sc, create("--provider", "demo")...)
	f.fails("has no model", "schedule", "update", sc.ID, "--model", "none")
	f.fails("has no thinking option", "schedule", "update", sc.ID, "--thinking", "bogus")
	f.ok(&sc, "schedule", "update", sc.ID, "--thinking", "high")
	if sc.ThinkingOption != "high" {
		t.Fatalf("thinking after the update = %q", sc.ThinkingOption)
	}
	f.ok(&sc, "schedule", "update", sc.ID, "--thinking", "")
	if sc.ThinkingOption != "" {
		t.Fatalf("thinking after it was cleared = %q", sc.ThinkingOption)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	f.fails("no longer exists", "schedule", "run-once", sc.ID)
	f.until("the schedule to end", func() bool {
		var list []protocol.Schedule
		f.ok(&list, "schedule", "ls")
		return len(list) == 1 && list[0].Completed
	})
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f.ok(&sc, "schedule", "update", sc.ID, "--cwd", dir)
	if sc.Completed || sc.NextRunAt == nil {
		t.Fatalf("the schedule whose directory is back = %+v", sc)
	}
	f.ok(&sc, "schedule", "update", sc.ID, "--cwd", t.TempDir())
	if sc.Completed || sc.NextRunAt == nil {
		t.Fatalf("the corrected schedule = %+v", sc)
	}
}

func TestCLIListShowsTheActivity(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "--no-wait", "please hang forever")
	f.until("the turn to wait for its command", func() bool { return protocol.AgentActivity(f.agent(id)) == protocol.ActivityWaiting })
	var listed []struct{ Status, Activity string }
	f.ok(&listed, "ls")
	if len(listed) != 1 || listed[0].Status != "running" || listed[0].Activity != "waiting" {
		t.Fatalf("while the command runs ls lists %+v", listed)
	}
	if out, err := runCLI(t, "--host", f.d.Addr(), "-o", "table", "ls"); err != nil || !strings.Contains(out, "ACTIVITY") || !strings.Contains(out, "waiting") {
		t.Fatalf("ls = %q, %v", out, err)
	}
	if err := f.cl.AbortAgent(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	f.until("the turn to end", func() bool { return f.agent(id).Status == protocol.AgentStatusIdle })
	f.ok(&listed, "ls")
	if len(listed) != 1 || listed[0].Activity != "idle" {
		t.Fatalf("after the turn ls lists %+v", listed)
	}
	var inspected struct{ Activity string }
	f.ok(&inspected, "agent", "inspect", id)
	if inspected.Activity != "idle" {
		t.Fatalf("inspect says %q", inspected.Activity)
	}
}
