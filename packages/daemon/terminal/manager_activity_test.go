//go:build unix && !ios && !android

package terminal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func captureText(t *testing.T, m *Manager, id string) string {
	t.Helper()
	res, err := m.CaptureLines(protocol.TerminalCaptureRequest{TerminalID: id})
	if err != nil {
		t.Fatal(err)
	}
	return res.Output
}

type activityLog struct {
	mu    sync.Mutex
	items []string
}

func (l *activityLog) add(info protocol.TerminalInfo, prev *protocol.TerminalActivity) {
	l.mu.Lock()
	defer l.mu.Unlock()
	from := "unknown"
	if prev != nil {
		from = prev.State + "/" + prev.AttentionReason
	}
	to := "unknown"
	if info.Activity != nil {
		to = info.Activity.State + "/" + info.Activity.AttentionReason
	}
	l.items = append(l.items, from+">"+to)
}

func (l *activityLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.items, ",")
}

func TestManagerActivityEnvAndReports(t *testing.T) {
	var updates sync.Map
	m := NewManager(func(info protocol.TerminalInfo) { updates.Store(info.ID, info) })
	m.SetActivityEndpoint("http://127.0.0.1:6767/api/terminal-activity", "/opt/kaji/bin/kaji")
	var log activityLog
	m.SetActivityListener(log.add)

	info, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 100}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.CloseAll)

	if err := m.WriteInput(info.ID, []byte("echo \"ID=$KAJI_TERMINAL_ID TOK=${#KAJI_ACTIVITY_TOKEN} URL=$KAJI_TERMINAL_ACTIVITY_URL CLI=$KAJI_HOOK_CLI TERM=$TERM\"\n")); err != nil {
		t.Fatal(err)
	}
	want := "ID=" + info.ID + " TOK=32 URL=http://127.0.0.1:6767/api/terminal-activity CLI=/opt/kaji/bin/kaji TERM=xterm-256color"
	waitUntil(t, "the activity environment", func() bool { return strings.Contains(captureText(t, m, info.ID), want) })

	m.mu.RLock()
	token := m.sessions[info.ID].token
	m.mu.RUnlock()

	if err := m.ReportActivity(info.ID, "wrong", protocol.HookActivityRunning); !errors.Is(err, ErrActivityForbidden) {
		t.Fatalf("a wrong token is forbidden, got %v", err)
	}
	if err := m.ReportActivity("term-missing", token, protocol.HookActivityRunning); !errors.Is(err, ErrActivityForbidden) {
		t.Fatalf("an unknown terminal is forbidden, got %v", err)
	}
	if err := m.ReportActivity(info.ID, token, "bogus"); err == nil {
		t.Fatal("an unknown state is rejected")
	}
	if err := m.ReportActivity(info.ID, token, protocol.HookActivityRunning); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(info.ID)
	if !got.Busy || got.Activity == nil || got.Activity.State != protocol.TerminalActivityWorking {
		t.Fatalf("running makes the terminal busy: %+v", got)
	}
	if err := m.ReportActivity(info.ID, token, protocol.HookActivityIdle); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(info.ID)
	if got.Busy || got.Activity.AttentionReason != protocol.TerminalAttentionFinished {
		t.Fatalf("idle after running is finished attention: %+v", got.Activity)
	}
	if cleared, err := m.ClearAttention(info.ID); err != nil || !cleared {
		t.Fatalf("ClearAttention = %v, %v", cleared, err)
	}
	if err := m.ReportActivity(info.ID, token, protocol.HookActivityRunning); err != nil {
		t.Fatal(err)
	}
	// A standalone Ctrl-C interrupts the agent's turn: no finished attention.
	if err := m.WriteInput(info.ID, []byte{0x03}); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(info.ID)
	if got.Activity != nil || got.Busy {
		t.Fatalf("an interrupt clears working activity: %+v", got.Activity)
	}
	if err := m.ReportActivity(info.ID, token, protocol.HookActivityNeedsInput); err != nil {
		t.Fatal(err)
	}
	wantLog := "unknown>working/,working/>idle/finished,idle/finished>idle/,idle/>working/,working/>unknown,unknown>idle/needs_input"
	if log.String() != wantLog {
		t.Fatalf("transitions:\n got %s\nwant %s", log.String(), wantLog)
	}
	if v, ok := updates.Load(info.ID); !ok || v.(protocol.TerminalInfo).Activity == nil {
		t.Fatal("activity changes are published as terminal updates")
	}
}

func TestManagerTitlesAndRename(t *testing.T) {
	m := NewManager(nil)
	info, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir()}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.CloseAll)
	if info.Named {
		t.Fatal("an untitled terminal counts as named")
	}
	if info.Title != "Terminal" {
		t.Fatalf("an untitled terminal is called Terminal, got %q", info.Title)
	}

	// The shell's titles apply until a rename.
	if err := m.WriteInput(info.ID, []byte("printf '\\033]2;%s\\007' building\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the shell's title", func() bool { got, _ := m.Get(info.ID); return got.Title == "building" && !got.Named })

	if err := m.WriteInput(info.ID, []byte("printf '\\033]633;C\\007'\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the command-running marker", func() bool { got, _ := m.Get(info.ID); return got.CommandRunning })
	if err := m.WriteInput(info.ID, []byte("printf '\\033]633;D;0\\007'\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the command-finished marker", func() bool { got, _ := m.Get(info.ID); return !got.CommandRunning })

	if _, err := m.Rename(info.ID, "   "); err == nil {
		t.Fatal("an empty title is rejected")
	}
	renamed, err := m.Rename(info.ID, "Dev server")
	if err != nil || renamed.Title != "Dev server" || !renamed.Named {
		t.Fatalf("Rename = %+v, %v", renamed, err)
	}
	if err := m.WriteInput(info.ID, []byte("printf '\\033]2;%s\\007' ignored; echo DONE_MARK\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the command after the rename", func() bool { return strings.Contains(captureText(t, m, info.ID), "DONE_MARK") })
	time.Sleep(2 * titleDebounce)
	if got, _ := m.Get(info.ID); got.Title != "Dev server" {
		t.Fatalf("a renamed terminal keeps its title, got %q", got.Title)
	}

	titled, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Title: "Logs"}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	if !titled.Named {
		t.Fatal("a terminal created with a title does not count as named")
	}
	if err := m.WriteInput(titled.ID, []byte("printf '\\033]2;%s\\007' auto; echo TITLED_MARK\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the titled terminal's command", func() bool { return strings.Contains(captureText(t, m, titled.ID), "TITLED_MARK") })
	time.Sleep(2 * titleDebounce)
	if got, _ := m.Get(titled.ID); got.Title != "Logs" || !got.Named {
		t.Fatalf("a title given at create is manual, got %q", got.Title)
	}
}

func TestManagerCaptureAndSnapshot(t *testing.T) {
	m := NewManager(nil)
	info, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.CloseAll)
	if err := m.WriteInput(info.ID, []byte("printf '\\033[31mred\\033[0m line\\n'; echo SECOND\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the output", func() bool { return strings.Contains(captureText(t, m, info.ID), "SECOND") })
	time.Sleep(100 * time.Millisecond)

	res, err := m.CaptureLines(protocol.TerminalCaptureRequest{TerminalID: info.ID})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Output, "\x1b") || !strings.Contains(res.Output, "red line") {
		t.Fatalf("plain capture has no escapes: %q", res.Output)
	}
	if res.TotalLines < 2 || len(res.Lines) != res.TotalLines {
		t.Fatalf("capture counts: %+v", res)
	}
	last := -1
	tail, err := m.CaptureLines(protocol.TerminalCaptureRequest{TerminalID: info.ID, Start: &last})
	if err != nil || len(tail.Lines) != 1 || tail.TotalLines != res.TotalLines {
		t.Fatalf("last line capture: %+v, %v", tail, err)
	}

	_, snap, detach, err := m.Attach(info.ID, "sub", Subscriber{})
	if err != nil {
		t.Fatal(err)
	}
	detach()
	if !strings.Contains(stripANSI(string(snap)), "SECOND") {
		t.Fatalf("the attach snapshot shows the output: %q", snap)
	}
}

func TestShellIntegrationEnv(t *testing.T) {
	if env := shellIntegrationEnv("/bin/bash", nil, t.TempDir()); env != nil {
		t.Fatalf("bash gets no integration, got %v", env)
	}
	state := t.TempDir()
	env := shellIntegrationEnv("/usr/local/bin/zsh", []string{"ZDOTDIR=/home/demo/.config/zsh"}, state)
	dir, ok := lookupEnv(env, "ZDOTDIR")
	if !ok || dir != filepath.Join(state, "shell-integration", "zsh") {
		t.Fatalf("ZDOTDIR = %q", dir)
	}
	if orig, _ := lookupEnv(env, "KAJI_ZSH_ZDOTDIR"); orig != "/home/demo/.config/zsh" {
		t.Fatalf("the user's ZDOTDIR is kept for the integration to restore, got %q", orig)
	}
	for _, name := range []string{".zshenv", "kaji-integration.zsh"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(b) == 0 {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("the integration directory is private: %v %v", st.Mode(), err)
	}
}
