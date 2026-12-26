//go:build unix && !ios && !android

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTerminalActivityRenameInputAndCapture(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	attention := make(chan protocol.TerminalAttentionEvent, 4)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnTerminalAttention: func(ev protocol.TerminalAttentionEvent) { attention <- ev },
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir(), Rows: 24, Cols: 160})
	if err != nil {
		t.Fatal(err)
	}

	capture := func() string {
		res, err := cl.CaptureTerminalLines(ctx, protocol.TerminalCaptureRequest{TerminalID: info.ID})
		if err != nil {
			t.Fatal(err)
		}
		return res.Output
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; screen:\n%s", what, capture())
	}

	// Scripted input, as `kaji terminal send-keys`, reads back the activity environment.
	if err := cl.SendTerminalInput(ctx, info.ID, "echo \"TOKEN=$KAJI_ACTIVITY_TOKEN URL=$KAJI_TERMINAL_ACTIVITY_URL\"\r"); err != nil {
		t.Fatal(err)
	}
	envLine := regexp.MustCompile(`TOKEN=([0-9a-f]{32}) URL=(http://127\.0\.0\.1:\d+/api/terminal-activity)`)
	var token, url string
	waitFor("the activity environment", func() bool {
		m := envLine.FindStringSubmatch(capture())
		if m == nil {
			return false
		}
		token, url = m[1], m[2]
		return true
	})

	post := func(tok, state string) int {
		body, _ := json.Marshal(protocol.TerminalActivityReport{TerminalID: info.ID, Token: tok, State: state})
		resp, err := http.Post(url, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("0000", protocol.HookActivityRunning); code != http.StatusForbidden {
		t.Fatalf("a wrong token is forbidden, got %d", code)
	}
	if code := post(token, protocol.HookActivityRunning); code != http.StatusNoContent {
		t.Fatalf("running = %d", code)
	}
	if code := post(token, protocol.HookActivityIdle); code != http.StatusNoContent {
		t.Fatalf("idle = %d", code)
	}
	select {
	case ev := <-attention:
		if ev.TerminalID != info.ID || ev.Reason != protocol.TerminalAttentionFinished || ev.Title != "Terminal finished" {
			t.Fatalf("attention event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no terminal_attention_required after a finished turn")
	}
	list, err := cl.ListTerminals(ctx, "")
	if err != nil || len(list) != 1 || list[0].Activity == nil || list[0].Activity.AttentionReason != protocol.TerminalAttentionFinished {
		t.Fatalf("listed activity: %+v, %v", list, err)
	}
	if cleared, err := cl.FocusTerminal(ctx, info.ID); err != nil || !cleared {
		t.Fatalf("FocusTerminal = %v, %v", cleared, err)
	}
	if code := post(token, protocol.HookActivityNeedsInput); code != http.StatusNoContent {
		t.Fatalf("needs-input = %d", code)
	}
	select {
	case ev := <-attention:
		if ev.Reason != protocol.TerminalAttentionNeedsInput || ev.Title != "Terminal needs input" {
			t.Fatalf("needs-input event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no terminal_attention_required when the session waits for input")
	}

	renamed, err := cl.RenameTerminal(ctx, info.ID, "Session")
	if err != nil || renamed.Title != "Session" {
		t.Fatalf("RenameTerminal = %+v, %v", renamed, err)
	}
	if _, err := cl.RenameTerminal(ctx, info.ID, " "); err == nil {
		t.Fatal("an empty title is rejected")
	}

	if err := cl.SendTerminalInput(ctx, info.ID, "printf 'one\\ntwo\\nthree\\n'\r"); err != nil {
		t.Fatal(err)
	}
	// A line of its own, because the echoed command contains the word before the shell runs it.
	printed := regexp.MustCompile(`(?m)^three\s*$`)
	waitFor("the printed lines", func() bool { return printed.MatchString(capture()) })
	start, end := -4, -2
	res, err := cl.CaptureTerminalLines(ctx, protocol.TerminalCaptureRequest{TerminalID: info.ID, Start: &start, End: &end})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lines) != 3 || res.TotalLines < 4 {
		t.Fatalf("ranged capture = %+v", res)
	}
	out, err := cl.CaptureTerminal(ctx, info.ID)
	if err != nil || !strings.Contains(out, "three") {
		t.Fatalf("CaptureTerminal still returns the output: %q, %v", out, err)
	}

	if !cl.ServerInfo().Features.RunningTerminals {
		t.Fatal("the daemon does not say that it can tell what terminals run")
	}
	if err := cl.SendTerminalInput(ctx, info.ID, "/bin/sleep 300\r"); err != nil {
		t.Fatal(err)
	}
	waitFor("the running command", func() bool {
		running, err := cl.RunningTerminals(ctx, []string{info.ID})
		return err == nil && len(running) == 1 && running[0] == (protocol.RunningTerminal{TerminalID: info.ID, Name: "sleep"})
	})
}

func TestTerminalOfAnUnknownWorkspace(t *testing.T) {
	cl, _ := arenaDaemon(t)
	if info, err := cl.CreateTerminal(t.Context(), protocol.CreateTerminalRequest{WorkspaceID: "nope"}); err == nil || !strings.Contains(err.Error(), "workspace not found: nope") {
		t.Fatalf("terminal = %+v %v", info, err)
	}
}

func TestTerminalOfAnUnknownProfileOrFolder(t *testing.T) {
	cl, repo := arenaDaemon(t)
	if info, err := cl.CreateTerminal(t.Context(), protocol.CreateTerminalRequest{Cwd: repo, ProfileID: "nosuch"}); err == nil || !strings.Contains(err.Error(), "terminal profile not found: nosuch") {
		t.Errorf("unknown profile: %+v %v", info, err)
	}
	gone := filepath.Join(repo, "gone")
	if info, err := cl.CreateTerminal(t.Context(), protocol.CreateTerminalRequest{Cwd: gone}); err == nil || !strings.Contains(err.Error(), "the folder "+gone+" does not exist") {
		t.Errorf("missing folder: %+v %v", info, err)
	}
}
