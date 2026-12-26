//go:build unix && !ios && !android

package agentworker_test

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestMain lets the test binary stand in for the kaji CLI's worker command and for the claude CLI.
func TestMain(m *testing.M) {
	switch {
	case os.Getenv("KAJI_FAKE_CLAUDE") == "1":
		fakeClaude()
		return
	case os.Getenv("KAJI_FAKE_HARNESS") != "":
		fakeHarness(os.Getenv("KAJI_FAKE_HARNESS"))
		return
	case len(os.Args) > 1 && os.Args[1] == "_agent-worker":
		var opts agentworker.Options
		fs := flag.NewFlagSet("_agent-worker", flag.ExitOnError)
		fs.StringVar(&opts.SessionID, "session", "", "")
		fs.StringVar(&opts.SocketPath, "socket", "", "")
		fs.StringVar(&opts.MetaPath, "meta", "", "")
		fs.StringVar(&opts.Build, "build", "", "")
		_ = fs.Parse(os.Args[2:])
		opts.IdleExit = 3 * time.Second
		if err := agentworker.Run(opts); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	os.Exit(m.Run())
}

// fakeClaude is an interactive stream-json Claude whose turns wait for files in the working directory: "steps" says one thing before and one after go-<prompt>, "ask" asks for a permission, "background" ends its turn and starts another one by itself at go-wake.
func fakeClaude() {
	enc := json.NewEncoder(os.Stdout)
	var mu sync.Mutex
	emit := func(v map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		v["session_id"] = "sess-1"
		_ = enc.Encode(v)
	}
	say := func(text string) {
		emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}})
	}
	result := func() {
		emit(map[string]any{"type": "result", "subtype": "success", "total_cost_usd": 0.01, "usage": map[string]any{"input_tokens": 10, "output_tokens": 2}})
	}
	interrupted := make(chan struct{}, 1)
	wait := func(name string) bool {
		for {
			select {
			case <-interrupted:
				emit(map[string]any{"type": "result", "subtype": "error_during_execution"})
				return false
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := os.Stat(name); err == nil {
				return true
			}
		}
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	defer func() {
		// "slow-exit" makes it take a moment to end its background shells, which it only does when it is terminated.
		if _, err := os.Stat("slow-exit"); err == nil {
			<-term
			time.Sleep(300 * time.Millisecond)
			_ = os.WriteFile("cleaned-up", nil, 0o600)
		}
	}()
	answers := make(chan string, 1)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var msg map[string]any
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg["type"] {
		case "control_request":
			emit(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": msg["request_id"]}})
			interrupted <- struct{}{}
		case "control_response":
			resp, _ := msg["response"].(map[string]any)
			inner, _ := resp["response"].(map[string]any)
			behavior, _ := inner["behavior"].(string)
			answers <- behavior
		case "user":
			m, _ := msg["message"].(map[string]any)
			prompt := fmt.Sprint(m["content"])
			go func() {
				emit(map[string]any{"type": "system", "subtype": "init"})
				switch {
				case strings.HasPrefix(prompt, "ask"):
					emit(map[string]any{"type": "control_request", "request_id": "req-1", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Bash", "input": map[string]any{"command": "make"}}})
					say("answered " + <-answers)
				case strings.HasPrefix(prompt, "steps"):
					say("before ")
					emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": "tool-1", "name": "Bash", "input": map[string]any{"command": "ls"}}}}})
					if !wait("go-steps") {
						return
					}
					emit(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tool-1", "content": "main.go"}}}})
					say(fmt.Sprintf("after pid %d", os.Getpid()))
				case strings.HasPrefix(prompt, "background"):
					say("started")
					result()
					wait("go-wake")
					say("woke up")
				default:
					say(fmt.Sprintf("%s pid %d", prompt, os.Getpid()))
				}
				result()
			}()
		}
	}
}

type fixture struct {
	t    *testing.T
	home string
	cwd  string
	// addr stays the same across restarts: it is part of the MCP address Claude was started with.
	addr string
	// bin is the executable the daemon starts workers with.
	bin string
	d   *server.Daemon
	cl  *client.Client
	ctx context.Context
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Socket paths are short; t.TempDir's are not.
	home, err := os.MkdirTemp("/tmp", "kaji-test-")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "kaji")
	if err := os.WriteFile(bin, fmt.Appendf(nil, "#!/bin/sh\nexec %q \"$@\"\n", exe), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(home, "claude")
	if err := os.WriteFile(script, fmt.Appendf(nil, "#!/bin/sh\nKAJI_FAKE_CLAUDE=1 exec %q \"$@\"\n", exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), fmt.Appendf(nil, "providers:\n  claude:\n    binary_path: %s\n%s", script, writeHarnesses(t, home, exe)), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	f := &fixture{t: t, home: home, cwd: t.TempDir(), addr: addr, bin: bin, ctx: ctx}
	t.Cleanup(func() {
		f.stop()
		cancel()
		for _, pid := range f.workers() {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		for range 100 {
			if len(f.workers()) == 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		_ = os.RemoveAll(home)
	})
	f.start()
	return f
}

// workers lists the PIDs of the workers that registered themselves.
func (f *fixture) workers() []int {
	files, _ := filepath.Glob(filepath.Join(f.home, "agent-workers", "*.json"))
	var pids []int
	for _, name := range files {
		var meta struct{ PID int }
		if b, err := os.ReadFile(name); err == nil && json.Unmarshal(b, &meta) == nil {
			pids = append(pids, meta.PID)
		}
	}
	return pids
}

func (f *fixture) start() {
	f.t.Helper()
	f.awaitFreeAddr()
	d, err := server.Start(server.Options{HomeDir: f.home, ListenAddr: f.addr, WorkerBinary: f.bin})
	if err != nil {
		f.t.Fatalf("start daemon: %v", err)
	}
	f.d = d
	f.cl = client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := f.cl.Connect(f.ctx); err != nil {
		f.t.Fatalf("connect: %v", err)
	}
}

// awaitFreeAddr waits until nothing answers on the daemon's address. The tests run in parallel, so a process another one is forking holds a copy of the closed listener until it execs. A trial listener could be copied the same way, so this dials.
func (f *fixture) awaitFreeAddr() {
	f.t.Helper()
	for range 500 {
		conn, err := net.DialTimeout("tcp", f.addr, time.Second)
		if err != nil {
			return
		}
		_ = conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	f.t.Fatalf("%s is still in use", f.addr)
}

func (f *fixture) stop() {
	if f.d != nil {
		f.cl.Close()
		f.d.Close()
		f.d = nil
	}
}

func (f *fixture) restart() {
	f.t.Helper()
	f.stop()
	f.start()
}

func (f *fixture) release(name string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.cwd, name), nil, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) session(prompt string) string {
	f.t.Helper()
	return f.sessionOf("claude", prompt)
}

func (f *fixture) send(id, text string) {
	f.t.Helper()
	if _, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: text}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) sessionOf(provider, prompt string) string {
	f.t.Helper()
	a, err := f.cl.CreateSession(f.ctx, protocol.CreateSessionRequest{Cwd: f.cwd, Config: protocol.SessionConfig{Provider: provider}, Prompt: prompt})
	if err != nil {
		f.t.Fatalf("create session: %v", err)
	}
	return a.ID
}

func (f *fixture) await(id, what string, ok func(protocol.SessionSnapshot) bool) protocol.SessionSnapshot {
	f.t.Helper()
	var last protocol.SessionSnapshot
	for range 1000 {
		a, err := f.cl.GetSession(f.ctx, id)
		if err == nil {
			if last = a; ok(a) {
				return a
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.t.Fatalf("timed out waiting for %s; session is %s (%s), timeline %v", what, last.Status, last.LastError, f.lines(id))
	return last
}

func idle(a protocol.SessionSnapshot) bool { return a.Status == protocol.SessionStatusIdle }

// lines renders the timeline without process IDs.
func (f *fixture) lines(id string) []string {
	f.t.Helper()
	page, err := f.cl.FetchTimeline(f.ctx, protocol.FetchTimelineRequest{SessionID: id})
	if err != nil {
		f.t.Fatalf("timeline: %v", err)
	}
	var out []string
	for _, r := range page.Rows {
		it := r.Item
		switch it.Type {
		case protocol.TimelineToolCall:
			out = append(out, fmt.Sprintf("tool %s %s", it.CallID, it.ToolStatus))
		default:
			text, _, _ := strings.Cut(it.Text, " pid ")
			out = append(out, fmt.Sprintf("%s: %s", it.Type, text))
		}
		if it.Streaming {
			out[len(out)-1] += " (streaming)"
		}
	}
	return out
}

// expect waits for the timeline to be want: after a restart the daemon replays the turn's events, and until then a finished message can show as streaming.
func (f *fixture) expect(id string, want ...string) {
	f.t.Helper()
	var got []string
	for range 250 {
		if got = f.lines(id); slices.Equal(got, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.t.Fatalf("timeline:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
}

func (f *fixture) awaitLines(id string, n int) {
	f.t.Helper()
	f.await(id, fmt.Sprintf("%d rows", n), func(protocol.SessionSnapshot) bool { return len(f.lines(id)) >= n })
}

var stepsDone = []string{"user_message: steps", "assistant_message: before ", "tool tool-1 completed", "assistant_message: after"}

func TestTurnGoesOnAcrossARestart(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	before := f.workers()
	f.restart()
	a, err := f.cl.GetSession(f.ctx, id)
	if err != nil || a.Status != protocol.SessionStatusRunning {
		t.Fatalf("the session must still be running after the restart: %s %v", a.Status, err)
	}
	f.expect(id, "user_message: steps", "assistant_message: before ", "tool tool-1 running")
	f.release("go-steps")
	f.await(id, "the turn to end", idle)
	f.expect(id, stepsDone...)
	if after := f.workers(); len(before) != 1 || len(after) != 1 || before[0] != after[0] {
		t.Fatalf("the turn must stay in its worker: %v then %v", before, after)
	}

	// The next turn continues in the same Claude process.
	page, _ := f.cl.FetchTimeline(f.ctx, protocol.FetchTimelineRequest{SessionID: id})
	_, pid, _ := strings.Cut(page.Rows[len(page.Rows)-1].Item.Text, " pid ")
	if _, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: "next"}); err != nil {
		t.Fatal(err)
	}
	f.await(id, "the next turn", func(a protocol.SessionSnapshot) bool { return idle(a) && a.LastAssistantText == "next pid "+pid })
}

func TestTurnThatEndedWithoutADaemonIsSettledOnce(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	if _, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: "queued"}); err != nil {
		t.Fatal(err)
	}
	f.stop()
	f.release("go-steps")
	time.Sleep(500 * time.Millisecond)
	f.start()
	want := append(append([]string(nil), stepsDone...), "user_message: queued", "assistant_message: queued")
	f.await(id, "the queued prompt", func(a protocol.SessionSnapshot) bool { return idle(a) && len(f.lines(id)) >= len(want) })
	f.expect(id, want...)
	f.restart()
	f.await(id, "the agent to load", idle)
	f.expect(id, want...)
}

func TestPermissionRequestSurvivesARestart(t *testing.T) {
	f := newFixture(t)
	id := f.session("ask")
	pending := func(a protocol.SessionSnapshot) bool { return len(a.PendingPermissions) == 1 }
	first := f.await(id, "the permission request", pending).PendingPermissions[0]
	f.restart()
	again := f.await(id, "the permission request after the restart", pending).PendingPermissions[0]
	if again.ID != first.ID || again.Command != "make" {
		t.Fatalf("the same request must be shown again: %+v then %+v", first, again)
	}
	if err := f.cl.ResolvePermission(f.ctx, protocol.PermissionResponseRequest{SessionID: id, PermissionID: again.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	f.await(id, "the turn to end", idle)
	f.expect(id, "user_message: ask", "assistant_message: answered allow")
}

func TestCancelAfterARestart(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	f.restart()
	if err := f.cl.AbortSession(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	f.await(id, "the turn to stop", idle)
}

func TestTurnClaudeStartedWithoutADaemonIsDelivered(t *testing.T) {
	f := newFixture(t)
	id := f.session("background")
	f.await(id, "the first turn", func(a protocol.SessionSnapshot) bool { return idle(a) && len(f.lines(id)) == 2 })
	f.stop()
	f.release("go-wake")
	time.Sleep(500 * time.Millisecond)
	f.start()
	f.await(id, "the autonomous turn", func(a protocol.SessionSnapshot) bool { return idle(a) && len(f.lines(id)) >= 3 })
	f.expect(id, "user_message: background", "assistant_message: started", "assistant_message: woke up")
}

func TestWorkerEndsWithItsSession(t *testing.T) {
	f := newFixture(t)
	id := f.session("hello")
	f.await(id, "the turn", idle)
	if len(f.workers()) != 1 {
		t.Fatalf("want one worker, got %v", f.workers())
	}
	if err := f.cl.DeleteSession(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if len(f.workers()) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the worker of a deleted agent kept running")
}

func TestNextTurnRunsOnTheNewBuild(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	old := f.workers()[0]
	f.stop()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(f.bin, later, later); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.release("go-steps")
	f.await(id, "the turn to end", idle)
	f.expect(id, stepsDone...)
	if got := f.workers(); len(got) != 1 || got[0] != old {
		t.Fatalf("the running turn must end in the worker it started in, %d: %v", old, got)
	}
	if _, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: "next"}); err != nil {
		t.Fatal(err)
	}
	f.await(id, "the next turn", func(a protocol.SessionSnapshot) bool { return idle(a) && len(f.lines(id)) == len(stepsDone)+2 })
	if got := f.workers(); len(got) != 1 || got[0] == old {
		t.Fatalf("the next turn must run in a worker of the new build: %v", got)
	}
}

func TestTurnFailsWhenItsWorkerDies(t *testing.T) {
	f := newFixture(t)
	id := f.session("steps")
	f.awaitLines(id, 3)
	if err := syscall.Kill(f.workers()[0], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	a := f.await(id, "the turn to fail", func(a protocol.SessionSnapshot) bool { return a.Status == protocol.SessionStatusError })
	if !strings.Contains(a.LastError, "worker process ended unexpectedly") {
		t.Fatalf("error: %s", a.LastError)
	}
	if _, err := f.cl.SendMessage(f.ctx, protocol.SendSessionMessageRequest{SessionID: id, Text: "next"}); err != nil {
		t.Fatal(err)
	}
	f.await(id, "the next turn", idle)
}

// A worker, and the agent in it, keep the environment they started with, so the next turn after a change of the proxy needs a new one.
func TestNextTurnRunsWithTheNewProxy(t *testing.T) {
	f := newFixture(t)
	id := f.session("first")
	f.await(id, "the first turn", idle)
	before := f.workers()
	cfg, err := f.cl.GetDaemonConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Proxy.URL = "http://127.0.0.1:7890"
	if _, err := f.cl.SetDaemonConfig(f.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	f.send(id, "second")
	f.await(id, "the second turn", func(a protocol.SessionSnapshot) bool { return idle(a) && strings.HasPrefix(a.LastAssistantText, "second pid") })
	if after := f.workers(); len(before) != 1 || len(after) != 1 || before[0] == after[0] {
		t.Fatalf("the worker must be a new one: %v then %v", before, after)
	}
}
