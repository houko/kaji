//go:build unix && !js

package providers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A shell-line terminal whose pipeline outlives the shell must still stop on terminal/kill and when the turn ends.
func TestACPTerminalKillStopsShellPipeline(t *testing.T) {
	replies := make(chan map[string]any, 8)
	replyAs := func(id string) func(any, error) error {
		return func(result any, err error) error {
			replies <- map[string]any{"id": id, "result": result, "error": err}
			return nil
		}
	}
	ts := newACPTerminals(t.TempDir(), nil)
	defer ts.closeAll()
	tid, err := ts.create("sleep 30 | (echo ready; cat)", nil, "", 0, func(env []string) []string { return env })
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	ts.mu.Lock()
	term := ts.m[tid]
	ts.mu.Unlock()
	// Wait until the pipeline is running so the kill does not race the shell's fork.
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		term.mu.Lock()
		out := term.outputString()
		term.mu.Unlock()
		if strings.Contains(out, "ready") {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("pipeline never started, output %q", out)
		}
	}

	params, _ := json.Marshal(map[string]any{"terminalId": tid})
	ts.handle("terminal/kill", params, replyAs("k"))
	select {
	case <-term.done:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal did not exit after terminal/kill")
	}
	go ts.handle("terminal/wait_for_exit", params, replyAs("w"))
	deadline := time.After(5 * time.Second)
	for {
		select {
		case r := <-replies:
			if r["id"] != "w" {
				continue
			}
			if _, ok := r["result"].(map[string]any); !ok || r["error"] != nil {
				t.Fatalf("wait_for_exit reply = %+v", r)
			}
			return
		case <-deadline:
			t.Fatal("terminal/wait_for_exit did not answer after kill")
		}
	}
}
