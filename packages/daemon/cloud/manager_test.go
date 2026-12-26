//go:build !js

package cloud

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"go.yaml.in/yaml/v3"
)

// world is everything around a manager: a provider, its machines, their daemons and the daemon's own store. Tests run in a synctest bubble, so the minutes pass at once.
type world struct {
	mu sync.Mutex

	account    string // the credentials' account; machines belong to one
	machines   map[string]string
	creates    int
	destroys   int
	userData   string
	createErr  error
	destroyErr error
	failure    string // reported by the provider
	createTime time.Duration
	unlisted   bool // the provider does not list its machines yet

	config  map[string]protocol.CloudProviderConfig
	records map[string]store.CloudNodeRecord
	saveErr error
	secrets map[string]string

	hosts    map[string]string
	activity protocol.CloudActivity
	quiet    int64  // seconds since a session last changed
	onHold   func() // runs when a node is asked to take no new work
	held     bool
	released int
	callErr  error
	cloned   []string

	rates     []store.CloudSpend
	ledgerErr error
	stopped   map[string]bool
	alerts    int

	scripts    []string
	runErr     error
	installErr error

	project string // the folder of the project that nodes are for
	tokens  map[string]string
	// tokenErr fails requests for tokens, signInErr the script that uses one.
	tokenErr   error
	unready    map[string]string // providers that do not work on a node, with the reason
	deployKeys map[string]string
	gitHubErr  error
	pool       protocol.CloudPoolConfig
	signInErr  error
}

func newWorld() *world {
	return &world{machines: map[string]string{}, records: map[string]store.CloudNodeRecord{}, secrets: map[string]string{}, hosts: map[string]string{}, tokens: map[string]string{}, unready: map[string]string{}, deployKeys: map[string]string{}, quiet: 1 << 30, stopped: map[string]bool{}}
}

func (w *world) lock() func() { w.mu.Lock(); return w.mu.Unlock }

// limit sets the daily budget of a provider.
func (w *world) limit(provider string, usd float64) {
	w.set(func() { w.config = map[string]protocol.CloudProviderConfig{provider: {DailyBudgetUSD: &usd}} })
}

// set changes the world while a manager uses it.
func (w *world) set(fn func()) {
	defer w.lock()()
	fn()
}

type fakeProvider struct {
	w       *world
	account string
}

func (p fakeProvider) Offer(_ context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	price := protocol.CloudPrice{Known: true, Hourly: 0.25, Currency: "USD"}
	if s.InstanceType == "mystery" {
		price = protocol.CloudPrice{Note: "unknown"}
	}
	return Offer{Spec: s, Arch: amd64, Image: "ubuntu", Price: price}, nil
}

func (p fakeProvider) Create(ctx context.Context, r Request) error {
	if err := sleep(ctx, p.w.createTime); err != nil {
		return err
	}
	defer p.w.lock()()
	p.w.creates++
	if p.w.createErr != nil {
		return p.w.createErr
	}
	p.w.machines[r.NodeID], p.w.userData = p.account, r.UserData
	return nil
}

func (p fakeProvider) Find(_ context.Context, r Request) (*Machine, error) {
	defer p.w.lock()()
	if p.w.machines[r.NodeID] != p.account || p.w.unlisted {
		return nil, nil
	}
	return &Machine{Address: testAddress, Failure: p.w.failure, Stopped: p.w.stopped[r.NodeID]}, nil
}

func (p fakeProvider) Stop(_ context.Context, r Request) error {
	defer p.w.lock()()
	p.w.stopped[r.NodeID] = true
	return nil
}

func (p fakeProvider) Start(_ context.Context, r Request) error {
	defer p.w.lock()()
	delete(p.w.stopped, r.NodeID)
	return nil
}

func (p fakeProvider) Destroy(_ context.Context, r Request) error {
	defer p.w.lock()()
	p.w.destroys++
	if p.w.destroyErr != nil {
		return p.w.destroyErr
	}
	delete(p.w.machines, r.NodeID)
	return nil
}

func (w *world) SetCloudRate(node, provider string, at time.Time, hourly float64) error {
	defer w.lock()()
	if w.ledgerErr != nil {
		return w.ledgerErr
	}
	for i := range w.rates {
		if s := &w.rates[i]; s.NodeID == node && s.End.IsZero() {
			if s.HourlyUSD == hourly {
				return nil
			}
			s.End = at
		}
	}
	if hourly > 0 {
		w.rates = append(w.rates, store.CloudSpend{NodeID: node, Provider: provider, Start: at, HourlyUSD: hourly})
	}
	return nil
}

func (w *world) ListCloudSpend(since time.Time) ([]store.CloudSpend, error) {
	defer w.lock()()
	if w.ledgerErr != nil {
		return nil, w.ledgerErr
	}
	var out []store.CloudSpend
	for _, s := range w.rates {
		if s.End.IsZero() || s.End.After(since) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (w *world) SaveCloudNode(rec store.CloudNodeRecord) error {
	defer w.lock()()
	if w.saveErr != nil {
		return w.saveErr
	}
	w.records[rec.Node.ID] = rec
	return nil
}

func (w *world) DeleteCloudNode(id string) error {
	defer w.lock()()
	delete(w.records, id)
	return nil
}

func (w *world) ListCloudNodes() ([]store.CloudNodeRecord, error) {
	defer w.lock()()
	return slices.Collect(maps.Values(w.records)), nil
}

func (w *world) GetInternal(key string) (string, bool, error) {
	defer w.lock()()
	v, ok := w.secrets[key]
	return v, ok, nil
}

func (w *world) SetInternal(key, value string) error {
	defer w.lock()()
	w.secrets[key] = value
	return nil
}

func (w *world) DeleteInternal(key string) error {
	defer w.lock()()
	delete(w.secrets, key)
	return nil
}

func (w *world) Add(id, _, url string) error {
	defer w.lock()()
	w.hosts[id] = url
	return nil
}

func (w *world) Remove(id string) error {
	defer w.lock()()
	delete(w.hosts, id)
	return nil
}

func (w *world) Call(_ context.Context, id, msgType string, req, out any) error {
	defer w.lock()()
	if w.hosts[id] == "" {
		return errors.New("no such host")
	}
	if w.callErr != nil {
		return w.callErr
	}
	switch msgType {
	case protocol.MsgCloudActivityReq:
		a := w.activity
		a.QuietSeconds = w.quiet
		*out.(*protocol.CloudActivity) = a
	case protocol.MsgDaemonPrepareRestartReq:
		if w.held = true; w.onHold != nil {
			w.onHold()
		}
		out.(*protocol.DaemonPrepareRestartResponse).Ready = true
	case protocol.MsgDaemonPrepareRestartCancelReq:
		w.held = false
		w.released++
	case protocol.MsgProjectListReq:
		list := []protocol.Project{}
		for _, repo := range w.cloned {
			list = append(list, protocol.Project{RemoteURL: repo})
		}
		*out.(*[]protocol.Project) = list
	case protocol.MsgProvidersListReq:
		var list []protocol.ProviderSnapshotEntry
		for _, id := range []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID} {
			p := protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: protocol.ProviderStatusReady}
			if why := w.unready[id]; why != "" {
				p.Status, p.Error = protocol.ProviderStatusUnavailable, why
			}
			list = append(list, p)
		}
		*out.(*[]protocol.ProviderSnapshotEntry) = list
	case protocol.MsgGitCloneReq:
		w.cloned = append(w.cloned, req.(map[string]string)["repo"])
	default:
		return errors.New("unexpected call " + msgType)
	}
	return nil
}

func (w *world) AddKey(_ context.Context, repo, title, publicKey string) error {
	defer w.lock()()
	if w.gitHubErr == nil {
		w.deployKeys[repo+" "+title] = publicKey
	}
	return w.gitHubErr
}

func (w *world) RemoveKey(_ context.Context, repo, title string) error {
	defer w.lock()()
	if w.gitHubErr == nil {
		delete(w.deployKeys, repo+" "+title)
	}
	return w.gitHubErr
}

const testKey = "sk-everyapi-n0de"

func (w *world) Issue(_ context.Context, name, address string, quotaUSD float64) (Token, error) {
	defer w.lock()()
	if w.tokenErr != nil {
		return Token{}, w.tokenErr
	}
	w.tokens[name] = fmt.Sprintf("%s %v", address, quotaUSD)
	return Token{Key: testKey, Gateway: "https://gateway.example"}, nil
}

func (w *world) Revoke(_ context.Context, name string) error {
	defer w.lock()()
	if w.tokenErr != nil {
		return w.tokenErr
	}
	delete(w.tokens, name)
	return nil
}

func (w *world) manager(t *testing.T, dir string) *Manager {
	t.Helper()
	m := NewManager(Options{
		Config: func() map[string]protocol.CloudProviderConfig { defer w.lock()(); return w.config },
		Store:  w, Secrets: w, Hosts: w, Dir: dir, OnChange: func() {}, Logger: slog.New(slog.DiscardHandler),
		Open: func(_ string, credentials map[string]string) (Provider, error) {
			return fakeProvider{w, cmp.Or(credentials["accessKeyId"], credentials["serviceAccount"])}, nil
		},
		Tokens:     w,
		DeployKeys: w,
		Pool: func() protocol.CloudPool {
			defer w.lock()()
			p, _, err := w.pool.Resolve(w.config)
			if err != nil {
				panic(err)
			}
			return p
		},
		Project:     func(string, string) (string, error) { return w.project, nil },
		Installable: func(string) error { return nil },
		Install: func(context.Context, sshtunnel.Target, func(string)) error {
			defer w.lock()()
			return w.installErr
		},
		Run: func(_ context.Context, _ sshtunnel.Target, script string) (string, error) {
			defer w.lock()()
			w.scripts = append(w.scripts, script)
			if w.signInErr != nil && strings.Contains(script, "KAJI_TOKEN") {
				return "", w.signInErr
			}
			if strings.Contains(script, "ssh-keygen") {
				return "ssh-ed25519 AAAA node\n", w.runErr
			}
			return "", w.runErr
		},
		OnAlert: func(protocol.CloudBudget) {
			defer w.lock()()
			w.alerts++
		},
	})
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	return m
}

func login(account string) protocol.CloudLoginRequest {
	return protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": account, "secretAccessKey": "s3cret"}}
}

// order approves a node and returns it.
func order(t *testing.T, m *Manager, spec protocol.CloudNodeSpec, setup string) protocol.CloudNode {
	t.Helper()
	spec.Provider = "aws"
	// Plain Ubuntu keeps the other steps out of tests that are not about them.
	spec.Image = cmp.Or(spec.Image, protocol.CloudStockImage)
	if err := m.Login(t.Context(), login("me")); err != nil {
		t.Fatal(err)
	}
	q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: spec, Setup: setup})
	if err != nil {
		t.Fatal(err)
	}
	n, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func nodesOf(t *testing.T, m *Manager) []protocol.CloudNode {
	t.Helper()
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	return st.Nodes
}

// onlyNode returns the single node, which has to be in a phase.
func onlyNode(t *testing.T, m *Manager, phase protocol.CloudNodePhase) protocol.CloudNode {
	t.Helper()
	nodes := nodesOf(t, m)
	if len(nodes) != 1 || nodes[0].Phase != phase {
		t.Fatalf("nodes = %+v, want one that is %s", nodes, phase)
	}
	return nodes[0]
}

func pass(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// bubble runs a test with a manager in fake time.
func bubble(t *testing.T, fn func(t *testing.T, w *world, m *Manager)) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		m := w.manager(t, dir)
		defer m.Close()
		fn(t, w, m)
	})
}

func TestNodeComesUpAndIsDestroyedWhenIdle(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{Name: "builder", Repo: "https://example.com/acme/app.git"}, "echo 'install agents'")
		pass(time.Second)
		ready := onlyNode(t, m, protocol.CloudNodeReady)
		if w.creates != 1 || ready.Address != testAddress || !m.OwnsHost(n.HostID) || m.OwnsHost("other") {
			t.Fatalf("node = %+v, creates = %d", ready, w.creates)
		}
		if uri := w.hosts[n.HostID]; !strings.HasPrefix(uri, "ssh://kaji@"+testAddress) {
			t.Fatalf("registered as %q", uri)
		}
		if !slices.Equal(w.cloned, []string{"https://example.com/acme/app.git"}) {
			t.Fatalf("cloned %v", w.cloned)
		}
		if len(w.scripts) != 2 || w.scripts[0] != readyScript {
			t.Fatalf("scripts = %q", w.scripts)
		}
		if _, ok := w.secrets[setupKey(n.ID)]; ok {
			t.Error("the setup script is kept after it ran")
		}

		// Work keeps it, however long it takes.
		w.set(func() { w.activity = protocol.CloudActivity{Working: []string{"1 running session"}} })
		pass(3 * time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeReady); n.IdleSince != nil || !strings.Contains(n.Detail, "1 running session") {
			t.Fatalf("working node = %+v", n)
		}
		w.set(func() { w.activity = protocol.CloudActivity{} })
		pass(29 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		pass(10 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 || len(w.machines) != 0 || len(w.hosts) != 0 || len(w.records) != 0 {
			t.Fatalf("left over: %+v %v %v", nodes, w.machines, w.hosts)
		}
		if !w.held {
			t.Error("the node was destroyed without holding new work first")
		}
		if entries, err := os.ReadDir(m.o.Dir); err != nil || len(entries) != 0 {
			t.Errorf("keys left behind: %v %v", entries, err)
		}
	})
}

func TestIdleNodeIsKept(t *testing.T) {
	for name, c := range map[string]struct {
		spec     protocol.CloudNodeSpec
		activity protocol.CloudActivity
		callErr  error
	}{
		"for unsaved work":      {activity: protocol.CloudActivity{Unsaved: []string{"commits on no remote in /home/kaji/app"}}},
		"when it never expires": {spec: protocol.CloudNodeSpec{IdleMinutes: protocol.CloudIdleNever}},
		"when it cannot answer": {callErr: errors.New("link down")},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				order(t, m, c.spec, "")
				pass(time.Second)
				onlyNode(t, m, protocol.CloudNodeReady)
				w.set(func() { w.activity, w.callErr = c.activity, c.callErr })
				pass(24 * time.Hour)
				onlyNode(t, m, protocol.CloudNodeReady)
				if w.destroys != 0 {
					t.Fatal("the machine was destroyed")
				}
			})
		})
	}
}

func TestShortWorkBetweenChecksCounts(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(25 * time.Minute)
		// A turn ran and ended unseen just before this check.
		w.set(func() { w.quiet = 10 })
		pass(time.Minute)
		w.set(func() { w.quiet = 1 << 30 })
		pass(20 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		pass(15 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
}

func TestWorkThatArrivesDuringTheLastCheckSavesTheNode(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{IdleMinutes: 5}, "")
		w.set(func() { w.onHold = func() { w.activity.Working = []string{"1 session about to start"} } })
		pass(20 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		if w.destroys != 0 || w.held || w.released == 0 {
			t.Fatalf("destroys = %d, held = %v, released = %d", w.destroys, w.held, w.released)
		}
	})
}

func TestNothingIsCreatedWithoutTheRightApproval(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		quote := func(machine string) protocol.CloudQuote {
			t.Helper()
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", InstanceType: machine}})
			if err != nil {
				t.Fatal(err)
			}
			return q
		}
		if _, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws"}}); err == nil {
			t.Fatal("a quote without credentials")
		}
		if err := m.Login(t.Context(), login("me")); err != nil {
			t.Fatal(err)
		}
		q, mystery := quote(""), quote("mystery")
		for name, req := range map[string]protocol.CloudApproveRequest{
			"no price":        {QuoteID: q.ID},
			"another price":   {QuoteID: q.ID, Hourly: 0.2, Currency: "USD"},
			"other currency":  {QuoteID: q.ID, Hourly: 0.25, Currency: "CNY"},
			"unknown instead": {QuoteID: q.ID, AcceptUnknownPrice: true},
			"unknown price":   {QuoteID: mystery.ID},
			"no such quote":   {QuoteID: "x", Hourly: 0.25, Currency: "USD"},
		} {
			if _, err := m.Approve(req); err == nil {
				t.Errorf("%s was approved", name)
			}
		}
		pass(quoteTTL + time.Second)
		if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: 0.25, Currency: "USD"}); err == nil {
			t.Error("an expired quote was approved")
		}
		if w.creates != 0 || len(w.records) != 0 {
			t.Fatalf("%d machines, %d records", w.creates, len(w.records))
		}
		q = quote("")
		approve := protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: 0.25, Currency: "USD"}
		if _, err := m.Approve(approve); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Approve(approve); err == nil {
			t.Error("one quote was approved twice")
		}
		pass(time.Second)
		if w.creates != 1 {
			t.Fatalf("%d machines", w.creates)
		}
	})
}

// eventsOf collects what a manager says about its nodes.
func eventsOf(m *Manager) func() string {
	var mu sync.Mutex
	var got []string
	m.o.OnEvent = func(typ string, c protocol.HookCloud) {
		mu.Lock()
		defer mu.Unlock()
		s := strings.TrimPrefix(typ, "cloud.")
		if c.Error != "" {
			s += "(" + c.Error + ")"
		}
		if c.NodeID == "" || c.Provider != "aws" {
			s += " of no node"
		}
		got = append(got, s)
	}
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		defer func() { got = nil }()
		return strings.Join(got, ", ")
	}
}

func TestNodeEvents(t *testing.T) {
	check := func(t *testing.T, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("events = %s; want %s", got, want)
		}
	}
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		events := eventsOf(m)
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		check(t, events(), "approved, created, ready")
		pass(2 * time.Hour)
		check(t, events(), "destroyed")
	})
	t.Run("stuck", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			events := eventsOf(m)
			n := order(t, m, protocol.CloudNodeSpec{}, "")
			pass(time.Second)
			events()
			w.set(func() { w.destroyErr = errors.New("denied") })
			if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
				t.Fatal(err)
			}
			pass(5 * time.Hour)
			check(t, events(), "destroy_failed(denied)")
			if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Forget: true}); err != nil {
				t.Fatal(err)
			}
			check(t, events(), "destroy_failed(It was forgotten before the provider said that its machine is gone: denied)")
		})
	})
	for name, c := range map[string]struct {
		set  func(*world)
		want string
	}{
		"create":  {func(w *world) { w.createErr = errors.New("no capacity") }, "no capacity"},
		"install": {func(w *world) { w.installErr = errors.New("no space left") }, "no space left"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				events := eventsOf(m)
				w.set(func() { c.set(w) })
				order(t, m, protocol.CloudNodeSpec{}, "")
				pass(time.Hour)
				got := events()
				if strings.Count(got, "step_failed(") != 1 || !strings.Contains(got, c.want) || strings.Contains(got, "ready") {
					t.Errorf("events = %s", got)
				}
			})
		})
	}
}

func TestFailedNodeCostsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(*world)
		want string
	}{
		"create":  {func(w *world) { w.createErr = errors.New("no capacity") }, "no capacity"},
		"machine": {func(w *world) { w.failure = "launch failed" }, "launch failed"},
		"boot":    {func(w *world) { w.runErr = errors.New("connection refused") }, "connection refused"},
		"script":  {func(w *world) { w.runErr = &sshtunnel.ScriptError{ExitCode: 1, Output: "broken image"} }, "broken image"},
		"install": {func(w *world) { w.installErr = errors.New("no space left") }, "no space left"},
		"daemon":  {func(w *world) { w.callErr = errors.New("not listening") }, "not listening"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { c.set(w) })
				n := order(t, m, protocol.CloudNodeSpec{}, "")
				pass(time.Hour)
				if failed := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(failed.Error, c.want) {
					t.Fatalf("error = %q, want %q in it", failed.Error, c.want)
				}
				if len(w.machines) != 0 || len(w.hosts) != 0 || w.destroys == 0 {
					t.Fatalf("machines = %v, hosts = %v, destroys = %d", w.machines, w.hosts, w.destroys)
				}
				if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID}); err != nil || len(nodesOf(t, m)) != 0 {
					t.Fatalf("dismissing it: %v", err)
				}
			})
		})
	}
}

func TestDestroyAsksTheNodeFirst(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{Name: "builder"}, "")
		pass(time.Second)
		destroy := func(force bool) error {
			return m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: "builder", Force: force})
		}
		for want, set := range map[string]func(){
			"1 terminal":      func() { w.activity.Working = []string{"1 terminal"} },
			"a stash":         func() { w.activity.Unsaved = []string{"a stash in /x"} },
			"cannot be asked": func() { w.callErr = errors.New("link down") },
		} {
			w.set(func() { w.activity, w.callErr = protocol.CloudActivity{}, nil })
			w.set(set)
			if err := destroy(false); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("destroy = %v, want %q", err, want)
			}
		}
		if w.destroys != 0 {
			t.Fatal("a refused request destroyed the machine")
		}
		if err := destroy(true); err != nil {
			t.Fatal(err)
		}
		pass(time.Second)
		if len(nodesOf(t, m)) != 0 || len(w.machines) != 0 {
			t.Fatalf("left over: %v", w.machines)
		}
	})
}

func TestDestructionIsRepeatedUntilTheMachineIsGone(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { w.destroyErr = errors.New("denied") })
		req := protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Forget: true}); err == nil {
			t.Fatal("a working node was forgotten")
		}
		if err := m.Destroy(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		pass(time.Hour)
		if stuck := onlyNode(t, m, protocol.CloudNodeDestroying); stuck.Error != "denied" || w.destroys < 5 {
			t.Fatalf("node = %+v after %d attempts", stuck, w.destroys)
		}
		if err := m.Logout(protocol.CloudLogoutRequest{Provider: "aws"}); err == nil {
			t.Fatal("the credentials for an existing machine were dropped")
		}
		w.set(func() { w.destroyErr = nil })
		pass(destroyRetryMax)
		if len(nodesOf(t, m)) != 0 || len(w.machines) != 0 {
			t.Fatalf("left over: %v", w.machines)
		}
		if err := m.Logout(protocol.CloudLogoutRequest{Provider: "aws"}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestStuckNodeCanBeForgotten(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { w.destroyErr = errors.New("denied") })
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Forget: true}); err != nil {
			t.Fatal(err)
		}
		attempts := w.destroys
		pass(time.Hour)
		if len(nodesOf(t, m)) != 0 || w.destroys > attempts+1 {
			t.Fatalf("still trying: %d after %d", w.destroys, attempts)
		}
	})
}

func TestMachineDeletedOutsideKaji(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { clear(w.machines) })
		w.set(func() { w.callErr = errors.New("link down") })
		pass(time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, "outside Kaji") || len(w.hosts) != 0 {
			t.Fatalf("node = %+v, hosts = %v", n, w.hosts)
		}
	})
}

func TestNewCredentialsMustShowTheMachines(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		if err := m.Login(t.Context(), login("someone else")); err == nil {
			t.Fatal("the credentials of another account were accepted")
		}
		if err := m.Login(t.Context(), login("me")); err != nil {
			t.Fatal(err)
		}
		st, err := m.Status()
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(st); strings.Contains(string(b), "s3cret") {
			t.Fatal("the status shows a secret")
		}
	})
}

// TestRestartTakesUpANode stops the manager in each phase and expects one machine in the end.
func TestRestartTakesUpANode(t *testing.T) {
	for name, stop := range map[string]func(*world){
		"booting":    func(w *world) { w.runErr = errors.New("connection refused") },
		"installing": func(w *world) { w.callErr = errors.New("not listening") },
		"ready":      func(*world) {},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { stop(w) })
				order(t, m, protocol.CloudNodeSpec{}, "true")
				pass(30 * time.Second)
				onlyNode(t, m, protocol.CloudNodePhase(name))
				m.Close()
				if len(w.machines) != 1 {
					t.Fatal("stopping the daemon destroyed the machine")
				}
				// Off for longer than the idle time: nobody saw what the node did.
				pass(2 * time.Hour)
				w.set(func() { w.runErr, w.callErr = nil, nil })
				again := w.manager(t, m.o.Dir)
				defer again.Close()
				pass(20 * time.Minute)
				onlyNode(t, again, protocol.CloudNodeReady)
				if w.creates != 1 {
					t.Fatalf("%d machines were requested", w.creates)
				}
				pass(15 * time.Minute)
				if len(nodesOf(t, again)) != 0 || len(w.machines) != 0 {
					t.Fatal("the idle node outlived the restart")
				}
			})
		})
	}
}

// TestLostAnswerLeavesNoMachine: the request reached the provider, but its answer did not come back.
func TestLostAnswerLeavesNoMachine(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createErr = errors.New("connection reset") })
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { w.machines[n.ID] = "me" }) // appears in the provider's list later
		pass(time.Hour)
		onlyNode(t, m, protocol.CloudNodeFailed)
		if len(w.machines) != 0 {
			t.Fatal("the machine was left running")
		}
	})
}

// TestSlowRequest: a request that is retried for minutes can reach the provider with its last try, whose machine is listed only a while after that.
func TestSlowRequest(t *testing.T) {
	const slow, listed = 4 * time.Minute, 30 * time.Second
	t.Run("answered", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.createTime, w.unlisted = slow, true })
			order(t, m, protocol.CloudNodeSpec{}, "")
			pass(slow + listed)
			w.set(func() { w.unlisted = false })
			pass(5 * time.Minute)
			onlyNode(t, m, protocol.CloudNodeReady)
		})
	})
	t.Run("answer lost", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.createTime, w.createErr = slow, errors.New("connection reset") })
			n := order(t, m, protocol.CloudNodeSpec{}, "")
			pass(slow + listed)
			w.set(func() { w.machines[n.ID] = "me" })
			pass(time.Hour)
			onlyNode(t, m, protocol.CloudNodeFailed)
			if len(w.machines) != 0 {
				t.Fatal("the machine was left running")
			}
		})
	})
}

func TestUserData(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if err := createKeys(dir); err != nil {
		t.Fatal(err)
	}
	doc, public, err := userData(dir)
	if err != nil {
		t.Fatal(err)
	}
	var conf cloudConfig
	if !strings.HasPrefix(doc, "#cloud-config\n") || yaml.Unmarshal([]byte(doc), &conf) != nil {
		t.Fatalf("user data = %s", doc)
	}
	if len(conf.Users) != 1 || !slices.Equal(conf.Users[0].Keys, []string{public}) || conf.SSHPwauth || !conf.DisableRoot {
		t.Fatalf("user data = %+v", conf)
	}
	identity, err := os.ReadFile(filepath.Join(dir, identityFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doc, strings.Split(string(identity), "\n")[2]) {
		t.Fatal("the daemon's own key is in the user data")
	}
	if len(doc) > 16<<10 {
		t.Fatalf("%d bytes are more than AWS takes", len(doc))
	}
	if err := writeKnownHosts(dir, testAddress); err != nil {
		t.Fatal(err)
	}
	known, err := os.ReadFile(filepath.Join(dir, knownHostsFile))
	if err != nil || string(known) != testAddress+" "+conf.SSHKeys["ed25519_public"]+"\n" {
		t.Fatalf("known hosts = %q %v", known, err)
	}
	for _, name := range []string{identityFile, hostKeyFile} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, info.Mode(), err)
		}
	}
}
