//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var phoneLanguages = []string{"en", "ja", "zh-Hans"}

// composeLine is the recipients from the left.
func (r *phoneHostRig) composeLine() []string {
	var out []string
	for _, v := range r.Query("role:button") {
		if id, ok := strings.CutPrefix(v.Props.TestID, "compose-to-"); ok {
			out = append(out, id)
		}
	}
	return out
}

func (r *phoneHostRig) wantLine(what string, want ...string) {
	r.host.t.Helper()
	r.Settle()
	if got := r.composeLine(); !slices.Equal(got, want) {
		r.host.t.Fatalf("%s: the line is %v, want %v", what, got, want)
	}
}

func TestComposeLinesUpPeopleBeforeProviders(t *testing.T) {
	r := startCompose(t, state.ComposeTarget{Staff: "mia"})
	r.wantLine("Mia was asked", "staff-mia", "staff-ken", "session-codex", "session-claude", orderui.WorkAll)
	if f := r.Find("id:compose-to-staff-mia").WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 390 {
		t.Fatalf("the chosen one is out of sight: %v", f)
	}
}

// Whoever the host names after the page has opened joins the line behind those who are in it.
func TestComposeTakesInWhoComesLate(t *testing.T) {
	r := startPhoneHost(t, nil, nil, PhoneCompose)
	staff := r.s.Shell.Studio.GetUntracked().Staff
	r.s.Providers.Set(phoneHostProviders[:1])
	r.s.Shell.OpenCompose(state.ComposeTarget{Provider: "codex"})
	r.wantLine("before the host has said much", "session-codex", orderui.WorkAll)
	r.s.Providers.Set(phoneHostProviders)
	r.wantLine("after the providers", "session-codex", "session-claude", orderui.WorkAll)
	ken := protocol.StudioEmployee{ID: "ken", Name: "Ken", Room: "engineering"}
	staff.Set([]protocol.StudioEmployee{ken})
	r.wantLine("after the staff", "session-codex", "session-claude", "staff-ken", orderui.WorkAll)

	// The page waits for the person it was opened for.
	r.s.Shell.ComposeOpen.Set(false)
	staff.Set(nil)
	r.Settle()
	r.s.Shell.OpenCompose(state.ComposeTarget{Staff: "ken"})
	r.wantLine("before Ken is known", "session-codex", "session-claude", orderui.WorkAll)
	if r.Enabled("id:home-dispatch-send") {
		t.Fatal("a text for nobody can be sent")
	}
	staff.Set([]protocol.StudioEmployee{ken})
	r.wantLine("once Ken is known", "staff-ken", "session-codex", "session-claude", orderui.WorkAll)
	if !r.Find("id:compose-to-staff-ken").Props.Selected {
		t.Fatal("Ken was asked and is not chosen")
	}
}

// Without a provider yet there is nobody to choose, and the default one is chosen as it comes.
func TestComposeWaitsForTheDefaultSession(t *testing.T) {
	r := startPhoneHost(t, nil, nil, PhoneCompose)
	r.s.Providers.Set(nil)
	r.Settle()
	r.s.Shell.OpenCompose(state.ComposeTarget{})
	r.Settle()
	r.s.Providers.Set(phoneHostProviders)
	r.Settle()
	got := r.s.Home.Config.Get().Provider
	if line := r.composeLine(); got == "" || line[0] != "session-"+got || !r.Find("id:compose-to-session-"+got).Props.Selected {
		t.Fatalf("the default agent %q should be chosen and lead: %v", got, line)
	}
}

// What was typed before the host has named its projects, its providers or its staff stays on the page as they come.
func TestComposeKeepsWhatWasTypedBeforeTheHostAnswered(t *testing.T) {
	text := func(r *phoneHostRig, want string) {
		t := r.host.t
		t.Helper()
		r.Settle()
		if got := r.Find("id:home-dispatch-input").Text; got != want {
			t.Fatalf("the page reads %q, want %q", got, want)
		}
	}
	t.Run("projects", func(t *testing.T) {
		r := startPhoneHost(t, nil, nil, PhoneCompose)
		projects := r.s.Projects.Get()
		if len(projects) == 0 {
			t.Fatal("the host has no project")
		}
		r.s.Projects.Set(nil)
		r.s.Shell.OpenCompose(state.ComposeTarget{Provider: "codex"})
		r.Settle()
		r.Type("id:home-dispatch-input", "Pl")
		r.s.Projects.Set(projects)
		text(r, "Pl")
		r.Type("id:home-dispatch-input", "an")
		text(r, "Plan")
		if r.s.Home.HasUnassigned() {
			t.Fatal("the text is offered a second time")
		}
	})
	t.Run("staff", func(t *testing.T) {
		r := startPhoneHost(t, nil, nil, PhoneCompose)
		r.s.Home.SetDraft("For a session")
		r.s.Shell.OpenCompose(state.ComposeTarget{Staff: "ken"})
		r.Settle()
		r.s.Shell.Studio.GetUntracked().Staff.Set([]protocol.StudioEmployee{{ID: "ken", Name: "Ken", Room: "engineering"}})
		text(r, "")
		r.s.Shell.ComposeOpen.Set(false)
		r.s.Shell.Studio.GetUntracked().Staff.Set(nil)
		r.s.Home.SetDraft("")
		r.Settle()
		r.s.Shell.OpenCompose(state.ComposeTarget{Staff: "ken"})
		r.Settle()
		r.Type("id:home-dispatch-input", "Plan")
		r.s.Shell.Studio.GetUntracked().Staff.Set([]protocol.StudioEmployee{{ID: "ken", Name: "Ken", Room: "engineering"}})
		text(r, "Plan")
	})
}

// inside fails unless id holds a finger within the screen's side margins.
func (r *phoneHostRig) inside(what, id string, width float32) {
	r.host.t.Helper()
	f := r.Find("id:" + id).WindowFrame()
	if f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X < 0 || float32(f.Origin.X+f.Size.Width) > width+.5 {
		r.host.t.Errorf("%s: %s is at %v", what, id, f)
	}
}

func TestComposeLeadsModelIsARow(t *testing.T) {
	for _, tag := range phoneLanguages {
		sessions, ready := phoneCompany()
		r := startPhoneHost(t, sessions, ready, PhoneCompose, nsgotest.Size(320, 640), nsgotest.Environment(core.Environment{Locale: tag}))
		r.s.Shell.OpenCompose(state.ComposeTarget{Staff: "mia"})
		r.Settle()
		r.Advance(time.Second)
		r.Press("id:compose-options")
		r.Advance(time.Second)
		if !r.Exists("id:studio-lead-model") {
			r.Press("id:studio-lead")
			r.Advance(time.Second)
			r.Press("id:studio-new-lead")
			r.Advance(time.Second)
		}
		r.inside(tag, "home-config", 320)
		lead, row := r.Find("id:studio-lead"), r.Find("id:home-config >> id:studio-lead-model")
		if a, b := lead.WindowFrame(), row.WindowFrame(); a.Origin.X != b.Origin.X || a.Size.Width != b.Size.Width {
			t.Errorf("%s: the lead's row is at %v, the model's at %v", tag, a, b)
		}
		// Icon, label, value and chevron stand where the row over it has them.
		if len(lead.Children) != 4 || len(row.Children) != 4 {
			t.Fatalf("%s: the rows have %d and %d parts", tag, len(lead.Children), len(row.Children))
		}
		for i, left := range []bool{true, true, false, false} {
			a, b := lead.Children[i].WindowFrame(), row.Children[i].WindowFrame()
			if left && a.Origin.X != b.Origin.X || !left && a.Origin.X+a.Size.Width != b.Origin.X+b.Size.Width {
				t.Errorf("%s: part %d is at %v, in the lead's row at %v", tag, i, b, a)
			}
		}
	}
}

func TestBotPageLooksLikeAConversation(t *testing.T) {
	call := func(seq int64, tool string, d protocol.ToolCallDetail) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "session-a", Sequence: seq, Item: protocol.TimelineItem{ID: tool, Type: protocol.TimelineToolCall, ToolName: tool, ToolStatus: protocol.ToolCallCompleted, Detail: &d}}
	}
	rows := []protocol.TimelineRow{
		{SessionID: "session-a", Sequence: 1, Item: protocol.TimelineItem{ID: "u", Type: protocol.TimelineUserMessage, Text: "Tidy up"}},
		call(2, "Search", protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "x"}),
		call(3, "Edit", protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "a.go"}),
		{SessionID: "session-a", Sequence: 4, Item: protocol.TimelineItem{ID: "m", Type: protocol.TimelineAssistantMessage, Text: "Done."}},
	}
	for _, tag := range phoneLanguages {
		r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10)}, func(h *phoneHost) {
			h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Provider: "codex", HomeSessionID: "session-a"}}})
			h.answer(protocol.MsgFetchTimelineReq, func(json.RawMessage) (any, string) {
				return protocol.FetchTimelineResponse{Rows: rows, LastSequence: 4}, ""
			})
		}, func(cx *core.Scope, s *state.AppState, _ *orderui.PhoneStudio) core.Node {
			return PhoneBot(cx, s, "luna")
		}, nsgotest.Size(320, 640), nsgotest.Environment(core.Environment{Locale: tag}))
		r.WaitFor("id:bot-chat-input", 5*time.Second)
		r.s.TimelineSignal("session-a").Set(rows)
		r.Settle()
		if n := len(r.Query("id:bot-home-work")); n != 1 {
			t.Fatalf("%s: %d rows of work, want one", tag, n)
		}
		if tag == "en" && !r.Exists("id:bot-home-work >> text:Changed 1 file, searched once") {
			t.Fatal("the row does not say what was done")
		}
		box := r.Find("id:bot-chat-input-box")
		rest := box.WindowFrame()
		if rest.Size.Height != 46 || box.Style.CornerRadius != 23 {
			t.Errorf("%s: the field is %v high with corners of %v", tag, rest.Size.Height, box.Style.CornerRadius)
		}
		if r.Exists("id:bot-chat-send-btn") {
			t.Errorf("%s: there is nothing to send yet", tag)
		}
		r.Type("id:bot-chat-input", "Look at the calendar")
		r.Settle()
		r.inside(tag, "bot-chat-send-btn", 312)
		in, send := r.Find("id:bot-chat-input").WindowFrame(), r.Find("id:bot-chat-send-btn").WindowFrame()
		if in.Origin.X+in.Size.Width > send.Origin.X+.5 {
			t.Errorf("%s: the text runs under Send", tag)
		}
		if got := r.Find("id:bot-chat-input-box").WindowFrame(); got != rest {
			t.Errorf("%s: the field moved from %v to %v with the first word", tag, rest, got)
		}
		r.Type("id:bot-chat-input", "\none\ntwo\nthree\nfour\nfive\nsix\nseven")
		r.Settle()
		if got := r.Find("id:bot-chat-input-box").WindowFrame(); got.Size.Height < 100 || got.Size.Height > 146 {
			t.Errorf("%s: with eight lines the field is %v high", tag, got.Size.Height)
		}
	}
}

func TestControlNarrowDeckKeepsItsWords(t *testing.T) {
	for _, tag := range phoneLanguages {
		// head is the room of the card's words, at width and with others waiting behind it.
		head := func(width core.Points, others ...protocol.SessionSnapshot) (float32, *controlRig) {
			r := startControl(t, append([]protocol.SessionSnapshot{controlTalk("a", 30, controlAsks("ls"))}, others...), nsgotest.Size(width, 640), nsgotest.Environment(core.Environment{Locale: tag}))
			words := r.Find("id:request-head").Children[1]
			return float32(words.WindowFrame().Size.Width), r
		}
		got, r := head(320, controlTalk("b", 20, controlAsks("ls")), controlTalk("c", 10, controlAsks("ls")))
		if got < 170 {
			t.Errorf("%s: the words have %v points", tag, got)
		}
		if name, words := r.Find("id:request-head").Children[1].Children[0].Children[0].WindowFrame(), got; float32(name.Size.Width) > words {
			t.Errorf("%s: the name runs out of its column", tag)
		}
		next, card := r.Find("id:control-deck-next"), r.Find("id:request-card").WindowFrame()
		if f := next.WindowFrame(); f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X+f.Size.Width > card.Origin.X+card.Size.Width {
			t.Errorf("%s: the key to the next one is at %v in a card at %v", tag, f, card)
		}
		if !r.Exists("id:control-deck-next >> text:2") {
			t.Errorf("%s: the count of the others is missing", tag)
		}
		if _, wide := head(390, controlTalk("b", 20, controlAsks("ls"))); wide.Exists("id:control-deck-next >> text:1") {
			t.Errorf("%s: a wider phone shows who waits", tag)
		}
	}
}

// The keyboard comes up with the page, and on a phone on its side it leaves room for the text and what sends it. The recipients and the choices make way until it is gone.
func TestComposeSendsAboveTheKeyboard(t *testing.T) {
	const keyboard = 200
	for name, to := range map[string]state.ComposeTarget{"session": {Provider: "codex"}, "person": {Staff: "mia"}} {
		t.Run(name, func(t *testing.T) {
			env := func(keyboard core.Points) core.Environment {
				return core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", KeyboardHeight: keyboard}
			}
			sessions, ready := phoneCompany()
			r := startPhoneHost(t, sessions, ready, PhoneCompose, nsgotest.Size(844, 390), nsgotest.Environment(env(keyboard)))
			r.s.Shell.OpenCompose(to)
			r.Settle()
			r.Advance(time.Second)
			parts := []string{"home-dispatch-input", "home-dispatch-send"}
			if to.Provider != "" {
				parts = append(parts, "compose-attach")
			}
			above := func(what string, limit core.Points) {
				t.Helper()
				for _, id := range parts {
					if f := r.Find("id:" + id).WindowFrame(); f.Size.Height < 44 || f.Origin.Y+f.Size.Height > limit {
						t.Errorf("%s: %s is at %v, the keyboard at %v", what, id, f, limit)
					}
				}
			}
			parts = append(parts, "compose-keyboard-hide")
			above("landscape", 390-keyboard)
			r.Press("id:compose-keyboard-hide")
			r.Settle()
			if r.Find("id:home-dispatch-input").Focused {
				t.Error("landscape: the keyboard stays up")
			}
			parts = parts[:len(parts)-1]

			choices := []string{"compose-to", "compose-options"}
			r.SetEnvironment(env(0))
			above("landscape without the keyboard", 390)
			if r.Exists("id:compose-keyboard-hide") {
				t.Error("landscape: the key to put the keyboard away stays without one")
			}
			r.Resize(390, 844)
			r.SetEnvironment(env(336))
			above("portrait", 844-336)
			for _, id := range choices {
				if !r.Exists("id:" + id) {
					t.Errorf("portrait: %s is missing", id)
				}
			}
		})
	}
}
