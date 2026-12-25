//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// lookingProvider hands every turn it gets to the test, as the session's program would see it.
type lookingProvider struct {
	checkedProvider
	turns chan providers.TurnRequest
}

func (lookingProvider) ID() string { return "looking" }
func (lookingProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "looking", Label: "Looking", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "looking", ID: "look", Label: "Look", IsDefault: true}}}
}
func (p lookingProvider) RunTurn(_ context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if strings.HasPrefix(r.SessionID, "metadata-") {
		return providers.TurnResult{}, errors.New("metadata turns are not scripted")
	}
	p.turns <- r
	sink.OnAssistantDelta("Seen.")
	return providers.TurnResult{LastText: "Seen."}, nil
}

func (p lookingProvider) turn(t *testing.T) providers.TurnRequest {
	t.Helper()
	select {
	case r := <-p.turns:
		return r
	case <-time.After(40 * time.Second):
		t.Fatal("the session got no turn")
		return providers.TurnRequest{}
	}
}

// attachedFile checks that a session can open the attachment where it says it is.
func attachedFile(t *testing.T, a protocol.SessionAttachment, kind, name, content string) {
	t.Helper()
	if a.Type != kind || a.Name != name || !filepath.IsAbs(a.Path) {
		t.Fatalf("attachment = %s %q at %q, want %s %q", a.Type, a.Name, a.Path, kind, name)
	}
	if got, err := os.ReadFile(a.Path); err != nil || string(got) != content {
		t.Fatalf("%s holds %q, %v, want %q", a.Path, got, err, content)
	}
}

const testPNG = "\x89PNG\r\n\x1a\npicture"

func TestAttachmentsCLI(t *testing.T) {
	p := lookingProvider{turns: make(chan providers.TurnRequest, 16)}
	c, cl := startAreaDaemon(t, "", p)
	src := t.TempDir()
	shot := writeTestFile(t, src, "shot.png", testPNG)
	notes := writeTestFile(t, src, "notes.txt", "read me")
	other := writeTestFile(t, t.TempDir(), "notes.txt", "another file of that name")
	huge := writeTestFile(t, src, "huge.bin", "")
	if err := os.Truncate(huge, protocol.MaxFileDownloadBytes+1); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	run := func(args ...string) []string {
		return append([]string{"run", "--provider", "looking", "--cwd", work}, args...)
	}

	c.refused("a prompt is required", run()...)
	c.refused("a prompt is required", run("", "--image", shot)...)
	c.refused("not an image", run("hello", "--image", notes)...)
	c.refused("is not a file", run("hello", "--file", src)...)
	c.refused("no such file", run("hello", "--file", filepath.Join(src, "gone"))...)
	c.refused("is larger than the 16", run("hello", "--file", huge)...)
	if list, err := cl.ListWorkspaces(t.Context(), true); err != nil || len(list) != 0 {
		t.Fatalf("refused runs left %+v, %v", list, err)
	}

	var res struct {
		SessionID string `json:"sessionId"`
		Status    string `json:"status"`
	}
	c.run(&res, run("--image", shot, "--idempotency-key", "k1")...)
	id := res.SessionID
	r := p.turn(t)
	if r.Prompt != "" || len(r.Attachments) != 1 || r.Attachments[0].Data == "" || res.Status != "completed" {
		t.Fatalf("a run with a picture alone sent %q with %+v and ended %q", r.Prompt, r.Attachments, res.Status)
	}
	attachedFile(t, r.Attachments[0], "image", "shot.png", testPNG)
	c.run(&res, run("--image", shot, "--idempotency-key", "k1")...)
	if res.SessionID != id {
		t.Fatalf("the same key ran %s and %s", id, res.SessionID)
	}

	c.refused("provide exactly one", "send", id)
	c.refused("the message is empty", "send", id, "", "--file", notes)
	c.run(&res, "send", id, "--file", notes)
	// The next turn is this message, so the repeated run above started none.
	r = p.turn(t)
	if r.Prompt != "" || len(r.Attachments) != 1 {
		t.Fatalf("a message with a file alone sent %q with %+v", r.Prompt, r.Attachments)
	}
	first := r.Attachments[0]
	attachedFile(t, first, "uploaded_file", "notes.txt", "read me")
	c.run(&res, "send", id, "compare", "--image", shot, "--file", other)
	r = p.turn(t)
	if r.Prompt != "compare" || len(r.Attachments) != 2 {
		t.Fatalf("a message with two files sent %q with %+v", r.Prompt, r.Attachments)
	}
	attachedFile(t, r.Attachments[0], "image", "shot.png", testPNG)
	attachedFile(t, r.Attachments[1], "uploaded_file", "notes.txt", "another file of that name")
	attachedFile(t, first, "uploaded_file", "notes.txt", "read me")
	// With the digest before it this name is longer than a file's may be.
	long := strings.Repeat("画", 82) + ".txt"
	c.run(&res, "send", id, "--file", writeTestFile(t, src, long, "a long name"))
	if r = p.turn(t); len(r.Attachments) != 1 {
		t.Fatalf("a message with a long file name sent %+v", r.Attachments)
	}
	attachedFile(t, r.Attachments[0], "uploaded_file", long, "a long name")

	c.run(&res, "session", "side-chat", id, "What is this?", "--file", notes)
	if r = p.turn(t); len(r.Attachments) != 1 {
		t.Fatalf("the side chat got %+v", r.Attachments)
	}
	attachedFile(t, r.Attachments[0], "uploaded_file", "notes.txt", "read me")

	// A subagent names no directory, and works in its caller's.
	t.Setenv("KAJI_SESSION_ID", id)
	t.Setenv("KAJI_HOST", "ws://"+c.addr+"/ws")
	cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.FlagQuiet = "", "", false
	out, err := runCLI(t, "-o", "json", "run", "--file", notes)
	if err != nil || json.Unmarshal([]byte(out), &res) != nil {
		t.Fatalf("run from a session: %v %s", err, out)
	}
	r = p.turn(t)
	if len(r.Attachments) != 1 || !strings.HasPrefix(r.Attachments[0].Path, r.Cwd) {
		t.Fatalf("the subagent in %s got %+v", r.Cwd, r.Attachments)
	}
	attachedFile(t, r.Attachments[0], "uploaded_file", "notes.txt", "read me")
}

func TestBoardCardAttachmentsCLI(t *testing.T) {
	p := lookingProvider{turns: make(chan providers.TurnRequest, 4)}
	c, cl := startAreaDaemon(t, "", p)
	src := t.TempDir()
	shot := writeTestFile(t, src, "shot.png", testPNG)
	notes := writeTestFile(t, src, "notes.txt", "read me")
	var projects []protocol.Project
	c.run(&projects, "project", "create", areaRepo(t))
	var b protocol.Board
	c.run(&b, "board", "create", "Pictures", "--project", projects[0].ID, "--provider", "looking")
	card := func() protocol.BoardCard {
		t.Helper()
		res, err := cl.ListBoardCards(t.Context(), b.ID)
		if err != nil || len(res.Cards) != 1 {
			t.Fatalf("cards = %+v, %v", res.Cards, err)
		}
		return res.Cards[0]
	}

	var cards []protocol.BoardCard
	c.run(&cards, "board", "add", "Match this", "--board", b.ID, "--image", shot)
	c.refused("not an image", "board", "add", "Second", "--board", b.ID, "--image", notes)
	c.refused("not an image", "board", "edit", cards[0].ID, "--board", b.ID, "--title", "Changed", "--image", notes)
	got := card()
	if len(got.Attachments) != 1 || got.Title != "Match this" {
		t.Fatalf("card = %+v", got)
	}
	attachedFile(t, got.Attachments[0], "image", "shot.png", testPNG)

	c.run(&cards, "board", "edit", got.ID, "--board", b.ID, "--file", notes)
	c.run(&cards, "board", "edit", got.ID, "--board", b.ID, "--prompt", "Match the picture")
	if got = card(); len(got.Attachments) != 2 || got.Attachments[0].Name != "shot.png" || got.Attachments[1].Name != "notes.txt" {
		t.Fatalf("attachments after an edit = %+v", got.Attachments)
	}
	c.run(&cards, "board", "edit", got.ID, "--board", b.ID, "--clear-attachments", "--file", notes)
	if got = card(); len(got.Attachments) != 1 {
		t.Fatalf("attachments after replacing them = %+v", got.Attachments)
	}
	c.run(&cards, "board", "start", got.ID)
	r := p.turn(t)
	if r.Prompt != "Match the picture" || len(r.Attachments) != 1 {
		t.Fatalf("the card's session got %q with %+v", r.Prompt, r.Attachments)
	}
	attachedFile(t, r.Attachments[0], "uploaded_file", "notes.txt", "read me")

	c.run(&cards, "board", "edit", got.ID, "--board", b.ID, "--clear-attachments")
	if got = card(); len(got.Attachments) != 0 {
		t.Fatalf("attachments after clearing them = %+v", got.Attachments)
	}
}
