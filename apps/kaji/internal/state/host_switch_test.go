//go:build !js && !ios && !android

package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startSavedPhone starts a phone that has saved hosts and used host last before.
func startSavedPhone(t *testing.T, last string, hosts ...HostEntry) (*AppState, *nsgotest.App) {
	t.Helper()
	stored := func(v any) string {
		b, err := json.Marshal(map[string]any{"version": 0, "value": v})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	list, err := json.Marshal(hosts)
	if err != nil {
		t.Fatal(err)
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		s.CompactLayout.Set(true)
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}),
		nsgotest.Storage(map[string]string{"kaji.remoteHosts": stored(string(list)), "kaji.lastHost": stored(last)}))
	return s, app
}

// answers reports whether the background session with saved host id is up.
func (s *AppState) answers(id string) bool {
	h, ok := s.RemoteSessions.GetUntracked()[id]
	return ok && h.Status == RemoteOnline
}

// A phone looks for the other computers also while the one it shows is away, or when it shows none.
func TestOtherComputersAreFoundWithoutTheCurrentOne(t *testing.T) {
	d, _ := startPairingDaemon(t)
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	for name, last := range map[string]string{"the last one is away": "away", "none is chosen": ""} {
		t.Run(name, func(t *testing.T) {
			s, app := startSavedPhone(t, last, HostEntry{ID: "away", Name: "Laptop", URL: "ws://" + addr + "/ws"}, HostEntry{ID: "there", Name: "Studio", URL: d.WSURL()})
			app.WaitUntil(20*time.Second, func() bool { return s.answers("there") })
			if s.ActiveHostID.GetUntracked() != last || s.ConnStatus.GetUntracked() == "connected" {
				t.Fatalf("the phone shows %q, which is %s", s.ActiveHostID.GetUntracked(), s.ConnStatus.GetUntracked())
			}
			app.WaitUntil(20*time.Second, func() bool { return len(s.DialingHosts.GetUntracked()) == 0 })
			if s.answers("away") {
				t.Fatal("the computer that hangs up counts as there")
			}
		})
	}
}

// The computer the app leaves stays in reach while the next one does not answer, and is lost when it goes, not when it came.
func TestTheComputerTheAppLeavesStaysInReach(t *testing.T) {
	d, _ := startPairingDaemon(t)
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	away := HostEntry{ID: "away", Name: "Laptop", URL: "ws://" + addr + "/ws"}
	s, app := startSavedPhone(t, "there", away, HostEntry{ID: "there", Name: "Studio", URL: d.WSURL()})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	go s.ConnectHost(away)
	app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "away" && s.answers("there") })
	if shown := core.Untracked(s.Scope, s.RemoteHosts); len(shown) != 1 || shown[0].ID != "there" {
		t.Fatalf("the other computers are %+v", shown)
	}

	app.FastForward(time.Hour)
	d.Close()
	app.WaitUntil(20*time.Second, func() bool { return s.RemoteSessions.GetUntracked()["there"].Status == RemoteOffline })
	if h := s.RemoteSessions.GetUntracked()["there"]; h.Lost.Sub(h.Fetched) < time.Hour {
		t.Fatalf("listed at %v, lost at %v", h.Fetched, h.Lost)
	}
}

// startTalk creates a workspace with a session on the host cl is connected to.
func startTalk(t *testing.T, cl *client.Client) (wsID, sessionID string) {
	t.Helper()
	ws, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	return ws.Workspace.ID, ag.ID
}

// What a computer listed is never shown as another one's, and is there again when the app returns to it.
func TestSwitchingHostsTakesTheListsAlong(t *testing.T) {
	d, owner := startPairingDaemon(t)
	ws, ag := startTalk(t, owner)
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	away, there := HostEntry{ID: "away", Name: "Laptop", URL: "ws://" + addr + "/ws"}, HostEntry{ID: "there", Name: "Studio", URL: d.WSURL()}
	s, app := startSavedPhone(t, "there", away, there)
	listed := func() bool {
		return slices.ContainsFunc(s.Sessions.GetUntracked(), func(a protocol.SessionSnapshot) bool { return a.ID == ag }) &&
			slices.ContainsFunc(s.Workspaces.GetUntracked(), func(w protocol.Workspace) bool { return w.ID == ws })
	}
	rowHosts := func() (hosts []string) {
		for _, r := range core.Untracked(s.Scope, s.Control.Rows.Get) {
			hosts = append(hosts, r.HostID)
		}
		return hosts
	}
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && listed() })
	app.Post(func() { s.SelectWorkspace(ws) })
	app.WaitUntil(5*time.Second, func() bool {
		return s.SelectedSessionID.GetUntracked() == ag && core.Untracked(s.Scope, s.Shell.PhoneTop).Page == PhoneThread
	})

	var leaked, forgotten atomic.Bool
	app.Post(func() {
		s.Scope.Effect(func() {
			host, sessions, spaces := s.ActiveHostID.Get(), len(s.Sessions.Get()), len(s.Workspaces.Get())
			if host == "away" && (sessions > 0 || spaces > 0 || s.SelectedWorkspaceID.Get() != "" || s.SelectedSessionID.Get() != "") {
				leaked.Store(true)
			}
			if host == "there" && (sessions == 0 || spaces == 0) {
				forgotten.Store(true)
			}
		})
	})
	app.Settle()
	go s.ConnectHost(away)
	app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "away" })
	if top := core.Untracked(s.Scope, s.Shell.PhoneTop); top.Page != "" {
		t.Fatalf("%q of the last computer is still open", top.Page)
	}
	if got := rowHosts(); !slices.Equal(got, []string{"there"}) {
		t.Fatalf("the conversations belong to %q", got)
	}
	if open := s.tsync.openedIDs(); len(open) != 0 {
		t.Fatalf("the next computer is asked for the chats %v", open)
	}
	app.WaitUntil(20*time.Second, func() bool { return s.answers("there") })
	if got := rowHosts(); !slices.Equal(got, []string{"there"}) {
		t.Fatalf("the conversations belong to %q", got)
	}

	go s.ConnectHost(there)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ActiveHostID.GetUntracked() == "there" && s.ConnStatus.GetUntracked() == "connected"
	})
	app.Settle()
	if got := rowHosts(); !slices.Equal(got, []string{""}) {
		t.Fatalf("back on the computer the conversations belong to %q", got)
	}
	if open := s.tsync.openedIDs(); !slices.Equal(open, []string{ag}) {
		t.Fatalf("back on the computer it streams %v", open)
	}
	if leaked.Load() {
		t.Fatal("the next computer showed what the last one listed")
	}
	if forgotten.Load() {
		t.Fatal("what was known of the computer the app returned to was gone")
	}

	app.Post(func() {
		s.RemoveHost("away")
		s.RemoveHost("there")
	})
	app.WaitUntil(5*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "" })
	if listed() || len(rowHosts()) != 0 {
		t.Fatal("a removed computer still lists its conversations")
	}
}

// A workspace can be opened from what is known of a computer before that one answers. What could not be read then is read once it does, and the files that were open the last time stay.
func TestAWorkspaceOpenedBeforeItsHostAnswersIsReadLater(t *testing.T) {
	for name, open := range map[string]func(s *AppState, host HostEntry, link SessionDeepLink, wsID string){
		"from a link": func(s *AppState, _ HostEntry, link SessionDeepLink, _ string) {
			s.WatchPendingSessionLinks(s.Scope)
			s.OpenSessionDeepLink(link)
		},
		// As a new window for the workspace does.
		"as soon as it is listed": func(s *AppState, host HostEntry, _ SessionDeepLink, wsID string) {
			s.Scope.Effect(func() {
				_ = s.Workspaces.Get()
				if s.SelectedWorkspaceID.GetUntracked() == "" && s.workspaceByID(wsID) != nil {
					s.Scope.Untrack(func() { s.SelectWorkspace(wsID) })
				}
			})
			go s.ConnectHost(host)
		},
	} {
		t.Run(name, func(t *testing.T) {
			da, _ := startPairingDaemon(t)
			db, owner := startPairingDaemon(t)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o600); err != nil {
				t.Fatal(err)
			}
			created, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: dir})
			if err != nil {
				t.Fatal(err)
			}
			ws := created.Workspace.ID
			if _, err := owner.SetWorkspaceEnv(t.Context(), protocol.WorkspaceEnvRequest{WorkspaceID: ws, Env: map[string]string{"PORT": "3000"}}); err != nil {
				t.Fatal(err)
			}
			ag, err := owner.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: ws, Config: protocol.SessionConfig{Provider: "demo"}})
			if err != nil {
				t.Fatal(err)
			}
			b := HostEntry{ID: "b", Name: "Studio", URL: db.WSURL()}
			s, app := startSavedPhone(t, "a", HostEntry{ID: "a", Name: "Laptop", URL: da.WSURL()}, b)
			app.WaitUntil(20*time.Second, func() bool {
				return s.ConnStatus.GetUntracked() == "connected" && len(s.RemoteSessions.GetUntracked()["b"].Sessions) == 1
			})
			files := func() []string { return s.Shell.WorkspaceLayouts.GetUntracked()["b:"+ws].OpenFiles }
			var forgotten atomic.Bool
			app.Post(func() {
				_ = s.Shell.WorkspaceLayouts.Set(map[string]WorkspaceLayout{"b:" + ws: {OpenFiles: []string{"notes.txt"}}})
				s.Scope.Effect(func() {
					if !slices.Equal(s.Shell.WorkspaceLayouts.Get()["b:"+ws].OpenFiles, []string{"notes.txt"}) {
						forgotten.Store(true)
					}
				})
				open(s, b, SessionDeepLink{ServerID: owner.ServerInfo().ServerID, SessionID: ag.ID}, ws)
			})
			app.WaitUntil(20*time.Second, func() bool {
				return s.SelectedSessionID.GetUntracked() == ag.ID && s.WorkspaceEnv.GetUntracked()["PORT"] == "3000" && len(s.OpenFiles.GetUntracked()) == 1
			})
			app.Settle()
			if got := files(); forgotten.Load() || !slices.Equal(got, []string{"notes.txt"}) {
				t.Fatalf("the workspace opens %q the next time, forgotten on the way: %v", got, forgotten.Load())
			}
		})
	}
}

// Opening another computer's conversation from within one closes the first and opens the second, whatever the first lay over.
func TestOpeningAnotherHostsConversationFromAConversation(t *testing.T) {
	t.Run("over a tab", func(t *testing.T) { openAnotherHostsConversation(t, false) })
	t.Run("over a bot's page", func(t *testing.T) { openAnotherHostsConversation(t, true) })
}

func openAnotherHostsConversation(t *testing.T, overBot bool) {
	t.Helper()
	da, ownerA := startPairingDaemon(t)
	db, ownerB := startPairingDaemon(t)
	first, _ := startTalk(t, ownerA)
	second, _ := startTalk(t, ownerB)
	s, app := startSavedPhone(t, "a", HostEntry{ID: "a", Name: "Laptop", URL: da.WSURL()}, HostEntry{ID: "b", Name: "Studio", URL: db.WSURL()})
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && s.workspaceByID(first) != nil && len(s.RemoteSessions.GetUntracked()["b"].Workspaces) == 1
	})
	if overBot {
		app.Post(func() {
			s.Bots.SelectedBotID.Set("bot")
			s.ActiveNav.Set(NavBotHub)
		})
		app.Settle()
	}
	app.Post(func() { s.SelectWorkspace(first) })
	app.Settle()
	if routes := core.Untracked(s.Scope, s.Shell.PhoneRoutes); overBot && (len(routes) != 2 || routes[0].Page != PhoneBot) {
		t.Fatalf("the conversation lies over %+v", routes)
	}
	app.Post(func() { s.OpenRemoteAttention("b", second) })
	app.WaitUntil(20*time.Second, func() bool {
		return s.SelectedWorkspaceID.GetUntracked() == second && core.Untracked(s.Scope, s.Shell.PhoneTop).Page == PhoneThread
	})
	if host := s.ActiveHostID.GetUntracked(); host != "b" {
		t.Fatalf("it opened on %q", host)
	}
}

// A message written while its computer was away goes out once that computer is back, also when the app shows another one.
func TestWaitingMessageGoesOutInTheBackground(t *testing.T) {
	other, _ := startPairingDaemon(t)
	home := t.TempDir()
	start := func(addr string) (*server.Daemon, *client.Client) {
		t.Helper()
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: addr})
		// Another process can hold the port of the first start for a moment.
		for deadline := time.Now().Add(20 * time.Second); err != nil && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
			d, err = server.Start(server.Options{HomeDir: home, ListenAddr: addr})
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
		if err := cl.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cl.Close() })
		return d, cl
	}
	d, owner := start("127.0.0.1:0")
	_, ag := startTalk(t, owner)
	b := HostEntry{ID: "b", Name: "Laptop", URL: other.WSURL()}
	s, app := startSavedPhone(t, "a", HostEntry{ID: "a", Name: "Studio", URL: d.WSURL()}, b)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && s.sessionUntracked(ag) != nil
	})
	owner.Close()
	d.Close()
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() != "connected" })

	const text = "Look at the size of the build"
	app.Post(func() { s.Outbox.Enqueue("a", OutboxEntry{ID: newClientMessageID(), SessionID: ag, Text: text}) })
	app.Settle()
	go s.ConnectHost(b)
	app.WaitUntil(20*time.Second, func() bool {
		return s.ActiveHostID.GetUntracked() == "b" && s.ConnStatus.GetUntracked() == "connected"
	})
	if n := len(s.Outbox.hostEntries("a")); n != 1 {
		t.Fatalf("%d messages wait for the computer that is away", n)
	}

	_, owner = start(strings.TrimSuffix(strings.TrimPrefix(d.WSURL(), "ws://"), "/ws"))
	app.WaitUntil(40*time.Second, func() bool { return len(s.Outbox.hostEntries("a")) == 0 })
	if host := s.ActiveHostID.GetUntracked(); host != "b" {
		t.Fatalf("the app went to %q", host)
	}
	app.WaitUntil(10*time.Second, func() bool {
		tail, err := owner.FetchTimeline(t.Context(), protocol.FetchTimelineRequest{SessionID: ag, Direction: protocol.TimelineDirectionTail, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(tail.Rows, func(r protocol.TimelineRow) bool {
			return r.Item.Type == protocol.TimelineUserMessage && r.Item.Text == text
		})
	})
}

// A second window opens on the computer the first one shows, with its own name and credentials, and not as this computer.
func TestWindowOpensOnTheHostItIsGiven(t *testing.T) {
	d, _ := startPairingDaemon(t)
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	studio := HostEntry{ID: "studio", Name: "Studio", URL: d.WSURL()}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://" + addr + "/ws", SkipFirstRun: true, Host: &studio})
		return core.View{}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Secrets(map[string]string{}))
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	if got := s.ActiveHostID.GetUntracked(); got != "studio" {
		t.Errorf("the window shows %q", got)
	}
}
