//go:build !js

package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeTitles is a title generator that records its requests and answers with the next title, optionally holding each answer until release is closed.
type fakeTitles struct {
	mu      sync.Mutex
	reqs    []TitleRequest
	titles  []string
	called  chan struct{}
	release chan struct{}
}

func (f *fakeTitles) generate(ctx context.Context, req TitleRequest) (string, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	title := f.titles[0]
	if len(f.titles) > 1 {
		f.titles = f.titles[1:]
	}
	f.mu.Unlock()
	if f.called != nil {
		f.called <- struct{}{}
	}
	if f.release != nil {
		<-f.release
	}
	return title, nil
}

func (f *fakeTitles) calls() []TitleRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]TitleRequest(nil), f.reqs...)
}

func newTitleTestManager(t *testing.T, gen *fakeTitles) *Manager {
	t.Helper()
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	mgr.SetTitleGenerator(gen.generate)
	return mgr
}

func sessionTitle(mgr *Manager, id string) (string, protocol.TitleSource) {
	snap, _ := mgr.Get(id)
	return snap.Title, snap.TitleSource
}

func TestSessionTitleGeneratedAfterFirstTurn(t *testing.T) {
	gen := &fakeTitles{titles: []string{"Fix flaky retry test"}}
	mgr := newTitleTestManager(t, gen)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "plain", Model: "small"}, Prompt: "the retry test fails sometimes\nplease look"})
	if err != nil {
		t.Fatal(err)
	}
	if ag.Title != "the retry test fails sometimes" || ag.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("new session title = %q (%s)", ag.Title, ag.TitleSource)
	}
	waitTurnFinished(t, mgr, ag.ID)
	waitFor(t, "the generated title", func() bool { title, _ := sessionTitle(mgr, ag.ID); return title == "Fix flaky retry test" })
	if _, src := sessionTitle(mgr, ag.ID); src != protocol.TitleSourceAuto {
		t.Fatalf("generated title source = %q", src)
	}
	reqs := gen.calls()
	if len(reqs) != 1 || reqs[0].Prompt != "the retry test fails sometimes\nplease look" || reqs[0].Reply != "reply" || reqs[0].Provider != "plain" || reqs[0].Model != "small" {
		t.Fatalf("generator requests = %+v", reqs)
	}

	// Later turns keep the title.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "and the docs"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	time.Sleep(50 * time.Millisecond)
	if n := len(gen.calls()); n != 1 {
		t.Fatalf("generated %d titles, want 1", n)
	}
}

func TestSessionTitleRenameDuringGenerationWins(t *testing.T) {
	gen := &fakeTitles{titles: []string{"Generated title"}, called: make(chan struct{}, 1), release: make(chan struct{})}
	mgr := newTitleTestManager(t, gen)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "plain"}, Prompt: "Investigate the crash"})
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	<-gen.called
	if _, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Title: "Crash triage"}); err != nil {
		t.Fatal(err)
	}
	close(gen.release)
	time.Sleep(100 * time.Millisecond)
	if title, src := sessionTitle(mgr, ag.ID); title != "Crash triage" || src != protocol.TitleSourceUser {
		t.Fatalf("title after a rename during generation = %q (%s)", title, src)
	}
}

func TestSessionTitleRegenerate(t *testing.T) {
	gen := &fakeTitles{titles: []string{"Regenerated title"}}
	mgr := newTitleTestManager(t, gen)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "plain", Title: "My billing session"}, Prompt: "Add invoice retries"})
	if err != nil {
		t.Fatal(err)
	}
	if ag.TitleSource != protocol.TitleSourceUser {
		t.Fatalf("named session source = %q", ag.TitleSource)
	}
	waitTurnFinished(t, mgr, ag.ID)
	time.Sleep(50 * time.Millisecond)
	if n := len(gen.calls()); n != 0 {
		t.Fatalf("a user title was sent for generation %d times", n)
	}

	if _, err := mgr.RegenerateTitle(context.Background(), ag.ID, false); !errors.Is(err, ErrUserTitle) {
		t.Fatalf("regenerate without force = %v, want ErrUserTitle", err)
	}
	if title, _ := sessionTitle(mgr, ag.ID); title != "My billing session" {
		t.Fatalf("refused regenerate changed the title to %q", title)
	}
	saved, err := mgr.RegenerateTitle(context.Background(), ag.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Title != "Regenerated title" || saved.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("forced regenerate = %q (%s)", saved.Title, saved.TitleSource)
	}
	if reqs := gen.calls(); len(reqs) != 1 || reqs[0].Prompt != "Add invoice retries" || reqs[0].Reply != "reply" {
		t.Fatalf("generator requests = %+v", reqs)
	}

	// An auto title regenerates without force.
	gen.mu.Lock()
	gen.titles = []string{"Invoice retry backoff"}
	gen.mu.Unlock()
	if saved, err = mgr.RegenerateTitle(context.Background(), ag.ID, false); err != nil || saved.Title != "Invoice retry backoff" {
		t.Fatalf("regenerate an auto title = %q, %v", saved.Title, err)
	}
}

func TestSessionTitleResetAndRename(t *testing.T) {
	gen := &fakeTitles{titles: []string{"Generated title"}}
	mgr := newTitleTestManager(t, gen)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "plain", Title: "Named"}, Prompt: "Tidy the changelog"})
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	saved, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, ResetTitle: true})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Title != "Tidy the changelog" || saved.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("reset title = %q (%s)", saved.Title, saved.TitleSource)
	}
	// The derived title is Kaji's again, so the next turn generates one.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "and the readme"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	waitFor(t, "the generated title", func() bool { title, _ := sessionTitle(mgr, ag.ID); return title == "Generated title" })
}

func TestSideChatKeepsDerivedTitle(t *testing.T) {
	gen := &fakeTitles{titles: []string{"Generated title"}}
	mgr := newTitleTestManager(t, gen)
	parent := runTurns(t, mgr, "plain", "Build the parser")
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID, Prompt: "Which file holds the lexer?"})
	if err != nil {
		t.Fatal(err)
	}
	if side.TitleSource != protocol.TitleSourceAuto {
		t.Fatalf("side chat title source = %q", side.TitleSource)
	}
	waitTurnFinished(t, mgr, side.ID)
	time.Sleep(50 * time.Millisecond)
	if title, _ := sessionTitle(mgr, side.ID); title != "Which file holds the lexer?" {
		t.Fatalf("side chat title = %q", title)
	}
	for _, r := range gen.calls() {
		if r.Prompt == "Which file holds the lexer?" {
			t.Fatal("a side chat title was generated")
		}
	}
}

func TestPromptTitle(t *testing.T) {
	for _, tc := range []struct {
		text, file, want string
	}{
		{"Fix the parser\nplease", "notes.md", "Fix the parser"},
		{"", "error.png", "error.png"},
		{" ", "error.png", "error.png"},
		{"", "pasted-1a2b3c4d.png", protocol.DefaultSessionTitle},
	} {
		if got := promptTitle(tc.text, []protocol.SessionAttachment{{Name: tc.file}}); got != tc.want {
			t.Errorf("promptTitle(%q, %q) = %q, want %q", tc.text, tc.file, got, tc.want)
		}
	}
}

func TestSessionNamedAfterAnAttachmentSentAlone(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "plain"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Attachments: []protocol.SessionAttachment{{Name: "error.png", Path: "error.png"}}}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if title, _ := sessionTitle(mgr, ag.ID); title != "error.png" {
		t.Fatalf("title = %q", title)
	}
}
