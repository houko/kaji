//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSessionNotes covers what a session says about itself outside its turns: a turn that is tried again, another model that takes over, where the work stands, and a rule it offers.
func TestPhoneSessionNotes(t *testing.T) {
	const overloaded = "API Error: 529 Overloaded"
	retry := protocol.TurnRetry{Attempt: 1, Max: 3, WaitSeconds: 30, Error: overloaded}
	rows := append(loginTurn(),
		protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "r", Severity: "warning", Text: retry.Text(), Retry: &retry},
		protocol.TimelineItem{Type: protocol.TimelineModelBackup, ID: "h", Text: "written by the daemon", FromProvider: "claude", ToProvider: "codex", Handover: &protocol.ModelHandover{FromModel: "opus", ToModel: "gpt-5", Error: overloaded}},
	)
	for lang, want := range map[string][]string{
		"en":      {"Trying again in 30 s", "goes on"},
		"ja":      {"30 秒後", "続けます"},
		"zh-Hans": {"30 秒后", "继续"},
	} {
		t.Run(lang, func(t *testing.T) {
			s := startPhone(t, core.Environment{Locale: lang, FontScale: 1.3}, core.Size{Width: 320, Height: 640}, rows, PhoneView)
			for i, id := range []string{"turn-retry-notice", "model-handover-row"} {
				s.WaitFor("id:"+id+" >> text:/(?s)"+want[i]+".*"+overloaded+"/", 3*time.Second)
			}
			if s.Exists("id:session-recap") || s.Exists("id:rule-proposal") {
				t.Error("a session without a recap or a rule shows one")
			}

			s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
				a := all[0]
				a.Sequence++
				a.Recap = &protocol.SessionRecap{Ask: "Signing in after the update", Text: "The login is fixed, the release is next."}
				a.RuleProposals = []protocol.RuleProposal{{ID: "p", Text: "Run the race detector before a push.", Reason: "It found the login bug."}}
				return []protocol.SessionSnapshot{a}
			})
			s.WaitFor("id:session-recap >> text:/(?s)Signing in after the update.The login is fixed, the release is next\\./", 3*time.Second)
			s.WaitFor("id:rule-proposal >> text:/race detector/", 3*time.Second)
			for _, id := range []string{"rule-proposal-decline", "rule-proposal-review"} {
				if f := s.FindMounted("id:" + id).WindowFrame(); f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320 {
					t.Errorf("%s is at %v", id, f)
				}
			}
			s.Press("id:rule-proposal-review")
			s.WaitFor("id:rule-dialog >> id:rule-adopt", 3*time.Second)
		})
	}
}
