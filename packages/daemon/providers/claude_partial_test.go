//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// callSink records what a turn shows in the order it is shown; text that goes on the same row is one entry.
type callSink struct {
	*recordingSink
	calls []string
}

func (s *callSink) add(kind, text string) {
	if n := len(s.calls); n > 0 && strings.HasPrefix(s.calls[n-1], kind+": ") {
		s.calls[n-1] += text
		return
	}
	s.calls = append(s.calls, kind+": "+text)
}

func (s *callSink) OnReasoningDelta(text string) { s.add("think", text) }
func (s *callSink) OnAssistantDelta(text string) { s.add("say", text) }
func (s *callSink) OnToolCallStart(callID, _ string, _ *protocol.ToolCallDetail) {
	s.calls = append(s.calls, "tool "+callID)
}

func liveSession(sink EventSink) (*claudeSession, *claudeTurn) {
	turn := &claudeTurn{ctx: context.Background(), sink: sink, done: make(chan struct{})}
	return &claudeSession{
		provider: &ClaudeProvider{}, turn: turn, closing: true,
		controlWaiters: map[string]chan map[string]any{}, taskTools: map[string]string{}, toolInputs: map[string]claudeToolInput{}, monitorTools: map[string]bool{},
		subagentTasks: map[string]string{}, subagents: map[string]*claudeSubagentState{}, parentInputs: map[string]map[string]any{},
	}, turn
}

func messageStart(id string) string {
	return fmt.Sprintf(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"message_start","message":{"id":%q,"content":[]}}}`, id)
}

func blockStart(index int, kind string) string {
	return fmt.Sprintf(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"content_block_start","index":%d,"content_block":{"type":%q}}}`, index, kind)
}

// delta is a piece of a text or thinking block.
func delta(index int, kind, text string) string {
	return fmt.Sprintf(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"content_block_delta","index":%d,"delta":{"type":"%s_delta","%s":%q}}}`, index, kind, kind, text)
}

// complete is the assistant frame of one finished block.
func complete(id, kind, text string) string {
	return fmt.Sprintf(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":%q,"content":[{"type":%q,%q:%q}]}}`, id, kind, kind, text)
}

func completeTool(id, call string) string {
	return fmt.Sprintf(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":%q,"content":[{"type":"tool_use","id":%q,"name":"Bash","input":{"command":"ls"}}]}}`, id, call)
}

const resultFrame = `{"type":"result","subtype":"success"}`

func TestClaudeReplyIsShownAsItIsWritten(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames []string
		want   []string
		last   string
		// asBefore is set where the complete frames alone show the same.
		asBefore bool
	}{
		{
			name:     "one block",
			frames:   []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Hel"), delta(0, "text", "lo"), complete("m1", "text", "Hello"), resultFrame},
			want:     []string{"say: Hello"},
			last:     "Hello",
			asBefore: true,
		},
		{
			name: "several blocks",
			frames: []string{
				messageStart("m1"), blockStart(0, "thinking"), delta(0, "thinking", "Let me "), delta(0, "thinking", "see."), complete("m1", "thinking", "Let me see."),
				blockStart(1, "text"), delta(1, "text", "One."), complete("m1", "text", "One."),
				blockStart(2, "text"), delta(2, "text", " Two"), delta(2, "text", "."), complete("m1", "text", " Two."), resultFrame,
			},
			want:     []string{"think: Let me see.", "say: One. Two."},
			last:     "One. Two.",
			asBefore: true,
		},
		{
			name: "complete frames after all the blocks",
			frames: []string{
				messageStart("m1"), blockStart(0, "text"), delta(0, "text", "One."), blockStart(1, "text"), delta(1, "text", " Two."),
				complete("m1", "text", "One."), complete("m1", "text", " Two."), resultFrame,
			},
			want:     []string{"say: One. Two."},
			last:     "One. Two.",
			asBefore: true,
		},
		{
			name: "text and tools",
			frames: []string{
				messageStart("m1"), blockStart(0, "text"), delta(0, "text", "First."), complete("m1", "text", "First."),
				blockStart(1, "tool_use"), `{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"command\""}}}`, completeTool("m1", "t1"),
				`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`,
				messageStart("m2"), blockStart(0, "text"), delta(0, "text", "Sec"), delta(0, "text", "ond."), complete("m2", "text", "Second."), resultFrame,
			},
			want:     []string{"say: First.", "tool t1", "say: Second."},
			last:     "First.Second.",
			asBefore: true,
		},
		{
			name:     "thinking only",
			frames:   []string{messageStart("m1"), blockStart(0, "thinking"), delta(0, "thinking", "Hm"), delta(0, "thinking", "m."), complete("m1", "thinking", "Hmm."), resultFrame},
			want:     []string{"think: Hmm."},
			asBefore: true,
		},
		{
			name:     "a release that sends complete frames only",
			frames:   []string{complete("m1", "thinking", "Hmm."), complete("m1", "text", "Hello"), resultFrame},
			want:     []string{"think: Hmm.", "say: Hello"},
			last:     "Hello",
			asBefore: true,
		},
		{
			name:     "a delta that got lost",
			frames:   []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Hel"), complete("m1", "text", "Hello"), resultFrame},
			want:     []string{"say: Hello"},
			last:     "Hello",
			asBefore: true,
		},
		{
			name:   "stopped midway",
			frames: []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Hel"), `{"type":"result","subtype":"error_during_execution"}`},
			want:   []string{"say: Hel"},
		},
		{
			name:     "a usage limit",
			frames:   []string{`{"type":"assistant","error":"rate_limit","message":{"id":"synthetic","content":[{"type":"text","text":"Limit reached"}]}}`, `{"type":"result","subtype":"success","is_error":true}`},
			asBefore: true,
		},
		{
			name: "a complete frame of another message in between",
			frames: []string{
				messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Hel"), complete("synthetic", "text", "Notice."),
				delta(0, "text", "lo"), complete("m1", "text", "Hello"), resultFrame,
			},
			want: []string{"say: Hel\n\nNotice.lo"},
			last: "Notice.Hello",
		},
		{
			name: "a subagent",
			frames: []string{
				messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Ask"),
				`{"type":"stream_event","parent_tool_use_id":"task","event":{"type":"message_start","message":{"id":"child"}}}`,
				`{"type":"stream_event","parent_tool_use_id":"task","event":{"type":"content_block_start","index":0,"content_block":{"type":"text"}}}`,
				`{"type":"stream_event","parent_tool_use_id":"task","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"child"}}}`,
				`{"type":"assistant","parent_tool_use_id":"task","message":{"id":"child","content":[{"type":"text","text":"child"}]}}`,
				delta(0, "text", "ing."), complete("m1", "text", "Asking."), resultFrame,
			},
			want:     []string{"say: Asking."},
			last:     "Asking.",
			asBefore: true,
		},
		{
			name: "asked again after the reply broke off",
			frames: []string{
				messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Hel"),
				messageStart("m2"), blockStart(0, "text"), delta(0, "text", "Hello"), delta(0, "text", " there"), complete("m2", "text", "Hello there"), resultFrame,
			},
			want: []string{"say: Hel\n\nHello there"},
			last: "Hello there",
		},
		{
			name:   "asked again without deltas",
			frames: []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Hel"), complete("m2", "text", "Good day"), resultFrame},
			want:   []string{"say: Hel\n\nGood day"},
			last:   "Good day",
		},
		{
			name:     "a gateway that names the message differently in each frame",
			frames:   []string{messageStart(""), blockStart(0, "text"), delta(0, "text", "Hel"), delta(0, "text", "lo"), complete("m1", "text", "Hello"), resultFrame},
			want:     []string{"say: Hello"},
			last:     "Hello",
			asBefore: true,
		},
		{
			name:   "a complete frame that differs",
			frames: []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Helo"), complete("m1", "text", "Hello"), resultFrame},
			want:   []string{"say: Helo\n\nHello"},
			last:   "Hello",
		},
		{
			name:   "a complete frame without the space around the text",
			frames: []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "\n\nHello"), delta(0, "text", "\n"), complete("m1", "text", "Hello"), resultFrame},
			want:   []string{"say: \n\nHello\n"},
			last:   "Hello",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink := &callSink{recordingSink: newRecordingSink()}
			s, turn := liveSession(sink)
			for _, f := range tc.frames {
				handleFrame(t, s, f)
			}
			<-turn.done
			if !slices.Equal(sink.calls, tc.want) {
				t.Errorf("shown %q, want %q", sink.calls, tc.want)
			}
			if turn.result.LastText != tc.last {
				t.Errorf("last text %q, want %q", turn.result.LastText, tc.last)
			}
			if !tc.asBefore {
				return
			}
			before := &callSink{recordingSink: newRecordingSink()}
			s, turn = liveSession(before)
			for _, f := range tc.frames {
				if !strings.Contains(f, `"stream_event"`) {
					handleFrame(t, s, f)
				}
			}
			if !slices.Equal(before.calls, sink.calls) || turn.result.LastText != tc.last {
				t.Errorf("the complete frames alone show %q (%q)", before.calls, turn.result.LastText)
			}
		})
	}
}

func handleFrame(t *testing.T, s *claudeSession, frame string) {
	t.Helper()
	var ev map[string]any
	if err := json.Unmarshal([]byte(frame), &ev); err != nil {
		t.Fatalf("%s: %v", frame, err)
	}
	s.handle(ev)
}

func TestClaudeShowsEveryPieceWhenItArrives(t *testing.T) {
	sink := &callSink{recordingSink: newRecordingSink()}
	s, _ := liveSession(sink)
	handleFrame(t, s, messageStart("m1"))
	handleFrame(t, s, blockStart(0, "text"))
	for i, want := range []string{"say: Hel", "say: Hello"} {
		handleFrame(t, s, delta(0, "text", []string{"Hel", "lo"}[i]))
		if !slices.Equal(sink.calls, []string{want}) {
			t.Fatalf("shown %q, want %q", sink.calls, want)
		}
	}
}

func TestClaudeTurnAfterAStoppedOneStartsClean(t *testing.T) {
	s, _ := liveSession(newRecordingSink())
	for _, f := range []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Hel"), `{"type":"result","subtype":"error_during_execution"}`} {
		handleFrame(t, s, f)
	}
	sink := &callSink{recordingSink: newRecordingSink()}
	s.turn = &claudeTurn{ctx: context.Background(), sink: sink, done: make(chan struct{})}
	for _, f := range []string{messageStart("m2"), blockStart(0, "text"), delta(0, "text", "Next"), complete("m2", "text", "Next"), resultFrame} {
		handleFrame(t, s, f)
	}
	if !slices.Equal(sink.calls, []string{"say: Next"}) {
		t.Fatalf("shown %q", sink.calls)
	}
}

func TestClaudeCompactionShowsNoSummaryDeltas(t *testing.T) {
	sink := &callSink{recordingSink: newRecordingSink()}
	s, turn := liveSession(sink)
	turn.compacting = true
	for _, f := range []string{messageStart("m1"), blockStart(0, "text"), delta(0, "text", "Summary")} {
		handleFrame(t, s, f)
	}
	if len(sink.calls) != 0 {
		t.Fatalf("shown %q", sink.calls)
	}
}

// TestClaudeWithoutPartialMessagesStillAnswers uses a release that exits over a flag it does not know: its turn and its compaction are started again without the flag, and later processes never get it.
func TestClaudeWithoutPartialMessagesStillAnswers(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := `#!/bin/sh
echo "$@" >> "$ARGS_LOG"
case " $* " in *" --include-partial-messages "*) echo "error: unknown option '--include-partial-messages'" >&2; exit 1;; esac
while read -r line; do
  case "$line" in
  *'"/compact'*) echo '{"type":"system","subtype":"compact_boundary","session_id":"s1","compact_metadata":{"trigger":"manual","pre_tokens":10}}';;
  *) echo '{"type":"assistant","session_id":"s1","message":{"id":"m1","content":[{"type":"text","text":"Hello"}]}}';;
  esac
  echo '{"type":"result","subtype":"success","session_id":"s1"}'
done
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(dir, "args")
	t.Setenv("ARGS_LOG", argsLog)
	starts := func() (with, without int) {
		b, err := os.ReadFile(argsLog)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(b)) {
			if strings.Contains(line, "--include-partial-messages") {
				with++
			} else {
				without++
			}
		}
		return with, without
	}
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	req := TurnRequest{Cwd: dir, Prompt: "hi", AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}}
	for i, session := range []string{"se-1", "se-2"} {
		t.Cleanup(func() { cl.CloseSession(session) })
		req.SessionID = session
		sink := newRecordingSink()
		res, err := cl.RunTurn(t.Context(), req, sink)
		if err != nil || res.LastText != "Hello" || sink.said() != "Hello" {
			t.Fatalf("%s: %q, shown %q, %v", session, res.LastText, sink.said(), err)
		}
		if with, without := starts(); with != 1 || without != i+1 {
			t.Fatalf("%s: %d starts with the flag and %d without, want 1 and %d", session, with, without, i+1)
		}
	}

	fresh := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { fresh.CloseSession("se-3") })
	req.SessionID = "se-3"
	if _, err := fresh.Compact(t.Context(), CompactRequest{TurnRequest: req}, newRecordingSink()); err != nil {
		t.Fatalf("compaction: %v", err)
	}
}

// A process that breaks down in the middle of a turn can name the flag in its last words, as when it prints its command line.
func TestClaudeCrashNamingTheFlagDoesNotSendThePromptAgain(t *testing.T) {
	dir := t.TempDir()
	bin, prompts := filepath.Join(dir, "claude"), filepath.Join(dir, "prompts")
	script := `#!/bin/sh
read -r line
echo prompt >> "$PROMPT_LOG"
echo '{"type":"assistant","session_id":"s1","message":{"id":"m1","content":[{"type":"text","text":"Deleting"}]}}'
echo "fatal: out of memory in claude $*" >&2
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROMPT_LOG", prompts)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	t.Cleanup(func() { cl.CloseSession("se-1") })
	sink := newRecordingSink()
	_, err := cl.RunTurn(t.Context(), TurnRequest{SessionID: "se-1", Cwd: dir, Prompt: "hi", AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionAllowOnce, nil
	}}, sink)
	if err == nil || !strings.Contains(err.Error(), "out of memory") {
		t.Fatalf("error %v", err)
	}
	if b, _ := os.ReadFile(prompts); strings.Count(string(b), "prompt") != 1 || sink.said() != "Deleting" {
		t.Fatalf("prompts sent: %q, shown %q", b, sink.said())
	}
}
