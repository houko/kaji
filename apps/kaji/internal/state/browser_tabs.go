package state

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/browserauto"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BrowserTab is one workspace browser tab, opened by the user or by a session's browser_new_tab.
type BrowserTab struct {
	ID          string
	WorkspaceID string
	// Seq numbers tabs in opening order; test IDs use it.
	Seq int
	// SourceURL is what the tab's web view was asked to load; URL is where it is now. They differ for a server of another computer, which the web view reaches through a forward.
	SourceURL string
	URL       string
	Title     string
	Loading   bool
	// Failed is why the tab shows no page: the system's reason for a load that failed, "" otherwise.
	Failed       string
	CanGoBack    bool
	CanGoForward bool
	// ViewportW and ViewportH pin the web view's size after browser_resize; zero fills the pane.
	ViewportW int
	ViewportH int
	BySession bool
	// Profile is the browser profile whose sign-ins the page has, "" for the default one.
	Profile string
	// HostID is the computer whose servers the tab has shown through a forward. Away says that the app is connected to another one, so the tab has no web view.
	HostID string
	Away   bool
}

// Label is the tab's strip label: its title, else its host.
func (t BrowserTab) Label() string {
	if strings.TrimSpace(t.Title) != "" {
		return t.Title
	}
	return BrowserURLLabel(t.URL)
}

// BrowserURLLabel shortens a URL for a tab strip.
func BrowserURLLabel(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err == nil && u.Host != "" {
		return u.Host
	}
	if rawURL == "" || rawURL == "about:blank" {
		return "New Tab"
	}
	if r := []rune(rawURL); len(r) > 22 {
		return string(r[:22]) + "…"
	}
	return rawURL
}

// BrowserState holds the app's browser tabs and runs browser_* session commands on them as this client's browser host.
type BrowserState struct {
	app *AppState

	Tabs *core.Signal[[]BrowserTab]
	// Active maps a workspace ID to its shown tab.
	Active *core.Signal[map[string]string]
	// Downloads are what pages gave to keep since the app started, the newest first.
	Downloads *core.Signal[[]BrowserDownload]
	profiles  *core.Persisted[[]BrowserProfile]
	// recent are the pages the user was at, the last one first.
	recent *core.Persisted[[]RecentPage]
	// closed are the pages of the tabs the user closed, the last one at the end, for ReopenTab.
	closed *core.Signal[[]closedTab]
	// Console maps a tab ID to what its page says about its console.
	Console *core.Signal[map[string]BrowserConsole]
	// HostLabel is the name sessions see for this window in browser_list_hosts.
	HostLabel  string
	instanceID string

	// awake are the tabs whose page runs.
	awake *core.Signal[map[string]bool]
	// uses maps a session ID to the tab it works in during its turn.
	uses *core.Signal[map[string]browserUse]

	// Touched only on the UI goroutine.
	seq     int
	keepers int // views that keep the pages running (KeepPages)
	refs    map[string]*core.Ref
	waiters map[string][]chan error
	// ended names the tabs whose page's process ended since their last page loaded.
	ended map[string]bool
	// forwards maps a tab ID to what its web view reaches another computer's servers through.
	forwards map[string][]shownForward
	host     string // the computer of the last hostChanged
	rest     pageRest
	// editAddress puts the keyboard into the address over the pages; nil while none shows.
	editAddress *func()
	// given counts the files each tab's pages gave since the user was last asked.
	given map[string]int

	refStore browserauto.RefStore
	tabLocks sync.Map // tab ID -> *sync.Mutex
}

// closedTab is a tab the user closed and the place it had among all tabs.
type closedTab struct {
	tab BrowserTab
	at  int
}

// closedTabsMax is how many closed tabs can be opened again.
const closedTabsMax = 25

func newBrowserState(s *AppState) *BrowserState {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "Kaji"
	}
	host = strings.TrimSuffix(host, ".local")
	instance := uuid.NewString()
	b := &BrowserState{
		app:        s,
		Tabs:       core.NewSignalFunc(s.Scope, []BrowserTab{}, nil),
		closed:     core.NewSignalFunc(s.Scope, []closedTab(nil), nil),
		Active:     core.NewSignalFunc(s.Scope, map[string]string{}, nil),
		profiles:   core.NewPersisted(s.Scope, "kaji.browserProfiles", []BrowserProfile{}, core.PersistOptions{}),
		recent:     newRecentPages(s.Scope),
		Downloads:  core.NewSignalFunc(s.Scope, []BrowserDownload{}, nil),
		Console:    core.NewSignalFunc(s.Scope, map[string]BrowserConsole{}, nil),
		awake:      core.NewSignalFunc(s.Scope, map[string]bool{}, nil),
		rest:       newPageRest(),
		uses:       core.NewSignalFunc(s.Scope, map[string]browserUse{}, nil),
		HostLabel:  fmt.Sprintf("%s · Kaji (%s)", host, instance[:4]),
		instanceID: instance,
		refs:       map[string]*core.Ref{},
		waiters:    map[string][]chan error{},
		ended:      map[string]bool{},
		forwards:   map[string][]shownForward{},
		given:      map[string]int{},
	}
	if !b.KeepsDownloads() {
		// Nothing leads to the files of the last run any more.
		_ = os.RemoveAll(b.ownDownloads())
	}
	b.eraseLeftProfiles()
	return b
}

// browserTabCommands run without a web view; the rest need the browser pane mounted.
var browserTabCommands = []string{protocol.BrowserCmdListTabs, protocol.BrowserCmdNewTab, protocol.BrowserCmdCloseTab, protocol.BrowserCmdResize}

// registerBrowserHost advertises this window to the daemon's browser tool broker. It may be called from a connection goroutine, so the web view capability is read on the scope's goroutine.
func (b *BrowserState) registerBrowserHost(cl *client.Client) {
	b.app.Scope.Post(func() {
		commands := browserTabCommands
		if core.Untracked(b.app.Scope, b.app.Scope.Env().HasWebView) {
			commands = protocol.BrowserAutomationCommandNames
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = cl.RegisterBrowserHost(ctx, protocol.BrowserHostRegistration{
				HostKind:          "Kaji Desktop",
				Label:             b.HostLabel,
				InstanceID:        b.instanceID,
				SupportedCommands: commands,
			})
		}()
	})
}

// WorkspaceTabs returns a workspace's tabs (tracked).
func (b *BrowserState) WorkspaceTabs(workspaceID string) []BrowserTab {
	var out []BrowserTab
	for _, t := range b.Tabs.Get() {
		if t.WorkspaceID == workspaceID {
			out = append(out, t)
		}
	}
	return out
}

// ActiveTabID returns the workspace's shown tab (tracked).
func (b *BrowserState) ActiveTabID(workspaceID string) string {
	return b.Active.Get()[workspaceID]
}

// Tab returns a tab by ID (untracked).
func (b *BrowserState) Tab(id string) (BrowserTab, bool) {
	for _, t := range b.Tabs.GetUntracked() {
		if t.ID == id {
			return t, true
		}
	}
	return BrowserTab{}, false
}

// OpenTab adds a tab of the default profile to a workspace and returns it; activate also shows it.
func (b *BrowserState) OpenTab(workspaceID, rawURL string, activate, bySession bool) BrowserTab {
	return b.OpenTabIn("", workspaceID, rawURL, activate, bySession)
}

// OpenTabIn is OpenTab for a profile.
func (b *BrowserState) OpenTabIn(profile, workspaceID, rawURL string, activate, bySession bool) BrowserTab {
	b.seq++
	t := BrowserTab{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		Seq:         b.seq,
		URL:         rawURL,
		BySession:   bySession,
		Profile:     profile,
	}
	t.SourceURL, t.HostID = b.source(t.ID, rawURL)
	t.Loading = t.SourceURL != ""
	if t.URL == "" {
		t.URL = "about:blank"
	}
	b.Tabs.Update(func(list []BrowserTab) []BrowserTab { return append(append([]BrowserTab(nil), list...), t) })
	if activate || b.Active.GetUntracked()[workspaceID] == "" {
		b.Activate(workspaceID, t.ID)
	}
	return t
}

// Activate shows a tab in its workspace.
func (b *BrowserState) Activate(workspaceID, tabID string) {
	b.Active.Update(func(m map[string]string) map[string]string {
		next := make(map[string]string, len(m)+1)
		for k, v := range m {
			next[k] = v
		}
		next[workspaceID] = tabID
		return next
	})
}

// CloseTab closes a tab for the user, who can open it again (ReopenTab).
func (b *BrowserState) CloseTab(id string) {
	list := b.Tabs.GetUntracked()
	if at := slices.IndexFunc(list, func(t BrowserTab) bool { return t.ID == id }); at >= 0 && list[at].URL != "about:blank" {
		closed := append(slices.Clone(b.closed.GetUntracked()), closedTab{tab: list[at], at: at})
		b.closed.Set(closed[max(0, len(closed)-closedTabsMax):])
	}
	b.removeTab(id)
}

// CanReopenTab reports whether the user closed a tab of the selected workspace that can open again (tracked).
func (b *BrowserState) CanReopenTab() bool {
	return lastClosedTab(b.app.SelectedWorkspaceID.Get(), b.closed.Get()) >= 0
}

func lastClosedTab(workspaceID string, closed []closedTab) int {
	for i := len(closed) - 1; i >= 0; i-- {
		if closed[i].tab.WorkspaceID == workspaceID {
			return i
		}
	}
	return -1
}

// ReopenTab opens the tab of the selected workspace that the user closed last at the page it showed, in the place it had, and shows it. It reports whether there was one.
func (b *BrowserState) ReopenTab() bool {
	ws, closed := b.app.SelectedWorkspaceID.GetUntracked(), b.closed.GetUntracked()
	i := lastClosedTab(ws, closed)
	if i < 0 {
		return false
	}
	c := closed[i]
	b.closed.Set(slices.Delete(slices.Clone(closed), i, i+1))
	t := BrowserTab{ID: uuid.NewString(), WorkspaceID: ws, Seq: c.tab.Seq, SourceURL: c.tab.URL, URL: c.tab.URL, Title: c.tab.Title, BySession: c.tab.BySession, Profile: c.tab.Profile, Loading: true, ViewportW: c.tab.ViewportW, ViewportH: c.tab.ViewportH}
	b.Tabs.Update(func(list []BrowserTab) []BrowserTab {
		return slices.Insert(slices.Clone(list), min(c.at, len(list)), t)
	})
	b.Activate(ws, t.ID)
	return true
}

// OnEditAddress says how the address over the pages is reached until the returned function runs.
func (b *BrowserState) OnEditAddress(edit func()) func() {
	b.editAddress = &edit
	return func() {
		if b.editAddress == &edit {
			b.editAddress = nil
		}
	}
}

// EditAddress puts the keyboard into the address over the pages, to type another one over it. It reports whether one shows.
func (b *BrowserState) EditAddress() bool {
	if b.editAddress == nil {
		return false
	}
	(*b.editAddress)()
	return true
}

// ReloadShown loads the page the selected workspace shows again. It reports whether there is one.
func (b *BrowserState) ReloadShown() bool {
	id := b.Active.GetUntracked()[b.app.SelectedWorkspaceID.GetUntracked()]
	if b.refs[id] == nil {
		return false
	}
	b.Reload(id)
	return true
}

// removeTab removes a tab; the workspace then shows its last remaining tab.
func (b *BrowserState) removeTab(id string) {
	delete(b.ended, id)
	b.wakeWaiters(id, errors.New("the tab was closed"))
	tab, ok := b.Tab(id)
	if !ok {
		return
	}
	b.Tabs.Update(func(list []BrowserTab) []BrowserTab {
		out := make([]BrowserTab, 0, len(list))
		for _, t := range list {
			if t.ID != id {
				out = append(out, t)
			}
		}
		return out
	})
	b.dropForwards(id)
	b.dropConsole(id)
	b.refStore.Clear(id)
	b.tabLocks.Delete(id)
	delete(b.given, id)
	if b.Active.GetUntracked()[tab.WorkspaceID] == id {
		next := ""
		for _, t := range b.Tabs.GetUntracked() {
			if t.WorkspaceID == tab.WorkspaceID {
				next = t.ID
			}
		}
		b.Activate(tab.WorkspaceID, next)
	}
}

func (b *BrowserState) updateTab(id string, fn func(*BrowserTab)) {
	b.Tabs.Update(func(list []BrowserTab) []BrowserTab {
		out := append([]BrowserTab(nil), list...)
		for i := range out {
			if out[i].ID == id {
				fn(&out[i])
			}
		}
		return out
	})
}

// Navigate loads rawURL in a tab.
func (b *BrowserState) Navigate(id, rawURL string) {
	tab, ok := b.Tab(id)
	if !ok || rawURL == "" {
		return
	}
	b.refStore.Clear(id)
	ref := b.refs[id]
	b.load(id, rawURL)
	// The web view reloads by itself when SourceURL changes; the same source needs an explicit load.
	if now, _ := b.Tab(id); tab.SourceURL == now.SourceURL && now.SourceURL != "" && ref != nil {
		ref.Load(core.WebSrc(now.SourceURL))
	}
}

// SetViewport pins a tab's web view size; zero restores filling the pane.
func (b *BrowserState) SetViewport(id string, w, h int) {
	b.updateTab(id, func(t *BrowserTab) { t.ViewportW, t.ViewportH = w, h })
}

// AttachWebView registers a tab's mounted web view; the returned function detaches it.
func (b *BrowserState) AttachWebView(id string, ref *core.Ref) func() {
	b.refs[id] = ref
	b.pageStarts(id)
	return func() {
		if b.refs[id] == ref {
			delete(b.refs, id)
			b.pageEnded(id)
		}
	}
}

// isShown reports whether the tab is the one visible in the selected workspace's Browser pane (untracked).
func (b *BrowserState) isShown(id string) bool {
	tab, ok := b.Tab(id)
	if !ok || tab.WorkspaceID != b.app.SelectedWorkspaceID.GetUntracked() || b.Active.GetUntracked()[tab.WorkspaceID] != id {
		return false
	}
	pane := b.app.ActivePane.GetUntracked() == PaneBrowser || b.app.SplitPane.GetUntracked() == PaneBrowser
	return pane && b.app.ActiveNav.GetUntracked() == NavWorkspace
}

// WebViewRef returns a tab's mounted web view, if any.
func (b *BrowserState) WebViewRef(id string) *core.Ref { return b.refs[id] }

// NoteNavigation records a tab's navigation state from its web view.
func (b *BrowserState) NoteNavigation(id string, nav core.WebNavigation) {
	nav.URL = b.PageURL(id, nav.URL)
	b.updateTab(id, func(t *BrowserTab) {
		if nav.Loading {
			t.Failed = ""
		} else if t.Failed != "" {
			// The web view is still at the page before the one that failed, whose address stays for another try.
			nav.URL, nav.Title = "", ""
		}
		if nav.URL != "" {
			if nav.URL != t.URL {
				b.refStore.Clear(id)
			}
			t.URL = nav.URL
		}
		if nav.Title != "" {
			t.Title = nav.Title
		}
		t.Loading = nav.Loading
		t.CanGoBack = nav.CanGoBack
		t.CanGoForward = nav.CanGoForward
	})
	if !nav.Loading {
		b.notePage(id, nav.Title)
	}
}

// NoteLoad records that a tab finished loading and wakes commands waiting for it.
func (b *BrowserState) NoteLoad(id string, nav core.WebNavigation) {
	b.updateTab(id, func(t *BrowserTab) { t.Failed = "" })
	b.NoteNavigation(id, nav)
	b.updateTab(id, func(t *BrowserTab) { t.Loading = false })
	b.notePage(id, nav.Title)
	delete(b.ended, id)
	b.wakeWaiters(id, nil)
}

// NoteFailure records that a tab's page could not be loaded and wakes commands waiting for it.
func (b *BrowserState) NoteFailure(id string, err error) {
	if errors.Is(err, core.ErrWebProcessGone) && !b.ended[id] {
		// The web view loads the page again by itself, once.
		b.ended[id] = true
		return
	}
	why := strings.TrimSpace(err.Error())
	if why == "" {
		why = "unknown error"
	}
	var page string
	if e := (*core.WebError)(nil); errors.As(err, &e) {
		page = b.PageURL(id, e.URL)
	}
	b.refStore.Clear(id)
	b.updateTab(id, func(t *BrowserTab) {
		t.Failed, t.Loading, t.Title = why, false, ""
		if page != "" {
			t.URL = page
		}
	})
	b.wakeWaiters(id, errors.New(why))
}

// Reload loads a tab's page again, or once more the one that failed.
func (b *BrowserState) Reload(id string) {
	t, ok := b.Tab(id)
	if !ok {
		return
	}
	if t.Failed != "" {
		b.Navigate(id, t.URL)
	} else if ref := b.refs[id]; ref != nil {
		b.refStore.Clear(id)
		ref.Reload()
	}
}

// wakeWaiters tells the commands waiting for a tab how its load ended, nil when the page is there.
func (b *BrowserState) wakeWaiters(id string, err error) {
	for _, ch := range b.waiters[id] {
		select {
		case ch <- err:
		default:
		}
	}
	delete(b.waiters, id)
}

func (b *BrowserState) addLoadWaiter(id string) chan error {
	ch := make(chan error, 1)
	b.waiters[id] = append(b.waiters[id], ch)
	return ch
}

// --- Browser automation host ---

const browserCommandTimeout = 12 * time.Second

var errBrowserNotMounted = errors.New("the tab's web view is not mounted")

func (b *BrowserState) reply(resp protocol.BrowserAutomationResponse) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = cl.SendBrowserAutomationResponse(ctx, resp)
	}()
}

func tabInfo(t BrowserTab, active bool) protocol.BrowserTabInfo {
	return protocol.BrowserTabInfo{
		BrowserID:    t.ID,
		WorkspaceID:  t.WorkspaceID,
		URL:          t.URL,
		Title:        t.Title,
		IsActive:     active,
		IsLoading:    t.Loading,
		CanGoBack:    t.CanGoBack,
		CanGoForward: t.CanGoForward,
	}
}

// handleAutomation runs on the UI goroutine. Tab bookkeeping answers at once; page commands run on a goroutine, one at a time per tab.
func (b *BrowserState) handleAutomation(req protocol.BrowserAutomationRequest) {
	cmd := req.Command
	fail := func(code, msg string, retryable bool) {
		b.reply(protocol.BrowserFailure(req.RequestID, code, msg, retryable))
	}
	switch cmd.Command {
	case protocol.BrowserCmdListTabs:
		active := b.Active.GetUntracked()
		tabs := []protocol.BrowserTabInfo{}
		for _, t := range b.Tabs.GetUntracked() {
			if req.WorkspaceID == "" || t.WorkspaceID == req.WorkspaceID {
				tabs = append(tabs, tabInfo(t, active[t.WorkspaceID] == t.ID))
			}
		}
		b.reply(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, Tabs: tabs}))
		return
	case protocol.BrowserCmdNewTab:
		ws := req.WorkspaceID
		if ws == "" {
			ws = b.app.SelectedWorkspaceID.GetUntracked()
		}
		if ws == "" {
			fail(protocol.BrowserErrDenied, "This browser tool needs a workspace. Open a workspace in Kaji, or start the session from one, before calling browser_new_tab.", false)
			return
		}
		t := b.OpenTab(ws, cmd.URL, false, true)
		b.noteUse(req.SessionID, t.ID)
		b.reply(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, BrowserID: t.ID, WorkspaceID: ws, URL: t.URL}))
		return
	}

	tab, ok := b.Tab(cmd.BrowserID)
	if !ok || (req.WorkspaceID != "" && tab.WorkspaceID != req.WorkspaceID) {
		fail(protocol.BrowserErrTabNotFound, "No browser tab found for ID: "+cmd.BrowserID, false)
		return
	}
	if cmd.Command != protocol.BrowserCmdCloseTab {
		b.noteUse(req.SessionID, tab.ID)
	}
	switch cmd.Command {
	case protocol.BrowserCmdCloseTab:
		b.removeTab(tab.ID)
		b.reply(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, BrowserID: tab.ID}))
		return
	case protocol.BrowserCmdResize:
		b.SetViewport(tab.ID, cmd.Width, cmd.Height)
		b.reply(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, BrowserID: tab.ID, Width: cmd.Width, Height: cmd.Height}))
		return
	}
	// A page that starts only now has to be there before the command looks at it.
	var loaded chan error
	if b.refs[tab.ID] == nil {
		if tab.SourceURL != "" && cmd.Command != protocol.BrowserCmdNavigate {
			loaded = b.addLoadWaiter(tab.ID)
		}
		if !b.runsUnseen() {
			b.revealBrowserPane(tab)
		}
	}
	b.wake(tab.ID)
	go b.runPageCommand(req, loaded)
}

// revealBrowserPane shows the Browser pane so the tab's web view mounts: a web view only runs while it is in the view tree.
func (b *BrowserState) revealBrowserPane(tab BrowserTab) {
	s := b.app
	if s.SelectedWorkspaceID.GetUntracked() == "" {
		s.SelectedWorkspaceID.Set(tab.WorkspaceID)
	}
	if s.ActiveNav.GetUntracked() != NavWorkspace {
		s.ActiveNav.Set(NavWorkspace)
	}
	if s.ActivePane.GetUntracked() != PaneBrowser && s.SplitPane.GetUntracked() != PaneBrowser {
		s.ActivePane.Set(PaneBrowser)
	}
}

// onUI runs fn on the UI goroutine and waits for its result.
func onUI[T any](b *BrowserState, timeout time.Duration, fn func() T) (T, bool) {
	ch := make(chan T, 1)
	b.app.Scope.Post(func() { ch <- fn() })
	select {
	case v := <-ch:
		return v, true
	case <-time.After(timeout):
		var zero T
		return zero, false
	}
}

func (b *BrowserState) waitMounted(id string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok, _ := onUI(b, time.Second, func() bool { return b.refs[id] != nil }); ok {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

type evalAnswer struct {
	out string
	err error
}

// eval runs script in a tab's page and returns its JSON result.
func (b *BrowserState) eval(id, script string, timeout time.Duration) (string, error) {
	ch := make(chan evalAnswer, 1)
	b.app.Scope.Post(func() {
		ref := b.refs[id]
		if ref == nil {
			ch <- evalAnswer{err: errBrowserNotMounted}
			return
		}
		ref.Evaluate(script, func(out string, err error) {
			select {
			case ch <- evalAnswer{out: out, err: err}:
			default:
			}
		})
	})
	select {
	case a := <-ch:
		return a.out, a.err
	case <-time.After(timeout):
		return "", fmt.Errorf("the page did not answer within %s", timeout)
	}
}

func (b *BrowserState) evalInto(id, script string, timeout time.Duration, out any) error {
	raw, err := b.eval(id, script, timeout)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}

func (b *BrowserState) capture(id string) ([]byte, error) {
	type answer struct {
		png []byte
		err error
	}
	ch := make(chan answer, 1)
	b.app.Scope.Post(func() {
		ref := b.refs[id]
		if ref == nil {
			ch <- answer{err: errBrowserNotMounted}
			return
		}
		b.app.Scope.Capture(ref, func(png []byte, err error) {
			select {
			case ch <- answer{png, err}:
			default:
			}
		})
	})
	select {
	case a := <-ch:
		return a.png, a.err
	case <-time.After(5 * time.Second):
		return nil, errors.New("the web view returned no frame")
	}
}

// snapshot has the tab's web view render its page, the whole document with fullPage, else its viewport (Ref.Snapshot). A target that cannot render a page answers an error with core.CodeUnavailable.
func (b *BrowserState) snapshot(id string, fullPage bool) ([]byte, error) {
	type answer struct {
		png []byte
		err error
	}
	ch := make(chan answer, 1)
	b.app.Scope.Post(func() {
		ref := b.refs[id]
		if ref == nil {
			ch <- answer{err: errBrowserNotMounted}
			return
		}
		ref.Snapshot(core.WebSnapshot{FullPage: fullPage}, func(png []byte, err error) {
			select {
			case ch <- answer{png, err}:
			default:
			}
		})
	})
	select {
	case a := <-ch:
		return a.png, a.err
	case <-time.After(10 * time.Second):
		return nil, errors.New("the web view rendered no page")
	}
}

func (b *BrowserState) lockTab(id string) func() {
	m, _ := b.tabLocks.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func notLoaded(requestID, url, why string) protocol.BrowserAutomationResponse {
	return protocol.BrowserFailure(requestID, protocol.BrowserErrLoadFailed, "The page "+url+" could not be loaded: "+why, true)
}

// runPageCommand runs a command that needs the tab's page, answering the request with its dialogs.
func (b *BrowserState) runPageCommand(req protocol.BrowserAutomationRequest, loaded chan error) {
	cmd := req.Command
	id := cmd.BrowserID
	defer b.lockTab(id)()
	if !b.waitMounted(id, 5*time.Second) {
		b.reply(protocol.BrowserFailure(req.RequestID, protocol.BrowserErrUnsupported, "The tab's web view is not running: open a workspace's Browser pane in Kaji and try again.", true))
		return
	}
	if loaded != nil {
		select {
		case err := <-loaded:
			if err != nil {
				t, _ := onUI(b, time.Second, func() BrowserTab { t, _ := b.Tab(id); return t })
				b.reply(notLoaded(req.RequestID, t.URL, err.Error()))
				return
			}
		case <-time.After(10 * time.Second):
		}
	}
	began := false
	if cmd.Command != protocol.BrowserCmdScreenshot {
		_, err := b.eval(id, browserauto.BeginCommandScript, 3*time.Second)
		began = err == nil
	}
	resp := b.execPage(req)
	resp.RequestID = req.RequestID
	if began {
		if raw, err := b.eval(id, browserauto.EndCommandScript, 2*time.Second); err == nil {
			resp.Dialogs = browserauto.ParseDialogs(raw)
		}
	}
	b.reply(resp)
}

func ptr(f float64) *float64 { return &f }

func (b *BrowserState) execPage(req protocol.BrowserAutomationRequest) protocol.BrowserAutomationResponse {
	cmd := req.Command
	id := cmd.BrowserID
	rid := req.RequestID
	ok := func(r protocol.BrowserAutomationResult) protocol.BrowserAutomationResponse {
		r.Command = cmd.Command
		r.BrowserID = id
		return protocol.BrowserSuccess(rid, r)
	}
	fail := func(code, msg string, retryable bool) protocol.BrowserAutomationResponse {
		return protocol.BrowserFailure(rid, code, msg, retryable)
	}
	pageErr := func(err error) protocol.BrowserAutomationResponse {
		if errors.Is(err, errBrowserNotMounted) {
			return fail(protocol.BrowserErrTabClosed, "Browser tab "+id+" has been closed", false)
		}
		return fail(protocol.BrowserErrUnknown, err.Error(), false)
	}
	resolve := func(ref string) (string, *protocol.BrowserAutomationResponse) {
		expr, found := b.refStore.ResolveExpression(id, ref)
		if !found {
			f := fail(protocol.BrowserErrStaleRef, browserauto.StaleRefMessage(ref), false)
			return "", &f
		}
		return expr, nil
	}
	actionable := func(expr, ref string, editable bool) (browserauto.Actionability, *protocol.BrowserAutomationResponse) {
		var a browserauto.Actionability
		if err := b.evalInto(id, browserauto.ActionabilityScript(expr, editable, 5000), 8*time.Second, &a); err != nil {
			f := pageErr(err)
			return a, &f
		}
		if !a.OK {
			var f protocol.BrowserAutomationResponse
			if a.Reason == "stale_ref" {
				f = fail(protocol.BrowserErrStaleRef, browserauto.StaleRefMessage(ref), false)
			} else {
				f = fail(protocol.BrowserErrTimeout, fmt.Sprintf("Browser element %s never became actionable: %s.", ref, a.Detail), true)
			}
			return a, &f
		}
		return a, nil
	}
	runRef := func(script, ref string) *protocol.BrowserAutomationResponse {
		var r browserauto.RefResult
		if err := b.evalInto(id, script, 8*time.Second, &r); err != nil {
			f := pageErr(err)
			return &f
		}
		if r.OK {
			return nil
		}
		var f protocol.BrowserAutomationResponse
		if r.Reason == "stale_ref" {
			f = fail(protocol.BrowserErrStaleRef, browserauto.StaleRefMessage(ref), false)
		} else {
			f = fail(protocol.BrowserErrUnsupported, "Browser element "+ref+": "+r.Detail+".", false)
		}
		return &f
	}
	// Trusted input goes to the window's visible web view only, and only input the platform gives (Env.CanSendWebInput); a background tab, or input the platform does not give, gets script events instead.
	canSendInput := func(ins ...core.WebInput) bool {
		v, _ := onUI(b, time.Second, func() bool {
			env := b.app.Scope.Env()
			return b.isShown(id) && core.Untracked(b.app.Scope, func() bool {
				return !slices.ContainsFunc(ins, func(in core.WebInput) bool { return !env.CanSendWebInput(in) })
			})
		})
		return v
	}
	sendInput := func(ins ...core.WebInput) error {
		done, posted := onUI(b, time.Second, func() bool {
			ref := b.refs[id]
			if ref == nil {
				return false
			}
			for _, in := range ins {
				ref.SendInput(in)
			}
			return true
		})
		if !posted || !done {
			return errBrowserNotMounted
		}
		// Give the platform a moment to deliver the input before the next step reads the page.
		time.Sleep(60 * time.Millisecond)
		return nil
	}
	// waitLoad answers why the page could not be loaded, nil when it is there or still loads after timeout.
	waitLoad := func(trigger func(), timeout time.Duration) error {
		ch, _ := onUI(b, time.Second, func() chan error {
			ch := b.addLoadWaiter(id)
			trigger()
			return ch
		})
		if ch == nil {
			return nil
		}
		select {
		case err := <-ch:
			return err
		case <-time.After(timeout):
			return nil
		}
	}
	currentTab := func() BrowserTab {
		t, _ := onUI(b, time.Second, func() BrowserTab { t, _ := b.Tab(id); return t })
		return t
	}
	pageURL := func(raw string) string {
		if u, answered := onUI(b, time.Second, func() string { return b.PageURL(id, raw) }); answered {
			return u
		}
		return raw
	}

	switch cmd.Command {
	case protocol.BrowserCmdSnapshot:
		if t := currentTab(); t.Failed != "" {
			return notLoaded(rid, t.URL, t.Failed)
		}
		raw, err := b.eval(id, browserauto.SnapshotScript, 10*time.Second)
		if err != nil {
			return pageErr(err)
		}
		snap, err := browserauto.ParseSnapshot(raw)
		if err != nil {
			return fail(protocol.BrowserErrUnknown, err.Error(), true)
		}
		b.refStore.Set(id, snap.Refs)
		t := currentTab()
		return ok(protocol.BrowserAutomationResult{
			WorkspaceID: t.WorkspaceID,
			URL:         pageURL(snap.URL),
			Title:       snap.Title,
			Format:      "aria-yaml",
			Snapshot:    snap.Text,
			Truncated:   snap.Truncated,
			Stats: &protocol.BrowserSnapshotStats{
				NodeCount:   snap.NodeCount,
				RefCount:    snap.RefCount,
				TextLength:  len(snap.Text),
				IframeCount: snap.IframeCount,
				MaxDepth:    snap.MaxDepth,
			},
		})

	case protocol.BrowserCmdClick:
		expr, f := resolve(cmd.Ref)
		if f != nil {
			return *f
		}
		a, f := actionable(expr, cmd.Ref, false)
		if f != nil {
			return *f
		}
		click := browserClickInput(a.X, a.Y, cmd.Button, cmd.DoubleClick, cmd.Modifiers)
		if canSendInput(click) {
			if err := sendInput(click); err != nil {
				return pageErr(err)
			}
		} else if f := runRef(browserauto.SyntheticClickScript(expr, a.X, a.Y, cmd.Button, cmd.DoubleClick, cmd.Modifiers), cmd.Ref); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, X: ptr(a.X), Y: ptr(a.Y)})

	case protocol.BrowserCmdFill:
		expr, f := resolve(cmd.Ref)
		if f != nil {
			return *f
		}
		if _, f := actionable(expr, cmd.Ref, true); f != nil {
			return *f
		}
		if f := runRef(browserauto.FillScript(expr, cmd.Value), cmd.Ref); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref})

	case protocol.BrowserCmdSelect:
		expr, f := resolve(cmd.Ref)
		if f != nil {
			return *f
		}
		if f := runRef(browserauto.SelectScript(expr, cmd.Value), cmd.Ref); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, Value: cmd.Value})

	case protocol.BrowserCmdType, protocol.BrowserCmdKeypress:
		var a browserauto.Actionability
		if cmd.Ref != "" {
			expr, f := resolve(cmd.Ref)
			if f != nil {
				return *f
			}
			if a, f = actionable(expr, cmd.Ref, cmd.Command == protocol.BrowserCmdType); f != nil {
				return *f
			}
			if f := runRef(browserauto.FocusScript(expr), cmd.Ref); f != nil {
				return *f
			}
		}
		in := core.WebKey(cmd.Key)
		if cmd.Command == protocol.BrowserCmdType {
			in = core.WebText(cmd.Text)
		}
		switch {
		case canSendInput(in):
			if err := sendInput(in); err != nil {
				return pageErr(err)
			}
		case cmd.Command == protocol.BrowserCmdType:
			if f := runRef(browserauto.InsertTextScript(cmd.Text), cmd.Ref); f != nil {
				return *f
			}
		default:
			if f := runRef(browserauto.KeyScript(cmd.Key), cmd.Ref); f != nil {
				return *f
			}
		}
		r := protocol.BrowserAutomationResult{Ref: cmd.Ref}
		if cmd.Command == protocol.BrowserCmdKeypress {
			r.Key = cmd.Key
		}
		if cmd.Ref != "" {
			r.X, r.Y = ptr(a.X), ptr(a.Y)
		}
		return ok(r)

	case protocol.BrowserCmdHover:
		expr, f := resolve(cmd.Ref)
		if f != nil {
			return *f
		}
		a, f := actionable(expr, cmd.Ref, false)
		if f != nil {
			return *f
		}
		if hover := core.WebMove(core.Points(a.X), core.Points(a.Y)); canSendInput(hover) {
			if err := sendInput(hover); err != nil {
				return pageErr(err)
			}
		} else if f := runRef(browserauto.HoverScript(expr, a.X, a.Y), cmd.Ref); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, X: ptr(a.X), Y: ptr(a.Y)})

	case protocol.BrowserCmdDrag:
		src, f := resolve(cmd.SourceRef)
		if f != nil {
			return *f
		}
		dst, f := resolve(cmd.TargetRef)
		if f != nil {
			return *f
		}
		sa, f := actionable(src, cmd.SourceRef, false)
		if f != nil {
			return *f
		}
		ta, f := actionable(dst, cmd.TargetRef, false)
		if f != nil {
			return *f
		}
		if drag := browserDragInputs(sa.X, sa.Y, ta.X, ta.Y); canSendInput(drag...) {
			if err := sendInput(drag...); err != nil {
				return pageErr(err)
			}
		} else if f := runRef(browserauto.DragScript(src, dst, sa.X, sa.Y, ta.X, ta.Y), cmd.SourceRef); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{SourceRef: cmd.SourceRef, TargetRef: cmd.TargetRef})

	case protocol.BrowserCmdScroll:
		expr := ""
		if cmd.Ref != "" {
			var f *protocol.BrowserAutomationResponse
			if expr, f = resolve(cmd.Ref); f != nil {
				return *f
			}
		}
		// Scrolling stays a script, not a trusted wheel: it scrolls the element's own scroll container even where the element is covered or off screen, where a wheel scrolls whatever lies under its point.
		var r browserauto.RefResult
		if err := b.evalInto(id, browserauto.ScrollScript(expr, cmd.DeltaX, cmd.DeltaY), 5*time.Second, &r); err != nil {
			return pageErr(err)
		}
		if !r.OK {
			return fail(protocol.BrowserErrStaleRef, browserauto.StaleRefMessage(cmd.Ref), false)
		}
		res := protocol.BrowserAutomationResult{Ref: cmd.Ref, DeltaX: cmd.DeltaX, DeltaY: cmd.DeltaY}
		var p struct{ X, Y float64 }
		if r.Detail != "" && json.Unmarshal([]byte(r.Detail), &p) == nil {
			res.X, res.Y = ptr(p.X), ptr(p.Y)
		}
		return ok(res)

	case protocol.BrowserCmdUpload:
		if len(cmd.Files) == 0 {
			return fail(protocol.BrowserErrUnsupported, "browser_upload received no file contents from the daemon.", false)
		}
		expr, f := resolve(cmd.Ref)
		if f != nil {
			return *f
		}
		if f := runRef(browserauto.UploadScript(expr, cmd.Files), cmd.Ref); f != nil {
			return *f
		}
		return ok(protocol.BrowserAutomationResult{Ref: cmd.Ref, FilePaths: cmd.FilePaths})

	case protocol.BrowserCmdEvaluate:
		expr := ""
		if cmd.Ref != "" {
			var f *protocol.BrowserAutomationResponse
			if expr, f = resolve(cmd.Ref); f != nil {
				return *f
			}
		}
		fn := strings.TrimRight(strings.TrimSpace(cmd.Function), ";")
		var r browserauto.EvaluateResult
		if err := b.evalInto(id, browserauto.EvaluateScript(fn, expr), 10*time.Second, &r); err != nil {
			return fail(protocol.BrowserErrUnknown, "Browser evaluate failed: "+truncateRunes(err.Error(), 2000), false)
		}
		if !r.OK {
			return fail(protocol.BrowserErrStaleRef, browserauto.StaleRefMessage(cmd.Ref), false)
		}
		out, truncated := browserauto.BoundEvaluateJSON(r.JSON)
		return ok(protocol.BrowserAutomationResult{ResultJSON: out, Truncated: truncated})

	case protocol.BrowserCmdLogs:
		var logs struct {
			Console []protocol.BrowserConsoleLogEntry `json:"console"`
			Network []protocol.BrowserNetworkLogEntry `json:"network"`
		}
		if err := b.evalInto(id, browserauto.LogsScript(cmd.MaxEntries), 5*time.Second, &logs); err != nil {
			return pageErr(err)
		}
		if logs.Console == nil {
			logs.Console = []protocol.BrowserConsoleLogEntry{}
		}
		if logs.Network == nil {
			logs.Network = []protocol.BrowserNetworkLogEntry{}
		}
		return ok(protocol.BrowserAutomationResult{Console: logs.Console, Network: logs.Network})

	case protocol.BrowserCmdWait:
		timeout := time.Duration(cmd.TimeoutMs) * time.Millisecond
		if timeout <= 0 {
			timeout = protocol.BrowserWaitDefaultTimeoutMs * time.Millisecond
		}
		deadline := time.Now().Add(timeout)
		for {
			var page struct {
				URL  string `json:"url"`
				Text string `json:"text"`
			}
			if err := b.evalInto(id, browserauto.PageTextScript, 3*time.Second, &page); err == nil {
				if cmd.URL != "" && strings.Contains(pageURL(page.URL), cmd.URL) {
					return ok(protocol.BrowserAutomationResult{Matched: "url"})
				}
				if cmd.Text != "" && strings.Contains(page.Text, cmd.Text) {
					return ok(protocol.BrowserAutomationResult{Matched: "text"})
				}
			} else if errors.Is(err, errBrowserNotMounted) {
				return pageErr(err)
			}
			if t := currentTab(); t.Failed != "" {
				return notLoaded(rid, t.URL, t.Failed)
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if cmd.Text != "" {
			return fail(protocol.BrowserErrTimeout, "Timed out waiting for browser text: "+cmd.Text, true)
		}
		return fail(protocol.BrowserErrTimeout, "Timed out waiting for browser URL: "+cmd.URL, true)

	case protocol.BrowserCmdNavigate:
		if err := waitLoad(func() { b.Navigate(id, cmd.URL) }, 10*time.Second); err != nil {
			return notLoaded(rid, cmd.URL, err.Error())
		}
		return ok(protocol.BrowserAutomationResult{URL: cmd.URL})

	case protocol.BrowserCmdBack, protocol.BrowserCmdForward, protocol.BrowserCmdReload:
		t := currentTab()
		if cmd.Command == protocol.BrowserCmdBack && !t.CanGoBack {
			return fail(protocol.BrowserErrDenied, "There is no history to go back to in this tab.", false)
		}
		if cmd.Command == protocol.BrowserCmdForward && !t.CanGoForward {
			return fail(protocol.BrowserErrDenied, "There is no forward history in this tab.", false)
		}
		if err := waitLoad(func() {
			if cmd.Command == protocol.BrowserCmdReload {
				b.Reload(id)
				return
			}
			b.refStore.Clear(id)
			ref := b.refs[id]
			if ref == nil {
				return
			}
			switch cmd.Command {
			case protocol.BrowserCmdBack:
				ref.GoBack()
			case protocol.BrowserCmdForward:
				ref.GoForward()
			}
		}, 10*time.Second); err != nil {
			return notLoaded(rid, currentTab().URL, err.Error())
		}
		return ok(protocol.BrowserAutomationResult{})

	case protocol.BrowserCmdScreenshot:
		data, w, h, truncated, err := b.screenshot(id, cmd.FullPage)
		if err != nil {
			if errors.Is(err, errBrowserNotMounted) {
				return pageErr(err)
			}
			return fail(protocol.BrowserErrNoFrame, "The browser tab produced no frame: "+err.Error(), true)
		}
		return ok(protocol.BrowserAutomationResult{MimeType: "image/png", DataBase64: base64.StdEncoding.EncodeToString(data), Width: w, Height: h, Truncated: truncated})
	}
	return fail(protocol.BrowserErrUnsupported, fmt.Sprintf("Browser automation command %q is not supported by Kaji Desktop.", cmd.Command), false)
}

// screenshot has the tab's web view render its viewport or, for a full-page capture, its whole document, cropped from the bottom to the screenshot size limit. Where the target cannot render a page, it captures the shown view's pixels instead, scrolling through the page and stitching the frames for a full-page capture.
func (b *BrowserState) screenshot(id string, fullPage bool) ([]byte, int, int, bool, error) {
	// WebKit on a Mac renders a page that is not on screen. Windows renders only a shown web view, and the pixels the fallback captures are the shown view's: bring the tab to the front of its workspace first.
	if shown, _ := onUI(b, time.Second, func() bool {
		if b.isShown(id) || b.app.Scope.Env().OS() == core.OSMacOS && b.runsUnseen() {
			return true
		}
		if tab, ok := b.Tab(id); ok && tab.WorkspaceID == b.app.SelectedWorkspaceID.GetUntracked() {
			b.Activate(tab.WorkspaceID, id)
			b.revealBrowserPane(tab)
		}
		return false
	}); !shown {
		time.Sleep(300 * time.Millisecond)
	}
	data, err := b.snapshot(id, fullPage)
	if err == nil {
		return browserauto.CropPNGWithin(data, protocol.BrowserScreenshotMaxBytes)
	}
	if core.ErrorCode(err) != core.CodeUnavailable {
		return nil, 0, 0, false, err
	}
	if !fullPage {
		data, err := b.capture(id)
		if err != nil {
			return nil, 0, 0, false, err
		}
		return browserauto.StitchPNGWithin([]browserauto.Segment{{PNG: data}}, 1, protocol.BrowserScreenshotMaxBytes)
	}
	var m browserauto.PageMetrics
	if err := b.evalInto(id, browserauto.PageMetricsScript, 3*time.Second, &m); err != nil {
		return nil, 0, 0, false, err
	}
	offsets, truncated := browserauto.FullPageOffsets(m.ScrollHeight, m.InnerHeight)
	segments := make([]browserauto.Segment, 0, len(offsets))
	for _, y := range offsets {
		if _, err := b.eval(id, browserauto.ScrollToScript(m.ScrollX, y), 3*time.Second); err != nil {
			return nil, 0, 0, false, err
		}
		// Let the page paint the scrolled frame before capturing it.
		time.Sleep(150 * time.Millisecond)
		data, err := b.capture(id)
		if err != nil {
			return nil, 0, 0, false, err
		}
		segments = append(segments, browserauto.Segment{PNG: data, OffsetY: y})
	}
	_, _ = b.eval(id, browserauto.ScrollToScript(m.ScrollX, m.ScrollY), 3*time.Second)
	data, w, h, dropped, err := browserauto.StitchPNGWithin(segments, m.InnerHeight, protocol.BrowserScreenshotMaxBytes)
	return data, w, h, truncated || dropped, err
}

// browserClickInput is a click at x, y as trusted input: the button ("left", "right" or "middle"), twice for a double click, with the modifier keys held ("Alt", "Control", "Meta", "Shift"; Meta is the platform key, Command on macOS).
func browserClickInput(x, y float64, button string, double bool, modifiers []string) core.WebInput {
	in := core.WebClick(core.Points(x), core.Points(y))
	switch button {
	case "right":
		in.Button = core.MouseButtonRight
	case "middle":
		in.Button = core.MouseButtonMiddle
	}
	if double {
		in.Clicks = 2
	}
	for _, m := range modifiers {
		switch m {
		case "Alt":
			in.Modifiers.Alt = true
		case "Control":
			in.Modifiers.Control = true
		case "Meta":
			in.Modifiers.Platform = true
		case "Shift":
			in.Modifiers.Shift = true
		}
	}
	return in
}

// browserDragInputs drag with the primary button from sx, sy to tx, ty as trusted input, by way of the midpoint, so the page sees the pointer move before the drop as DragScript's events do. The moves hold the button, as Ref.SendInput gives them between the press and the release.
func browserDragInputs(sx, sy, tx, ty float64) []core.WebInput {
	move := func(x, y float64) core.WebInput {
		in := core.WebMove(core.Points(x), core.Points(y))
		in.Button = core.MouseButtonLeft
		return in
	}
	return []core.WebInput{
		core.WebDown(core.Points(sx), core.Points(sy)),
		move((sx+tx)/2, (sy+ty)/2),
		move(tx, ty),
		core.WebUp(core.Points(tx), core.Points(ty)),
	}
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
