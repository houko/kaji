//go:build !js

package phone

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startCard mounts one card in place, with the host marked as answering.
func startCard(t *testing.T, place RequestPlace, req state.ControlRequest) (*nsgotest.App, *int) {
	t.Helper()
	opened := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		name := func() string { return "Ken" }
		return core.View{Style: core.Style{Width: core.Pt(360)}, Children: []core.Node{
			RequestCard{App: s, Request: req, Place: place, Avatar: FaceAvatar{Face: name, Size: AvatarDeck}, Name: name, OnOpen: func() { opened++ }},
		}}
	}, nsgotest.Size(390, 844))
	app.Settle()
	return app, &opened
}

func askToRun(command string) state.ControlRequest {
	return state.ControlRequest{Key: "permission:p1", Kind: state.ControlPermission, Card: state.SlotCard{Kind: state.SlotPermission, Permission: protocol.SessionPermissionRequest{ID: "p1", ToolName: "Bash", Command: command}}}
}

func TestRequestCardShortCommand(t *testing.T) {
	app, _ := startCard(t, InDeck, askToRun("go test ./..."))
	if !app.Exists("id:request-allow") || !app.Exists("id:request-deny") || app.Exists("id:request-view") {
		t.Fatal("a command that shows whole can be allowed from the deck")
	}
	if app.Exists("id:request-always") {
		t.Fatal("the deck does not offer to allow for good")
	}
}

func TestRequestCardLongCommandIsNeverAllowedUnseen(t *testing.T) {
	long := strings.Repeat("echo one two three four five six seven\n", 14) + "rm -rf build"
	for _, place := range []RequestPlace{InDeck, InDock} {
		app, opened := startCard(t, place, askToRun(long))
		if app.Exists("id:request-allow") || !app.Exists("id:request-view") {
			t.Fatalf("place %d: a command that is cut can be allowed", place)
		}
		app.Press("id:request-view")
		if *opened != 0 {
			t.Fatalf("place %d: a card that has just come up took a tap", place)
		}
		app.Advance(state.CardGuard)
		app.Press("id:request-view")
		if *opened != 1 {
			t.Fatalf("place %d: the whole command did not open", place)
		}
	}

	app, opened := startCard(t, InThread, askToRun(long))
	if app.Exists("id:request-allow") || app.Exists("id:request-always") {
		t.Fatal("the conversation allows a command that is cut")
	}
	app.Advance(state.CardGuard)
	app.Press("id:request-view")
	app.Settle()
	if *opened != 0 || !app.Exists("id:request-allow") || app.Exists("id:request-view") {
		t.Fatal("the conversation shows the whole command in place, and then it can be allowed")
	}
}

func TestRequestCardAlwaysAsks(t *testing.T) {
	app, _ := startCard(t, InThread, askToRun("go test ./..."))
	app.Advance(state.CardGuard)
	app.Press("id:request-always")
	app.Advance(time.Second)
	if !app.Exists("id:request-always-yes") {
		t.Fatal("allowing for good was not confirmed")
	}
	// The daemon allows the tool and not the command, so that is what the card has to name.
	if got := app.Find("id:request-always").Props.Label; !strings.Contains(got, "Bash") || strings.Contains(got, "go test") {
		t.Fatalf("always allow is labelled %q", got)
	}
}

func TestRequestCardQuestions(t *testing.T) {
	ask := func(items ...protocol.SessionQuestionItem) state.ControlRequest {
		return state.ControlRequest{Key: "question:q1", Kind: state.ControlQuestion, Card: state.SlotCard{Kind: state.SlotQuestion, Question: protocol.SessionQuestionRequest{ID: "q1", Questions: items}}}
	}
	choice := protocol.SessionQuestionItem{Question: "Which one?", Options: []protocol.SessionQuestionOption{{Label: "First"}, {Label: "Second"}}}
	for name, c := range map[string]struct {
		req     state.ControlRequest
		answers bool
	}{
		"one choice":    {ask(choice), true},
		"free answer":   {ask(protocol.SessionQuestionItem{Question: "Why?"}), false},
		"two questions": {ask(choice, choice), false},
	} {
		app, _ := startCard(t, InDeck, c.req)
		if got := app.Exists("id:request-option-0"); got != c.answers {
			t.Errorf("%s: options in the deck = %v", name, got)
		}
		if got := app.Exists("id:request-open"); got == c.answers {
			t.Errorf("%s: the deck sends to the conversation = %v", name, got)
		}
	}
	app, _ := startCard(t, InThread, ask(protocol.SessionQuestionItem{Question: "Why?"}))
	if !app.Exists("id:request-reply-input") || !app.Exists("id:request-reply-send") {
		t.Fatal("the conversation has no field for a free answer")
	}
}

func TestUnbroken(t *testing.T) {
	const command = "go test ./session/... -race -count=20\nls"
	got := unbroken(command)
	if strings.ReplaceAll(got, joiner, "") != command {
		t.Fatalf("unbroken changed the command: %q", got)
	}
	for _, r := range []string{"-" + "race", "/session", "=20"} {
		if strings.Contains(got, r) {
			t.Errorf("%q can be broken after its first character in %q", r, got)
		}
	}
	if strings.Contains(got, " "+joiner) || strings.Contains(got, joiner+" ") {
		t.Errorf("a space no longer breaks in %q", got)
	}
}
