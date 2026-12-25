package protocol

import "testing"

func TestDoingOf(t *testing.T) {
	testing_ := &AgentDoing{Kind: DoingTesting}
	for _, tc := range []struct {
		name string
		a    AgentSnapshot
		want AgentDoingKind
	}{
		{"new agent", AgentSnapshot{Status: AgentStatusIdle}, DoingIdle},
		{"running tests", AgentSnapshot{Status: AgentStatusRunning, Doing: testing_}, DoingTesting},
		{"a daemon that does not say", AgentSnapshot{Status: AgentStatusRunning}, DoingWorking},
		{"asking before a command", AgentSnapshot{Status: AgentStatusRunning, Doing: testing_, PendingPermissions: []AgentPermissionRequest{{ID: "p"}}}, DoingWaiting},
		{"waiting for a lock", AgentSnapshot{Status: AgentStatusIdle, WaitingOn: &AgentWaitingOn{Lock: "build"}}, DoingWaiting},
		{"background subagent", AgentSnapshot{Status: AgentStatusIdle, ProviderSubagents: []ProviderSubagent{{Status: ProviderSubagentRunning}}}, DoingWaiting},
		{"failed", AgentSnapshot{Status: AgentStatusError}, DoingIdle},
		{"left over from a turn", AgentSnapshot{Status: AgentStatusIdle, Doing: testing_}, DoingIdle},
		{"archived", AgentSnapshot{Status: AgentStatusIdle, Archived: true, WaitingOn: &AgentWaitingOn{Lock: "build"}}, DoingIdle},
	} {
		if got := DoingOf(tc.a); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}
