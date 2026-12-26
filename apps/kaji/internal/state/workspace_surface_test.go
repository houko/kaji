package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// surfaceDaemon is a relay.Transport to a daemon with two worktrees of one repository, /a and /b, /empty, where there is nothing, and /folder, which holds the repositories api and web, that fails or keeps back the requests it is told to.
type surfaceDaemon struct {
	toClient chan []byte
	done     chan struct{}
	once     sync.Once

	mu    sync.Mutex
	fails map[string]string
	held  map[string]chan struct{}
	asked map[string]int
	// files are the contents of files, and watched the files that are subscribed to, by subscription.
	files, watched map[string]string
	fresh          int                 // requests that asked to look anew
	cwds           map[string][]string // the folders each kind of request was about
	gone           string              // the repository of /folder that was deleted
}

func (d *surfaceDaemon) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case b := <-d.toClient:
		return websocket.MessageText, b, nil
	case <-d.done:
		return 0, nil, errors.New("closed")
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (d *surfaceDaemon) Close(websocket.StatusCode, string) error {
	d.once.Do(func() { close(d.done) })
	return nil
}

func (d *surfaceDaemon) send(kind protocol.EnvelopeType, payload any) {
	raw, _ := json.Marshal(payload)
	b, _ := json.Marshal(protocol.Envelope{Type: kind, Payload: raw})
	select {
	case d.toClient <- b:
	case <-d.done:
	}
}

func (d *surfaceDaemon) Write(_ context.Context, _ websocket.MessageType, data []byte) error {
	var env protocol.Envelope
	if json.Unmarshal(data, &env) != nil {
		return nil
	}
	if env.Type == protocol.EnvelopeHello {
		d.send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "fake"})
		return nil
	}
	var sm protocol.SessionMessage
	if env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil {
		return nil
	}
	var req struct {
		Cwd            string `json:"cwd"`
		Path           string `json:"path"`
		SubscriptionID string `json:"subscriptionId"`
		Fresh          bool   `json:"fresh"`
	}
	_ = json.Unmarshal(sm.Data, &req)
	name := req.Cwd[min(1, len(req.Cwd)):]
	reply := protocol.SessionMessage{Type: sm.Type, RequestID: sm.RequestID}
	switch sm.Type {
	case protocol.MsgMetadataImprovePromptReq:
		var ask protocol.MetadataImprovePromptRequest
		_ = json.Unmarshal(sm.Data, &ask)
		reply.Data, _ = json.Marshal(protocol.MetadataImprovePromptResponse{Prompt: strings.TrimPrefix(ask.Prompt, "pls ")})
	case protocol.MsgSpeechSynthesizeReq:
		reply.Data, _ = json.Marshal(protocol.SpeechSynthesizeResponse{})
	case protocol.MsgFileListReq:
		reply.Data, _ = json.Marshal([]protocol.FileEntry{{Name: name + ".txt", Path: name + ".txt"}})
	case protocol.MsgCheckoutStatusReq:
		st := protocol.CheckoutStatus{Cwd: req.Cwd, IsGitRepo: true, Branch: "branch-" + name}
		if name == "folder" || d.isGone(req.Cwd) {
			st = protocol.CheckoutStatus{Cwd: req.Cwd}
		}
		reply.Data, _ = json.Marshal(st)
	case protocol.MsgFolderRepositoriesReq:
		at := func(path, branch string) protocol.FolderRepository {
			return protocol.FolderRepository{Path: path, Status: protocol.CheckoutStatus{Cwd: req.Cwd + "/" + path, IsGitRepo: true, Branch: branch}}
		}
		list := slices.DeleteFunc([]protocol.FolderRepository{at("api", "main"), at("web", "next")}, func(r protocol.FolderRepository) bool { return d.isGone(r.Status.Cwd) })
		reply.Data, _ = json.Marshal(protocol.FolderRepositories{Cwd: req.Cwd, Repositories: list})
	case protocol.MsgCheckoutDiffReq:
		reply.Data, _ = json.Marshal(protocol.CheckoutDiffResponse{Cwd: req.Cwd, Files: []protocol.CheckoutDiffFile{{Path: name + ".txt", Status: "modified"}}})
	case protocol.MsgCheckoutCommitsReq:
		reply.Data, _ = json.Marshal([]protocol.GitCommit{{Hash: name}})
	case protocol.MsgCheckoutBranchesReq:
		reply.Data, _ = json.Marshal([]string{"branch-" + name})
	case protocol.MsgProfileListReq:
		reply.Data, _ = json.Marshal([]protocol.SessionProfile{{ID: "reviewer"}})
	case protocol.MsgWorkflowListReq:
		reply.Data, _ = json.Marshal([]protocol.WorkflowSpec{{ID: "release"}})
	case protocol.MsgMetadataTranslateReq:
		var ask protocol.MetadataTranslateRequest
		_ = json.Unmarshal(sm.Data, &ask)
		reply.Data, _ = json.Marshal(protocol.MetadataTranslateResponse{Text: ask.Language + ": " + ask.Text})
	case protocol.MsgAbortSessionReq:
		reply.Data = []byte(`{"aborted":true}`)
	case protocol.MsgFileReadReq, protocol.MsgFileSubscribeReq, protocol.MsgFileUnsubscribeReq:
		reply.Data = d.file(sm.Type, req.Cwd+"/"+req.Path, req.SubscriptionID)
	default:
		reply.Type, reply.Error = protocol.MsgRPCError, "not supported"
	}
	if name == "empty" && reply.Error == "" {
		reply.Data = []byte("null")
	}
	d.mu.Lock()
	d.asked[sm.Type]++
	if d.cwds == nil {
		d.cwds = map[string][]string{}
	}
	d.cwds[sm.Type] = append(d.cwds[sm.Type], req.Cwd)
	if req.Fresh {
		d.fresh++
	}
	if why := d.fails[sm.Type]; why != "" {
		reply.Type, reply.Error, reply.Data = protocol.MsgRPCError, why, nil
	}
	held := d.held[sm.Type]
	d.mu.Unlock()
	if held == nil {
		d.send(protocol.EnvelopeSession, reply)
		return nil
	}
	go func() {
		select {
		case <-held:
			d.send(protocol.EnvelopeSession, reply)
		case <-d.done:
		}
	}()
	return nil
}

// file answers a request about a file, whose content is also its revision.
func (d *surfaceDaemon) file(kind, path, sub string) json.RawMessage {
	d.mu.Lock()
	defer d.mu.Unlock()
	content, ok := d.files[path]
	var out any
	switch kind {
	case protocol.MsgFileReadReq:
		out = protocol.FileReadResponse{Path: filepath.Base(path), Content: content, Revision: content}
	case protocol.MsgFileSubscribeReq:
		sub = fmt.Sprintf("file-%d", d.asked[kind])
		d.watched[sub] = path
		version := protocol.FileVersion{Status: protocol.FileVersionReady, Revision: content}
		if !ok {
			version = protocol.FileVersion{Status: protocol.FileVersionMissing}
		}
		out = protocol.FileSubscribeResponse{SubscriptionID: sub, Initial: version}
	default:
		delete(d.watched, sub)
	}
	b, _ := json.Marshal(out)
	return b
}

// write changes a file on the daemon's disk, or deletes it when content is empty.
func (d *surfaceDaemon) write(path, content string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.files[path] = content; content == "" {
		delete(d.files, path)
	}
}

func (d *surfaceDaemon) watches() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.watched)
}

// fail makes the daemon refuse requests of these kinds with why, or answer them again when why is empty.
func (d *surfaceDaemon) fail(why string, kinds ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, k := range kinds {
		d.fails[k] = why
	}
}

// hold keeps back the answers to requests of these kinds made from now on until the function it returns is called.
func (d *surfaceDaemon) hold(kinds ...string) (release func()) {
	gate := make(chan struct{})
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, k := range kinds {
		d.held[k] = gate
	}
	return func() {
		d.mu.Lock()
		for _, k := range kinds {
			delete(d.held, k)
		}
		d.mu.Unlock()
		close(gate)
	}
}

func (d *surfaceDaemon) times(kind string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.asked[kind]
}

// lastCwd is the folder the last request of a kind was about.
func (d *surfaceDaemon) lastCwd(kind string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if all := d.cwds[kind]; len(all) > 0 {
		return all[len(all)-1]
	}
	return ""
}

func (d *surfaceDaemon) isGone(cwd string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.gone != "" && cwd == d.gone
}

func (d *surfaceDaemon) lose(cwd string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gone = cwd
}

func (d *surfaceDaemon) searches() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fresh
}

var surfaceReads = []string{protocol.MsgFileListReq, protocol.MsgCheckoutStatusReq, protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutCommitsReq, protocol.MsgCheckoutBranchesReq}

func startSurfaceApp(t *testing.T) (*nsgotest.App, *AppState, *surfaceDaemon) {
	t.Helper()
	d := &surfaceDaemon{toClient: make(chan []byte, 64), done: make(chan struct{}), fails: map[string]string{}, held: map[string]chan struct{}{}, asked: map[string]int{}, files: map[string]string{}, watched: map[string]string{}}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		// Without a URL the app would connect to the daemon that runs on this machine.
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return ui.Toasts{Toaster: s.Toasts}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return d, nil }}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	// The app's own first connection has failed by now. A new number for it ends its retries, the first of which would take this client away within a second.
	app.WaitUntil(5*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })
	s.mu.Lock()
	s.reconnectSeq++
	s.client = cl
	s.mu.Unlock()
	s.Workspaces.Set([]protocol.Workspace{{ID: "a", Cwd: "/a"}, {ID: "b", Cwd: "/b"}, {ID: "empty", Cwd: "/empty"}})
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a", Status: protocol.SessionStatusRunning}})
	app.Settle()
	return app, s, d
}

// surfaceShows are the names of the workspaces whose files, status, changes, commits and branches show, "-" for what shows nothing.
func surfaceShows(s *AppState) [5]string {
	out := [5]string{"-", "-", "-", "-", "-"}
	if v := s.WorkspaceFiles.GetUntracked(); len(v) > 0 {
		out[0] = v[0].Name[:1]
	}
	if v := s.CheckoutStatus.GetUntracked(); v != nil {
		out[1] = v.Cwd[1:]
	}
	if v := s.DiffFiles.GetUntracked(); len(v) > 0 {
		out[2] = v[0].Path[:1]
	}
	if v := s.GitCommits.GetUntracked(); len(v) > 0 {
		out[3] = v[0].Hash
	}
	if v := s.GitBranches.GetUntracked(); len(v) > 0 {
		out[4] = v[0][len("branch-"):]
	}
	return out
}

func surfaceOf(ws string) [5]string { return [5]string{ws, ws, ws, ws, ws} }

func waitSurface(t *testing.T, app *nsgotest.App, s *AppState, want [5]string) {
	t.Helper()
	app.WaitUntil(5*time.Second, func() bool { return surfaceShows(s) == want })
}

// settleAnswers gives answers that must change nothing the time to arrive: nothing tells that they have.
func settleAnswers(app *nsgotest.App) {
	time.Sleep(200 * time.Millisecond)
	app.Settle()
}

// What was read of the workspace left must not show, or be acted on, as the next one's while that is still being read.
func TestSwitchingWorkspacesClearsGitData(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))

	release := d.hold(surfaceReads...)
	s.SelectWorkspace("b")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgFileListReq) == 2 })
	app.Settle()
	if got := surfaceShows(s); got != surfaceOf("-") {
		t.Fatalf("before the answers about b arrived, %v showed", got)
	}
	release()
	waitSurface(t, app, s, surfaceOf("b"))

	// The answers about a workspace the user has left again are dropped.
	release = d.hold(surfaceReads...)
	asked := d.times(protocol.MsgCheckoutBranchesReq)
	s.SelectWorkspace("a")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgCheckoutBranchesReq) == asked+1 })
	d.fail("not answered", surfaceReads...)
	s.SelectWorkspace("b")
	release()
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgCheckoutBranchesReq) == asked+2 })
	settleAnswers(app)
	if got := surfaceShows(s); got != surfaceOf("-") {
		t.Fatalf("late answers about a showed %v in b", got)
	}
}

// One request that takes long does not keep the others from showing.
func TestSlowReadHoldsNothingElseUp(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	release := d.hold(protocol.MsgFileListReq)
	defer release()
	s.SelectWorkspace("a")
	waitSurface(t, app, s, [5]string{"-", "a", "a", "a", "a"})
}

// A refresh that fails leaves what was read before.
func TestFailedRefreshKeepsGitData(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	d.fail("context deadline exceeded", surfaceReads...)
	s.RefreshWorkspaceSurface("a", "/a", "")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgCheckoutBranchesReq) == 2 })
	settleAnswers(app)
	if got := surfaceShows(s); got != surfaceOf("a") {
		t.Fatalf("after a failed refresh %v showed", got)
	}
}

// Changes and commits that could not be read are not reported as none, and can be read again.
func TestFailedFirstReadIsNotEmpty(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	release := d.hold(protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutCommitsReq)
	d.fail("busy", protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutCommitsReq)
	s.SelectWorkspace("a")
	waitSurface(t, app, s, [5]string{"a", "a", "-", "-", "a"})
	if !s.DiffReview.Loading.GetUntracked() || !s.GitHistory.Loading.GetUntracked() {
		t.Fatal("changes and commits on their way are not said to load")
	}
	release()
	app.WaitUntil(5*time.Second, func() bool {
		return !s.DiffReview.Loading.GetUntracked() && !s.GitHistory.Loading.GetUntracked()
	})
	if e := s.DiffReview.Error.GetUntracked(); e == nil || !strings.Contains(e.Message, "busy") {
		t.Fatalf("the failed diff says %+v", e)
	}
	if e := s.GitHistory.Error.GetUntracked(); !strings.Contains(e, "busy") {
		t.Fatalf("the failed history says %q", e)
	}
	if s.GitHistory.ended {
		t.Fatal("a history that could not be read counts as read to its end")
	}

	d.fail("", protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutCommitsReq)
	s.DiffReview.Retry()
	waitSurface(t, app, s, surfaceOf("a"))
	if s.DiffReview.Error.GetUntracked() != nil || s.GitHistory.Error.GetUntracked() != "" {
		t.Fatal("the failure stayed after the retry")
	}
	// The changes of one scope do not stand in for another that could not be read, and are not on screen any more.
	was, _ := s.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: "/a"})
	d.fail("busy", protocol.MsgCheckoutDiffReq)
	s.DiffReview.ChooseMode(protocol.DiffModeStaged, "")
	s.RefreshWorkspaceSurface("a", "/a", "")
	app.WaitUntil(5*time.Second, func() bool { return s.DiffReview.Error.GetUntracked() != nil })
	if got := surfaceShows(s); got != [5]string{"a", "a", "-", "a", "a"} {
		t.Fatalf("after another scope failed %v showed", got)
	}
	if s.DiffReview.Shows(was) {
		t.Fatal("the changes taken off the screen count as shown")
	}
}

// A checkout that had no changes and no commits is still said to have none when a refresh fails.
func TestFailedRefreshKeepsAnEmptyAnswer(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("empty")
	app.WaitUntil(5*time.Second, func() bool {
		return !s.DiffReview.Loading.GetUntracked() && !s.GitHistory.Loading.GetUntracked()
	})
	d.fail("busy", surfaceReads...)
	s.RefreshWorkspaceSurface("empty", "/empty", "")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgCheckoutBranchesReq) == 2 })
	settleAnswers(app)
	if e := s.DiffReview.Error.GetUntracked(); e != nil {
		t.Errorf("no changes became %q", e.Message)
	}
	if e := s.GitHistory.Error.GetUntracked(); e != "" {
		t.Errorf("no commits became %q", e)
	}
}

func TestFailedRefreshKeepsProfilesAndWorkflows(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	refresh := func() {
		s.RefreshTunnelsAndHub()
		s.RefreshWorkflows()
	}
	refresh()
	app.WaitUntil(5*time.Second, func() bool {
		return len(s.Profiles.GetUntracked()) == 1 && len(s.Workflows.GetUntracked()) == 1
	})
	d.fail("busy", protocol.MsgProfileListReq, protocol.MsgWorkflowListReq)
	refresh()
	app.WaitUntil(5*time.Second, func() bool {
		return d.times(protocol.MsgSkillListReq) == 2 && d.times(protocol.MsgWorkflowRunsReq) == 2
	})
	settleAnswers(app)
	if len(s.Profiles.GetUntracked()) != 1 || len(s.Workflows.GetUntracked()) != 1 {
		t.Fatalf("after a failed refresh the profiles are %v and the workflows %v", s.Profiles.GetUntracked(), s.Workflows.GetUntracked())
	}
	// They are the host's own.
	s.clearHostChoices()
	if len(s.Profiles.GetUntracked()) != 0 || len(s.Workflows.GetUntracked()) != 0 {
		t.Fatal("the profiles and workflows of a host stayed after leaving it")
	}
}

func TestStopThatFailsSaysSo(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	d.fail("the session does not answer", protocol.MsgAbortSessionReq)
	s.StopActiveSession()
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:the session does not answer") })
}

// openWatched opens a file of the selected workspace and waits until the daemon reports its changes.
func openWatched(app *nsgotest.App, s *AppState, path string) {
	s.OpenFile(path)
	app.WaitUntil(5*time.Second, func() bool { return watchOf(s, path) != "" })
}

// watchOf is the subscription of the tab of path.
func watchOf(s *AppState, path string) string {
	for _, t := range s.OpenFiles.GetUntracked() {
		if t.Path == path {
			return t.SubscriptionID
		}
	}
	return ""
}

// The files open in a workspace may change while the user is in another one.
func TestReturningToAWorkspaceShowsItsFilesAsTheyAre(t *testing.T) {
	const path = "notes.md"
	for name, c := range map[string]struct {
		typed, disk       string
		away              bool
		content, original string
		state             string
	}{
		"changed":                         {disk: "two", content: "two", original: "two"},
		"changed over unsaved edits":      {typed: "mine", disk: "two", content: "mine", original: "one", state: DiskChanged},
		"deleted":                         {content: "one", original: "one", state: DiskDeleted},
		"changed while the host was away": {disk: "two", away: true, content: "two", original: "two"},
		"not changed, with unsaved edits": {typed: "mine", disk: "one", content: "mine", original: "one"},
	} {
		t.Run(name, func(t *testing.T) {
			app, s, d := startSurfaceApp(t)
			d.write("/a/"+path, "one")
			s.SelectWorkspace("a")
			openWatched(app, s, path)
			if c.typed != "" {
				s.UpdateOpenFileContent(c.typed)
			}
			s.SelectWorkspace("b")
			app.WaitUntil(5*time.Second, func() bool { return len(d.watches()) == 0 })
			d.write("/a/"+path, c.disk)
			cl := s.Client()
			if c.away {
				s.mu.Lock()
				s.client = nil
				s.mu.Unlock()
			}
			s.SelectWorkspace("a")
			if c.away {
				app.Settle()
				s.mu.Lock()
				s.client = cl
				s.mu.Unlock()
				s.resubscribeOpenFiles()
			}
			tab := func() OpenFileTab { return s.OpenFiles.GetUntracked()[0] }
			app.WaitUntil(5*time.Second, func() bool {
				return tab().SubscriptionID != "" && tab().DiskState == c.state && tab().Content == c.content && tab().Original == c.original
			})
			settleAnswers(app)
			if got := tab(); got.DiskState != c.state || got.Content != c.content || s.OpenFileContent.GetUntracked() != c.content {
				t.Fatalf("the tab shows %+v", got)
			}
			if got := d.watches(); len(got) != 1 || got[tab().SubscriptionID] != "/a/"+path {
				t.Fatalf("the daemon watches %v for the tab with %q", got, tab().SubscriptionID)
			}
		})
	}
}

// The answers of visits that are over arrive after the user came back, and both workspaces have a file of that name.
func TestSwitchingBackAtOnceKeepsOneWatch(t *testing.T) {
	const path = "notes.md"
	app, s, d := startSurfaceApp(t)
	d.write("/a/"+path, "one")
	d.write("/b/"+path, "other")
	for _, ws := range []string{"b", "a"} {
		s.SelectWorkspace(ws)
		openWatched(app, s, path)
	}
	release := d.hold(protocol.MsgFileSubscribeReq)
	asked := d.times(protocol.MsgFileSubscribeReq)
	for _, ws := range []string{"b", "a", "b", "a"} {
		s.SelectWorkspace(ws)
	}
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgFileSubscribeReq) == asked+4 })
	release()
	app.WaitUntil(5*time.Second, func() bool { return watchOf(s, path) != "" && len(d.watches()) == 1 })
	settleAnswers(app)
	if got := d.watches(); len(got) != 1 || got[watchOf(s, path)] != "/a/"+path {
		t.Fatalf("the daemon watches %v for the tab with %q", got, watchOf(s, path))
	}
	if got := s.OpenFileContent.GetUntracked(); got != "one" {
		t.Fatalf("the tab shows %q", got)
	}
}
