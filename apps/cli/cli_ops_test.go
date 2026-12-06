//go:build !js

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
	"github.com/yldm/kaji/packages/relay"
)

func TestQuietIDsAndYAML(t *testing.T) {
	list := []protocol.AgentSnapshot{{ID: "ag-1"}, {ID: "ag-2"}}
	if got := quietIDs(list); strings.Join(got, ",") != "ag-1,ag-2" {
		t.Fatalf("quietIDs(list) = %v", got)
	}
	if got := quietIDs(map[string]any{"agentId": "ag-9", "status": "reloaded"}); len(got) != 1 || got[0] != "ag-9" {
		t.Fatalf("quietIDs(map) = %v", got)
	}
	if got := quietIDs(protocol.AgentReloadResponse{Agent: protocol.AgentSnapshot{ID: "ag-3"}}); len(got) != 1 || got[0] != "ag-3" {
		t.Fatalf("quietIDs(nested) = %v", got)
	}
	b, err := toYAML(protocol.AgentSnapshot{ID: "ag-1", ThinkingOption: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "thinkingOption: high") {
		t.Fatalf("yaml should use json tag names:\n%s", b)
	}
}

func TestWriteTableHeaders(t *testing.T) {
	var buf bytes.Buffer
	writeTable(&buf, []string{"ID", "NAME"}, [][]string{{"p-1", "demo"}})
	if !strings.HasPrefix(buf.String(), "ID") {
		t.Fatalf("missing header: %q", buf.String())
	}
	flagNoHeaders = true
	defer func() { flagNoHeaders = false }()
	buf.Reset()
	writeTable(&buf, []string{"ID", "NAME"}, [][]string{{"p-1", "demo"}})
	if strings.Contains(buf.String(), "ID") {
		t.Fatalf("--no-headers still printed header: %q", buf.String())
	}
}

func TestTargetFromPairingLink(t *testing.T) {
	link, err := relay.EncodePairingURL(protocol.PairingOffer{
		ServerID:        "srv-1",
		DirectURL:       "ws://10.0.0.5:6767/ws",
		RelayURL:        "wss://relay.example.test/relay/ws",
		DaemonPublicKey: "cHVibGljLWtleQ",
		AuthToken:       "offer-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !isPairingLink(link) || isPairingLink("127.0.0.1:6767") || isPairingLink("ws://host/ws") {
		t.Fatal("isPairingLink misclassified input")
	}
	tgt, err := targetFromHost(link, "")
	if err != nil {
		t.Fatal(err)
	}
	if tgt.primary.URL != "ws://10.0.0.5:6767/ws" || tgt.primary.RelayPublicKey != "" || tgt.primary.AuthToken != "offer-token" {
		t.Fatalf("primary = %+v", tgt.primary)
	}
	if tgt.fallback == nil || tgt.fallback.URL != "wss://relay.example.test/relay/ws" || tgt.fallback.RelayPublicKey != "cHVibGljLWtleQ" {
		t.Fatalf("fallback = %+v", tgt.fallback)
	}
	explicit, _ := targetFromHost(link, "cli-token")
	if explicit.primary.AuthToken != "cli-token" {
		t.Fatal("--token must override the offer token")
	}
	plain, _ := targetFromHost("10.0.0.5:7000", "")
	if plain.primary.URL != "ws://10.0.0.5:7000/ws" || plain.fallback != nil {
		t.Fatalf("plain = %+v", plain)
	}
	if _, err := targetFromHost("kaji://pair?offer=!!!", ""); err == nil {
		t.Fatal("expected error for a malformed pairing link")
	}
}

func TestEffectiveHostPrecedence(t *testing.T) {
	t.Setenv("KAJI_HOST", "env-host:1")
	t.Setenv("KAJI_HOME", "")
	flagHost, flagHome = "", ""
	defer func() { flagHost, flagHome = "", "" }()
	if h, err := effectiveHost(false, false); err != nil || h != "env-host:1" {
		t.Fatalf("env fallback: %q %v", h, err)
	}
	flagHost = "flag-host:2"
	if h, _ := effectiveHost(false, true); h != "flag-host:2" {
		t.Fatalf("flag should win: %q", h)
	}
	flagHome = "/tmp/kaji-home"
	if _, err := effectiveHost(true, true); err == nil {
		t.Fatal("expected --home/--host conflict")
	}
	if h, err := effectiveHost(true, false); err != nil || h != "" {
		t.Fatalf("--home alone must ignore KAJI_HOST: %q %v", h, err)
	}
	t.Setenv("KAJI_HOME", "/tmp/kaji-home")
	if _, err := effectiveHost(false, false); err == nil {
		t.Fatal("expected KAJI_HOME/KAJI_HOST conflict")
	}
}

func TestWorkspaceRequestModes(t *testing.T) {
	req, err := workspaceRequest("/repo", "", "worktree", "", "", "feat/x", "main", "", 0)
	if err != nil || !req.CreateWorktree || req.BranchName != "feat/x" || req.BaseBranch != "main" {
		t.Fatalf("branch-off: %+v %v", req, err)
	}
	req, err = workspaceRequest("/repo", "", "worktree", "", "", "", "", "release", 0)
	if err != nil || req.BranchName != "release" {
		t.Fatalf("checkout-branch inferred: %+v %v", req, err)
	}
	req, err = workspaceRequest("/repo", "", "worktree", "checkout-pr", "pr-slug", "", "", "", 42)
	if err != nil || req.PRNumber != 42 || req.WorktreeSlug != "pr-slug" {
		t.Fatalf("checkout-pr: %+v %v", req, err)
	}
	for _, bad := range [][]string{
		{"local", "", "x"},              // worktree options without worktree isolation
		{"worktree", "checkout-pr", ""}, // missing PR number
		{"worktree", "checkout-branch", ""},
		{"sandbox", "", ""},
	} {
		if _, err := workspaceRequest("/repo", "", bad[0], bad[1], "", bad[2], "", "", 0); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}
}

func TestMatchAgent(t *testing.T) {
	list := []protocol.AgentSnapshot{
		{ID: "ag-abc12345", Title: "Fix login"},
		{ID: "ag-abd99999", Title: "Docs"},
	}
	if a, err := matchAgent(list, "abc"); err != nil || a.ID != "ag-abc12345" {
		t.Fatalf("prefix without ag-: %v %v", a.ID, err)
	}
	if a, err := matchAgent(list, "fix login"); err != nil || a.ID != "ag-abc12345" {
		t.Fatalf("title: %v %v", a.ID, err)
	}
	if _, err := matchAgent(list, "ab"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguity, got %v", err)
	}
	if _, err := matchAgent(list, "zzz"); err == nil {
		t.Fatal("expected not found")
	}
}

func TestParseFlags(t *testing.T) {
	kv, err := parseKeyValues("--label", []string{"a=1,b=2", "c="})
	if err != nil || kv["a"] != "1" || kv["b"] != "2" || kv["c"] != "" || len(kv) != 3 {
		t.Fatalf("labels = %v %v", kv, err)
	}
	if _, err := parseKeyValues("--label", []string{"novalue"}); err == nil {
		t.Fatal("expected key=value error")
	}
	env, err := parseEnvFlags([]string{"LIST=a,b", "EMPTY="})
	if err != nil || env["LIST"] != "a,b" || env["EMPTY"] != "" {
		t.Fatalf("env = %v %v", env, err)
	}
	for in, want := range map[string]time.Duration{"30": 30 * time.Second, "5m": 5 * time.Minute, "1.5": 1500 * time.Millisecond} {
		if got, err := parseDurationFlag("--timeout", in); err != nil || got != want {
			t.Fatalf("parseDurationFlag(%q) = %v %v", in, got, err)
		}
	}
	if _, err := parseDurationFlag("--timeout", "-1"); err == nil {
		t.Fatal("expected error for negative duration")
	}
}

func TestSelectRowsAndFilters(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := []protocol.TimelineRow{
		{Sequence: 1, Timestamp: base, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "hi"}},
		{Sequence: 2, Timestamp: base.Add(time.Minute), Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash"}},
		{Sequence: 3, Timestamp: base.Add(2 * time.Minute), Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "done"}},
		{Sequence: 4, Timestamp: base.Add(3 * time.Minute), Item: protocol.TimelineItem{Type: protocol.TimelineError, Text: "boom"}},
	}
	if got := selectRows(rows, time.Time{}, "tools", -1); len(got) != 1 || got[0].Sequence != 2 {
		t.Fatalf("tools filter = %v", got)
	}
	if got := selectRows(rows, time.Time{}, "text", 1); len(got) != 1 || got[0].Sequence != 3 {
		t.Fatalf("text tail = %v", got)
	}
	if got := selectRows(rows, base.Add(90*time.Second), "", -1); len(got) != 2 {
		t.Fatalf("since = %v", got)
	}
	if got := selectRows(rows, time.Time{}, "errors", 0); len(got) != 0 {
		t.Fatalf("tail 0 = %v", got)
	}
	if lastAssistantMessage(rows) != "done" {
		t.Fatal("lastAssistantMessage")
	}
}

func TestTimelineWriterStreamsWithoutDuplicates(t *testing.T) {
	var buf bytes.Buffer
	tw := newTimelineWriter(&buf, "", false, true)
	asst := protocol.TimelineRow{Sequence: 5, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage}}
	send := func(row protocol.TimelineRow, text, delta string) {
		row.Item.Text = text
		tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &row, Delta: delta})
	}
	send(asst, "Hel", "Hel")
	send(asst, "Hello", "lo")
	send(asst, "Hello", "") // finalize snapshot must not reprint
	tool := protocol.TimelineRow{Sequence: 6, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallRunning}}
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tool.Item.ToolStatus = protocol.ToolCallCompleted
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	tw.handle(protocol.AgentStreamEvent{Type: protocol.StreamPermissionRequested, Permission: &protocol.AgentPermissionRequest{ID: "perm-1", ToolName: "Edit"}})
	want := "Hello\n[Tool: Bash] running\n[Tool: Bash] completed\n[Permission Required] Edit (perm-1)\n"
	if buf.String() != want {
		t.Fatalf("got %q\nwant %q", buf.String(), want)
	}

	var js bytes.Buffer
	jw := newTimelineWriter(&js, "text", true, false)
	row := asst
	row.Item.Text = "Hi"
	jw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &row, Delta: "Hi"})
	jw.handle(protocol.AgentStreamEvent{Type: protocol.StreamTimeline, Row: &tool})
	lines := strings.Split(strings.TrimSpace(js.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"text":"Hi"`) {
		t.Fatalf("ndjson = %q", js.String())
	}
}

func TestFilterAgentsScopesAndSorts(t *testing.T) {
	now := time.Now()
	list := []protocol.AgentSnapshot{
		{ID: "ag-idle", Status: protocol.AgentStatusIdle, WorkspaceID: "ws-1", CreatedAt: now, Labels: map[string]string{"team": "core"}},
		{ID: "ag-run", Status: protocol.AgentStatusRunning, WorkspaceID: "ws-1", CreatedAt: now.Add(-time.Hour), Labels: map[string]string{"team": "core"}},
		{ID: "ag-arch", Status: protocol.AgentStatusIdle, WorkspaceID: "ws-1", Archived: true, CreatedAt: now},
		{ID: "ag-old-ws", Status: protocol.AgentStatusIdle, WorkspaceID: "ws-gone", CreatedAt: now},
	}
	active := map[string]bool{"ws-1": true}
	got := filterAgents(list, active, agentListOptions{}, nil)
	if len(got) != 2 || got[0].ID != "ag-run" || got[1].ID != "ag-idle" {
		t.Fatalf("default scope = %v", ids(got))
	}
	if got := filterAgents(list, active, agentListOptions{global: true}, nil); len(got) != 3 {
		t.Fatalf("global = %v", ids(got))
	}
	if got := filterAgents(list, active, agentListOptions{all: true}, nil); len(got) != 4 {
		t.Fatalf("all = %v", ids(got))
	}
	if got := filterAgents(list, active, agentListOptions{all: true}, map[string]string{"team": "core"}); len(got) != 2 {
		t.Fatalf("labels = %v", ids(got))
	}
}

func ids(list []protocol.AgentSnapshot) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.ID
	}
	return out
}

func TestSelectPermissions(t *testing.T) {
	pending := []protocol.AgentPermissionRequest{{ID: "perm-aaaa"}, {ID: "perm-bbbb"}}
	if got, _ := selectPermissions(pending, "", false); len(got) != 2 {
		t.Fatal("no id should select all")
	}
	if got, err := selectPermissions(pending, "perm-b", false); err != nil || got[0].ID != "perm-bbbb" {
		t.Fatalf("prefix = %v %v", got, err)
	}
	if _, err := selectPermissions(pending, "perm-x", false); err == nil {
		t.Fatal("expected not found")
	}
}

// --- end-to-end against an in-process daemon ---

var stdoutMu sync.Mutex

// runCLI executes the kaji root command with args and returns captured stdout.
func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	origErr := os.Stderr
	os.Stdout = w
	devnull, _ := os.Open(os.DevNull)
	os.Stderr = devnull
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	root := newRootCmd()
	root.SetArgs(args)
	root.SilenceUsage = true
	root.SilenceErrors = true
	runErr := root.Execute()
	w.Close()
	os.Stdout = orig
	os.Stderr = origErr
	devnull.Close()
	return <-done, runErr
}

func TestCLIAgentOpsEndToEnd(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := d.WSURL()
	dir := t.TempDir()

	out, err := runCLI(t, "--host", host, "-o", "json", "run", "--provider", "demo", "--cwd", dir, "--title", "CLI demo", "--label", "team=core", "--env", "DEMO_FLAG=1", "--wait-timeout", "30s", "inspect the repo")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res runResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("run output %q: %v", out, err)
	}
	if res.Status != "completed" || res.Title != "CLI demo" {
		t.Fatalf("run result = %+v", res)
	}
	agentID := res.AgentID

	out, err = runCLI(t, "--host", host, "-q", "ls", "--label", "team=core")
	if err != nil || strings.TrimSpace(out) != agentID {
		t.Fatalf("ls -q = %q %v", out, err)
	}

	out, err = runCLI(t, "--host", host, "-o", "yaml", "inspect", strings.TrimPrefix(agentID, "ag-")[:4])
	if err != nil || !strings.Contains(out, "id: "+agentID) || !strings.Contains(out, "team: core") {
		t.Fatalf("inspect yaml = %q %v", out, err)
	}

	out, err = runCLI(t, "--host", host, "logs", agentID, "--filter", "text", "--tail", "1")
	if err != nil || !strings.Contains(out, "Analysis for") {
		t.Fatalf("logs = %q %v", out, err)
	}

	out, err = runCLI(t, "--host", host, "-o", "json", "agent", "update", agentID, "--name", "Renamed", "--label", "team=,owner=ops")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	var upd protocol.AgentSnapshot
	_ = json.Unmarshal([]byte(out), &upd)
	if upd.Title != "Renamed" || upd.Labels["owner"] != "ops" || upd.Labels["team"] != "" {
		t.Fatalf("update result = %+v", upd)
	}

	if out, err = runCLI(t, "--host", host, "agent", "mode", agentID, "plan"); err != nil || !strings.Contains(out, "plan") {
		t.Fatalf("mode = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "-o", "json", "agent", "reload", agentID); err != nil || !strings.Contains(out, `"reloaded"`) {
		t.Fatalf("reload = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "agent", "detach", agentID); err != nil || !strings.Contains(out, "has no parent") {
		t.Fatalf("detach = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "permit", "ls"); err != nil || !strings.Contains(out, "No pending permissions") {
		t.Fatalf("permit ls = %q %v", out, err)
	}

	// Structured output: the demo provider never answers with conforming JSON, so the retry loop must give up with a schema error.
	_, err = runCLI(t, "--host", host, "run", "--provider", "demo", "--cwd", dir, "--output-schema", `{"type":"object","properties":{"verdict":{"type":"string"}},"required":["verdict"],"additionalProperties":false}`, "review")
	if err == nil || !strings.Contains(err.Error(), "did not match") {
		t.Fatalf("expected schema failure, got %v", err)
	}

	if out, err = runCLI(t, "--host", host, "archive", agentID); err != nil || !strings.Contains(out, "Archived") {
		t.Fatalf("archive = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "-q", "ls"); err != nil || strings.Contains(out, agentID) {
		t.Fatalf("archived agent still listed: %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "delete", agentID); err != nil || !strings.Contains(out, "Deleted") {
		t.Fatalf("delete = %q %v", out, err)
	}

	// Project and workspace CRUD.
	out, err = runCLI(t, "--host", host, "-o", "json", "project", "create", dir)
	if err != nil {
		t.Fatalf("project create: %v", err)
	}
	var projs []protocol.Project
	if err := json.Unmarshal([]byte(out), &projs); err != nil || len(projs) != 1 {
		t.Fatalf("project create output %q: %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "project", "rename", projs[0].ID, "Demo Project"); err != nil || !strings.Contains(out, "Demo Project") {
		t.Fatalf("project rename = %q %v", out, err)
	}
	out, err = runCLI(t, "--host", host, "-q", "workspace", "create", "--path", dir, "--title", "scratch")
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}
	wsID := strings.TrimSpace(out)
	if out, err = runCLI(t, "--host", host, "workspace", "rename", wsID, "--reset"); err != nil || strings.Contains(out, "scratch") {
		t.Fatalf("workspace rename --reset = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "workspace", "archive", wsID); err != nil || !strings.Contains(out, wsID+"  archived") {
		t.Fatalf("workspace archive = %q %v", out, err)
	}
	if out, err = runCLI(t, "--host", host, "project", "delete", projs[0].ID); err != nil || !strings.Contains(out, "Deleted project") {
		t.Fatalf("project delete = %q %v", out, err)
	}
}

func TestCLIPermitFlow(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := d.WSURL()

	out, err := runCLI(t, "--host", host, "-o", "json", "run", "--provider", "demo", "--cwd", t.TempDir(), "please run shell check with permission")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res runResult
	_ = json.Unmarshal([]byte(out), &res)
	if res.Status != "permission" {
		t.Fatalf("expected run to stop on a permission request, got %+v", res)
	}

	out, err = runCLI(t, "--host", host, "-o", "json", "permit", "ls")
	if err != nil {
		t.Fatal(err)
	}
	var pending []pendingPermission
	if err := json.Unmarshal([]byte(out), &pending); err != nil || len(pending) != 1 || pending[0].AgentID != res.AgentID {
		t.Fatalf("permit ls = %q %v", out, err)
	}

	if out, err = runCLI(t, "--host", host, "permit", "deny", res.AgentID, "--all", "--message", "read-only please"); err != nil || !strings.Contains(out, "denied") {
		t.Fatalf("permit deny = %q %v", out, err)
	}
	out, err = runCLI(t, "--host", host, "-o", "json", "wait", res.AgentID, "--timeout", "20s")
	if err != nil {
		t.Fatal(err)
	}
	var wr waitResult
	_ = json.Unmarshal([]byte(out), &wr)
	if wr.Status != "idle" || !strings.Contains(wr.Message, "denied") {
		t.Fatalf("wait after deny = %+v", wr)
	}
	out, err = runCLI(t, "--host", host, "logs", res.AgentID, "--filter", "tools")
	if err != nil || !strings.Contains(out, "Denied by user: read-only please") && !strings.Contains(out, "[Tool: Bash] canceled") {
		t.Fatalf("logs tools = %q %v", out, err)
	}
}

func TestCLISendToBusyAgentWaitsForItsOwnTurn(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := d.WSURL()

	out, err := runCLI(t, "--host", host, "-o", "json", "run", "--no-wait", "--provider", "demo", "--cwd", t.TempDir(), "first task")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res runResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("run output %q: %v", out, err)
	}

	// The first turn is still running, so this message is queued behind it; send must report the reply to this message, not the first turn's.
	out, err = runCLI(t, "--host", host, "-o", "json", "send", res.AgentID, "second task", "--timeout", "30s")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	var wr waitResult
	if err := json.Unmarshal([]byte(out), &wr); err != nil {
		t.Fatalf("send output %q: %v", out, err)
	}
	if wr.Status != "idle" || !strings.Contains(wr.Message, "second task") {
		t.Fatalf("send result = %+v", wr)
	}
}

func TestRunWaitFlagFalseMeansNoWait(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	out, err := runCLI(t, "--host", d.WSURL(), "-o", "json", "run", "--wait=false", "--provider", "demo", "--cwd", t.TempDir(), "please run shell check with permission")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var res runResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("run output %q: %v", out, err)
	}
	if res.Status != "running" && res.Status != "created" {
		t.Fatalf("--wait=false should return without waiting, got %+v", res)
	}
}
