//go:build !js

package pages

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskscreens "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBotPageSaysThatItsTurnWasCutShort opens a bot whose last turn was stopped, or cut off by the daemon's end.
func TestBotPageSaysThatItsTurnWasCutShort(t *testing.T) {
	stopped := protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedStopped, TurnDurationMs: 42_000, Text: "Stopped after 42s"}
	cut := protocol.TimelineItem{Type: protocol.TimelineTurnInterrupted, Interrupted: protocol.TurnInterruptedDaemonExit, Text: protocol.TurnCutByExitText}
	for _, c := range []struct {
		name, locale string
		phone        bool
		end          protocol.TimelineItem
		want         string
	}{
		{"stopped", "en", false, stopped, "Stopped after 42s"},
		{"stopped on the phone", "en", true, stopped, "Stopped after 42 sec"},
		{"cut off", "ja", false, cut, "Kaji が予期せず終了したため、このターンは完了していません"},
		{"cut off on the phone", "ja", true, cut, "Kaji が予期せず終了したため、このターンは完了していません"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bot := protocol.Bot{ID: "luna", Name: "Luna", Provider: "codex", HomeSessionID: "agent-a"}
			c.end.ID = "end"
			items := []protocol.TimelineItem{
				{ID: "u", Type: protocol.TimelineUserMessage, Text: "Tidy up"},
				{ID: "c", Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCanceled, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."}},
				c.end,
			}
			rows := make([]protocol.TimelineRow, len(items))
			for i, it := range items {
				rows[i] = protocol.TimelineRow{SessionID: "agent-a", Sequence: int64(i + 1), Item: it}
			}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				s.Bots.Bots.Set([]protocol.Bot{bot})
				s.Bots.SelectedBotID.Set(bot.ID)
				s.Sessions.Set([]protocol.SessionSnapshot{controlTalk("a", 10)})
				s.TimelineSignal("agent-a").Set(rows)
				if !c.phone {
					return deskscreens.BotHomeTab(cx, s)
				}
				s.CompactLayout.Set(true)
				return botPhoneHome(cx, s, func() protocol.Bot { return bot }, screens.BotsConfirms{NewChat: core.NewSignal(cx, false)})
			}, nsgotest.Size(700, 900), nsgotest.Environment(core.Environment{Locale: c.locale}))
			app.WaitFor("id:bot-home-messages >> text:"+c.want+" >> nth=0", 3*time.Second)
		})
	}
}

// TestCutTurnIsExplainedInTheUsersLanguage reads the reason of a turn the daemon's end cut off where an agent's last error shows, and a provider's own words, which stay as they are.
func TestCutTurnIsExplainedInTheUsersLanguage(t *testing.T) {
	const translated = "Kaji が予期せず終了したため、このターンは完了していません"
	s := startControl(t, nil).s
	for lastError, want := range map[string]string{protocol.TurnCutByExitText: translated, "The build ran out of space": "The build ran out of space"} {
		a := controlTalk("a", 10, controlDone(protocol.AttentionError))
		a.LastError = lastError
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			home := state.HomeRow{Workspace: protocol.Workspace{ID: "a"}, Kind: state.AttentionFailed, Session: a}
			if got := home.Summary(cx); got != want {
				t.Errorf("the row on Home says %q, want %q", got, want)
			}
			for _, owner := range []state.ControlRow{{}, {Owner: state.ControlMission}} {
				owner.Kind, owner.Session = state.AttentionFailed, a
				if got := (controlRowState{cx: cx, controlPage: &controlPage{app: s}, row: func() state.ControlRow { return owner }}).preview(); got != want {
					t.Errorf("the row on Control says %q, want %q", got, want)
				}
			}
			if got := screens.ControlWaitText(cx, lastError); got != want {
				t.Errorf("the Studio control room says %q, want %q", got, want)
			}
			contact := workContact{workTeam: workTeam{app: s}, row: func() state.ControlRow {
				return state.ControlRow{Workspace: home.Workspace, Kind: state.AttentionFailed, Session: a}
			}}
			return core.View{Children: []core.Node{deskscreens.HomeLastTurn(cx, func() state.HomeRow { return home }), contact.current(cx)}}
		}, nsgotest.Environment(core.Environment{Locale: "ja"}))
		for _, id := range []string{"home-last-turn", "phone-contact-chat"} {
			if !app.Exists("id:" + id + " >> text:" + want) {
				t.Errorf("%s does not say %q", id, want)
			}
		}
	}
}
