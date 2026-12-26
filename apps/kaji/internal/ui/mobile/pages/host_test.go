//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneHost is a computer whose answers the test writes. What it has no answer for gets an empty one.
type phoneHost struct {
	t       *testing.T
	mu      sync.Mutex
	answers map[string]func(json.RawMessage) (any, string)
	asked   map[string][]json.RawMessage
}

// phoneHostRig is a phone page connected to a phoneHost.
type phoneHostRig struct {
	*nsgotest.App
	s    *state.AppState
	host *phoneHost
}

// answer has the host answer requests of type kind with what f returns, a value or an error.
func (h *phoneHost) answer(kind string, f func(json.RawMessage) (any, string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answers[kind] = f
}

func (h *phoneHost) always(kind string, v any) {
	h.answer(kind, func(json.RawMessage) (any, string) { return v, "" })
}

// got are the requests of type kind the host was sent.
func (h *phoneHost) got(kind string) []json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.asked[kind])
}

func (h *phoneHost) serve(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	send := func(env protocol.Envelope) {
		b, _ := json.Marshal(env)
		_ = conn.Write(r.Context(), websocket.MessageText, b)
	}
	for {
		_, raw, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var env protocol.Envelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		switch env.Type {
		case protocol.EnvelopeHello:
			info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "phone-host"})
			send(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
		case protocol.EnvelopePing:
			send(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
		case protocol.EnvelopeSession:
			var req protocol.SessionMessage
			if json.Unmarshal(env.Payload, &req) != nil {
				continue
			}
			h.mu.Lock()
			h.asked[req.Type] = append(h.asked[req.Type], req.Data)
			f := h.answers[req.Type]
			h.mu.Unlock()
			// An answer may wait for the test, and must not hold the others up.
			go func() {
				out, fail := any(map[string]any{}), ""
				if f != nil {
					out, fail = f(req.Data)
				}
				resp := protocol.SessionMessage{Type: strings.TrimSuffix(req.Type, "request") + "response", RequestID: req.RequestID}
				if fail != "" {
					resp.Type, resp.Error = protocol.MsgRPCError, fail
				} else {
					resp.Data, _ = protocol.MarshalSessionPayload(out)
				}
				payload, _ := json.Marshal(resp)
				send(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
			}()
		}
	}
}

var phoneHostProviders = []protocol.ProviderSnapshotEntry{
	{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, Modes: []protocol.SessionMode{{ID: "ask", Label: "Ask"}, {ID: "full", Label: "Full access"}}},
	{Provider: "claude", Label: "Claude", Enabled: true, Status: protocol.ProviderStatusReady},
}

// startPhoneHost mounts page on a phone whose host has sessions, one workspace for each. ready, which may be nil, writes more answers.
func startPhoneHost(t *testing.T, sessions []protocol.SessionSnapshot, ready func(*phoneHost), page func(*core.Scope, *state.AppState, *orderui.PhoneStudio) core.Node, opts ...nsgotest.Option) *phoneHostRig {
	t.Helper()
	h := &phoneHost{t: t, answers: map[string]func(json.RawMessage) (any, string){}, asked: map[string][]json.RawMessage{}}
	var spaces []protocol.Workspace
	for _, a := range sessions {
		if !slices.ContainsFunc(spaces, func(w protocol.Workspace) bool { return w.ID == a.WorkspaceID }) {
			spaces = append(spaces, protocol.Workspace{ID: a.WorkspaceID, Title: "Talk " + a.WorkspaceID, ProjectID: "kaji"})
		}
	}
	projects := []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}}
	h.always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: projects, Workspaces: spaces, Sessions: sessions})
	h.always(protocol.MsgFetchWorkspacesReq, spaces)
	h.always(protocol.MsgProvidersListReq, phoneHostProviders)
	h.always(protocol.MsgStudioStaffReq, []protocol.StudioEmployee{})
	if ready != nil {
		ready(h)
	}
	srv := httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(srv.Close)
	r := &phoneHostRig{host: h}
	r.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		r.s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws", SkipFirstRun: true})
		ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
		r.s.CompactLayout.Set(true)
		return core.View{Style: phone.Fill, Children: []core.Node{page(cx, r.s, NewPhoneStudio(cx, r.s))}}
	}, append([]nsgotest.Option{nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{Locale: "en"})}, opts...)...)
	r.WaitUntil(10*time.Second, func() bool {
		return r.s.ConnStatus.GetUntracked() == "connected" && len(r.s.Sessions.GetUntracked()) == len(sessions) && len(r.s.Workspaces.GetUntracked()) == len(spaces) && len(r.s.Providers.GetUntracked()) == len(phoneHostProviders) && r.s.Shell.Studio.GetUntracked().Ready.GetUntracked() && r.s.Shell.Studio.GetUntracked().StaffRead.GetUntracked()
	})
	r.Settle()
	r.Advance(state.CardGuard)
	return r
}

func phoneControlPage(cx *core.Scope, s *state.AppState, studio *orderui.PhoneStudio) core.Node {
	s.Shell.SelectMobileTab(state.MobileTabControl)
	return PhoneControl(cx, s, studio)
}

func TestControlAnswerTheHostNeverTookAsksAgain(t *testing.T) {
	asks := controlTalk("a", 10, controlAsks("go test"))
	asks.Sequence = 5
	refuse := make(chan struct{})
	r := startPhoneHost(t, []protocol.SessionSnapshot{asks}, func(h *phoneHost) {
		h.answer(protocol.MsgPermissionRespReq, func(json.RawMessage) (any, string) { <-refuse; return nil, "the link is gone" })
	}, phoneControlPage)
	r.Press("id:request-allow")
	r.Advance(2 * state.AnswerHold)
	if len(r.s.Control.Deck.Get()) != 0 {
		t.Fatal("the deck should go on while the answer is on its way")
	}
	// The host's own snapshot has not moved, and still has to win over the local one.
	asks.Title = "as the host has it"
	r.host.always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Sessions: []protocol.SessionSnapshot{asks}})
	close(refuse)
	r.WaitUntil(5*time.Second, func() bool { return r.s.Sessions.GetUntracked()[0].Title == asks.Title })
	r.Settle()
	if deck := r.s.Control.Deck.Get(); len(deck) != 1 || deck[0].Card.Permission.ID != "ask-a" || r.s.Sessions.Get()[0].Sequence != asks.Sequence {
		t.Fatalf("the request did not come back: deck %+v", deck)
	}
	r.Advance(state.CardGuard)
	r.Press("id:request-allow")
	r.WaitUntil(5*time.Second, func() bool { return len(r.host.got(protocol.MsgPermissionRespReq)) == 2 })
}

func TestControlRetrySendsOnce(t *testing.T) {
	sent := make(chan struct{})
	prompt := []protocol.TimelineRow{{Sequence: 1, Item: protocol.TimelineItem{ID: "m1", Type: protocol.TimelineUserMessage, Text: "ship it"}}}
	child := controlTalk("b", 5, controlDone(protocol.AttentionError))
	child.ID, child.ParentSessionID = "child", "session-b"
	r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlDone(protocol.AttentionError)), controlTalk("b", 20), child}, func(h *phoneHost) {
		h.always(protocol.MsgFetchTimelineReq, protocol.FetchTimelineResponse{Rows: prompt, LastSequence: 1})
		h.answer(protocol.MsgSendSessionMsgReq, func(json.RawMessage) (any, string) { <-sent; return nil, "no answer" })
	}, phoneControlPage)
	const retry = "id:control-act-workspace:a"
	r.WaitFor(retry, 5*time.Second)
	if row, _ := r.s.Control.Row("workspace:b"); row.Kind != state.AttentionFailed || r.Exists("id:control-act-workspace:b") {
		t.Fatalf("a sub-agent's failure (row %v) should not send its parent's message again", row.Kind)
	}
	r.Press(retry)
	r.Settle()
	if r.Exists(retry) {
		t.Fatal("Retry can be tapped again while the message is on its way")
	}
	close(sent)
	r.WaitFor(retry, 5*time.Second)
	if n := len(r.host.got(protocol.MsgSendSessionMsgReq)); n != 1 {
		t.Fatalf("the message went out %d times", n)
	}
}

func TestBotPageAnswersOneRequestAtATime(t *testing.T) {
	a := controlTalk("a", 10, controlAsks("go test"))
	second := a.PendingPermissions[0]
	second.ID, second.Command, second.CreatedAt = "ask-2", "rm -rf build", second.CreatedAt.Add(time.Second)
	a.PendingPermissions = append(a.PendingPermissions, second)
	r := startPhoneHost(t, []protocol.SessionSnapshot{a}, func(h *phoneHost) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Provider: "codex", HomeSessionID: a.ID}}})
	}, func(cx *core.Scope, s *state.AppState, _ *orderui.PhoneStudio) core.Node {
		return PhoneBot(cx, s, "luna")
	})
	const allow = "id:bot-home-perm-allow"
	r.WaitFor(allow, 5*time.Second)
	r.Advance(state.CardGuard)
	r.Press(allow)
	r.Settle()
	if r.Exists(allow) || !r.Exists("id:bot-home-perm-outcome") {
		t.Fatal("the answered card should show its outcome alone")
	}
	r.Advance(state.AnswerHold)
	r.Press(allow)
	r.Settle()
	if r.Exists("id:bot-home-perm-outcome") {
		t.Fatal("the card that has just come up took a tap")
	}
	r.Advance(state.CardGuard)
	r.Press(allow)
	r.WaitUntil(5*time.Second, func() bool { return len(r.host.got(protocol.MsgPermissionRespReq)) == 2 })
	r.Advance(state.AnswerHold)
	if r.Exists("id:bot-home-permissions") {
		t.Fatal("nothing is asked any more")
	}
}

// phoneCompany has Ken lead a mission that Mia builds.
func phoneCompany() (sessions []protocol.SessionSnapshot, ready func(*phoneHost)) {
	ken, mia := controlTalk("w", 10), controlTalk("w", 5, controlWorks)
	ken.ID, ken.Provider, ken.Mode = "session-ken", "codex", "ask"
	mia.ID, mia.Provider, mia.Mode = "session-mia", "codex", "ask"
	staff := []protocol.StudioEmployee{{ID: "ken", Name: "Ken", Room: "engineering"}, {ID: "mia", Name: "Mia", Room: "engineering", Seat: 1}}
	mission := protocol.BotItem{ID: "m1", BotID: "ken", SessionID: ken.ID, WorkspaceID: "w", Title: "Search", Status: protocol.BotItemInProgress, CreatedAt: ken.UpdatedAt, UpdatedAt: ken.UpdatedAt,
		Studio: &protocol.StudioMission{Phase: "building", Lead: "Ken", Room: "engineering", ProjectID: "kaji", ActiveID: mia.ID, Hires: []protocol.StudioHire{{EmployeeID: "mia", Name: "Mia", Role: "Engineer", SessionID: mia.ID}}}}
	return []protocol.SessionSnapshot{ken, mia}, func(h *phoneHost) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "ken", Name: "Ken", Provider: "codex"}}})
		h.always(protocol.MsgBotItemListReq, map[string]any{"items": []protocol.BotItem{mission}})
		h.always(protocol.MsgStudioStaffReq, staff)
	}
}

func TestLeadsPageChangesTheirOwnSession(t *testing.T) {
	sessions, ready := phoneCompany()
	r := startPhoneHost(t, sessions, ready, func(cx *core.Scope, s *state.AppState, studio *orderui.PhoneStudio) core.Node {
		return PhoneContact(cx, s, studio, "ken")
	})
	if row, ok := r.s.Control.Row("mission:m1"); !ok || row.Session.ID != "session-mia" || row.Staff.ID != "ken" {
		t.Fatalf("Ken's row should have the session whose turn it is, got %q", row.Session.ID)
	}
	r.Press("id:contact-permissions")
	r.Advance(time.Second)
	r.Press("id:contact-mode-1")
	r.WaitUntil(5*time.Second, func() bool { return len(r.host.got(protocol.MsgUpdateSessionReq)) == 1 })
	var req protocol.UpdateSessionRequest
	if err := json.Unmarshal(r.host.got(protocol.MsgUpdateSessionReq)[0], &req); err != nil || req.SessionID != "session-ken" || req.Mode != "full" {
		t.Fatalf("the change went to %q (%v), want Ken's own session", req.SessionID, err)
	}
}

func startCompose(t *testing.T, to state.ComposeTarget) *phoneHostRig {
	t.Helper()
	sessions, ready := phoneCompany()
	r := startPhoneHost(t, sessions, ready, PhoneCompose)
	r.s.Shell.OpenCompose(to)
	r.Settle()
	r.Advance(time.Second)
	return r
}

func TestComposeRingsWhoStarts(t *testing.T) {
	r := startCompose(t, state.ComposeTarget{Provider: "codex"})
	want := func(what, provider string) {
		t.Helper()
		r.Settle()
		for _, id := range []string{"codex", "claude"} {
			if got := r.Find("id:compose-to-session-" + id).Props.Selected; got != (id == provider) {
				t.Fatalf("%s: %s ringed = %v, want %s", what, id, got, provider)
			}
		}
		if got := r.s.Home.Config.Get().Provider; got != provider {
			t.Fatalf("%s: %s would start, want %s", what, got, provider)
		}
	}
	want("as asked", "codex")
	// The host now names Claude first, which makes it the default.
	r.s.Providers.Set([]protocol.ProviderSnapshotEntry{phoneHostProviders[1], phoneHostProviders[0]})
	want("after the default changed", "codex")
	r.s.Home.SetProvider("claude")
	want("after the options named another", "claude")
	r.Press("id:compose-to-session-codex")
	want("after a tap", "codex")
}

func TestComposeNamesWhoGetsTheOrder(t *testing.T) {
	for staff, own := range map[string]bool{"ken": true, "mia": false} {
		r := startCompose(t, state.ComposeTarget{Staff: staff, Project: "kaji"})
		label := r.Find("id:home-dispatch-send").Props.Label
		if got := strings.Contains(strings.ToLower(label), staff); got != own {
			t.Errorf("work for %s: the button says %q", staff, label)
		}
	}
}

// TestComposeLinesUpWhoArrivesLate opens the page before the host has named anyone.
func TestComposeLinesUpWhoArrivesLate(t *testing.T) {
	r := startPhoneHost(t, nil, nil, PhoneCompose)
	line := func() (keys []string) {
		r.Settle()
		var ends []core.Points
		for _, v := range r.Query("id:compose-to >> role:button") {
			keys, ends = append(keys, strings.TrimPrefix(v.Props.TestID, "compose-to-")), append(ends, v.WindowFrame().Origin.X)
		}
		if !slices.IsSorted(ends) {
			t.Fatalf("%q stand at %v", keys, ends)
		}
		return keys
	}
	want := func(what string, keys ...string) {
		t.Helper()
		if got := line(); !slices.Equal(got, keys) {
			t.Fatalf("%s: %q, want %q", what, got, keys)
		}
	}
	r.s.Providers.Set(phoneHostProviders[:1])
	r.Settle()
	r.s.Shell.OpenCompose(state.ComposeTarget{Provider: "codex"})
	want("as it opens", "session-codex", "everyone")
	studio := r.s.Shell.Studio.GetUntracked()
	studio.Staff.Set([]protocol.StudioEmployee{{ID: "ken", Name: "Ken", Room: "engineering"}})
	want("with the staff", "session-codex", "staff-ken", "everyone")
	r.s.Providers.Set([]protocol.ProviderSnapshotEntry{phoneHostProviders[1], phoneHostProviders[0]})
	want("with another provider", "session-codex", "staff-ken", "session-claude", "everyone")
}
