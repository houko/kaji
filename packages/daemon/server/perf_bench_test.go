//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/hub"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type benchNoopTransport struct{}

func (benchNoopTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	<-ctx.Done()
	return 0, nil, ctx.Err()
}

func (benchNoopTransport) Write(context.Context, websocket.MessageType, []byte) error {
	return nil
}

func (benchNoopTransport) Close(websocket.StatusCode, string) error {
	return nil
}

// makeBenchClient creates a wsClient with a draining sendCh so benchmarks never block on outbound queues.
func makeBenchClient(id string, perms sessionPermissions, owned bool) (*wsClient, func()) {
	c := &wsClient{
		id:          id,
		clientID:    "cli-" + id,
		clientType:  protocol.ClientDesktop,
		transport:   benchNoopTransport{},
		sendCh:      make(chan outboundFrame, 1024),
		connectedAt: time.Now().UTC(),
	}
	c.setAuthLocked(true, perms)
	c.subs.setOwned(owned)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for frame := range c.sendCh {
			if c.bufBytes.Add(-int64(len(frame.data))) < 0 {
				c.bufBytes.Store(0)
			}
		}
	}()
	stop := func() {
		c.close()
		<-done
	}
	return c, stop
}

func newBenchDaemon(b *testing.B) *Daemon {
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
	am, err := session.NewManager(st, providers.NewRegistry(cfgMgr.Config()))
	if err != nil {
		b.Fatal(err)
	}
	return &Daemon{
		cfgMgr:     cfgMgr,
		store:      st,
		sessions:   am,
		hub:        hub.NewManager(st),
		secrets:    secrets.NewService(st, home),
		listenAddr: "127.0.0.1:6767",
		clients:    make(map[string]*wsClient),
		startedAt:  time.Now().UTC(),
	}
}

func registerBenchClients(b *testing.B, d *Daemon, count int, owned bool) []*wsClient {
	b.Helper()
	ownerPerms := newSessionPermissions(protocol.AllDaemonPermissions)
	clients := make([]*wsClient, 0, count)
	stops := make([]func(), 0, count)
	for i := 0; i < count; i++ {
		c, stop := makeBenchClient(fmt.Sprintf("sock-%04d", i), ownerPerms, owned)
		d.addClient(c)
		clients = append(clients, c)
		stops = append(stops, func() {
			d.removeClient(c)
			stop()
		})
	}
	b.Cleanup(func() {
		for _, stop := range stops {
			stop()
		}
	})
	return clients
}

func BenchmarkBroadcastSessionEvent_AllClients(b *testing.B) {
	for _, n := range []int{50, 200, 500} {
		b.Run(fmt.Sprintf("clients=%d", n), func(b *testing.B) {
			d := newBenchDaemon(b)
			registerBenchClients(b, d, n, false)
			ev := protocol.SessionSnapshot{
				ID:          "se-bench-1",
				WorkspaceID: "ws-bench-1",
				Title:       "Refactor websocket hub fanout",
				Provider:    "claude",
				Model:       "claude-opus-4-6",
				Status:      protocol.SessionStatusRunning,
				UpdatedAt:   time.Now().UTC(),
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				d.broadcastSessionEvent(protocol.MsgSessionUpdateEvent, ev)
			}
		})
	}
}

func BenchmarkBroadcastSessionEvent_OwnedSubscriptions_Selective(b *testing.B) {
	d := newBenchDaemon(b)
	clients := registerBenchClients(b, d, 500, true)
	// Only 2 of 500 clients subscribe to se-hot; the other 498 subscribe to other sessions.
	for i, c := range clients {
		if i < 2 {
			c.subs.addTimeline([]string{"se-hot"})
		} else {
			c.subs.addTimeline([]string{fmt.Sprintf("se-other-%d", i)})
		}
	}
	ev := protocol.SessionStreamEvent{
		SessionID: "se-hot",
		TurnID:    "turn-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Streaming assistant output chunk with realistic markdown payload.",
		Timestamp: time.Now().UTC(),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.broadcastSessionEvent(protocol.MsgSessionStreamEvent, ev)
	}
}

func BenchmarkBroadcastSessionEvent_OwnedSubscriptions_ZeroSubscribers(b *testing.B) {
	d := newBenchDaemon(b)
	clients := registerBenchClients(b, d, 500, true)
	for i, c := range clients {
		c.subs.addTimeline([]string{fmt.Sprintf("se-other-%d", i)})
	}
	ev := protocol.SessionStreamEvent{
		SessionID: "se-unwatched",
		TurnID:    "turn-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Streaming assistant output chunk nobody is currently watching.",
		Timestamp: time.Now().UTC(),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.broadcastSessionEvent(protocol.MsgSessionStreamEvent, ev)
	}
}

func BenchmarkBroadcastSessionEvent_NoClients(b *testing.B) {
	d := newBenchDaemon(b)
	ev := protocol.SessionStreamEvent{
		SessionID: "se-solo",
		TurnID:    "turn-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Streaming delta when no clients are connected.",
		Timestamp: time.Now().UTC(),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.broadcastSessionEvent(protocol.MsgSessionStreamEvent, ev)
	}
}

func BenchmarkSendSessionReply_LargePayload(b *testing.B) {
	d := newBenchDaemon(b)
	clients := registerBenchClients(b, d, 1, false)
	c := clients[0]

	rows := make([]protocol.TimelineRow, 200)
	now := time.Now().UTC()
	for i := range rows {
		rows[i] = protocol.TimelineRow{
			SessionID: "se-1",
			Epoch:     1,
			Sequence:  int64(i + 1),
			Timestamp: now,
			Item: protocol.TimelineItem{
				Type:   protocol.TimelineAssistantMessage,
				ID:     fmt.Sprintf("item-%04d", i),
				TurnID: fmt.Sprintf("turn-%02d", i/10),
				Text:   "Here is a moderately detailed assistant response explaining the architectural change and diff summary for the requested module.",
			},
		}
	}
	resp := protocol.FetchTimelineResponse{
		SessionID:    "se-1",
		Epoch:        1,
		Rows:         rows,
		HasMore:      true,
		LastSequence: 200,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.sendSessionReply(c, protocol.MsgFetchTimelineResp, "req-1", resp, nil)
	}
}

func BenchmarkDispatchSessionAttention(b *testing.B) {
	d := newBenchDaemon(b)
	clients := registerBenchClients(b, d, 200, false)
	now := time.Now().UTC()
	for i, c := range clients {
		c.mu.Lock()
		c.presence = &protocol.ClientHeartbeat{
			AppVisible:       i%2 == 0,
			LastActivityAt:   now.Add(-time.Duration(i) * time.Second),
			FocusedSessionID: fmt.Sprintf("se-other-%d", i),
		}
		c.mu.Unlock()
	}
	sig := session.AttentionSignal{
		Session: protocol.SessionSnapshot{
			ID:          "se-attn-1",
			WorkspaceID: "ws-attn-1",
			Title:       "Finish migration",
			Provider:    "claude",
			Status:      protocol.SessionStatusIdle,
		},
		Reason:  protocol.AttentionPermission,
		Message: "Run go test ./...",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.dispatchSessionAttention(sig)
	}
}

func makeBenchDirectoryData(nProj, nWS, nSessions int) ([]protocol.Project, []protocol.Workspace, []protocol.SessionSnapshot) {
	now := time.Now().UTC()
	projects := make([]protocol.Project, nProj)
	for i := range projects {
		projects[i] = protocol.Project{
			ID:            fmt.Sprintf("proj-%03d", i),
			Name:          fmt.Sprintf("Project %03d", i),
			Path:          fmt.Sprintf("/workspace/repo-%03d", i),
			IsGitRepo:     true,
			DefaultBranch: "main",
			CreatedAt:     now,
			UpdatedAt:     now,
		}
	}
	workspaces := make([]protocol.Workspace, nWS)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:         fmt.Sprintf("ws-%03d", i),
			ProjectID:  fmt.Sprintf("proj-%03d", i%nProj),
			Title:      fmt.Sprintf("Workspace %03d", i),
			Cwd:        fmt.Sprintf("/workspace/repo-%03d/wt-%03d", i%nProj, i),
			Kind:       protocol.WorkspaceKindWorktree,
			Branch:     fmt.Sprintf("feat/task-%03d", i),
			BaseBranch: "main",
			LabelIDs:   []string{"lbl-1", "lbl-2"},
			CreatedAt:  now,
			UpdatedAt:  now,
		}
	}
	sessions := make([]protocol.SessionSnapshot, nSessions)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%04d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%nWS),
			Title:       fmt.Sprintf("Session task %04d", i),
			Provider:    "claude",
			Model:       "claude-opus-4-6",
			Cwd:         fmt.Sprintf("/workspace/repo-%03d/wt-%03d", i%nProj, i%nWS),
			Status:      protocol.SessionStatusIdle,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
	}
	return projects, workspaces, sessions
}

func BenchmarkDirectoryChanges_Unchanged(b *testing.B) {
	projects, workspaces, sessions := makeBenchDirectoryData(50, 100, 200)
	ds := newDirectorySync()
	initResp := ds.read(nil, projects, workspaces, sessions)
	cursor := initResp.Cursor

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp := ds.read(&cursor, projects, workspaces, sessions)
		if resp.Mode != protocol.DirectoryModeChanges || len(resp.Sessions) != 0 {
			b.Fatalf("unexpected response: mode=%s sessions=%d", resp.Mode, len(resp.Sessions))
		}
	}
}

func BenchmarkDirectoryChanges_OneUpdate(b *testing.B) {
	projects, workspaces, sessions := makeBenchDirectoryData(50, 100, 200)
	ds := newDirectorySync()
	initResp := ds.read(nil, projects, workspaces, sessions)
	cursor := initResp.Cursor

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sessions[0].Title = fmt.Sprintf("Updated title %d", i)
		resp := ds.read(&cursor, projects, workspaces, sessions)
		if resp.Mode != protocol.DirectoryModeChanges || len(resp.Sessions) != 1 {
			b.Fatalf("unexpected response: mode=%s sessions=%d", resp.Mode, len(resp.Sessions))
		}
		cursor = resp.Cursor
	}
}

func BenchmarkConnectedClientsNotify(b *testing.B) {
	d := newBenchDaemon(b)
	clients := registerBenchClients(b, d, 100, false)
	for i := 0; i < 50; i++ {
		clients[i].mu.Lock()
		clients[i].clientsSub = true
		clients[i].mu.Unlock()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.flushClientsChanged()
	}
}

func BenchmarkSecurityMiddleware_Localhost(b *testing.B) {
	d := newBenchDaemon(b)
	handler := d.securityMiddleware(http.HandlerFunc(d.handleHealth))
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:6767/health", nil)
	req.Host = "127.0.0.1:6767"
	req.Header.Set("Origin", "http://localhost:6767")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("unexpected status %d", rec.Code)
		}
	}
}

func BenchmarkWatcherForgetDir_RegularFile(b *testing.B) {
	w, err := newWorkspaceWatcher(nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(w.Close)

	root := "/tmp/bench-repo"
	wr := &watchedRoot{root: root, dirs: make(map[string]struct{}, 1000)}
	w.mu.Lock()
	w.roots[root] = wr
	for i := 0; i < 1000; i++ {
		dir := fmt.Sprintf("%s/pkg-%02d/sub-%02d", root, i/20, i%20)
		wr.dirs[dir] = struct{}{}
		w.dirRoots[dir] = map[string]struct{}{root: {}}
		w.indexDirLocked(wr, dir)
	}
	w.mu.Unlock()

	filePath := "/tmp/bench-repo/pkg-10/sub-05/edited.go"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.forgetDir(filePath)
	}
}

func BenchmarkCheckReadPaths_ReadOnly(b *testing.B) {
	d := newBenchDaemon(b)
	base := b.TempDir()
	var targetDir string
	for i := 0; i < 40; i++ {
		dir := filepath.Join(base, fmt.Sprintf("ws-%02d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		if i == 20 {
			targetDir = dir
		}
		if _, err := d.store.SaveWorkspace(protocol.Workspace{
			ID:    fmt.Sprintf("ws-%02d", i),
			Title: fmt.Sprintf("WS %02d", i),
			Cwd:   dir,
			Kind:  protocol.WorkspaceKindDirectory,
		}); err != nil {
			b.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(targetDir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		b.Fatal(err)
	}

	viewer := &wsClient{
		id: "viewer-1",
	}
	viewer.setAuthLocked(true, newSessionPermissions([]protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead}))
	raw, _ := protocol.MarshalSessionPayload(map[string]string{
		"cwd":  targetDir,
		"path": "main.go",
	})
	sm := protocol.SessionMessage{
		Type: protocol.MsgFileReadReq,
		Data: raw,
	}

	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := d.checkReadPaths(ctx, viewer, sm); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSinglePassWireParity(t *testing.T) {
	cases := []struct {
		name string
		data any
	}{
		{"nil", nil},
		{"typed_nil_slice", ([]protocol.Project)(nil)},
		{"empty_slice", []protocol.Project{}},
		{"bool_false", false},
		{"zero_int", 0},
		{"empty_string", ""},
		{"struct", protocol.SessionSnapshot{ID: "se-1", Title: "Hello"}},
	}
	for _, tc := range cases {
		t.Run("event/"+tc.name, func(t *testing.T) {
			got, err := marshalSessionEvent(protocol.MsgSessionUpdateEvent, tc.data)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := protocol.MarshalSessionPayload(tc.data)
			smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionUpdateEvent, Data: raw})
			want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
			if string(got) != string(want) {
				t.Fatalf("wire mismatch:\ngot:  %s\nwant: %s", got, want)
			}
		})
	}
}

func TestDirectoryFingerprintDetectsChanges(t *testing.T) {
	sh := newStructHasher()
	now := time.Now().UTC()
	ws := protocol.Workspace{
		ID:        "ws-1",
		Title:     "Initial",
		LabelIDs:  []string{"a", "b"},
		Env:       map[string]string{"K1": "V1", "K2": "V2"},
		CreatedAt: now,
		UpdatedAt: now,
	}
	fp1 := computeFingerprint(sh, &ws)
	fp2 := computeFingerprint(sh, &ws)
	if fp1 != fp2 {
		t.Fatal("identical workspace produced different fingerprints")
	}

	wsTitle := ws
	wsTitle.Title = "Changed"
	if computeFingerprint(sh, &wsTitle) == fp1 {
		t.Fatal("title change not detected")
	}

	wsSlice := ws
	wsSlice.LabelIDs = []string{"a", "c"}
	if computeFingerprint(sh, &wsSlice) == fp1 {
		t.Fatal("slice element change not detected")
	}

	wsMap := ws
	wsMap.Env = map[string]string{"K1": "V1", "K2": "V3"}
	if computeFingerprint(sh, &wsMap) == fp1 {
		t.Fatal("map value change not detected")
	}

	// Nil vs empty omitempty slices must match json.Marshal behavior.
	wsNil := ws
	wsNil.LabelIDs = nil
	wsEmpty := ws
	wsEmpty.LabelIDs = []string{}
	if computeFingerprint(sh, &wsNil) != computeFingerprint(sh, &wsEmpty) {
		t.Fatal("omitempty nil vs empty slice should share fingerprint")
	}
}

func TestWatcherForgetDirRemovesDescendants(t *testing.T) {
	w, err := newWorkspaceWatcher(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	root := "/tmp/repo"
	gitDir := "/tmp/repo/.git"
	wr := &watchedRoot{root: root, gitDir: gitDir, commonDir: gitDir, dirs: map[string]struct{}{}}
	w.mu.Lock()
	w.roots[root] = wr
	for _, dir := range []string{root, root + "/a", root + "/a/b", root + "/c", gitDir, gitDir + "/refs/heads"} {
		wr.dirs[dir] = struct{}{}
		w.dirRoots[dir] = map[string]struct{}{root: {}}
		w.indexDirLocked(wr, dir)
	}
	w.mu.Unlock()

	// Regular file does not disturb watched dirs.
	w.forgetDir(root + "/a/file.go")
	w.mu.Lock()
	if len(w.dirRoots) != 6 {
		w.mu.Unlock()
		t.Fatalf("regular file forgetDir removed dirs: got %d", len(w.dirRoots))
	}
	w.mu.Unlock()

	// Removing intermediate unwatched dir .git/refs removes .git/refs/heads.
	w.forgetDir(gitDir + "/refs")
	w.mu.Lock()
	if _, ok := w.dirRoots[gitDir+"/refs/heads"]; ok {
		w.mu.Unlock()
		t.Fatal(".git/refs/heads was not removed when .git/refs was forgotten")
	}
	w.mu.Unlock()

	// Removing /tmp/repo/a removes /tmp/repo/a and /tmp/repo/a/b, preserving /tmp/repo/c.
	w.forgetDir(root + "/a")
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.dirRoots[root+"/a"]; ok {
		t.Fatal("/tmp/repo/a still in dirRoots")
	}
	if _, ok := w.dirRoots[root+"/a/b"]; ok {
		t.Fatal("/tmp/repo/a/b still in dirRoots")
	}
	if _, ok := w.dirRoots[root+"/c"]; !ok {
		t.Fatal("/tmp/repo/c was unexpectedly removed")
	}
}

func TestDirectoryTypedHasherCoversAllFields(t *testing.T) {
	if !projectTypedFast || !workspaceTypedFast || !sessionTypedFast {
		t.Fatalf("typed fast path disabled: project=%v(%d) workspace=%v(%d) session=%v(%d)",
			projectTypedFast, reflect.TypeOf(protocol.Project{}).NumField(),
			workspaceTypedFast, reflect.TypeOf(protocol.Workspace{}).NumField(),
			sessionTypedFast, reflect.TypeOf(protocol.SessionSnapshot{}).NumField())
	}
	sh := newStructHasher()
	verifyAllFields := func(name string, zero any, fpFn func(any) valueFingerprint) {
		t.Helper()
		baseVal := reflect.ValueOf(zero)
		baseFP := fpFn(zero)
		rt := baseVal.Type()
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if !f.IsExported() || f.Tag.Get("json") == "-" {
				continue
			}
			mutPtr := reflect.New(rt)
			mut := mutPtr.Elem()
			fv := mut.Field(i)
			switch fv.Kind() {
			case reflect.String:
				fv.SetString("changed-" + f.Name)
			case reflect.Bool:
				fv.SetBool(true)
			case reflect.Int, reflect.Int64:
				fv.SetInt(42)
			case reflect.Slice:
				s := reflect.MakeSlice(fv.Type(), 1, 1)
				if s.Index(0).Kind() == reflect.String {
					s.Index(0).SetString("item")
				}
				fv.Set(s)
			case reflect.Map:
				m := reflect.MakeMap(fv.Type())
				val := reflect.New(fv.Type().Elem()).Elem()
				if val.Kind() == reflect.String {
					val.SetString("v")
				} else if val.Kind() == reflect.Interface {
					val.Set(reflect.ValueOf("v"))
				}
				m.SetMapIndex(reflect.ValueOf("k"), val)
				fv.Set(m)
			case reflect.Pointer:
				elem := reflect.New(fv.Type().Elem())
				if fv.Type().Elem() == reflect.TypeOf(time.Time{}) {
					elem.Elem().Set(reflect.ValueOf(time.Unix(12345, 0).UTC()))
				}
				fv.Set(elem)
			case reflect.Struct:
				if fv.Type() == reflect.TypeOf(time.Time{}) {
					fv.Set(reflect.ValueOf(time.Unix(12345, 0).UTC()))
				}
			default:
				t.Fatalf("%s.%s: unhandled field kind %s", name, f.Name, fv.Kind())
			}
			if fpFn(mut.Interface()) == baseFP {
				t.Errorf("%s.%s: mutation did not change typed fingerprint", name, f.Name)
			}
		}
	}

	verifyAllFields("Project", protocol.Project{}, func(v any) valueFingerprint {
		p := v.(protocol.Project)
		return sh.hashProject(&p)
	})
	verifyAllFields("Workspace", protocol.Workspace{}, func(v any) valueFingerprint {
		w := v.(protocol.Workspace)
		return sh.hashWorkspace(&w)
	})
	verifyAllFields("SessionSnapshot", protocol.SessionSnapshot{}, func(v any) valueFingerprint {
		a := v.(protocol.SessionSnapshot)
		return sh.hashSessionSnapshot(&a)
	})
}

func TestMarshalSessionReplyWireParity(t *testing.T) {
	cases := []struct {
		name    string
		resp    string
		reqID   string
		errText string
		code    string
		hasData bool
		data    any
	}{
		{"ok_with_data", protocol.MsgFetchTimelineResp, "req-1", "", "", true, map[string]int{"n": 7}},
		{"ok_no_data", protocol.MsgProjectRemoveResp, "req-2", "", "", false, nil},
		{"error_no_data", protocol.MsgRPCError, "req-3", `bad "quote" <tag>`, "E_CODE", false, nil},
		{"error_with_data", protocol.MsgRPCError, "req-4", "boom", "E_KILN", true, &protocol.KilnError{Code: "E_KILN", Message: "boom"}},
		{"raw_message", protocol.MsgScriptListResp, "req-5", "warn", "", true, json.RawMessage(`[{"id":"dev"}]`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := marshalSessionReply(tc.resp, tc.reqID, tc.errText, tc.code, tc.hasData, tc.data)
			if err != nil {
				t.Fatal(err)
			}
			var raw json.RawMessage
			if tc.hasData {
				raw, err = protocol.MarshalSessionPayload(tc.data)
				if err != nil {
					t.Fatal(err)
				}
			}
			smBytes, err := json.Marshal(protocol.SessionMessage{
				Type:      tc.resp,
				RequestID: tc.reqID,
				Error:     tc.errText,
				Code:      tc.code,
				Data:      raw,
			})
			if err != nil {
				t.Fatal(err)
			}
			want, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Fatalf("wire mismatch:\ngot:  %s\nwant: %s", got, want)
			}
		})
	}
}

func TestMarshalSessionAttentionFramesParity(t *testing.T) {
	ts := time.Date(2026, 12, 25, 13, 20, 0, 123456000, time.UTC)
	cases := []struct {
		name string
		ev   protocol.SessionAttentionEvent
	}{
		{
			name: "standard_permission",
			ev: protocol.SessionAttentionEvent{
				SessionID:   "se-1",
				WorkspaceID: "ws-1",
				Reason:      protocol.AttentionPermission,
				Timestamp:   ts,
				Notification: protocol.AttentionNotification{
					Title: "Session needs permission · Finish migration",
					Body:  "Run go test ./...",
					Data: map[string]any{
						"serverId":       "srv-1",
						"sessionId":      "se-1",
						"reason":         "permission",
						"notificationId": "session:se-1",
						"workspaceId":    "ws-1",
					},
				},
			},
		},
		{
			name: "muted_with_action_and_special_chars",
			ev: protocol.SessionAttentionEvent{
				SessionID: "se-2",
				Reason:    protocol.AttentionFinished,
				Timestamp: ts,
				Muted:     true,
				Notification: protocol.AttentionNotification{
					Title: `Done "quoted" <tag> & café`,
					Body:  "line1\nline2",
					Data: map[string]any{
						"z": "last",
						"a": `first <"&>`,
					},
					Action: &protocol.NotificationAction{
						Kind:      protocol.NotificationActionQuestion,
						RequestID: "q-1",
						Options:   []string{"Yes", "No"},
					},
				},
			},
		},
		{
			name: "non_string_data_fallback",
			ev: protocol.SessionAttentionEvent{
				SessionID: "se-3",
				Reason:    protocol.AttentionError,
				Timestamp: ts,
				Notification: protocol.AttentionNotification{
					Title: "Error",
					Body:  "boom",
					Data: map[string]any{
						"count": 42,
						"k":     "v",
					},
				},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotNotify, gotSilent, err := marshalSessionAttentionFrames(&tc.ev, true, true)
			if err != nil {
				t.Fatal(err)
			}
			evNotify := tc.ev
			evNotify.ShouldNotify = true
			wantNotify, err := marshalSessionEvent(protocol.MsgSessionAttentionEvent, evNotify)
			if err != nil {
				t.Fatal(err)
			}
			evSilent := tc.ev
			evSilent.ShouldNotify = false
			wantSilent, err := marshalSessionEvent(protocol.MsgSessionAttentionEvent, evSilent)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotNotify) != string(wantNotify) {
				t.Fatalf("notify wire mismatch:\n got: %s\nwant: %s", gotNotify, wantNotify)
			}
			if string(gotSilent) != string(wantSilent) {
				t.Fatalf("silent wire mismatch:\n got: %s\nwant: %s", gotSilent, wantSilent)
			}
		})
	}
}

func TestDecodeRequestPathsParity(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		wantOK bool
	}{
		{"cwd_path", `{"cwd":"/tmp/ws","path":"main.go"}`, true},
		{"case_insensitive", `{"CWD":"/tmp/ws","RepoRoot":"/tmp/repo","limit":10,"flag":true}`, true},
		{"empty_obj", `{}`, true},
		{"paths_array_fallback", `{"dir":"/tmp/ws","paths":["a.go","b.go"]}`, false},
		{"escaped_fallback", `{"cwd":"/tmp/a\"b"}`, false},
		{"nested_fallback", `{"cwd":"/tmp/ws","meta":{"x":1}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := decodeRequestPaths([]byte(tc.raw))
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			var want requestPaths
			if err := json.Unmarshal([]byte(tc.raw), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("mismatch:\n got: %+v\nwant: %+v", got, want)
			}
		})
	}
}
