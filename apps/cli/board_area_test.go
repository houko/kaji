//go:build !js

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// blockingProvider answers a turn only once release is closed, so a test can look at work in progress.
type blockingProvider struct {
	checkedProvider
	release chan struct{}
}

func (blockingProvider) ID() string { return "blocking" }
func (blockingProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "blocking", Label: "Blocking", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "blocking", ID: "wait", Label: "Wait", IsDefault: true}}}
}
func (p blockingProvider) RunTurn(ctx context.Context, _ providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	select {
	case <-p.release:
	case <-ctx.Done():
		return providers.TurnResult{}, ctx.Err()
	}
	sink.OnAssistantDelta("Done.")
	return providers.TurnResult{LastText: "Done."}, nil
}

// startAreaDaemon runs a daemon with the given config.yaml and returns the CLI pointed at it and a client that reads its state.
func startAreaDaemon(t *testing.T, config string, extra ...providers.Provider) (shipCLI, *client.Client) {
	t.Helper()
	for _, name := range []string{"KAJI_HOST", "KAJI_HOME", "KAJI_SESSION_ID", "KAJI_WORKSPACE_ID"} {
		t.Setenv(name, "")
	}
	home := t.TempDir()
	if config != "" {
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: append(extra, providers.NewMockProvider())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	return shipCLI{t, d.Addr()}, cl
}

func areaRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	testGit(t, t.TempDir(), "init", "-q", "-b", "main", repo)
	testGit(t, repo, "config", "user.name", "Test")
	testGit(t, repo, "config", "user.email", "test@example.com")
	testGit(t, repo, "commit", "-q", "--allow-empty", "-m", "Start")
	return repo
}

func TestBoardEditCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	ctx := t.Context()
	var projects []protocol.Project
	c.run(&projects, "project", "create", areaRepo(t))
	project := projects[0].ID

	var b protocol.Board
	c.run(&b, "board", "create", "Backlog", "--project", project, "--provider", "demo", "--base-branch", "main")
	c.refused("nothing to change", "board", "set", "--board", b.ID)
	c.refused("must not be empty", "board", "set", "--board", b.ID, "--name", " ")
	c.refused("needs a name", "board", "create", " ", "--project", project)
	c.run(&b, "board", "set", "--board", b.ID, "--name", "Next", "--base-branch", "", "--archive-on-accept")
	c.refused("nothing to change", "board", "autorun", "--board", b.ID)
	c.refused("not a range of hours", "board", "autorun", "--board", b.ID, "--pause", "at night")
	c.run(&b, "board", "autorun", "--board", b.ID, "--pause", "14-18, 22:30-6")
	if b.AutoRun.Enabled || b.AutoRun.Pause != "14:00-18:00, 22:30-06:00" {
		t.Fatalf("auto-run = %+v", b.AutoRun)
	}
	c.run(&b, "board", "autorun", "off", "--board", b.ID)
	if b.AutoRun.Pause != "14:00-18:00, 22:30-06:00" {
		t.Fatalf("auto-run off loses the pause hours: %+v", b.AutoRun)
	}
	c.run(&b, "board", "autorun", "--board", b.ID, "--pause", "")
	if b.AutoRun.Pause != "" {
		t.Fatalf("auto-run = %+v", b.AutoRun)
	}
	res, err := cl.ListBoardCards(ctx, b.ID)
	if err != nil || res.Board.Name != "Next" || res.Board.Provider != "demo" || res.Board.BaseBranch != "" || !res.Board.ArchiveOnAccept {
		t.Fatalf("board = %+v, %v", res.Board, err)
	}

	ids := map[string]string{}
	for _, title := range []string{"one", "two", "three"} {
		var added []protocol.BoardCard
		c.run(&added, "board", "add", title, "--board", b.ID, "--prompt", "do "+title)
		ids[title] = added[0].ID
	}
	order := func(status protocol.WorkspaceBoardStatus) string {
		t.Helper()
		res, err := cl.ListBoardCards(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(res.Cards, func(x, y protocol.BoardCard) int {
			if x.Order < y.Order {
				return -1
			}
			return 1
		})
		var titles []string
		for _, card := range res.Cards {
			if card.Status == status {
				titles = append(titles, card.Title)
			}
		}
		return strings.Join(titles, " ")
	}
	var moved []protocol.BoardCard
	for _, step := range []struct {
		card, want string
		flags      []string
	}{
		{"three", "three one two", []string{"--top"}},
		{"three", "one three two", []string{"--after", ids["one"]}},
		{"two", "two one three", []string{"--before", ids["one"]}},
		{"two", "one three two", nil},
	} {
		c.run(&moved, append([]string{"board", "move", ids[step.card], "todo", "--project", project}, append(step.flags, "--board", b.ID)...)...)
		if got := order(protocol.BoardTodo); got != step.want {
			t.Fatalf("after moving %s with %v: %q, want %q", step.card, step.flags, got, step.want)
		}
	}
	c.refused("unknown board column", "board", "move", ids["one"], "later")
	c.refused("start it", "board", "move", ids["one"], "in_progress")
	c.refused("not found", "board", "move", ids["one"], "done", "--board", "nosuch")
	c.refused("--board", "board", "move", ids["one"], "done", "--board", "")
	c.refused("--before", "board", "move", ids["one"], "todo", "--before", "")
	c.refused("not in the board's done column", "board", "move", ids["one"], "done", "--board", b.ID, "--after", ids["two"])
	c.run(&moved, "board", "move", ids["one"], "done")
	if got := order(protocol.BoardDone); got != "one" {
		t.Fatalf("done column = %q", got)
	}

	c.refused("nothing to change", "board", "edit", ids["two"], "--project", project)
	c.refused("not on this project's boards", "board", "edit", "nosuch", "--project", project, "--title", "x")
	// Without --board the card is found on any board of the project.
	c.run(&moved, "board", "edit", ids["two"], "--project", project, "--title", "Two")
	var card protocol.BoardCard
	c.run(&card, "board", "show", ids["two"], "--project", project)
	if card.Title != "Two" || card.Prompt != "do two" {
		t.Fatalf("edited card = %+v", card)
	}

	var done map[string]string
	c.run(&done, "board", "delete-card", ids["two"])
	if got := order(protocol.BoardTodo); got != "three" || done["id"] != ids["two"] {
		t.Fatalf("after deleting a card: %q, %v", got, done)
	}
	c.run(&done, "board", "delete", b.ID)
	list, err := cl.ListBoards(ctx, project)
	if err != nil || slices.ContainsFunc(list, func(x protocol.Board) bool { return x.ID == b.ID }) {
		t.Fatalf("boards after delete = %+v, %v", list, err)
	}
	c.refused("not found", "board", "delete", b.ID)

	var bot protocol.Bot
	c.run(&bot, "bot", "create", "Ann", "--provider", "demo")
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"board", "create", "Elsewhere"}, {"board", "show", "nosuch"}, {"studio", "order", "Write it", "--bot", bot.ID}} {
		if err := runCLIError(c.addr, args...); err == nil || !strings.Contains(err.Error(), "pass --project") || strings.Contains(err.Error(), "--workspace") {
			t.Errorf("kaji %v outside a workspace: %v, want only the advice to pass --project", args, err)
		}
	}
}

func TestBoardStartInSessionCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	var projects []protocol.Project
	repo := areaRepo(t)
	c.run(&projects, "project", "create", repo)
	var run struct {
		SessionID string `json:"sessionId"`
	}
	c.run(&run, "run", "--provider", "demo", "--cwd", repo, "--wait-timeout", "30s", "hello")
	var cards []protocol.BoardCard
	c.run(&cards, "board", "add", "Follow up", "--project", projects[0].ID)
	c.refused("session not found", "board", "start", cards[0].ID, "--session", "nosuch")
	c.refused("--session", "board", "start", cards[0].ID, "--session", "")
	c.run(&cards, "board", "start", cards[0].ID, "--session", run.SessionID)
	res, err := cl.ListBoardCards(t.Context(), cards[0].BoardID)
	if err != nil || len(res.Cards) != 1 || res.Cards[0].SessionID != run.SessionID || !res.Cards[0].Started() {
		t.Fatalf("started card = %+v, %v", res.Cards, err)
	}
}

func TestScheduleRuntimeCLI(t *testing.T) {
	release := make(chan struct{})
	c, cl := startAreaDaemon(t, "schedules:\n  max_concurrent_runs: 1\n", blockingProvider{release: release})
	dir := t.TempDir()
	var ids []string
	for _, name := range []string{"first", "second"} {
		sc, err := cl.CreateSchedule(t.Context(), protocol.Schedule{Name: name, Prompt: "work", Provider: "blocking", Cwd: dir, EveryMs: time.Hour.Milliseconds()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sc.ID)
	}
	var snap protocol.ScheduleRuntimeSnapshot
	c.run(&snap, "schedule", "runtime")
	if snap.SlotsInUse != 0 || snap.MaxConcurrentRuns != 1 {
		t.Fatalf("idle runtime = %+v", snap)
	}
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		_, _ = cl.RunScheduleOnce(context.Background(), ids[0])
	}()
	// A closing daemon does not wait for a turn, which would go on writing to the home that the test removes.
	defer func() {
		close(release)
		<-ran
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		c.run(&snap, "schedule", "runtime")
		if len(snap.InFlight) == 1 && snap.InFlight[0].ScheduleID == ids[0] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never showed: %+v", snap)
		}
		time.Sleep(50 * time.Millisecond)
	}
	out, err := runCLI(t, "--host", c.addr, "-o", "table", "schedule", "runtime")
	if err != nil || !strings.Contains(out, "1 of 1 in use") || !strings.Contains(out, "first") {
		t.Fatalf("runtime = %q, %v", out, err)
	}
}

func TestBotGroupFileCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	var bot protocol.Bot
	c.run(&bot, "bot", "create", "Ann", "--provider", "demo")
	var g protocol.BotGroup
	c.run(&g, "bot", "group", "create", "Team", "--member", bot.ID)
	var f protocol.BotGroupFile
	c.run(&f, "bot", "group", "file", "write", g.ID, "plan", "Ship it")
	if f.Name != "plan.md" {
		t.Fatalf("written file = %+v", f)
	}
	src := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(src, []byte(strings.Repeat("x", 40<<10)), 0o600); err != nil {
		t.Fatal(err)
	}
	c.run(&f, "bot", "group", "file", "write", g.ID, "big.txt", "--from", src)
	c.refused("too large to show", "bot", "group", "file", "show", g.ID, "big.txt")
	c.refused("one of them", "bot", "group", "file", "write", g.ID, "plan")
	if err := os.WriteFile(src, []byte("\xff\xfe\x00bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.refused("not UTF-8 text", "bot", "group", "file", "write", g.ID, "bin.dat", "--from", src)
	c.refused("path separators", "bot", "group", "file", "write", g.ID, "../up", "x")
	c.run(&f, "bot", "group", "file", "show", g.ID, "plan")
	if f.Content != "Ship it" {
		t.Fatalf("shown file = %+v", f)
	}
	var done map[string]string
	c.run(&done, "bot", "group", "file", "delete", g.ID, "plan")
	c.refused("no shared file", "bot", "group", "file", "delete", g.ID, "plan")
	snap, err := cl.GetBotGroupMemory(t.Context(), g.ID)
	if err != nil || len(snap.Files) != 1 || snap.Files[0].Name != "big.txt" {
		t.Fatalf("files left = %+v, %v", snap.Files, err)
	}
	var files []protocol.BotGroupFile
	c.run(&files, "bot", "group", "file", "ls", g.ID)
	if len(files) != 1 || files[0].SizeBytes != 40<<10 {
		t.Fatalf("listed files = %+v", files)
	}

	// Bots leave files without an extension too.
	for _, name := range []string{"LOG", "TODO", "TODO.md", "a.b.md"} {
		if err := os.WriteFile(filepath.Join(snap.Dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c.run(&f, "bot", "group", "file", "write", g.ID, "LOG", "new longer text")
	if f.Name != "LOG" || f.Content != "new longer text" {
		t.Fatalf("written file = %+v", f)
	}
	c.run(&done, "bot", "group", "file", "delete", g.ID, "TODO")
	c.refused("no shared file", "bot", "group", "file", "delete", g.ID, "a.b")
	c.run(&files, "bot", "group", "file", "ls", g.ID)
	if len(files) != 4 || slices.ContainsFunc(files, func(f protocol.BotGroupFile) bool { return f.Name == "TODO" }) {
		t.Fatalf("files after deleting TODO = %+v", files)
	}
}

func TestPluginUseCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	dir := t.TempDir()
	manifest := `id: helper
name: Helper
version: 0.1.0
commands:
  - name: explain
    description: Explain something
    template: "Explain {{args}} briefly"
settings:
  - {key: greeting, type: string, default: Hello}
  - {key: retries, type: number}
  - {key: loud, type: boolean}
  - {key: tone, type: select, options: [calm, brisk]}
  - {key: token, type: secret}
`
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	var p protocol.PluginManifest
	c.run(&p, "plugin", "install", dir)
	c.run(&p, "plugin", "show", "helper")
	if len(p.Commands) != 1 || len(p.Settings) != 5 {
		t.Fatalf("shown plugin = %+v", p)
	}
	c.refused("not installed", "plugin", "show", "nosuch")
	c.refused("not installed", "plugin", "settings", "set", "nosuch", "a=b")

	var shown struct {
		Values map[string]any `json:"values"`
	}
	c.run(&shown, "plugin", "settings", "set", "helper", "greeting=Hi=there", "retries=3", "loud=true", "tone=calm", "token=hush")
	if shown.Values["token"] != "********" {
		t.Fatalf("the secret was printed: %v", shown.Values["token"])
	}
	c.run(&shown, "plugin", "settings", "set", "helper", "--unset", "tone", "retries=4")
	got, err := cl.GetPluginSettings(t.Context(), "helper")
	if err != nil || got["greeting"] != "Hi=there" || got["retries"] != 4.0 || got["loud"] != true || got["token"] != "hush" || got["tone"] != nil {
		t.Fatalf("stored settings = %v, %v", got, err)
	}
	c.run(&shown, "plugin", "settings", "show", "helper", "--show-secrets")
	if shown.Values["token"] != "hush" {
		t.Fatalf("--show-secrets = %v", shown.Values)
	}
	// A value given with --secret stays hidden though the plugin does not declare the setting as a secret.
	withStdin(t, "hush-hush\n", func() {
		c.run(&shown, "plugin", "settings", "set", "helper", "--secret", "greeting")
	})
	if shown.Values["greeting"] != "********" {
		t.Fatalf("--secret printed %v", shown.Values["greeting"])
	}
	if got, err := cl.GetPluginSettings(t.Context(), "helper"); err != nil || got["greeting"] != "hush-hush" {
		t.Fatalf("stored settings = %v, %v", got, err)
	}
	// The tests' standard input is empty.
	c.refused("no value was given for token", "plugin", "settings", "set", "helper", "--secret", "token")
	c.refused("nothing to change", "plugin", "settings", "set", "helper")
	c.refused("no setting", "plugin", "settings", "set", "helper", "colour=red")
	c.refused("must be a number", "plugin", "settings", "set", "helper", "retries=few")
	c.refused("true or false", "plugin", "settings", "set", "helper", "loud=very")
	c.refused("one of calm, brisk", "plugin", "settings", "set", "helper", "tone=shrill")

	c.refused("disabled", "plugin", "call", "helper", "greet")
	c.refused("helper, which adds /explain, is disabled", "plugin", "run", "explain")
	var on map[string]bool
	c.run(&on, "plugin", "global", "on")
	var ran protocol.PluginCommandResult
	c.run(&ran, "plugin", "run", "explain", "the", "cache")
	if ran.PluginID != "helper" || ran.Prompt != "Explain the cache briefly" {
		t.Fatalf("command result = %+v", ran)
	}
	c.refused("not found", "plugin", "run", "nosuch")

	var answer map[string]any
	c.run(&answer, "plugin", "call", "cloudflared-tunnel", "settings.write", "--params", `{"binaryPath":"/opt/cloudflared"}`)
	if got, err := cl.GetPluginSettings(t.Context(), "cloudflared-tunnel"); err != nil || got["binaryPath"] != "/opt/cloudflared" {
		t.Fatalf("settings after the call = %v, %v", got, err)
	}
	c.refused("JSON object", "plugin", "call", "helper", "status", "--params", "null")
	c.refused("not key=value", "plugin", "call", "helper", "status", "loose")
}

func TestArenaCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	repo := areaRepo(t)
	c.refused("at least two", "arena", "launch", "Write it", "--cwd", repo, "--agent", "demo")
	c.refused("unknown setting", "arena", "launch", "Write it", "--cwd", repo, "--agent", "demo", "--agent", "demo,speed=9")
	c.refused("not a Git repository", "arena", "launch", "Write it", "--cwd", t.TempDir(), "--agent", "demo", "--agent", "demo")
	c.refused("--workspace", "arena", "launch", "Write it", "--workspace", "", "--agent", "demo", "--agent", "demo")

	var res protocol.ArenaLaunchResponse
	c.run(&res, "arena", "launch", "Write it", "--cwd", repo, "--agent", "demo,label=Left", "--agent", "demo,label=Right", "--check", "echo looked; test -f answer.txt")
	if len(res.Lanes) != 2 || res.Lanes[0].Workspace.Branch == res.Lanes[1].Workspace.Branch || !strings.HasSuffix(res.Lanes[1].Workspace.Title, "Right") {
		t.Fatalf("lanes = %+v", res.Lanes)
	}
	var groups []struct {
		GroupID string               `json:"groupId"`
		Prompt  string               `json:"prompt"`
		Lanes   []protocol.ArenaLane `json:"lanes"`
	}
	c.run(&groups, "arena", "ls")
	if len(groups) != 1 || groups[0].GroupID != res.GroupID || groups[0].Prompt != "Write it" || len(groups[0].Lanes) != 2 || groups[0].Lanes[0].Session == nil {
		t.Fatalf("arenas = %+v", groups)
	}

	winner, loser := res.Lanes[0].Workspace, res.Lanes[1].Workspace
	ids := runCLICapture(t, c.addr, "arena", "launch", "Write it", "--cwd", repo, "--agent", "demo", "--agent", "demo", "-o", "table", "-q")
	if got := strings.Fields(ids); len(got) != 2 || !strings.HasPrefix(got[0], "ws-") {
		t.Errorf("arena launch -q printed %q", ids)
	}
	if err := os.WriteFile(filepath.Join(winner.Cwd, "answer.txt"), []byte("left\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.refused("uncommitted changes", "arena", "adopt", winner.ID)
	testGit(t, winner.Cwd, "add", "answer.txt")
	testGit(t, winner.Cwd, "commit", "-q", "-m", "Answer")
	var check protocol.ArenaCheck
	c.run(&check, "arena", "check", winner.ID)
	if check.Status != protocol.ArenaCheckPassed || check.Output != "looked" {
		t.Errorf("check = %+v", check)
	}
	c.refused("failed", "arena", "check", loser.ID)
	var adopted protocol.ArenaAdoptResponse
	c.run(&adopted, "arena", "adopt", winner.ID)
	var standings []protocol.ArenaStanding
	c.run(&standings, "arena", "standings")
	if len(standings) != 1 || standings[0].Provider != "demo" || standings[0].Entered != 2 || standings[0].Kept != 1 || standings[0].Passed != 1 {
		t.Errorf("standings = %+v", standings)
	}
	if _, err := os.Stat(filepath.Join(repo, "answer.txt")); err != nil {
		t.Fatalf("the winner was not merged: %v", err)
	}
	open, err := cl.ListWorkspaces(t.Context(), false)
	if err != nil || slices.ContainsFunc(open, func(w protocol.Workspace) bool { return w.ID == loser.ID }) || !slices.Equal(adopted.ArchivedIDs, []string{loser.ID}) {
		t.Fatalf("after adopting: %+v, %v", adopted, err)
	}

	var plain []protocol.Workspace
	c.run(&plain, "workspace", "create", "--path", t.TempDir())
	c.refused("not part of an arena", "arena", "adopt", plain[0].ID)
}

func TestTrackerIssuesCLI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"issues":[{"key":"KAJI-7","fields":{"summary":"Fix login","updated":"2026-01-02T03:04:05.678+0900","status":{"name":"To Do"}}}]}`)
	}))
	defer srv.Close()
	t.Setenv("LINEAR_API_TOKEN", "")
	t.Setenv("JIRA_BASE_URL", srv.URL)
	t.Setenv("JIRA_USER", "ann@example.com")
	t.Setenv("JIRA_API_TOKEN", "token")
	c, _ := startAreaDaemon(t, "")
	var issues []protocol.ForgeIssue
	c.run(&issues, "forge", "issues", "--tracker", "jira")
	if len(issues) != 1 || issues[0].Identifier != "KAJI-7" || issues[0].UpdatedAt.IsZero() {
		t.Fatalf("issues = %+v", issues)
	}
	c.refused("LINEAR_API_TOKEN", "forge", "issues", "--tracker", "linear")
	c.refused("linear or jira", "forge", "issues", "--tracker", "trello")
	c.refused("open or all", "forge", "issues", "--tracker", "jira", "--state", "closed")
}

func TestSpeechFilesCLI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/say" {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, "spoken audio")
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(file)
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "heard " + string(b) + " in " + r.FormValue("language")})
	}))
	defer srv.Close()
	c, _ := startAreaDaemon(t, "speech:\n  enabled: true\n  stt_endpoint: "+srv.URL+"/hear\n  tts_endpoint: "+srv.URL+"/say\n")
	dir := t.TempDir()
	clip := filepath.Join(dir, "clip.webm")
	if err := os.WriteFile(clip, []byte("clip"), 0o600); err != nil {
		t.Fatal(err)
	}
	var heard protocol.SpeechTranscribeResponse
	c.run(&heard, "speech", "transcribe", clip, "--language", "fr")
	if heard.Text != "heard clip in fr" {
		t.Fatalf("transcript = %+v", heard)
	}
	c.refused("neither a .wav nor a .webm", "speech", "transcribe", filepath.Join(dir, "clip.mp3"))
	var saved map[string]any
	c.run(&saved, "speech", "say", "hello", "--save", filepath.Join(dir, "hello.mp3"))
	if b, err := os.ReadFile(filepath.Join(dir, "hello.mp3")); err != nil || string(b) != "spoken audio" {
		t.Fatalf("saved audio = %q, %v", b, err)
	}
}

type googleFake func(*http.Request) (*http.Response, error)

func (f googleFake) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGoogleMailReviewCLI(t *testing.T) {
	version, sent := "v1", false
	real := http.DefaultTransport
	http.DefaultTransport = googleFake(func(r *http.Request) (*http.Response, error) {
		host := r.URL.Hostname()
		if host == "127.0.0.1" || host == "localhost" {
			return real.RoundTrip(r)
		}
		body, status := `{}`, http.StatusOK
		switch {
		case host == "oauth2.googleapis.com":
			body = `{"access_token":"a","token_type":"Bearer","refresh_token":"r","expires_in":3600,"scope":"openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/gmail.metadata https://www.googleapis.com/auth/gmail.compose"}`
		case strings.Contains(r.URL.Path, "/userinfo"):
			body = `{"email":"ann@example.com"}`
		case strings.HasSuffix(r.URL.Path, "/drafts/send"):
			sent = true
		case strings.Contains(r.URL.Path, "/drafts"):
			body = `{"id":"draft-1","message":{"id":"` + version + `"}}`
		default:
			status = http.StatusNotFound
		}
		return &http.Response{Request: r, StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	defer func() { http.DefaultTransport = real }()

	c, cl := startAreaDaemon(t, "")
	dir := t.TempDir()
	draft := filepath.Join(dir, "draft.json")
	if err := os.WriteFile(draft, []byte(`{"id":"draft-1","version":"v1","account":"ann@example.com","to":"bob@example.com","subject":"Report","body":"Done"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.GoogleWorkImportClient(t.Context(), []byte(`{"installed":{"client_id":"kaji.apps.googleusercontent.com","client_secret":"test"}}`)); err != nil {
		t.Fatal(err)
	}
	flow, err := cl.GoogleWorkConnectStart(t.Context(), protocol.GoogleWorkAccess{Mail: true})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(flow.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(u.Query().Get("redirect_uri") + "?code=x&state=" + url.QueryEscape(u.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := cl.GoogleWorkStatus(t.Context()); err == nil && st.Connected {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("Google never connected: %+v, %v", st, err)
		}
	}

	var ok protocol.GoogleWorkMailReviewResponse
	c.run(&ok, "google", "mail", "review", draft)
	if !ok.OK {
		t.Fatal("an unchanged draft was not confirmed")
	}
	version = "v2"
	if err := runCLIError(c.addr, "google", "mail", "review", draft); err == nil {
		t.Fatal("a draft changed in Gmail was confirmed")
	}
	if err := os.WriteFile(draft, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c.refused("not a saved draft", "google", "mail", "review", draft)
	if sent {
		t.Fatal("review sent the mail")
	}
}

func TestStudioDetailOutput(t *testing.T) {
	fail := 1
	it := protocol.BotItem{ID: "studio-1", Status: protocol.BotItemNeedsYou, Studio: &protocol.StudioMission{
		Room: "engineering", Phase: "review", Lead: "Ann", Provider: "demo", Check: "make test", ReworkReason: "Handle retries", Repairs: 3, RepairsUsed: 1,
		Minutes: "Agreed on the scope", SignalReport: "latency steady", NextCycle: "cycle-2", Mandate: &protocol.StudioMandate{Round: 2, Objective: "Grow"},
		Evidence:      &protocol.StudioEvidence{ExitCode: &fail, Output: "retry_test failed", Diff: protocol.TurnDiffStat{Files: 2, Additions: 30, Deletions: 4}},
		QualityRounds: []protocol.StudioQualityRound{{Verdicts: []protocol.StudioCritique{{Role: "art director", Score: 7, Observation: "Flat", Fix: "Add contrast"}}}},
	}}
	var out strings.Builder
	writeStudioItem(&out, it)
	for _, want := range []string{"Handle retries", "1 of 3 used", "Agreed on the scope", "latency steady", "cycle-2", "2  Grow", "retry_test failed", "2 file(s), +30 -4", "art director  7/10  Flat", "fix: Add contrast"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
}
