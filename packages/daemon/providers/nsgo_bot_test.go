//go:build !js

package providers

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-agio/agent"
	"github.com/yldm-ai/kaji/packages/daemon/providers/nsgobottest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func nsgoBotConf(b *nsgobottest.Bot) protocol.ProviderUserConf {
	return protocol.ProviderUserConf{
		Extends: protocol.NSGoBotProviderID,
		Env:     map[string]string{protocol.NSGoBotAccessEnv: b.Access()},
		Options: map[string]any{protocol.NSGoBotOptionAddress: b.Host},
	}
}

func nsgoBotTestProvider(t *testing.T, b *nsgobottest.Bot) *profileProvider {
	t.Helper()
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	reg := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{protocol.NSGoBotProviderID: nsgoBotConf(b)}})
	t.Cleanup(reg.Close)
	p, ok := reg.Get(protocol.NSGoBotProviderID)
	if !ok {
		t.Fatal("the bot is not registered")
	}
	return p.(*profileProvider)
}

func nsgoBotContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func nsgoBotWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting until %s", what)
		}
	}
}

func (s *recordingSink) said() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.assistant
}

func TestNSGoBotEndpoint(t *testing.T) {
	fingerprint := strings.Repeat("ab", 32)
	code := func(port, fingerprint, token string) string {
		return `{"port":` + port + `,"fingerprint":"` + fingerprint + `","token":"` + token + `"}`
	}
	good := code("47841", fingerprint, "secret")
	for _, c := range []struct {
		address, code, addr string
		err                 error
	}{
		{"bot.local", good, "bot.local:47841", nil},
		{" 10.0.0.2 ", good + "\n", "10.0.0.2:47841", nil},
		{"10.0.0.2:9000", good, "10.0.0.2:9000", nil},
		{"fd00::2", good, "[fd00::2]:47841", nil},
		{"[fd00::2]", good, "[fd00::2]:47841", nil},
		{"[fd00::2]:9000", good, "[fd00::2]:9000", nil},
		{"", good, "", errNSGoBotNotConfigured},
		{"bot.local", "", "", errNSGoBotNotConfigured},
		{"https://bot.local", good, "", errNSGoBotAddress},
		{"me@bot.local", good, "", errNSGoBotAddress},
		{"bot.local:x", good, "", errNSGoBotAddress},
		{"bot.local:", good, "", errNSGoBotAddress},
		{":9000", good, "", errNSGoBotAddress},
		{"bot.local", "secret", "", errNSGoBotAccess},
		{"bot.local", code("0", fingerprint, "secret"), "", errNSGoBotAccess},
		{"bot.local", code("47841", "abcd", "secret"), "", errNSGoBotAccess},
		{"bot.local", code("47841", fingerprint, ""), "", errNSGoBotAccess},
	} {
		e, err := newNSGoBotEndpoint(map[string]string{protocol.NSGoBotAccessEnv: c.code}, map[string]any{protocol.NSGoBotOptionAddress: c.address})
		if e.addr != c.addr || !errors.Is(err, c.err) {
			t.Errorf("%q with %q = %q, %v; want %q, %v", c.address, c.code, e.addr, err, c.addr, c.err)
		}
	}
}

func TestNSGoBotStatus(t *testing.T) {
	b := nsgobottest.Start(t, nil)
	for _, c := range []struct {
		change func(*protocol.ProviderUserConf)
		want   protocol.ProviderStatus
	}{
		{func(*protocol.ProviderUserConf) {}, protocol.ProviderStatusReady},
		{func(c *protocol.ProviderUserConf) { c.Env = nil }, protocol.ProviderStatusUnavailable},
		{func(c *protocol.ProviderUserConf) { c.Env = map[string]string{protocol.NSGoBotAccessEnv: "{}"} }, protocol.ProviderStatusError},
	} {
		conf := nsgoBotConf(b)
		c.change(&conf)
		if s := NewNSGoBotProvider(conf).Snapshot(t.Context()); s.Status != c.want || !s.IsNSGoBot() {
			t.Errorf("status = %s, want %s", s.Status, c.want)
		}
	}
}

func TestNSGoBotCatalogShowsItsModel(t *testing.T) {
	b := nsgobottest.Start(t, nil)
	p := nsgoBotTestProvider(t, b)
	if err := p.Refresh(nsgoBotContext(t)); err != nil {
		t.Fatal(err)
	}
	models := p.Snapshot(t.Context()).Models
	if len(models) != 1 || models[0].ID != "studio-large" || models[0].Label != "Studio Large" || !models[0].IsDefault {
		t.Fatalf("models = %+v", models)
	}
	b.RemoveModel()
	if err := p.Refresh(nsgoBotContext(t)); err == nil || err.Error() != errNSGoBotNoModel.Error() {
		t.Fatalf("err without a model = %v", err)
	}
}

// The token must only reach the server the access code names, and every reason not to connect must be told apart.
func TestNSGoBotConnectionProblems(t *testing.T) {
	b, other := nsgobottest.Start(t, nil), nsgobottest.Start(t, nil)
	check := func(conf protocol.ProviderUserConf) error {
		return NewNSGoBotProvider(conf).CheckConnection(nsgoBotContext(t))
	}
	if err := check(nsgoBotConf(b)); err != nil {
		t.Fatal(err)
	}
	wrong := nsgoBotConf(b)
	wrong.Options = map[string]any{protocol.NSGoBotOptionAddress: other.Addr}
	if err := check(wrong); !errors.Is(err, errNSGoBotFingerprint) {
		t.Errorf("another server: err = %v", err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := l.Addr().String()
	l.Close()
	wrong.Options = map[string]any{protocol.NSGoBotOptionAddress: nobody}
	if err := check(wrong); err == nil || !strings.HasPrefix(err.Error(), "NSGo Bot cannot be reached at "+nobody) {
		t.Errorf("nobody there: err = %v", err)
	}
	b.Refuse("it is being updated")
	if err := check(nsgoBotConf(b)); err == nil || !strings.Contains(err.Error(), "it is being updated") {
		t.Errorf("a refusal: err = %v", err)
	}
	b.ChangeToken()
	if err := check(nsgoBotConf(b)); !errors.Is(err, errNSGoBotToken) {
		t.Errorf("an old token: err = %v", err)
	}
	if len(b.Prompts()) != 0 {
		t.Error("checking the connection sent the bot a message")
	}
}

func TestNSGoBotTurn(t *testing.T) {
	b := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, text string) {
		b.Apply(turn, agent.Event{Type: agent.ThinkingDelta, Segment: "s1", Text: "Look first."})
		b.Run(turn, "s2", "List the files", "notes.txt")
		b.Say(turn, "s3", "There is one file: notes.txt.")
		b.Apply(turn, agent.Event{Type: agent.Usage, Input: 120, Output: 7})
		b.Finish(turn, "")
	})
	// What others said to the bot is not part of this turn, even the same words.
	earlier := b.Begin("What is there?")
	b.Say(earlier, "s1", "Nothing yet.")
	b.Finish(earlier, "")
	p := nsgoBotTestProvider(t, b)
	sink := newRecordingSink()
	res, err := p.RunTurn(nsgoBotContext(t), TurnRequest{Prompt: "What is there?", Background: noBackground{}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if sink.assistant != "There is one file: notes.txt." || res.LastText != sink.assistant || sink.reasoning != "Look first." {
		t.Errorf("said %q, last %q, thought %q", sink.assistant, res.LastText, sink.reasoning)
	}
	if len(sink.tools) != 1 || sink.tools["turn-2/s2"] != protocol.ToolCallCompleted {
		t.Errorf("tools = %v", sink.tools)
	}
	if res.Usage.InputTokens != 120 || res.Usage.OutputTokens != 7 || res.Usage.ContextWindowMaxTokens != 100000 {
		t.Errorf("usage = %+v", res.Usage)
	}
	if res.Model != "Studio Large" {
		t.Errorf("model = %q, want the name of the bot's", res.Model)
	}
	if res.Persistence == nil || res.Persistence.ProviderSessionID != "bot" || res.Persistence.Provider != protocol.NSGoBotProviderID {
		t.Errorf("persistence = %+v", res.Persistence)
	}
}

func TestNSGoBotTurnProblems(t *testing.T) {
	b := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, _ string) { b.Finish(turn, "the model is out of credit") })
	p := nsgoBotTestProvider(t, b)
	run := func(req TurnRequest) error {
		_, err := p.RunTurn(nsgoBotContext(t), req, newRecordingSink())
		return err
	}
	if err := run(TurnRequest{Prompt: "Hello", Background: noBackground{}}); err == nil || err.Error() != "the model is out of credit" {
		t.Errorf("a failed turn: err = %v", err)
	}
	if err := run(TurnRequest{Prompt: "Name this branch"}); !errors.Is(err, errNSGoBotOwnConversation) {
		t.Errorf("a request of Kaji's own: err = %v", err)
	}
	picture := []protocol.SessionAttachment{{Type: "image", Name: "a.png", Path: "/tmp/a.png", MimeType: "image/png"}}
	if err := run(TurnRequest{Prompt: "Look", Attachments: picture, Background: noBackground{}}); !errors.Is(err, errNSGoBotFiles) {
		t.Errorf("a file: err = %v", err)
	}
	if got := b.Prompts(); len(got) != 1 {
		t.Errorf("the bot got %q", got)
	}
	b.RemoveModel()
	if err := run(TurnRequest{Prompt: "Hello", Background: noBackground{}}); err == nil || !strings.Contains(err.Error(), "no model is set yet") {
		t.Errorf("without a model: err = %v", err)
	}
}

func TestNSGoBotTakesMessagesDuringATurn(t *testing.T) {
	b := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, text string) {
		b.Say(turn, "s1", "Got "+text+". ")
		if text == "two" {
			b.Finish(turn, "")
		}
	})
	p := nsgoBotTestProvider(t, b)
	sink, steer := newRecordingSink(), make(chan string, 1)
	go func() {
		for sink.said() == "" {
			time.Sleep(5 * time.Millisecond)
		}
		steer <- "two"
	}()
	if _, err := p.RunTurn(nsgoBotContext(t), TurnRequest{Prompt: "one", SteerCh: steer, Background: noBackground{}}, sink); err != nil {
		t.Fatal(err)
	}
	if sink.assistant != "Got one. Got two. " {
		t.Fatalf("said %q", sink.assistant)
	}
}

func TestNSGoBotStop(t *testing.T) {
	b := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, _ string) {
		b.Apply(turn, agent.Event{Type: agent.ToolStart, Segment: "s0", Tool: "bash", Preview: "Wait"})
		b.Say(turn, "s1", "Working")
	})
	p := nsgoBotTestProvider(t, b)
	ctx, cancel := context.WithCancel(nsgoBotContext(t))
	sink := newRecordingSink()
	go func() {
		for sink.said() == "" {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := p.RunTurn(ctx, TurnRequest{Prompt: "Go", Background: noBackground{}}, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if b.Stops() != 1 {
		t.Fatalf("the bot was stopped %d times", b.Stops())
	}
	if got := sink.tools["turn-1/s0"]; got != protocol.ToolCallCanceled {
		t.Fatalf("the command is still shown as %s", got)
	}
}

// The bot works on while nobody is connected, so a lost connection must neither end the turn nor repeat what was shown.
func TestNSGoBotReconnects(t *testing.T) {
	t.Run("a short loss passes without a word", func(t *testing.T) {
		if sink := nsgoBotLosesConnection(t); len(sink.notices) != 0 {
			t.Fatalf("notices = %q", sink.notices)
		}
	})
	t.Run("a longer one is told, and so is its end", func(t *testing.T) {
		after := nsgoBotLostAfter
		nsgoBotLostAfter = 0
		defer func() { nsgoBotLostAfter = after }()
		sink := nsgoBotLosesConnection(t)
		if len(sink.notices) != 2 || !strings.Contains(sink.notices[0], "was lost") || !strings.Contains(sink.notices[1], "connected again") {
			t.Fatalf("notices = %q", sink.notices)
		}
	})
}

// nsgoBotLosesConnection runs a turn whose connection breaks in the middle of a sentence.
func nsgoBotLosesConnection(t *testing.T) *recordingSink {
	t.Helper()
	sink := newRecordingSink()
	b := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, _ string) {
		b.Apply(turn, agent.Event{Type: agent.TextDelta, Segment: "s1", Text: "First half, "})
		for sink.said() == "" {
			time.Sleep(5 * time.Millisecond)
		}
		b.Disconnect()
		b.Apply(turn, agent.Event{Type: agent.TextDelta, Segment: "s1", Text: "second half."})
		b.Finish(turn, "")
	})
	p := nsgoBotTestProvider(t, b)
	if _, err := p.RunTurn(nsgoBotContext(t), TurnRequest{Prompt: "Go", Background: noBackground{}}, sink); err != nil {
		t.Fatal(err)
	}
	if sink.assistant != "First half, second half." {
		t.Fatalf("said %q", sink.assistant)
	}
	if len(b.Prompts()) != 1 {
		t.Fatalf("the bot got %q", b.Prompts())
	}
	return sink
}

func TestNSGoBotRestartEndsTheTurn(t *testing.T) {
	sink := newRecordingSink()
	b := nsgobottest.Start(t, func(b *nsgobottest.Bot, turn, _ string) {
		b.Say(turn, "s1", "Working")
		nsgoBotWait(t, "the text was shown", func() bool { return sink.said() == "Working" })
		b.Restart()
	})
	// What was said before an earlier restart keeps its ID through this one.
	b.Finish(b.Begin("Hello"), "")
	b.Restart()
	p := nsgoBotTestProvider(t, b)
	if _, err := p.RunTurn(nsgoBotContext(t), TurnRequest{Prompt: "Go", Background: noBackground{}}, sink); !errors.Is(err, errNSGoBotRestarted) {
		t.Fatalf("err = %v", err)
	}
}

// Somebody else can stop the run a message waits for, and the bot drops the message then without a word.
func TestNSGoBotDroppedMessage(t *testing.T) {
	b := nsgobottest.Start(t, nil)
	b.HoldMessages()
	b.SetRunning(true)
	p := nsgoBotTestProvider(t, b)
	go func() {
		time.Sleep(2 * nsgoBotDroppedAfter)
		b.SetRunning(false)
	}()
	began := time.Now()
	_, err := p.RunTurn(nsgoBotContext(t), TurnRequest{Prompt: "Go", Background: noBackground{}}, newRecordingSink())
	if !errors.Is(err, errNSGoBotDropped) {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(began); took < 2*nsgoBotDroppedAfter {
		t.Fatalf("the message counted as dropped after %s, while the bot still worked", took)
	}
}

func TestNSGoBotHistory(t *testing.T) {
	b := nsgobottest.Start(t, nil)
	p := nsgoBotTestProvider(t, b)
	if list, err := p.ListProviderSessions(nsgoBotContext(t), "/work"); err != nil || len(list) != 0 {
		t.Fatalf("sessions of a new bot = %+v, %v", list, err)
	}
	turn := b.Begin("What is there?")
	b.Run(turn, "s1", "List the files", "notes.txt")
	b.Say(turn, "s2", "One file.")
	b.Finish(turn, "")
	b.Begin("Still running")
	list, err := p.ListProviderSessions(nsgoBotContext(t), "/work")
	if err != nil || len(list) != 1 || list[0].ProviderSessionID != "bot" || list[0].Cwd != "/work" || list[0].Title != "Still running" {
		t.Fatalf("sessions = %+v, %v", list, err)
	}
	items, err := p.ReadSessionHistory(nsgoBotContext(t), "bot", "/work")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range items {
		got = append(got, string(i.Type))
	}
	if want := []string{"user_message", "tool_call", "assistant_message"}; !slices.Equal(got, want) {
		t.Fatalf("history = %v, want %v", got, want)
	}
	if d := items[1].Detail; d == nil || d.Output != "notes.txt" || d.Description != "List the files" || items[1].ToolStatus != protocol.ToolCallCompleted {
		t.Fatalf("tool call = %+v", items[1])
	}
}
