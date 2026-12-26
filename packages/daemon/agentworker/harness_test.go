//go:build unix && !ios && !android

package agentworker_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type obj = map[string]any

// fakeHarness speaks the protocol of the harness kind ("codex", "acp" or "pi"). Its turns follow fakeClaude's: "steps" says one thing before and one after go-steps, "ask" asks for a permission, "steer" waits for a message, "outage" fails halfway as if the model's service were down and does "steps" when it is asked to go on, and anything else is repeated with the session it ran in.
func fakeHarness(kind string) {
	h := &harness{enc: json.NewEncoder(os.Stdout), session: "sess-1", answers: make(chan string, 1), steered: make(chan string, 1)}
	handle := map[string]func(obj){"codex": h.codex, "acp": h.acp, "pi": h.pi}[kind]
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var msg obj
		if json.Unmarshal(sc.Bytes(), &msg) == nil {
			handle(msg)
		}
	}
}

type harness struct {
	mu      sync.Mutex
	enc     *json.Encoder
	session string
	answers chan string
	steered chan string
}

func (h *harness) emit(v obj) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = h.enc.Encode(v)
}

func (h *harness) reply(msg obj, result obj) {
	h.emit(obj{"jsonrpc": "2.0", "id": msg["id"], "result": result})
}

// turn runs one prompt with a protocol's ways to speak, to show a tool call and to ask for a permission.
func (h *harness) turn(prompt string, say func(string), tool func(done bool), ask func()) error {
	switch {
	case prompt == "outage":
		say("half")
		return errors.New("unexpected status 503 Service Unavailable")
	case strings.HasPrefix(prompt, "steps"), strings.HasPrefix(prompt, "The last request to the model failed"):
		say("before ")
		tool(false)
		for {
			if _, err := os.Stat("go-steps"); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		tool(true)
		say("after")
	case strings.HasPrefix(prompt, "ask"):
		ask()
		say("answered " + <-h.answers)
	case strings.HasPrefix(prompt, "steer"):
		say("waiting ")
		say("got " + <-h.steered)
	default:
		say(prompt + " in " + h.session)
	}
	return nil
}

func at(v any, path ...string) any {
	for _, k := range path {
		m, _ := v.(obj)
		v = m[k]
	}
	return v
}

func promptText(blocks any) string {
	list, _ := blocks.([]any)
	var texts []string
	for _, b := range list {
		texts = append(texts, fmt.Sprint(at(b, "text")))
	}
	return texts[len(texts)-1]
}

func (h *harness) codex(msg obj) {
	notify := func(method string, params obj) { h.emit(obj{"jsonrpc": "2.0", "method": method, "params": params}) }
	thread := func() { h.reply(msg, obj{"thread": obj{"id": h.session}}) }
	params := msg["params"]
	switch msg["method"] {
	case nil:
		h.answers <- fmt.Sprint(at(msg, "result", "decision"))
	case "initialize":
		h.reply(msg, obj{"userAgent": "codex/0.150.0"})
	case "thread/start", "thread/read":
		thread()
	case "thread/resume":
		if _, err := os.Stat("go-forget"); err == nil {
			h.emit(obj{"jsonrpc": "2.0", "id": msg["id"], "error": obj{"code": -32600, "message": "no rollout found for thread id sess-1"}})
			return
		}
		h.session = fmt.Sprint(at(params, "threadId"))
		thread()
	case "thread/fork", "thread/rollback":
		h.session = "sess-rewound"
		thread()
	case "thread/compact/start":
		h.reply(msg, obj{})
		notify("item/completed", obj{"item": obj{"type": "contextCompaction", "id": "c-1"}})
	case "turn/steer":
		h.reply(msg, obj{})
		h.steered <- promptText(at(params, "input"))
	case "turn/start":
		h.reply(msg, obj{"turn": obj{"id": "t-1"}})
		go func() {
			err := h.turn(promptText(at(params, "input")),
				func(text string) { notify("item/agentMessage/delta", obj{"delta": text}) },
				func(done bool) {
					item := obj{"type": "commandExecution", "id": "tool-1", "command": "ls"}
					if !done {
						notify("item/started", obj{"item": item})
						return
					}
					item["exitCode"] = 0
					notify("item/completed", obj{"item": item})
				},
				func() {
					h.emit(obj{"jsonrpc": "2.0", "id": "p-1", "method": "item/commandExecution/requestApproval", "params": obj{"itemId": "tool-1", "command": "make"}})
				})
			if err != nil {
				notify("turn/completed", obj{"turn": obj{"id": "t-1", "status": "failed", "error": obj{"message": err.Error()}}})
				return
			}
			notify("turn/completed", obj{"turn": obj{"id": "t-1", "status": "completed"}})
		}()
	}
}

func (h *harness) acp(msg obj) {
	update := func(u obj) {
		h.emit(obj{"jsonrpc": "2.0", "method": "session/update", "params": obj{"sessionId": h.session, "update": u}})
	}
	params := msg["params"]
	switch msg["method"] {
	case nil:
		h.answers <- fmt.Sprint(at(msg, "result", "outcome", "optionId"))
	case "initialize":
		h.reply(msg, obj{"protocolVersion": 1, "agentCapabilities": obj{"loadSession": true}})
	case "session/new", "session/load":
		h.reply(msg, obj{"sessionId": h.session})
		update(obj{"sessionUpdate": "available_commands_update", "availableCommands": []obj{{"name": "from-session", "description": "Seen in a turn"}}})
	case "session/prompt":
		go func() {
			_ = h.turn(promptText(at(params, "prompt")),
				func(text string) {
					update(obj{"sessionUpdate": "agent_message_chunk", "content": obj{"type": "text", "text": text}})
				},
				func(done bool) {
					if !done {
						update(obj{"sessionUpdate": "tool_call", "toolCallId": "tool-1", "title": "ls", "status": "in_progress"})
						return
					}
					update(obj{"sessionUpdate": "tool_call_update", "toolCallId": "tool-1", "title": "ls", "status": "completed"})
				},
				func() {
					h.emit(obj{"jsonrpc": "2.0", "id": "p-1", "method": "session/request_permission", "params": obj{
						"toolCall": obj{"toolCallId": "tool-1", "title": "make"},
						"options":  []obj{{"optionId": "accept", "kind": "allow_once"}, {"optionId": "decline", "kind": "reject_once"}},
					}})
				})
			h.reply(msg, obj{"stopReason": "end_turn"})
		}()
	}
}

func (h *harness) pi(msg obj) {
	respond := func(data obj) {
		h.emit(obj{"id": msg["id"], "type": "response", "command": msg["type"], "success": true, "data": data})
	}
	switch msg["type"] {
	case "extension_ui_response":
		answer := "decline"
		if msg["confirmed"] == true {
			answer = "accept"
		}
		h.answers <- answer
	case "get_state":
		respond(obj{"sessionId": h.session})
	case "compact":
		respond(obj{"tokensBefore": 182000})
	case "prompt":
		respond(nil)
		go func() {
			_ = h.turn(fmt.Sprint(msg["message"]),
				func(text string) {
					h.emit(obj{"type": "message_update", "assistantMessageEvent": obj{"type": "text_delta", "delta": text}})
				},
				func(done bool) {
					ev := obj{"type": "tool_execution_start", "toolCallId": "tool-1", "toolName": "bash", "args": obj{"command": "ls"}}
					if done {
						ev["type"], ev["result"] = "tool_execution_end", "main.go"
					}
					h.emit(ev)
				},
				func() {
					h.emit(obj{"type": "extension_ui_request", "id": "ui-1", "method": "confirm", "title": "Bash", "message": "make"})
				})
			h.emit(obj{"type": "agent_end"})
		}()
	default:
		respond(nil)
	}
}

// harnesses maps the providers under test to the protocol their fake speaks. "mine" is an ACP agent added in the settings.
var harnesses = map[string]string{"codex": "codex", "cursor": "acp", "mine": "acp", "pi": "pi"}

func writeHarnesses(t *testing.T, home, exe string) (config string) {
	t.Helper()
	for id, kind := range harnesses {
		script := filepath.Join(home, "fake-"+id)
		if err := os.WriteFile(script, fmt.Appendf(nil, "#!/bin/sh\nKAJI_FAKE_HARNESS=%s exec %q \"$@\"\n", kind, exe), 0o755); err != nil {
			t.Fatal(err)
		}
		if id != "mine" {
			config += fmt.Sprintf("  %s:\n    binary_path: %s\n", id, script)
		}
	}
	return config + fmt.Sprintf("  mine:\n    extends: acp\n    command: [%s, acp]\n", filepath.Join(home, "fake-mine"))
}

func forEachHarness(t *testing.T, test func(t *testing.T, f *fixture, provider string)) {
	for provider := range harnesses {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			test(t, newFixture(t), provider)
		})
	}
}

func TestEveryProvidersTurnGoesOnAcrossARestart(t *testing.T) {
	forEachHarness(t, func(t *testing.T, f *fixture, provider string) {
		id := f.sessionOf(provider, "steps")
		f.awaitLines(id, 3)
		before := f.workers()
		f.restart()
		f.expect(id, "user_message: steps", "assistant_message: before ", "tool tool-1 running")
		f.release("go-steps")
		a := f.await(id, "the turn to end", idle)
		f.expect(id, stepsDone...)
		if after := f.workers(); len(before) != 1 || !slices.Equal(before, after) {
			t.Fatalf("the turn must stay in its worker: %v then %v", before, after)
		}
		if a.Persistence == nil || a.Persistence.Provider != provider || a.Persistence.ProviderSessionID != "sess-1" {
			t.Fatalf("the session to resume: %+v", a.Persistence)
		}
		f.send(id, "next")
		f.await(id, "the next turn", func(a protocol.SessionSnapshot) bool { return idle(a) && a.LastAssistantText == "next in sess-1" })
	})
}

func TestEveryProvidersPermissionRequestSurvivesARestart(t *testing.T) {
	forEachHarness(t, func(t *testing.T, f *fixture, provider string) {
		id := f.sessionOf(provider, "ask")
		pending := func(a protocol.SessionSnapshot) bool { return len(a.PendingPermissions) == 1 }
		first := f.await(id, "the permission request", pending).PendingPermissions[0]
		f.restart()
		again := f.await(id, "the permission request after the restart", pending).PendingPermissions[0]
		if again.ID != first.ID {
			t.Fatalf("the same request must be shown again: %+v then %+v", first, again)
		}
		if err := f.cl.ResolvePermission(f.ctx, protocol.PermissionResponseRequest{SessionID: id, PermissionID: first.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
			t.Fatal(err)
		}
		f.await(id, "the turn to end", idle)
		f.expect(id, "user_message: ask", "assistant_message: answered accept")
	})
}

func TestEveryProvidersTurnStopsAfterARestart(t *testing.T) {
	forEachHarness(t, func(t *testing.T, f *fixture, provider string) {
		id := f.sessionOf(provider, "steps")
		f.awaitLines(id, 3)
		f.restart()
		if err := f.cl.AbortSession(f.ctx, id); err != nil {
			t.Fatal(err)
		}
		f.await(id, "the turn to stop", idle)
	})
}

func TestSteeringReachesTheWorker(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart=%v", restart), func(t *testing.T) {
			f := newFixture(t)
			id := f.sessionOf("codex", "steer")
			f.awaitLines(id, 2)
			if restart {
				f.restart()
			}
			if _, err := f.cl.SteerSession(f.ctx, protocol.SteerSessionRequest{SessionID: id, Text: "left"}); err != nil {
				t.Fatal(err)
			}
			a := f.await(id, "the turn to end", idle)
			if a.LastAssistantText != "waiting got left" {
				t.Fatalf("the message must reach the running turn: %q, timeline %v", a.LastAssistantText, f.lines(id))
			}
		})
	}
}

func TestCompactionRunsInTheWorker(t *testing.T) {
	for _, provider := range []string{"codex", "pi"} {
		t.Run(provider, func(t *testing.T) {
			f := newFixture(t)
			id := f.sessionOf(provider, "hello")
			f.await(id, "the turn", idle)
			before := f.workers()
			if _, err := f.cl.CompactSession(f.ctx, protocol.SessionCompactRequest{SessionID: id}); err != nil {
				t.Fatal(err)
			}
			var detail *protocol.CompactionDetail
			f.await(id, "the compaction", func(a protocol.SessionSnapshot) bool {
				page, err := f.cl.FetchTimeline(f.ctx, protocol.FetchTimelineRequest{SessionID: id})
				if err != nil || !idle(a) {
					return false
				}
				// The session is idle a moment before the row has the result, and until then the row is streaming.
				item := page.Rows[len(page.Rows)-1].Item
				detail = item.Compaction
				return detail != nil && !item.Streaming
			})
			if provider == "pi" && detail.BeforeTokens != 182000 {
				t.Fatalf("the reported context must reach the timeline: %+v", detail)
			}
			if after := f.workers(); len(before) != 1 || !slices.Equal(before, after) {
				t.Fatalf("the compaction must run in the agent's worker: %v then %v", before, after)
			}
		})
	}
}

func TestRewindAfterATurnInTheWorker(t *testing.T) {
	f := newFixture(t)
	id := f.sessionOf("codex", "one")
	f.await(id, "the first turn", idle)
	f.send(id, "two")
	f.await(id, "the second turn", func(a protocol.SessionSnapshot) bool { return idle(a) && a.LastAssistantText == "two in sess-1" })
	page, err := f.cl.FetchTimeline(f.ctx, protocol.FetchTimelineRequest{SessionID: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.cl.RewindSession(f.ctx, protocol.RewindSessionRequest{SessionID: id, ToSequence: page.Rows[2].Sequence, Mode: "conversation"}); err != nil {
		t.Fatal(err)
	}
	f.expect(id, "user_message: one", "assistant_message: one in sess-1")
	f.send(id, "three")
	f.await(id, "the turn after the rewind", func(a protocol.SessionSnapshot) bool {
		return idle(a) && a.LastAssistantText == "three in sess-rewound"
	})
}

func TestCommandsOfAWorkersSessionAreListed(t *testing.T) {
	f := newFixture(t)
	id := f.sessionOf("cursor", "hello")
	f.await(id, "the turn", idle)
	cmds, err := f.cl.ListProviderCommands(f.ctx, "cursor", f.cwd)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(cmds, func(c protocol.SlashCommand) bool { return c.Name == "/from-session" }) {
		t.Fatalf("the commands the session advertised are missing: %+v", cmds)
	}
}

// A turn that failed for a passing reason runs again in its worker, and what the worker replays after a restart lands on the rows of the last try.
func TestRetriedTurnGoesOnAcrossARestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.sessionOf("codex", "outage")
	const wait = "notification: The model could not be reached. Trying again in 15 s (1 of 5): unexpected status 503 Service Unavailable"
	f.expect(id, "user_message: outage", "assistant_message: half", wait)
	f.awaitLines(id, 5)
	before := f.workers()
	f.restart()
	f.expect(id, "user_message: outage", "assistant_message: half", wait, "assistant_message: before ", "tool tool-1 running")
	f.release("go-steps")
	f.await(id, "the turn to end", idle)
	f.expect(id, "user_message: outage", "assistant_message: half", wait, "assistant_message: before ", "tool tool-1 completed", "assistant_message: after")
	if after := f.workers(); len(before) != 1 || !slices.Equal(before, after) {
		t.Fatalf("the turn must stay in its worker: %v then %v", before, after)
	}
}

// A daemon that ends while a turn waits for its next try leaves nothing running, so the next daemon asks the session to continue.
func TestSessionWaitingToRetryContinuesAfterARestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.sessionOf("codex", "outage")
	f.awaitLines(id, 3)
	f.release("go-steps")
	f.restart()
	a := f.await(id, "the session to continue", func(a protocol.SessionSnapshot) bool { return idle(a) && len(f.lines(id)) > 3 })
	if a.Persistence == nil || a.Persistence.ProviderSessionID != "sess-1" {
		t.Fatalf("the session to resume: %+v", a.Persistence)
	}
}

// An agent that lost its conversation says so through the worker, and the same turn runs again in it with the history.
func TestLostSessionGoesOnInTheWorker(t *testing.T) {
	f := newFixture(t)
	id := f.sessionOf("codex", "hello")
	f.await(id, "the first turn", idle)
	before := f.workers()
	f.release("go-forget")
	f.send(id, "go on")
	f.await(id, "the second turn", func(a protocol.SessionSnapshot) bool { return idle(a) && len(f.lines(id)) == 5 })
	if got := f.lines(id); got[3] != "compaction: " || !strings.Contains(got[4], "hello in sess-1") || !strings.HasSuffix(got[4], "go on in sess-1") {
		t.Fatalf("timeline = %q", got)
	}
	if after := f.workers(); len(before) != 1 || !slices.Equal(before, after) {
		t.Fatalf("the turn must stay in the session's worker: %v then %v", before, after)
	}
}

// A worker that ends gives Claude Code the time to end its background shells, which nobody else can find once it is gone.
func TestEndingWorkerLetsClaudeCleanUp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.release("slow-exit")
	f.await(f.session("hello"), "the first answer", idle)
	workers := f.workers()
	if len(workers) != 1 {
		t.Fatalf("workers: %v", workers)
	}
	if err := syscall.Kill(workers[0], syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if len(f.workers()) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(f.cwd, "cleaned-up")); err != nil {
		t.Fatal("the worker was gone before Claude Code had cleaned up")
	}
}
