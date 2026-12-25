package protocol

import (
	"encoding/json"
	"regexp"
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

func TestSessionIDListAcceptsStringOrArray(t *testing.T) {
	var one ClearSessionAttentionRequest
	if err := json.Unmarshal([]byte(`{"sessionId":"a1"}`), &one); err != nil || len(one.SessionID) != 1 || one.SessionID[0] != "a1" {
		t.Fatalf("single id: %+v err=%v", one, err)
	}
	var many ClearSessionAttentionRequest
	if err := json.Unmarshal([]byte(`{"sessionId":["a1","a2"]}`), &many); err != nil || len(many.SessionID) != 2 {
		t.Fatalf("id array: %+v err=%v", many, err)
	}
	var bad ClearSessionAttentionRequest
	if err := json.Unmarshal([]byte(`{"sessionId":42}`), &bad); err == nil {
		t.Fatal("expected an error for a numeric sessionId")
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
	got := ParseNotificationPreferences([]byte(`{"events":{"sessionFinished":true,"sessionError":false},"plugins":{"muted":[" b ","a","b",""]}}`))
	if !got.Enabled || !got.Events.SessionFinished || got.Events.SessionError || !got.Events.SessionPermission || !got.Events.TerminalNeedsInput {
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
		{NotificationKind{Kind: "session", Reason: AttentionPermission}, true},
		{NotificationKind{Kind: "session", Reason: AttentionError}, true},
		{NotificationKind{Kind: "session", Reason: AttentionFinished}, false},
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
	if p.ShouldDeliver(NotificationKind{Kind: "session", Reason: AttentionPermission}) {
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

func TestBuildSessionAttentionNotification(t *testing.T) {
	ag := SessionSnapshot{ID: "a1", WorkspaceID: "w1", Title: "Fix login"}
	n := BuildSessionAttentionNotification("srv", ag, AttentionFinished, "**Done** with the fix")
	if n.Title != "Session finished · Fix login" || n.Body != "Done with the fix" {
		t.Fatalf("finished notification: %+v", n)
	}
	if n.Data["sessionId"] != "a1" || n.Data["workspaceId"] != "w1" || n.Data["reason"] != AttentionFinished || n.Data["serverId"] != "srv" {
		t.Fatalf("notification data: %+v", n.Data)
	}
	ag.PendingPermissions = []SessionPermissionRequest{{ToolName: "Bash", Description: "Run tests"}}
	if n := BuildSessionAttentionNotification("srv", ag, AttentionPermission, ""); n.Body != "Bash - Run tests" {
		t.Fatalf("permission body: %q", n.Body)
	}
	ag.PendingPermissions = nil
	if n := BuildSessionAttentionNotification("srv", ag, AttentionError, ""); n.Body != "Encountered an error." {
		t.Fatalf("error fallback body: %q", n.Body)
	}
}

func TestSessionAndWorkspaceStateBuckets(t *testing.T) {
	idle := SessionSnapshot{ID: "a", WorkspaceID: "w", Status: SessionStatusIdle}
	unread := idle
	unread.AttentionRequired, unread.AttentionReason = true, AttentionFinished
	failed := SessionSnapshot{ID: "b", WorkspaceID: "w", Status: SessionStatusError, AttentionRequired: true, AttentionReason: AttentionError}
	readError := SessionSnapshot{ID: "c", WorkspaceID: "w", Status: SessionStatusError}
	running := SessionSnapshot{ID: "d", WorkspaceID: "w", Status: SessionStatusRunning}
	asking := SessionSnapshot{ID: "e", WorkspaceID: "w", Status: SessionStatusRunning, AttentionRequired: true, AttentionReason: "permission:Bash", PendingPermissions: []SessionPermissionRequest{{ID: "p"}}}
	for snap, want := range map[*SessionSnapshot]string{&idle: BucketDone, &unread: BucketAttention, &failed: BucketFailed, &readError: BucketDone, &running: BucketRunning, &asking: BucketNeedsInput} {
		if got := SessionStateBucket(*snap); got != want {
			t.Errorf("SessionStateBucket(%s) = %q, want %q", snap.ID, got, want)
		}
	}
	if got := WorkspaceStateBucket([]SessionSnapshot{idle, unread, running}, "w"); got != BucketRunning {
		t.Errorf("running should outrank an unread finish, got %q", got)
	}
	if got := WorkspaceStateBucket([]SessionSnapshot{unread, failed, asking}, "w"); got != BucketNeedsInput {
		t.Errorf("needs input should win, got %q", got)
	}
	archived := asking
	archived.Archived = true
	if got := WorkspaceStateBucket([]SessionSnapshot{unread, archived}, "w"); got != BucketAttention {
		t.Errorf("archived sessions must not count, got %q", got)
	}
	if got := WorkspaceStateBucket([]SessionSnapshot{unread}, "other"); got != BucketDone {
		t.Errorf("other workspaces must not count, got %q", got)
	}
}

func TestGlanceablePermission(t *testing.T) {
	session := func(cmds ...string) SessionSnapshot {
		var a SessionSnapshot
		for i, c := range cmds {
			a.PendingPermissions = append(a.PendingPermissions, SessionPermissionRequest{ID: string(rune('a' + i)), Command: c})
		}
		return a
	}
	if p, op, ok := GlanceablePermission(session("go test ./...")); !ok || p.ID != "a" || op != "go test ./..." {
		t.Fatalf("a plain command: %+v %q %v", p, op, ok)
	}
	question := session("ls")
	question.PendingQuestions = []SessionQuestionRequest{{ID: "q"}}
	for name, a := range map[string]SessionSnapshot{"none": session(), "two": session("ls", "ls"), "with a question": question, "no operation": session(""), "high risk": session("sudo ls"), "too long": session(strings.Repeat("x", GlanceableOperationLimit+1))} {
		if _, _, ok := GlanceablePermission(a); ok {
			t.Errorf("%s: answerable at a glance", name)
		}
	}
	for _, cmd := range []string{"rm -rf build", "rm -v -rf build", "rm build -rf", "rm --recursive build", "rm '-rf' build", "/bin/rm -Rv build", "find . -delete", "find . -name x -exec rm {} +", "git -C web reset --hard", "git reset HEAD~1 --hard", "git -C web clean -xdf", "git clean --force", "git -C web push --force", "git push -uf origin main", "git push origin +main", "chmod 777 -R .", "chown --recursive me ."} {
		if _, _, ok := GlanceablePermission(session(cmd)); ok {
			t.Errorf("%q is answerable at a glance", cmd)
		}
	}
	for _, cmd := range []string{"rm build.log", "rm my-report.txt", "docker run --rm alpine tar -xf a.tar", "find . -name rm", "git -C web status", "git push origin fix-force", "git reset file.go", "git clean -n", "chmod +x run.sh", "cat main.go"} {
		if _, _, ok := GlanceablePermission(session(cmd)); !ok {
			t.Errorf("%q is not answerable at a glance", cmd)
		}
	}
	for source, want := range map[AutoReviewSource]bool{AutoReviewSourcePolicy: false, AutoReviewSourceModel: false, AutoReviewSourceUnavailable: true} {
		a := session("cat ~/.aws/credentials")
		a.PendingPermissions[0].AutoReview = &AutoReview{Decision: AutoReviewAsk, Source: source}
		if _, _, ok := GlanceablePermission(a); ok != want {
			t.Errorf("a request auto mode handed over by %s: answerable at a glance is %v", source, ok)
		}
	}
}

func TestSessionHasOwnWork(t *testing.T) {
	sub := func(status ProviderSubagentStatus, dismissed bool) []ProviderSubagent {
		return []ProviderSubagent{{ID: "s", Status: status, Background: true, Dismissed: dismissed}}
	}
	for name, tc := range map[string]struct {
		snap SessionSnapshot
		want bool
	}{
		"running turn":              {SessionSnapshot{Status: SessionStatusRunning}, true},
		"starting":                  {SessionSnapshot{Status: SessionStatusInitializing}, true},
		"idle":                      {SessionSnapshot{Status: SessionStatusIdle}, false},
		"subagent outlives turn":    {SessionSnapshot{Status: SessionStatusIdle, ProviderSubagents: sub(ProviderSubagentRunning, false)}, true},
		"subagent finished":         {SessionSnapshot{Status: SessionStatusIdle, ProviderSubagents: sub(ProviderSubagentCompleted, false)}, false},
		"subagent dismissed":        {SessionSnapshot{Status: SessionStatusIdle, ProviderSubagents: sub(ProviderSubagentRunning, true)}, false},
		"only a background command": {SessionSnapshot{Status: SessionStatusIdle, BackgroundWork: []BackgroundWorkItem{{ID: "b", Kind: BackgroundWorkKindShell}}}, false},
		"waits for another session": {SessionSnapshot{Status: SessionStatusIdle, WaitingOn: &SessionWaitingOn{}}, false},
		"archived with a subagent":  {SessionSnapshot{Status: SessionStatusIdle, Archived: true, ProviderSubagents: sub(ProviderSubagentRunning, false)}, false},
		"archived in its turn":      {SessionSnapshot{Status: SessionStatusRunning, Archived: true}, true},
	} {
		if got := SessionHasOwnWork(tc.snap); got != tc.want {
			t.Errorf("%s: SessionHasOwnWork = %v, want %v", name, got, tc.want)
		}
	}
}

func TestPlainMarkdownParityWithRegex(t *testing.T) {
	refFence := regexp.MustCompile(`(?m)^\s*(?:` + "```" + `|~~~)[^\n]*$`)
	refImage := regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	refLink := regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	refHeading := regexp.MustCompile(`(?m)^ {0,3}#{1,6}\s+`)
	refQuote := regexp.MustCompile(`(?m)^ {0,3}>+ ?`)
	refList := regexp.MustCompile(`(?m)^ {0,3}(?:[*+-]|\d+\.)\s+`)
	refRule := regexp.MustCompile(`(?m)^ {0,3}(?:[-*_] *){3,}$`)
	refCode := regexp.MustCompile("`([^`]+)`")
	refBold := regexp.MustCompile(`\*\*([^*]+)\*\*`)
	refBoldUnder := regexp.MustCompile(`__([^_]+)__`)
	refItalic := regexp.MustCompile(`\*([^*\n]+)\*`)
	refItalicUndr := regexp.MustCompile(`_([^_\n]+)_`)
	refStrike := regexp.MustCompile(`~~([^~]+)~~`)
	refAutolink := regexp.MustCompile(`<([^>\n]+)>`)

	refPlainMarkdown := func(text string) string {
		t := strings.ReplaceAll(text, "\r\n", "\n")
		t = refFence.ReplaceAllString(t, "")
		t = refImage.ReplaceAllString(t, "$1")
		t = refLink.ReplaceAllString(t, "$1")
		t = refHeading.ReplaceAllString(t, "")
		t = refQuote.ReplaceAllString(t, "")
		t = refList.ReplaceAllString(t, "")
		t = refRule.ReplaceAllString(t, "")
		t = refCode.ReplaceAllString(t, "$1")
		t = refBold.ReplaceAllString(t, "$1")
		t = refBoldUnder.ReplaceAllString(t, "$1")
		t = refItalic.ReplaceAllString(t, "$1")
		t = refItalicUndr.ReplaceAllString(t, "$1")
		t = refStrike.ReplaceAllString(t, "$1")
		t = refAutolink.ReplaceAllString(t, "$1")
		return strings.Join(strings.Fields(t), " ")
	}

	cases := []string{
		"",
		"   \t\n  ",
		"Plain prose without markdown at all.",
		"# Heading 1\n## Heading 2\n####### Not a heading",
		"   ### Indented heading\n    #### Too indented",
		"###\n- list after heading newline",
		"> quoted\n>> nested quote\n   > indented",
		"- item 1\n* item 2\n+ item 3\n12. numbered\n12.notlist",
		"---\n***\n___\n- - -\n*  *  *\n---x\n--",
		"```go\nfunc main() {}\n```\n~~~python\nprint(1)\n~~~",
		"![alt text](https://example.com/img.png) and ![](empty.png) and ![broken](no-end",
		"[click here](https://example.com) and [](empty-label) and [a[b](c)](d)",
		"Inline `code` and ``empty`` and `multi\nline`",
		"**bold** and __under__ and ***triple*** and **a*b** and ____",
		"*italic* and _under_ and *across\nnewline* and a_b_c",
		"~~struck~~ and ~~a~b~~ and ~single~",
		"<https://example.com> and <> and <multi\nline>",
		"Mixed\r\n# Summary\r\n\r\n- Updated **transport** in `packages/relay/transport.go` with [details](https://example.com)\r\n> Note: ~~old~~ *new* path\r\n```\r\ncode block\r\n```\r\n",
		"![- item](url) exposed list after image",
		"> - quoted list item",
		"> ---",
		"# > heading before quote",
		"Unicode Café 日本語 **太字** [リンク](https://example.jp)",
		"-\n    # not a heading after list newline",
		"###   \n> quoted after heading newline",
		"* \n   ---",
		"-   \n\n- second",
		"[![alt](img.png)](https://example.com)",
		"Pure ASCII with trailing space   ",
		"Pure ASCII clean",
	}
	for i, tc := range cases {
		got := PlainMarkdown(tc)
		want := refPlainMarkdown(tc)
		if got != want {
			t.Errorf("case %d (%q):\n got: %q\nwant: %q", i, tc, got, want)
		}
	}
}
