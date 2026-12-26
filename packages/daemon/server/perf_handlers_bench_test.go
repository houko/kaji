//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/bots"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/hub"
	"github.com/yldm-ai/kaji/packages/daemon/plugins"
	"github.com/yldm-ai/kaji/packages/daemon/power"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/terminal"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newHandlerBenchDaemon(b *testing.B) *Daemon {
	b.Helper()
	home := b.TempDir()
	cfgMgr, err := config.Open(home)
	if err != nil {
		b.Fatal(err)
	}
	st, err := store.Open(home)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	prov := providers.NewRegistry(cfgMgr.Config())
	am, err := session.NewManager(st, prov)
	if err != nil {
		b.Fatal(err)
	}
	tm := terminal.NewManager(nil)
	b.Cleanup(func() { tm.CloseAll() })
	d := &Daemon{
		cfgMgr:     cfgMgr,
		store:      st,
		git:        git.NewService(),
		files:      files.NewService(),
		providers:  prov,
		plugins:    plugins.NewManager(st),
		sessions:   am,
		terminals:  tm,
		hub:        hub.NewManager(st),
		secrets:    secrets.NewService(st, home),
		awake:      power.NewHolder(protocol.KeepAwakeOff, nil, nil),
		listenAddr: "127.0.0.1:6767",
		clients:    make(map[string]*wsClient),
		startedAt:  time.Now().UTC(),
	}
	d.bots = bots.NewService(bots.Deps{
		HomeDir: home,
		Store:   st,
		Sessions: am,
		Config:  cfgMgr.Config,
	})
	return d
}

func runGitBench(b *testing.B, dir string, args ...string) {
	b.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Bench",
		"GIT_AUTHOR_EMAIL=bench@example.com",
		"GIT_COMMITTER_NAME=Bench",
		"GIT_COMMITTER_EMAIL=bench@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

func initGitRepoBench(b *testing.B, dir string, remote string) {
	b.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	runGitBench(b, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	runGitBench(b, dir, "add", "README.md")
	runGitBench(b, dir, "commit", "-m", "init")
	if remote != "" {
		runGitBench(b, dir, "remote", "add", "origin", remote)
	}
}

type benchFeedTransport struct {
	frames [][]byte
	idx    int
	done   chan struct{}
}

func (t *benchFeedTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	if t.idx >= len(t.frames) {
		return 0, nil, context.Canceled
	}
	f := t.frames[t.idx]
	t.idx++
	return websocket.MessageText, f, nil
}

func (t *benchFeedTransport) Write(context.Context, websocket.MessageType, []byte) error {
	return nil
}

func (t *benchFeedTransport) Close(websocket.StatusCode, string) error {
	return nil
}

func BenchmarkServeTransport_InboundHeartbeat(b *testing.B) {
	b.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d, err := Start(Options{HomeDir: b.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { d.Close() })

	const batch = 256
	frame := []byte(`{"type":"session","payload":{"type":"client_heartbeat","requestId":"hb-1","data":{"clientId":"cli-1","activeWorkspaceId":"ws-1","focused":true}}}`)
	frames := make([][]byte, batch)
	for i := range frames {
		frames[i] = frame
	}
	meta := connMeta{transport: protocol.SessionTransportLocal}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr := &benchFeedTransport{frames: frames}
		d.serveTransport(context.Background(), tr, meta)
	}
}

func BenchmarkHandleSessionRPC_DeepDispatch(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	c, stop := makeBenchClient("deep-1", newSessionPermissions(protocol.AllDaemonPermissions), false)
	defer stop()
	ctx := context.Background()

	// Seed session preferences so MsgSessionPreferencesGetReq hits stored prefs.
	model := "claude-opus-4-6"
	if _, err := d.sessionPreferences(&protocol.SessionPreferenceChange{Provider: "claude", Model: &model}); err != nil {
		b.Fatal(err)
	}

	b.Run("BotTemplates", func(b *testing.B) {
		sm := protocol.SessionMessage{Type: protocol.MsgBotTemplatesReq, RequestID: "r1"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			d.handleSessionRPC(ctx, c, sm)
		}
	})

	b.Run("SessionPreferencesGet", func(b *testing.B) {
		sm := protocol.SessionMessage{Type: protocol.MsgSessionPreferencesGetReq, RequestID: "r2"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			d.handleSessionRPC(ctx, c, sm)
		}
	})

	b.Run("ListCommands", func(b *testing.B) {
		sm := protocol.SessionMessage{Type: protocol.MsgListCommandsReq, RequestID: "r3"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			d.handleSessionRPC(ctx, c, sm)
		}
	})

	b.Run("DaemonStatus", func(b *testing.B) {
		for i := 0; i < 40; i++ {
			_, _ = d.store.SaveSession(protocol.SessionSnapshot{
				ID:          fmt.Sprintf("ag-st-%02d", i),
				WorkspaceID: "ws-1",
				Provider:    "demo",
				Status:      protocol.SessionStatusIdle,
				UpdatedAt:   time.Now().UTC(),
			})
		}
		am, err := session.NewManager(d.store, d.providers)
		if err != nil {
			b.Fatal(err)
		}
		d.sessions = am
		sm := protocol.SessionMessage{Type: protocol.MsgDaemonStatusReq, RequestID: "r4"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			d.handleSessionRPC(ctx, c, sm)
		}
	})

	b.Run("WorkspaceEnvGet", func(b *testing.B) {
		wsDir := b.TempDir()
		if err := os.WriteFile(filepath.Join(wsDir, ".env"), []byte("FOO=bar\nBAZ=qux\nPORT=8080\nAPI_URL=http://localhost:3000\n"), 0o644); err != nil {
			b.Fatal(err)
		}
		ws, err := d.store.SaveWorkspace(protocol.Workspace{
			ID:    "ws-env-1",
			Title: "Env WS",
			Cwd:   wsDir,
			Env:   map[string]string{"EXTRA": "1"},
		})
		if err != nil {
			b.Fatal(err)
		}
		raw, _ := json.Marshal(protocol.WorkspaceEnvRequest{WorkspaceID: ws.ID})
		sm := protocol.SessionMessage{Type: protocol.MsgWorkspaceEnvGetReq, RequestID: "r5", Data: raw}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			d.handleSessionRPC(ctx, c, sm)
		}
	})
}

func BenchmarkStoredBaseRef(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	root := b.TempDir()
	var targetRoot, targetSub string
	for i := 0; i < 100; i++ {
		dir := filepath.Join(root, fmt.Sprintf("ws-%03d", i))
		if err := os.MkdirAll(filepath.Join(dir, "pkg", "sub"), 0o755); err != nil {
			b.Fatal(err)
		}
		base := ""
		if i%2 == 0 {
			base = "main"
		}
		_, err := d.store.SaveWorkspace(protocol.Workspace{
			ID:         fmt.Sprintf("ws-%03d", i),
			Title:      fmt.Sprintf("WS %d", i),
			Cwd:        dir,
			BaseBranch: base,
		})
		if err != nil {
			b.Fatal(err)
		}
		if i == 50 {
			targetRoot = dir
			targetSub = filepath.Join(dir, "pkg", "sub")
		}
	}

	b.Run("ExactRoot", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if got := d.storedBaseRef(targetRoot); got != "main" {
				b.Fatalf("got %q, want main", got)
			}
		}
	})

	b.Run("NestedSubdir", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if got := d.storedBaseRef(targetSub); got != "main" {
				b.Fatalf("got %q, want main", got)
			}
		}
	})
}

func BenchmarkACPCatalog(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	_, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		for i := 0; i < 20; i++ {
			c.CustomACP = append(c.CustomACP, protocol.CustomACPProviderConfig{
				ID:      fmt.Sprintf("custom-%d", i),
				Command: "echo",
			})
		}
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries := d.acpCatalog()
		if len(entries) == 0 {
			b.Fatal("empty catalog")
		}
	}
}

func BenchmarkSettleShipTurn_NoPendingRestacks(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	ag, err := d.store.SaveSession(protocol.SessionSnapshot{
		ID:          "ag-turn-1",
		WorkspaceID: "ws-1",
		Provider:    "demo",
		Status:      protocol.SessionStatusIdle,
		UpdatedAt:   time.Now().UTC(),
	})
	if err != nil {
		b.Fatal(err)
	}
	ev := session.TurnSettled{Session: ag}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.settleShipTurn(ev)
	}
}

func BenchmarkWorkspaceSessionSelection(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	now := time.Now().UTC()
	for i := 0; i < 60; i++ {
		st := protocol.SessionStatusIdle
		if i == 37 {
			st = protocol.SessionStatusRunning
		}
		_, err := d.store.SaveSession(protocol.SessionSnapshot{
			ID:          fmt.Sprintf("ag-sel-%03d", i),
			WorkspaceID: "ws-sel",
			Provider:    "demo",
			Status:      st,
			UpdatedAt:   now.Add(time.Duration(i) * time.Second),
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	am, err := session.NewManager(d.store, d.providers)
	if err != nil {
		b.Fatal(err)
	}
	d.sessions = am
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ag, err := d.workspaceSession("ws-sel", "")
		if err != nil || ag == nil || ag.ID != "ag-sel-037" {
			b.Fatalf("unexpected session: %+v, %v", ag, err)
		}
	}
}

func BenchmarkCleanupContextAndEvidence(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	root := b.TempDir()
	proj, err := d.store.SaveProject(protocol.Project{
		ID:        "proj-cln",
		Name:      "Cln",
		Path:      filepath.Join(root, "main"),
		IsGitRepo: true,
	})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	var wss []protocol.Workspace
	for i := 0; i < 80; i++ {
		wsDir := filepath.Join(root, fmt.Sprintf("wt-%03d", i))
		// Do not create wsDir on disk so cleanupEvidence focuses on store/agent/shared O(N^2) work without spawning 80 git calls per iteration.
		ws, err := d.store.SaveWorkspace(protocol.Workspace{
			ID:        fmt.Sprintf("ws-cln-%03d", i),
			ProjectID: proj.ID,
			Title:     fmt.Sprintf("WT %d", i),
			Cwd:       wsDir,
			Kind:      protocol.WorkspaceKindWorktree,
			CreatedAt: now.Add(-time.Duration(i) * time.Hour),
		})
		if err != nil {
			b.Fatal(err)
		}
		wss = append(wss, ws)
		_, _ = d.store.SaveSession(protocol.SessionSnapshot{
			ID:          fmt.Sprintf("ag-cln-%03d", i),
			WorkspaceID: ws.ID,
			Provider:    "demo",
			Status:      protocol.SessionStatusIdle,
			UpdatedAt:   now,
		})
	}
	am, err := session.NewManager(d.store, d.providers)
	if err != nil {
		b.Fatal(err)
	}
	d.sessions = am
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cc, err := d.loadCleanupContext()
		if err != nil {
			b.Fatal(err)
		}
		for _, ws := range wss {
			_ = d.cleanupEvidence(ctx, cc, ws)
		}
	}
}

func BenchmarkScheduleWebhookEndpoint(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	for i := 0; i < 50; i++ {
		scID := fmt.Sprintf("sc-%03d", i)
		_, err := d.store.SaveSchedule(protocol.Schedule{
			ID:   scID,
			Name: fmt.Sprintf("Schedule %d", i),
			Webhook: &protocol.ScheduleWebhookTrigger{
				Preset: "github",
				Events: []string{"push"},
			},
		})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := d.store.EnsureWebhookEndpoint(protocol.WebhookTargetSchedule, scID, "github"); err != nil {
			b.Fatal(err)
		}
		wfID := fmt.Sprintf("wf-%03d", i)
		_, err = d.store.SaveWorkflow(protocol.WorkflowSpec{
			ID:      wfID,
			Name:    fmt.Sprintf("Workflow %d", i),
			Trigger: "webhook:github:push",
		})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := d.store.EnsureWebhookEndpoint(protocol.WebhookTargetWorkflow, wfID, "github"); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ep, ok, err := d.scheduleWebhookEndpoint("sc-025")
		if err != nil || !ok || ep.TargetID != "sc-025" {
			b.Fatalf("unexpected endpoint: %+v, %v, %v", ep, ok, err)
		}
	}
}

func BenchmarkFindMoveProject(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	root := b.TempDir()
	// 12 projects without stored RemoteURL + 1 target project at the end WITH stored RemoteURL.
	for i := 0; i < 12; i++ {
		dir := filepath.Join(root, fmt.Sprintf("repo-%02d", i))
		initGitRepoBench(b, dir, fmt.Sprintf("https://github.com/example/other-%02d.git", i))
		_, err := d.store.SaveProject(protocol.Project{
			ID:        fmt.Sprintf("proj-m-%02d", i),
			Name:      fmt.Sprintf("Repo %d", i),
			Path:      dir,
			IsGitRepo: true,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	targetDir := filepath.Join(root, "repo-target")
	initGitRepoBench(b, targetDir, "https://github.com/example/target.git")
	_, err := d.store.SaveProject(protocol.Project{
		ID:        "proj-m-target",
		Name:      "Target",
		Path:      targetDir,
		IsGitRepo: true,
		RemoteURL: "https://github.com/example/target.git",
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := d.findMoveProject(ctx, "git@github.com:example/target.git")
		if err != nil || p == nil || p.ID != "proj-m-target" {
			b.Fatalf("got %+v, %v", p, err)
		}
	}
}

type benchSessionProvider struct {
	id       string
	sessions []protocol.ProviderSessionSummary
}

func (p benchSessionProvider) ID() string { return p.id }
func (p benchSessionProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: p.id, Status: protocol.ProviderStatusReady}
}
func (p benchSessionProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (p benchSessionProvider) RunTurn(context.Context, providers.TurnRequest, providers.EventSink) (providers.TurnResult, error) {
	return providers.TurnResult{}, nil
}
func (p benchSessionProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return p.sessions, nil
}

func BenchmarkListProjectSuggestions_MultiRepo(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	root := b.TempDir()
	now := time.Now().UTC()
	sessions := make([]protocol.ProviderSessionSummary, 0, 12)
	for i := 0; i < 12; i++ {
		dir := filepath.Join(root, fmt.Sprintf("proj-%02d", i))
		initGitRepoBench(b, dir, "")
		sub := filepath.Join(dir, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			b.Fatal(err)
		}
		sessions = append(sessions, protocol.ProviderSessionSummary{
			Provider:          "bench-prov",
			ProviderSessionID: fmt.Sprintf("sess-%02d", i),
			Cwd:               sub,
			UpdatedAt:         now.Add(-time.Duration(i) * time.Minute),
		})
	}
	d.providers.Register(benchSessionProvider{id: "bench-prov", sessions: sessions})
	ctx := context.Background()
	req := protocol.ProjectSuggestionsRequest{Providers: []string{"bench-prov"}, Limit: 20}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := d.listProjectSuggestions(ctx, req, now)
		if err != nil || len(res.Suggestions) != 12 {
			b.Fatalf("got %d suggestions, err=%v", len(res.Suggestions), err)
		}
	}
}

func BenchmarkInspectWorkspaceArchive(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	root := b.TempDir()
	repo := filepath.Join(root, "repo")
	initGitRepoBench(b, repo, "")
	wtDir := filepath.Join(root, "wt")
	runGitBench(b, repo, "worktree", "add", "-b", "feat-bench", wtDir)
	proj, err := d.store.SaveProject(protocol.Project{ID: "proj-arch", Name: "Repo", Path: repo, IsGitRepo: true})
	if err != nil {
		b.Fatal(err)
	}
	ws, err := d.store.SaveWorkspace(protocol.Workspace{
		ID:              "ws-arch",
		ProjectID:       proj.ID,
		Title:           "Feat",
		Cwd:             wtDir,
		Kind:            protocol.WorkspaceKindWorktree,
		OriginalWorkDir: repo,
		Branch:          "feat-bench",
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		insp, err := d.inspectWorkspaceArchive(ctx, ws.ID)
		if err != nil || insp.WorkspaceID != ws.ID {
			b.Fatalf("inspect: %+v, %v", insp, err)
		}
	}
}

func BenchmarkTunnelSlugLabel(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = serviceTunnelSlug("Frontend Dev Server (Vite)", "feat/perf-pass4_server-handlers-optimization", "My Awesome Kaji Project!")
	}
}

func TestDecodeInboundEnvelopeParity(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{
			name: "session_simple",
			raw:  `{"type":"session","payload":{"type":"client_heartbeat","requestId":"r1","data":{"clientId":"c1","focused":true}}}`,
		},
		{
			name: "session_whitespace_and_reordered",
			raw:  `  { "payload" : { "data" : [1, 2, {"a": "b\"c"}], "subscribe": true, "subscriptionId": "sub-1", "requestId" : "r2", "type" : "timeline.subscribe" } , "type" : "session" }  `,
		},
		{
			name: "session_escaped_strings_fallback",
			raw:  `{"type":"session","payload":{"type":"terminal.input.request","requestId":"r\u0033","data":{"data":"hello\nworld"}}}`,
		},
		{
			name: "session_empty_payload_object",
			raw:  `{"type":"session","payload":{}}`,
		},
		{
			name: "ping_with_timestamp",
			raw:  `{"type":"ping","timestamp":1700000000123}`,
		},
		{
			name: "ping_without_timestamp",
			raw:  `{"type":"ping"}`,
		},
		{
			name: "hello_fallback",
			raw:  `{"type":"hello","clientId":"cli-1","protocolVersion":5}`,
		},
		{
			name:    "invalid_outer_json",
			raw:     `{"type":"session","payload":`,
			wantErr: true,
		},
		{
			name:    "invalid_data_json",
			raw:     `{"type":"session","payload":{"type":"foo","data":{bad}}}`,
			wantErr: true,
		},
		{
			name:    "trailing_garbage",
			raw:     `{"type":"ping"} garbage`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wantEnv protocol.Envelope
			wantOuterErr := json.Unmarshal([]byte(tc.raw), &wantEnv)
			var wantSM protocol.SessionMessage
			var wantSessionErr error
			if wantOuterErr == nil && wantEnv.Type == protocol.EnvelopeSession {
				wantSessionErr = json.Unmarshal(wantEnv.Payload, &wantSM)
			}

			gotEnv, gotSM, hasSession, gotErr := decodeInboundEnvelope([]byte(tc.raw))
			if tc.wantErr {
				if gotErr == nil {
					t.Fatalf("expected error, got env=%+v sm=%+v", gotEnv, gotSM)
				}
				return
			}
			if gotErr != nil {
				t.Fatalf("unexpected error: %v", gotErr)
			}
			if gotEnv.Type != wantEnv.Type || gotEnv.Timestamp != wantEnv.Timestamp || gotEnv.ClientID != wantEnv.ClientID {
				t.Fatalf("env mismatch: got %+v, want %+v", gotEnv, wantEnv)
			}
			if wantEnv.Type == protocol.EnvelopeSession {
				if wantSessionErr != nil {
					t.Fatalf("unexpected baseline session err: %v", wantSessionErr)
				}
				if !hasSession {
					if err := json.Unmarshal(gotEnv.Payload, &gotSM); err != nil {
						t.Fatalf("fallback session unmarshal failed: %v", err)
					}
				}
				if gotSM.Type != wantSM.Type || gotSM.RequestID != wantSM.RequestID || gotSM.SubscriptionID != wantSM.SubscriptionID || gotSM.Subscribe != wantSM.Subscribe || gotSM.Error != wantSM.Error || gotSM.Code != wantSM.Code || string(gotSM.Data) != string(wantSM.Data) {
					t.Fatalf("session message mismatch:\ngot:  %+v (data=%s)\nwant: %+v (data=%s)", gotSM, string(gotSM.Data), wantSM, string(wantSM.Data))
				}
			}
		})
	}
}

func TestTunnelSlugLabelParity(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "untitled"},
		{"---", "untitled"},
		{"Dev Server", "dev-server"},
		{"  My_Awesome--App!! ", "my-awesome-app"},
		{"feat/perf-pass4_server", "feat-perf-pass4-server"},
		{"UPPER123lower", "upper123lower"},
	}
	for _, tc := range cases {
		if got := tunnelSlugLabel(tc.in); got != tc.want {
			t.Errorf("tunnelSlugLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStoredBaseRefEdgeCases(t *testing.T) {
	home := t.TempDir()
	cfgMgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	d := &Daemon{cfgMgr: cfgMgr, store: st}

	root := t.TempDir()
	wsDir := filepath.Join(root, "repo")
	nested := filepath.Join(wsDir, "a", "b")
	otherRepo := filepath.Join(wsDir, "subrepo")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(otherRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Cwd: wsDir, BaseBranch: "develop"}); err != nil {
		t.Fatal(err)
	}
	if got := d.storedBaseRef(wsDir); got != "develop" {
		t.Fatalf("exact match: got %q, want develop", got)
	}
	if got := d.storedBaseRef(nested); got != "develop" {
		t.Fatalf("nested match: got %q, want develop", got)
	}
	// A nested directory with its own .git boundary must NOT inherit the outer workspace's base branch.
	if got := d.storedBaseRef(otherRepo); got != "" {
		t.Fatalf("nested .git boundary: got %q, want empty", got)
	}
	// Sibling prefix "/repo-2" must NOT match "/repo".
	if got := d.storedBaseRef(wsDir + "-2"); got != "" {
		t.Fatalf("sibling prefix: got %q, want empty", got)
	}
}

func TestCleanupContextSharedCwdDetection(t *testing.T) {
	home := t.TempDir()
	cfgMgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	prov := providers.NewRegistry(cfgMgr.Config())
	am, err := session.NewManager(st, prov)
	if err != nil {
		t.Fatal(err)
	}
	tm := terminal.NewManager(nil)
	t.Cleanup(func() { tm.CloseAll() })
	d := &Daemon{cfgMgr: cfgMgr, store: st, sessions: am, terminals: tm, git: git.NewService()}

	dirShared := filepath.Join(t.TempDir(), "shared")
	dirSolo := filepath.Join(t.TempDir(), "solo")
	w1, _ := st.SaveWorkspace(protocol.Workspace{ID: "ws-s1", Cwd: dirShared, Kind: protocol.WorkspaceKindWorktree})
	w2, _ := st.SaveWorkspace(protocol.Workspace{ID: "ws-s2", Cwd: dirShared + string(filepath.Separator), Kind: protocol.WorkspaceKindWorktree})
	w3, _ := st.SaveWorkspace(protocol.Workspace{ID: "ws-solo", Cwd: dirSolo, Kind: protocol.WorkspaceKindWorktree})

	cc, err := d.loadCleanupContext()
	if err != nil {
		t.Fatal(err)
	}
	if !d.cleanupEvidence(context.Background(), cc, w1).shared {
		t.Fatal("w1 should be marked shared")
	}
	if !d.cleanupEvidence(context.Background(), cc, w2).shared {
		t.Fatal("w2 should be marked shared")
	}
	if d.cleanupEvidence(context.Background(), cc, w3).shared {
		t.Fatal("w3 should not be marked shared")
	}
}
