//go:build !js

package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// writingClaude is a Claude Code that writes one reply in pieces and stops halfway until the file at $go exists.
const writingClaude = `#!/bin/sh
case " $* " in
*" --version "*) echo '1.0.0 (Claude Code)'; exit 0;;
*" --input-format "*) ;;
*) exit 1;;
esac
say() { printf '%s\n' "$1"; }
piece() { say '{"type":"stream_event","session_id":"s1","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"'"$1"'"}}}'; }
read -r prompt
say '{"type":"system","subtype":"init","session_id":"s1"}'
say '{"type":"stream_event","session_id":"s1","event":{"type":"message_start","message":{"id":"m1"}}}'
say '{"type":"stream_event","session_id":"s1","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}'
piece 'The login page fails for two reasons.\n\n'
piece '1. The session cookie is set '
piece 'before the redirect.\n'
until [ -e "$go" ]; do sleep 0.05; done
piece '2. The token expires '
piece 'a minute early.'
say '{"type":"assistant","session_id":"s1","message":{"id":"m1","content":[{"type":"text","text":"The login page fails for two reasons.\n\n1. The session cookie is set before the redirect.\n2. The token expires a minute early."}]}}'
say '{"type":"result","subtype":"success","session_id":"s1"}'
read -r next
`

// ClaudeLiveReply covers a reply of Claude Code: it is on screen while it is being written, and the finished one is there once.
func ClaudeLiveReply(t *testing.T) {
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "claude-live-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, bin, finish := filepath.Join(root, "app"), filepath.Join(root, "bin"), filepath.Join(root, "finish")
	for _, d := range []string{dir, bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.Replace(writingClaude, "\n", "\ngo='"+finish+"'\n", 1)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Fix the login", InitialSession: &protocol.SessionConfig{Provider: "claude", Title: "Fix the login"}, InitialPrompt: "Why does the login fail?"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation >> text:/before the redirect/ >> nth=0", 10*time.Second)
	app.WaitFor("id:session-conversation >> id:turn-elapsed", 3*time.Second)
	app.Screenshot("claude-live-reply/01-writing")

	if err := os.WriteFile(finish, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-conversation >> text:/a minute early/ >> nth=0", 10*time.Second)
	app.WaitForGone("id:turn-elapsed", 8*time.Second)
	app.Settle()
	app.Screenshot("claude-live-reply/02-written")
	if app.Exists("id:session-conversation >> text:/before the redirect/ >> nth=1") {
		t.Fatal("the finished reply shows its text twice")
	}
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: res.Session.ID})
	if err != nil {
		t.Fatal(err)
	}
	var replies []string
	for _, row := range page.Rows {
		if row.Item.Type == protocol.TimelineAssistantMessage {
			replies = append(replies, row.Item.Text)
		}
	}
	const want = "The login page fails for two reasons.\n\n1. The session cookie is set before the redirect.\n2. The token expires a minute early."
	if len(replies) != 1 || replies[0] != want {
		t.Fatalf("replies %q", replies)
	}
}
