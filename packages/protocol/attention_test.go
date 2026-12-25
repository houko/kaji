package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAttentionKind(t *testing.T) {
	cases := map[string]string{
		"":                "",
		"finished":        AttentionFinished,
		"error":           AttentionError,
		"permission":      AttentionPermission,
		"permission:Bash": AttentionPermission,
		"question:plan":   AttentionPermission,
		"something-else":  "",
	}
	for in, want := range cases {
		if got := AttentionKind(in); got != want {
			t.Errorf("AttentionKind(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAgentIDListAcceptsStringOrArray(t *testing.T) {
	var one ClearAgentAttentionRequest
	if err := json.Unmarshal([]byte(`{"agentId":"a1"}`), &one); err != nil || len(one.AgentID) != 1 || one.AgentID[0] != "a1" {
		t.Fatalf("single id: %+v err=%v", one, err)
	}
	var many ClearAgentAttentionRequest
	if err := json.Unmarshal([]byte(`{"agentId":["a1","a2"]}`), &many); err != nil || len(many.AgentID) != 2 {
		t.Fatalf("id array: %+v err=%v", many, err)
	}
	var bad ClearAgentAttentionRequest
	if err := json.Unmarshal([]byte(`{"agentId":42}`), &bad); err == nil {
		t.Fatal("expected an error for a numeric agentId")
	}
}

func TestParseNotificationPreferencesFillsDefaults(t *testing.T) {
	def := DefaultNotificationPreferences()
	if got := ParseNotificationPreferences(nil); got.Enabled != def.Enabled || got.Events != def.Events {
		t.Fatalf("nil input should give defaults, got %+v", got)
	}
	if got := ParseNotificationPreferences([]byte("not json")); got.Events != def.Events {
		t.Fatalf("invalid input should give defaults, got %+v", got)
	}
	got := ParseNotificationPreferences([]byte(`{"events":{"agentFinished":true,"agentError":false},"plugins":{"muted":[" b ","a","b",""]}}`))
	if !got.Enabled || !got.Events.AgentFinished || got.Events.AgentError || !got.Events.AgentPermission || !got.Events.TerminalNeedsInput {
		t.Fatalf("partial events not merged with defaults: %+v", got.Events)
	}
	if strings.Join(got.Plugins.Muted, ",") != "a,b" {
		t.Fatalf("muted plugins not normalized: %v", got.Plugins.Muted)
	}
}

func TestNotificationPreferencesShouldDeliver(t *testing.T) {
	p := DefaultNotificationPreferences()
	checks := []struct {
		kind NotificationKind
		want bool
	}{
		{NotificationKind{Kind: "agent", Reason: AttentionPermission}, true},
		{NotificationKind{Kind: "agent", Reason: AttentionError}, true},
		{NotificationKind{Kind: "agent", Reason: AttentionFinished}, false},
		{NotificationKind{Kind: "terminal", Reason: TerminalAttentionNeedsInput}, true},
		{NotificationKind{Kind: "terminal", Reason: TerminalAttentionFinished}, false},
		{NotificationKind{Kind: "plugin", PluginID: "x"}, true},
	}
	for _, c := range checks {
		if got := p.ShouldDeliver(c.kind); got != c.want {
			t.Errorf("ShouldDeliver(%+v) = %v, want %v", c.kind, got, c.want)
		}
	}
	p.Plugins.Muted = []string{"x"}
	if p.ShouldDeliver(NotificationKind{Kind: "plugin", PluginID: "x"}) {
		t.Error("muted plugin delivered")
	}
	p.Enabled = false
	if p.ShouldDeliver(NotificationKind{Kind: "agent", Reason: AttentionPermission}) {
		t.Error("disabled preferences delivered")
	}
}

func TestNotificationPreviewStripsMarkdownAndTruncates(t *testing.T) {
	got := NotificationPreview("### Analysis for `demo`\n\n- Read **main.go** and [docs](https://example.com)\n```go\nx := 1\n```\n")
	if got != "Analysis for demo Read main.go and docs x := 1" {
		t.Fatalf("unexpected preview %q", got)
	}
	long := strings.Repeat("word ", 100)
	p := NotificationPreview(long)
	if len([]rune(p)) > notificationPreviewLimit || !strings.HasSuffix(p, "...") {
		t.Fatalf("long text not truncated: %d %q", len(p), p[len(p)-5:])
	}
	if NotificationPreview("  \n ") != "" {
		t.Fatal("blank text should give an empty preview")
	}
}

func TestBuildAgentAttentionNotification(t *testing.T) {
	ag := AgentSnapshot{ID: "a1", WorkspaceID: "w1", Title: "Fix login"}
	n := BuildAgentAttentionNotification("srv", ag, AttentionFinished, "**Done** with the fix")
	if n.Title != "Agent finished · Fix login" || n.Body != "Done with the fix" {
		t.Fatalf("finished notification: %+v", n)
	}
	if n.Data["agentId"] != "a1" || n.Data["workspaceId"] != "w1" || n.Data["reason"] != AttentionFinished || n.Data["serverId"] != "srv" {
		t.Fatalf("notification data: %+v", n.Data)
	}
	ag.PendingPermissions = []AgentPermissionRequest{{ToolName: "Bash", Description: "Run tests"}}
	if n := BuildAgentAttentionNotification("srv", ag, AttentionPermission, ""); n.Body != "Bash - Run tests" {
		t.Fatalf("permission body: %q", n.Body)
	}
	ag.PendingPermissions = nil
	if n := BuildAgentAttentionNotification("srv", ag, AttentionError, ""); n.Body != "Encountered an error." {
		t.Fatalf("error fallback body: %q", n.Body)
	}
}

func TestAgentAndWorkspaceStateBuckets(t *testing.T) {
	idle := AgentSnapshot{ID: "a", WorkspaceID: "w", Status: AgentStatusIdle}
	unread := idle
	unread.AttentionRequired, unread.AttentionReason = true, AttentionFinished
	failed := AgentSnapshot{ID: "b", WorkspaceID: "w", Status: AgentStatusError, AttentionRequired: true, AttentionReason: AttentionError}
	readError := AgentSnapshot{ID: "c", WorkspaceID: "w", Status: AgentStatusError}
	running := AgentSnapshot{ID: "d", WorkspaceID: "w", Status: AgentStatusRunning}
	asking := AgentSnapshot{ID: "e", WorkspaceID: "w", Status: AgentStatusRunning, AttentionRequired: true, AttentionReason: "permission:Bash", PendingPermissions: []AgentPermissionRequest{{ID: "p"}}}
	for snap, want := range map[*AgentSnapshot]string{&idle: BucketDone, &unread: BucketAttention, &failed: BucketFailed, &readError: BucketDone, &running: BucketRunning, &asking: BucketNeedsInput} {
		if got := AgentStateBucket(*snap); got != want {
			t.Errorf("AgentStateBucket(%s) = %q, want %q", snap.ID, got, want)
		}
	}
	if got := WorkspaceStateBucket([]AgentSnapshot{idle, unread, running}, "w"); got != BucketRunning {
		t.Errorf("running should outrank an unread finish, got %q", got)
	}
	if got := WorkspaceStateBucket([]AgentSnapshot{unread, failed, asking}, "w"); got != BucketNeedsInput {
		t.Errorf("needs input should win, got %q", got)
	}
	archived := asking
	archived.Archived = true
	if got := WorkspaceStateBucket([]AgentSnapshot{unread, archived}, "w"); got != BucketAttention {
		t.Errorf("archived agents must not count, got %q", got)
	}
	if got := WorkspaceStateBucket([]AgentSnapshot{unread}, "other"); got != BucketDone {
		t.Errorf("other workspaces must not count, got %q", got)
	}
}

func TestGlanceablePermission(t *testing.T) {
	agent := func(cmds ...string) AgentSnapshot {
		var a AgentSnapshot
		for i, c := range cmds {
			a.PendingPermissions = append(a.PendingPermissions, AgentPermissionRequest{ID: string(rune('a' + i)), Command: c})
		}
		return a
	}
	if p, op, ok := GlanceablePermission(agent("go test ./...")); !ok || p.ID != "a" || op != "go test ./..." {
		t.Fatalf("a plain command: %+v %q %v", p, op, ok)
	}
	question := agent("ls")
	question.PendingQuestions = []AgentQuestionRequest{{ID: "q"}}
	for name, a := range map[string]AgentSnapshot{"none": agent(), "two": agent("ls", "ls"), "with a question": question, "no operation": agent(""), "high risk": agent("sudo ls"), "too long": agent(strings.Repeat("x", GlanceableOperationLimit+1))} {
		if _, _, ok := GlanceablePermission(a); ok {
			t.Errorf("%s: answerable at a glance", name)
		}
	}
	for _, cmd := range []string{"rm -rf build", "rm -v -rf build", "rm build -rf", "rm --recursive build", "rm '-rf' build", "/bin/rm -Rv build", "find . -delete", "find . -name x -exec rm {} +", "git -C web reset --hard", "git reset HEAD~1 --hard", "git -C web clean -xdf", "git clean --force", "git -C web push --force", "git push -uf origin main", "git push origin +main", "chmod 777 -R .", "chown --recursive me ."} {
		if _, _, ok := GlanceablePermission(agent(cmd)); ok {
			t.Errorf("%q is answerable at a glance", cmd)
		}
	}
	for _, cmd := range []string{"rm build.log", "rm my-report.txt", "docker run --rm alpine tar -xf a.tar", "find . -name rm", "git -C web status", "git push origin fix-force", "git reset file.go", "git clean -n", "chmod +x run.sh", "cat main.go"} {
		if _, _, ok := GlanceablePermission(agent(cmd)); !ok {
			t.Errorf("%q is not answerable at a glance", cmd)
		}
	}
	for source, want := range map[AutoReviewSource]bool{AutoReviewSourcePolicy: false, AutoReviewSourceModel: false, AutoReviewSourceUnavailable: true} {
		a := agent("cat ~/.aws/credentials")
		a.PendingPermissions[0].AutoReview = &AutoReview{Decision: AutoReviewAsk, Source: source}
		if _, _, ok := GlanceablePermission(a); ok != want {
			t.Errorf("a request auto mode handed over by %s: answerable at a glance is %v", source, ok)
		}
	}
}

func TestAgentHasOwnWork(t *testing.T) {
	sub := func(status ProviderSubagentStatus, dismissed bool) []ProviderSubagent {
		return []ProviderSubagent{{ID: "s", Status: status, Background: true, Dismissed: dismissed}}
	}
	for name, tc := range map[string]struct {
		snap AgentSnapshot
		want bool
	}{
		"running turn":              {AgentSnapshot{Status: AgentStatusRunning}, true},
		"starting":                  {AgentSnapshot{Status: AgentStatusInitializing}, true},
		"idle":                      {AgentSnapshot{Status: AgentStatusIdle}, false},
		"subagent outlives turn":    {AgentSnapshot{Status: AgentStatusIdle, ProviderSubagents: sub(ProviderSubagentRunning, false)}, true},
		"subagent finished":         {AgentSnapshot{Status: AgentStatusIdle, ProviderSubagents: sub(ProviderSubagentCompleted, false)}, false},
		"subagent dismissed":        {AgentSnapshot{Status: AgentStatusIdle, ProviderSubagents: sub(ProviderSubagentRunning, true)}, false},
		"only a background command": {AgentSnapshot{Status: AgentStatusIdle, BackgroundWork: []BackgroundWorkItem{{ID: "b", Kind: BackgroundWorkKindShell}}}, false},
		"waits for another agent":   {AgentSnapshot{Status: AgentStatusIdle, WaitingOn: &AgentWaitingOn{}}, false},
		"archived with a subagent":  {AgentSnapshot{Status: AgentStatusIdle, Archived: true, ProviderSubagents: sub(ProviderSubagentRunning, false)}, false},
		"archived in its turn":      {AgentSnapshot{Status: AgentStatusRunning, Archived: true}, true},
	} {
		if got := AgentHasOwnWork(tc.snap); got != tc.want {
			t.Errorf("%s: AgentHasOwnWork = %v, want %v", name, got, tc.want)
		}
	}
}
