//go:build !js

package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
)

func setupBenchPlugins(b *testing.B) *Manager {
	b.Helper()
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	mgr := NewManager(st)
	mgr.Configure(b.TempDir(), nil)
	mgr.InitGlobalEnabled(true)
	mgr.SeedBuiltins()

	for i := 0; i < 6; i++ {
		dir := b.TempDir()
		if i%2 == 0 {
			hooksDir := filepath.Join(dir, "hooks")
			if err := os.MkdirAll(hooksDir, 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(hooksDir, "session.turn.before.sh"), []byte("#!/bin/sh\necho '{}'\n"), 0o755); err != nil {
				b.Fatal(err)
			}
		}
		manifest := fmt.Sprintf(`id: bench-plugin-%02d
name: Bench Plugin %02d
version: 1.0.0
description: Benchmark plugin %d
commands:
  - name: bench-cmd-%02d
    description: Benchmark command %d
    template: "run {{args}}"
`, i, i, i, i, i)
		if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
			b.Fatal(err)
		}
		if _, err := mgr.InstallFromDirectory(dir); err != nil {
			b.Fatal(err)
		}
	}
	return mgr
}

func BenchmarkManagerList(b *testing.B) {
	mgr := setupBenchPlugins(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		list, err := mgr.List()
		if err != nil || len(list) == 0 {
			b.Fatalf("list=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkParticipantsLookup(b *testing.B) {
	mgr := setupBenchPlugins(b)
	b.Run("no_matches_hot_hook", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			parts := mgr.participants(HookToolPermissionBefore)
			if len(parts) != 0 {
				b.Fatalf("unexpected parts: %d", len(parts))
			}
		}
	})
	b.Run("matching_script_hooks", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			parts := mgr.participants(HookSessionTurnBefore)
			if len(parts) != 3 {
				b.Fatalf("expected 3 parts, got %d", len(parts))
			}
		}
	})
}

func BenchmarkIsBuiltinID(b *testing.B) {
	ids := []string{"worktree-include", "claude-usage-source", "custom-plugin-xyz"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = isBuiltinID(ids[i%len(ids)])
	}
}

func BenchmarkSlashCommands(b *testing.B) {
	mgr := setupBenchPlugins(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cmds := mgr.SlashCommands()
		if len(cmds) != 6 {
			b.Fatalf("expected 6 commands, got %d", len(cmds))
		}
	}
}

func TestPluginHookDirCacheFreshness(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr := NewManager(st)
	mgr.Configure(t.TempDir(), nil)
	mgr.InitGlobalEnabled(true)

	dir := t.TempDir()
	manifest := "id: hook-fresh\nname: Hook Fresh\nversion: 1.0.0\n"
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if parts := mgr.participants(HookSessionTurnBefore); len(parts) != 0 {
		t.Fatalf("expected 0 participants initially, got %d", len(parts))
	}

	hooksDir := filepath.Join(dir, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(hooksDir, HookSessionTurnBefore+".sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho '{}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if parts := mgr.participants(HookSessionTurnBefore); len(parts) != 1 {
		t.Fatalf("expected 1 participant after adding script, got %d", len(parts))
	}
	before, err := os.Stat(hooksDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	// A file system whose clock moves in larger steps gives both changes the same time.
	if err := os.Chtimes(hooksDir, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if parts := mgr.participants(HookSessionTurnBefore); len(parts) != 0 {
		t.Fatalf("expected 0 participants after removing script, got %d", len(parts))
	}
}

type discardWriteCloser struct{ io.Writer }

func (discardWriteCloser) Close() error { return nil }

func BenchmarkPluginProcessSendAndDecode(b *testing.B) {
	proc := &pluginProcess{
		pluginID: "bench",
		stdin:    discardWriteCloser{Writer: io.Discard},
		logs:     &logRing{},
		pending:  make(map[string]chan processReply),
		tunnels:  make(map[string]chan tunnelEvent),
		ready:    make(chan struct{}),
		done:     make(chan struct{}),
	}
	msg := map[string]any{
		"type":      "hook",
		"requestId": "req-1",
		"name":      HookSessionTurnBefore,
		"input":     map[string]any{"turnId": "t-1", "source": "user"},
	}
	b.Run("send", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := proc.send(msg); err != nil {
				b.Fatal(err)
			}
		}
	})
	line := strings.Repeat(`{"type":"log","level":"info","message":"ok"}`+"\n", 16)
	b.Run("readLoop_16msgs", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			proc.readLoop(strings.NewReader(line))
		}
	})
}

func TestSlashCommandsCacheIsolationAndGlobalToggle(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr := NewManager(st)
	mgr.Configure(t.TempDir(), nil)
	mgr.InitGlobalEnabled(true)

	dir := t.TempDir()
	manifest := "id: cmd-cache\nname: Cmd Cache\nversion: 1.0.0\ncommands:\n  - name: hello\n    description: hi\n    template: hi\n"
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	cmds := mgr.SlashCommands()
	if len(cmds) != 1 || cmds[0].Name != "hello" {
		t.Fatalf("unexpected commands: %+v", cmds)
	}
	cmds[0].Name = "mutated"
	if again := mgr.SlashCommands(); len(again) != 1 || again[0].Name != "hello" {
		t.Fatalf("slash command cache mutated: %+v", again)
	}
	mgr.SetGlobalEnabled(false)
	if off := mgr.SlashCommands(); len(off) != 0 {
		t.Fatalf("expected 0 commands when global disabled, got %+v", off)
	}
}

func TestPluginProcessSendAndFastReadParity(t *testing.T) {
	var gotBuf bytes.Buffer
	proc := &pluginProcess{
		pluginID: "parity",
		stdin:    discardWriteCloser{Writer: &gotBuf},
		logs:     &logRing{},
		pending:  make(map[string]chan processReply),
		tunnels:  make(map[string]chan tunnelEvent),
		ready:    make(chan struct{}),
		done:     make(chan struct{}),
	}

	messages := []map[string]any{
		{"type": "hook", "requestId": "req-1", "name": HookSessionTurnBefore, "input": map[string]any{"turnId": "t-1", "count": 42, "ok": true, "nilVal": nil}},
		{"type": "html", "text": "<a href=\"x&y\">line1\nline2\t\\end</a>\x01"},
		{"type": "unicode", "msg": "hello 世界 \"quoted\" \u2028"},
		{"type": "raw", "data": json.RawMessage(`{"k":[1,2]}`), "env": map[string]string{"B": "2", "A": "1"}},
	}
	for i, msg := range messages {
		gotBuf.Reset()
		if err := proc.send(msg); err != nil {
			t.Fatalf("case %d send: %v", i, err)
		}
		var wantBuf bytes.Buffer
		enc := json.NewEncoder(&wantBuf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(msg); err != nil {
			t.Fatal(err)
		}
		if gotBuf.String() != wantBuf.String() {
			t.Fatalf("case %d mismatch:\n got: %s\nwant: %s", i, gotBuf.String(), wantBuf.String())
		}
	}

	// Verify fast readLoop path for log, result, error, fatal, and escaped fallback.
	resCh := make(chan processReply, 1)
	errCh := make(chan processReply, 1)
	proc.pending["r1"] = resCh
	proc.pending["r2"] = errCh
	stream := strings.Join([]string{
		`{"type":"log","level":"info","message":"hello"}`,
		`{"type":"log","message":"plain"}`,
		`{"type":"log","level":"warn","message":"escaped \"quote\"\nline"}`,
		`{"type":"result","requestId":"r1","output":{"ok":true}}`,
		`{"type":"error","requestId":"r2","error":"boom"}`,
		`{"type":"fatal","error":"died"}`,
	}, "\n") + "\n"
	proc.readLoop(strings.NewReader(stream))

	r1 := <-resCh
	if r1.err != nil || string(r1.output) != `{"ok":true}` {
		t.Fatalf("r1: %+v", r1)
	}
	r2 := <-errCh
	if r2.err == nil || r2.err.Error() != "boom" {
		t.Fatalf("r2: %+v", r2)
	}
	if proc.lastError() != "died" {
		t.Fatalf("lastError=%q want died", proc.lastError())
	}
	logs := proc.logs.tail(10)
	if len(logs) != 4 || logs[0].Text != "[info] hello" || logs[1].Text != "plain" || logs[2].Text != "[warn] escaped \"quote\"\nline" || logs[3].Text != "fatal: died" {
		t.Fatalf("unexpected logs: %+v", logs)
	}
}
