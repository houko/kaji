//go:build !js

package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSuggestedReplies(t *testing.T) {
	ctx := context.Background()
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	var mu sync.Mutex
	var reqs []SuggestRequest
	var fail error
	mgr.SetReplySuggester(func(_ context.Context, req SuggestRequest) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		reqs = append(reqs, req)
		return []string{"Run the tests", "Commit it", "Explain it", "One too many"}, fail
	})
	ag := runTurns(t, mgr, "plain", "fix the retry test")

	// Several clients that show the session cost one request.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if got, err := mgr.SuggestReplies(ctx, ag.ID); err != nil || !slices.Equal(got, []string{"Run the tests", "Commit it", "Explain it"}) {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
	wg.Wait()
	if len(reqs) != 1 || reqs[0].Prompt != "fix the retry test" || reqs[0].Reply == "" || reqs[0].Provider != "plain" {
		t.Fatalf("requests = %+v", reqs)
	}

	// The next turn gets replies of its own, and a model that failed is not asked again.
	fail = errors.New("no model")
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "thirty seconds"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	for range 2 {
		if got, err := mgr.SuggestReplies(ctx, ag.ID); err != nil || len(got) != 0 {
			t.Fatalf("got %q, %v", got, err)
		}
	}
	if len(reqs) != 2 || reqs[1].Prompt != "thirty seconds" {
		t.Fatalf("requests = %+v", reqs)
	}
	if _, err := mgr.SuggestReplies(ctx, "gone"); err == nil {
		t.Error("an unknown session has replies")
	}
}

func TestLastExchange(t *testing.T) {
	row := func(kind protocol.TimelineItemType, text string) protocol.TimelineRow {
		return protocol.TimelineRow{Item: protocol.TimelineItem{Type: kind, Text: text}}
	}
	user, reply, tool := protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineToolCall
	for name, c := range map[string]struct {
		rows          []protocol.TimelineRow
		prompt, reply string
	}{
		"a turn":            {[]protocol.TimelineRow{row(user, "a"), row(reply, "b"), row(user, "c"), row(reply, "d"), row(tool, ""), row(reply, "e")}, "c", "e"},
		"the user was last": {[]protocol.TimelineRow{row(user, "a"), row(reply, "b"), row(user, "c")}, "c", ""},
		"a tool was last":   {[]protocol.TimelineRow{row(user, "a"), row(reply, "b"), row(tool, "")}, "", ""},
		"no message":        {[]protocol.TimelineRow{row(reply, "b"), row(reply, " ")}, "", "b"},
	} {
		prompt, last := lastExchange(c.rows)
		got := ""
		if last != nil {
			got = last.Item.Text
		}
		if prompt != c.prompt || got != c.reply {
			t.Errorf("%s: %q, %q", name, prompt, got)
		}
	}
	if got := lastRunes(" "+strings.Repeat("a", 9)+"続け", 3); got != "…a続け" {
		t.Errorf("got %q", got)
	}
}

func TestRepliesFit(t *testing.T) {
	rest := protocol.SessionSnapshot{Provider: "claude", Status: protocol.SessionStatusIdle}
	if !repliesFit(rest) {
		t.Fatal("a session at rest gets none")
	}
	for name, change := range map[string]func(*protocol.SessionSnapshot){
		"at work":   func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusRunning },
		"failed":    func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusError },
		"asks":      func(a *protocol.SessionSnapshot) { a.PendingPermissions = make([]protocol.SessionPermissionRequest, 1) },
		"side chat": func(a *protocol.SessionSnapshot) { a.SideChatOf = "x" },
		"archived":  func(a *protocol.SessionSnapshot) { a.Archived = true },
		"the demo":  func(a *protocol.SessionSnapshot) { a.Provider = demoProviderID },
	} {
		a := rest
		change(&a)
		if repliesFit(a) {
			t.Errorf("%s: gets replies", name)
		}
	}
}
