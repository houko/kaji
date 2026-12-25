//go:build !js

package mobile

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileWaitingAgents covers the phone's row of a workspace whose agent ended its turn to wait: it says what it waits for, in the color of a workspace at work, and what the agent does once it goes on.
func MobileWaitingAgents(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	app.Post(func() {
		agents := slices.Clone(st.Agents.GetUntracked())
		for i := range agents {
			a := &agents[i]
			switch a.ID {
			case "agent-main":
				a.WaitingOn = &protocol.AgentWaitingOn{AgentIDs: []string{"a", "b"}, Subagents: 1}
			case "agent-relay":
				a.WaitingOn = &protocol.AgentWaitingOn{Lock: "build"}
			}
		}
		st.Agents.Set(agents)
	})
	app.WaitFor("id:ws-row-main >> text:Waiting for 3 agents", 3*time.Second)
	app.WaitFor("id:ws-row-relay >> text:Waiting for lock build", 3*time.Second)
	app.Settle()
	app.Screenshot("waiting-agents/phone")

	// At work the row says what the agent does, and asking the user comes before that.
	app.Post(func() {
		agents := slices.Clone(st.Agents.GetUntracked())
		for i := range agents {
			a := &agents[i]
			if a.ID != "agent-main" && a.ID != "agent-relay" {
				continue
			}
			a.WaitingOn, a.Status = nil, protocol.AgentStatusRunning
			a.Doing = &protocol.AgentDoing{Kind: protocol.DoingTesting, Detail: "go test ./..."}
			if a.ID == "agent-relay" {
				a.Doing = &protocol.AgentDoing{Kind: protocol.DoingCoding, Detail: "main.go"}
			}
		}
		st.Agents.Set(agents)
	})
	app.WaitFor("id:ws-row-main >> text:Running tests", 3*time.Second)
	app.WaitFor("id:ws-row-relay >> text:Writing code", 3*time.Second)
	app.Settle()
	app.Screenshot("waiting-agents/phone-at-work")
}
