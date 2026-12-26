//go:build !js

package cloud

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	quoteTTL = 15 * time.Minute
	// maxSetup bounds the setup script of a node.
	maxSetup = 256 << 10

	pollInterval   = 5 * time.Second
	requestTimeout = 5 * time.Minute
	bootTimeout    = 15 * time.Minute
	setupTimeout   = 20 * time.Minute
	tokenTimeout   = 5 * time.Minute
	installTimeout = 10 * time.Minute
	linkTimeout    = 3 * time.Minute
	cloneTimeout   = 10 * time.Minute
	callTimeout    = 30 * time.Second

	// listedAfter is how long a new machine may be missing from the provider's list; until then "not listed" does not mean that there is none.
	listedAfter = 2 * time.Minute

	checkInterval = time.Minute
	// staleCheck is the gap between two answers of a node after which its idle time starts over: nobody knows what it did meanwhile.
	staleCheck = 3 * checkInterval
	// lostInterval is how often the provider is asked about a node that does not answer.
	lostInterval = 5 * time.Minute

	destroyRetry    = 5 * time.Second
	destroyRetryMax = 5 * time.Minute
	// destroyFailures is after how many failed attempts the failure is an event. One attempt can fail for a moment; the next ones go on.
	destroyFailures = 3
)

// Store keeps the nodes.
type Store interface {
	SaveCloudNode(store.CloudNodeRecord) error
	DeleteCloudNode(id string) error
	ListCloudNodes() ([]store.CloudNodeRecord, error)
	// SetCloudRate and ListCloudSpend keep what the nodes cost.
	SetCloudRate(node, provider string, at time.Time, hourly float64) error
	ListCloudSpend(since time.Time) ([]store.CloudSpend, error)
}

// Secrets seals values that never leave the daemon.
type Secrets interface {
	GetInternal(key string) (string, bool, error)
	SetInternal(key, value string) error
	DeleteInternal(key string) error
}

// Hosts are the daemon's connected hosts, among which placement chooses.
type Hosts interface {
	Add(id, name, url string) error
	Remove(id string) error
	Call(ctx context.Context, id, msgType string, req, out any) error
}

// Options are what the manager works with; every field but Tokens and DeployKeys is needed.
type Options struct {
	Store   Store
	Secrets Secrets
	Hosts   Hosts
	// Config returns the current configuration of the providers, by their ID.
	Config func() map[string]protocol.CloudProviderConfig
	// Dir holds the SSH keys of the nodes.
	Dir  string
	Open Opener
	// Installable reports why kaji cannot be installed on a Linux machine of an architecture, before one is paid for.
	Installable func(arch string) error
	// Install puts kaji on a node and starts its daemon as a service.
	Install func(ctx context.Context, t sshtunnel.Target, progress func(string)) error
	// Run runs a shell script on a node.
	Run func(ctx context.Context, t sshtunnel.Target, script string) (string, error)
	// Tokens gives each node an EveryAPI token of its own; without it nodes get none.
	Tokens Tokens
	// DeployKeys gives each node access to its GitHub repositories; without it nodes get none.
	DeployKeys DeployKeys
	// Pool returns the settings in force.
	Pool func() protocol.CloudPool
	// Project returns the folder of the daemon's project that a node is for: the one that project names, or else the one of a repository. It is "" when there is none for the repository.
	Project  func(project, repo string) (string, error)
	OnChange func()
	// OnEvent hears of each step in the life of a node (the cloud events of package protocol). It can be called with the lock of the manager held and must not call it back; it may be nil.
	OnEvent func(eventType string, c protocol.HookCloud)
	// OnAlert reports that the day's cost at the pool's provider passed cloud_pool.daily_alert_usd.
	OnAlert func(protocol.CloudBudget)
	Logger  *slog.Logger
}

// Manager owns the cloud nodes of a daemon. One goroutine drives each node from its request to the destruction of its machine, and takes up where it was after a restart.
type Manager struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.RWMutex
	closed bool
	quotes map[string]quote
	nodes  map[string]*node

	// waiting is the work that asked for a node, with the last time it did. After a failure nothing is created before growAfter, for the reason growWhy.
	waiting   map[string]time.Time
	growing   bool
	growAfter time.Time
	growWhy   string
}

type quote struct {
	protocol.CloudQuote
	image     string
	provision string
	setup     string
}

type node struct {
	rec store.CloudNodeRecord // guarded by Manager.mu
	// step is cancelled when the node has to be destroyed, whatever it is doing.
	step context.Context
	stop context.CancelFunc
	// quiet serializes the checks that end in a destruction, since each of them holds and releases the node's work.
	quiet sync.Mutex
	// prepare serializes what is installed for the work of other projects.
	prepare sync.Mutex
}

var errDestroying = errors.New("the node is being destroyed")

// NewManager returns a manager that does nothing until Start.
func NewManager(o Options) *Manager {
	m := &Manager{o: o, quotes: map[string]quote{}, nodes: map[string]*node{}, waiting: map[string]time.Time{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	return m
}

// Start takes up the nodes of an earlier run.
func (m *Manager) Start() error {
	recs, err := m.o.Store.ListCloudNodes()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range recs {
		// The prices in the configuration may have changed while the daemon was off.
		if err := m.o.Store.SetCloudRate(rec.Node.ID, rec.Node.Spec.Provider, time.Now(), rate(m.o.Pool(), rec)); err != nil {
			m.o.Logger.Error("save what a cloud node costs", "node", rec.Node.ID, "error", err)
		}
		m.launch(rec)
	}
	m.wg.Go(m.govern)
	return nil
}

// Close stops driving the nodes and leaves their machines alone.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
}

// launch needs m.mu.
func (m *Manager) launch(rec store.CloudNodeRecord) {
	n := &node{rec: rec}
	n.step, n.stop = context.WithCancel(m.ctx)
	m.nodes[rec.Node.ID] = n
	m.wg.Go(func() { m.drive(n) })
}

func (m *Manager) dir(id string) string { return filepath.Join(m.o.Dir, id) }

func credentialsKey(provider string) string { return "cloud.credentials." + provider }
func setupKey(id string) string             { return "cloud.setup." + id }

// hostID names the connected host of a node.
func hostID(id string) string { return "cloud-" + id }

func displayName(n protocol.CloudNode) string {
	return cmp.Or(n.Spec.Name, n.Spec.Provider+"-"+n.ID)
}

// provider opens a node's cloud with the stored credentials.
func (m *Manager) provider(id string) (Provider, error) {
	e, err := lookup(id)
	if err != nil {
		return nil, err
	}
	raw, ok, err := m.o.Secrets.GetInternal(credentialsKey(id))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("there are no credentials for %s; run `kaji cloud login %s`", e.Name, id)
	}
	var credentials map[string]string
	if err := json.Unmarshal([]byte(raw), &credentials); err != nil {
		return nil, fmt.Errorf("the stored credentials for %s are damaged", e.Name)
	}
	return m.o.Open(id, credentials)
}

// Status lists the providers and nodes.
func (m *Manager) Status() (protocol.CloudStatus, error) {
	out := protocol.CloudStatus{Providers: make([]protocol.CloudProvider, len(catalog))}
	now := time.Now()
	for i, e := range catalog {
		e, c := m.configured(e)
		_, ok, err := m.o.Secrets.GetInternal(e.credKey)
		if err != nil {
			return out, err
		}
		p := e.CloudProvider
		p.Configured = ok
		p.Images = e.layers(c)
		p.Image = c.Image
		if p.Image == "" {
			p.Image = protocol.CloudStockImage
			if e.images {
				p.Image = autoImage
			}
		}
		m.mu.Lock()
		p.Budget = m.budgetStatus(e.ID, c, now)
		m.mu.Unlock()
		out.Providers[i] = p
	}
	m.mu.RLock()
	out.Pool = m.poolStatus()
	out.Nodes = make([]protocol.CloudNode, 0, len(m.nodes))
	for _, n := range m.nodes {
		out.Nodes = append(out.Nodes, n.rec.Node)
	}
	m.mu.RUnlock()
	slices.SortFunc(out.Nodes, func(a, b protocol.CloudNode) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

// machines returns the nodes of a provider that may have a machine.
func (m *Manager) machines(provider string) []store.CloudNodeRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.CloudNodeRecord
	for _, n := range m.nodes {
		if n.rec.Node.Spec.Provider == provider && n.rec.Node.Phase != protocol.CloudNodeFailed {
			out = append(out, n.rec)
		}
	}
	return out
}

// Login stores the credentials of a provider. Those of another account would make the daemon believe that its machines are gone, so new credentials have to show the machines that exist.
func (m *Manager) Login(ctx context.Context, req protocol.CloudLoginRequest) error {
	e, err := lookup(req.Provider)
	if err != nil {
		return err
	}
	credentials, err := e.checkCredentials(req.Credentials)
	if err != nil {
		return err
	}
	p, err := m.o.Open(e.ID, credentials)
	if err != nil {
		return err
	}
	for _, rec := range m.machines(e.ID) {
		machine, err := p.Find(ctx, Request{NodeID: rec.Node.ID, Spec: rec.Node.Spec})
		if err != nil {
			return fmt.Errorf("looking up node %s with these credentials: %w", rec.Node.ID, err)
		}
		if machine == nil {
			return fmt.Errorf("these credentials do not show the machine of node %s; use the account that it belongs to, or destroy the node first", rec.Node.ID)
		}
	}
	b, err := json.Marshal(credentials)
	if err != nil {
		return err
	}
	if err := m.o.Secrets.SetInternal(credentialsKey(e.ID), string(b)); err != nil {
		return err
	}
	m.o.OnChange()
	return nil
}

// Logout forgets the credentials of a provider without machines.
func (m *Manager) Logout(req protocol.CloudLogoutRequest) error {
	e, err := lookup(req.Provider)
	if err != nil {
		return err
	}
	if recs := m.machines(e.ID); len(recs) > 0 {
		return fmt.Errorf("node %s still needs the %s credentials; destroy it first", recs[0].Node.ID, e.Name)
	}
	if err := m.o.Secrets.DeleteInternal(credentialsKey(e.ID)); err != nil {
		return err
	}
	m.o.OnChange()
	return nil
}

func validNodeName(s string) bool {
	if len(s) == 0 || len(s) > 60 {
		return false
	}
	c := s[0]
	if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == ' ' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Quote prices a node. It creates nothing, here or at the provider. What the request leaves out takes the settings of the provider and of the pool.
func (m *Manager) Quote(ctx context.Context, req protocol.CloudQuoteRequest) (protocol.CloudQuote, error) {
	pool := m.o.Pool()
	req.Spec.Provider = cmp.Or(req.Spec.Provider, pool.Provider)
	e, err := lookup(req.Spec.Provider)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	e, c := m.configured(e)
	req.Spec.DiskGB = cmp.Or(req.Spec.DiskGB, pool.DiskGB)
	req.Spec.IdleMinutes = cmp.Or(req.Spec.IdleMinutes, int(pool.IdleDestroy/time.Minute))
	spec, err := e.complete(req.Spec)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	if err := e.allows(spec.InstanceType); err != nil {
		return protocol.CloudQuote{}, err
	}
	if spec.Name != "" && !validNodeName(spec.Name) {
		return protocol.CloudQuote{}, errors.New("a node name has up to 60 letters, digits, spaces, dashes and underscores and starts with a letter or digit")
	}
	if req.Setup == "" && pool.SetupFile != "" {
		b, err := os.ReadFile(pool.SetupFile)
		if err != nil {
			return protocol.CloudQuote{}, fmt.Errorf("cloud_pool.setup_file: %w", err)
		}
		req.Setup = string(b)
	}
	if len(req.Setup) > maxSetup {
		return protocol.CloudQuote{}, fmt.Errorf("the setup script is larger than %d KB", maxSetup>>10)
	}
	dir, err := m.o.Project(spec.Project, spec.Repo)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	p, err := m.provider(e.ID)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	offer, err := p.Offer(ctx, spec)
	if err != nil {
		return protocol.CloudQuote{}, fmt.Errorf("%s: %w", e.Name, err)
	}
	chosen, err := e.image(ctx, p, c, offer, dir)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	offer = chosen.offer
	// Whoever wants plain Ubuntu gets it without agents, which would be all that a token is for.
	quota := 0.0
	if m.o.Tokens != nil && offer.Spec.Image != protocol.CloudStockImage {
		quota = c.EveryAPIQuota()
	}
	if err := m.o.Installable(offer.Arch); err != nil {
		return protocol.CloudQuote{}, err
	}
	if listed, ok := pool.Types[offer.Spec.InstanceType]; ok && !offer.Price.Known && e.ID == pool.Provider && offer.Spec.Region == pool.Region {
		offer.Price = protocol.CloudPrice{Known: true, Hourly: listed, Currency: usd, Note: "the price is the one in cloud_pool.types; " + offer.Price.Note}
	}
	var id [6]byte
	_, _ = rand.Read(id[:])
	now := time.Now().UTC()
	q := quote{protocol.CloudQuote{ID: hex.EncodeToString(id[:]), Spec: offer.Spec, Arch: offer.Arch, Price: offer.Price, ImageNote: chosen.note, EveryAPIQuotaUSD: quota, ExpiresAt: now.Add(quoteTTL)}, offer.Image, chosen.provision, req.Setup}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, old := range m.quotes {
		if now.After(old.ExpiresAt) {
			delete(m.quotes, id)
		}
	}
	if q.NotCovered, err = m.coversLocked(pool, q.Spec, q.Price); err != nil {
		return protocol.CloudQuote{}, err
	}
	q.Covered = q.NotCovered == ""
	m.quotes[q.ID] = q
	return q.CloudQuote, nil
}

// Approve creates the node of a quote, once, after its price was accepted or if the pool's budget still covers it.
func (m *Manager) Approve(req protocol.CloudApproveRequest) (protocol.CloudNode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return protocol.CloudNode{}, errors.New("the daemon is stopping")
	}
	q, ok := m.quotes[req.QuoteID]
	if !ok || time.Now().After(q.ExpiresAt) {
		return protocol.CloudNode{}, errors.New("there is no such quote, or it was used or has expired; ask for a new one")
	}
	e, err := lookup(q.Spec.Provider)
	if err != nil {
		return protocol.CloudNode{}, err
	}
	// Again and not only with the quote: the configuration may have changed since, and other nodes may have been created.
	e, c := m.configured(e)
	if err := e.allows(q.Spec.InstanceType); err != nil {
		return protocol.CloudNode{}, err
	}
	if req.WithinBudget {
		why, err := m.coversLocked(m.o.Pool(), q.Spec, q.Price)
		if err != nil {
			return protocol.CloudNode{}, err
		}
		if why != "" {
			return protocol.CloudNode{}, errors.New("the pool does not cover this node: " + why)
		}
	} else if q.Price.Known {
		if req.Hourly != q.Price.Hourly || req.Currency != q.Price.Currency {
			return protocol.CloudNode{}, fmt.Errorf("the approval has to name the price of the quote, %v %s per hour", q.Price.Hourly, q.Price.Currency)
		}
	} else if !req.AcceptUnknownPrice {
		return protocol.CloudNode{}, errors.New("the price of this quote is unknown; the approval has to accept that")
	}
	if _, ok, err := m.o.Secrets.GetInternal(credentialsKey(q.Spec.Provider)); err != nil || !ok {
		return protocol.CloudNode{}, cmp.Or(err, errors.New("the credentials for the provider are gone"))
	}
	now := time.Now().UTC()
	rec := store.CloudNodeRecord{Image: q.image, Provision: q.provision, TokenQuotaUSD: q.EveryAPIQuotaUSD, SetupDone: q.setup == "", Node: protocol.CloudNode{
		ID: q.ID, Spec: q.Spec, Arch: q.Arch, Price: q.Price, Phase: protocol.CloudNodeCreating, CreatedAt: now, HostID: hostID(q.ID), Pool: req.WithinBudget,
	}}
	if !req.WithinBudget {
		if err := m.admit(rec.Node, e, c, now); err != nil {
			return protocol.CloudNode{}, err
		}
	}
	err = createKeys(m.dir(q.ID))
	if err == nil && q.setup != "" {
		err = m.o.Secrets.SetInternal(setupKey(q.ID), q.setup)
	}
	if err == nil {
		err = m.o.Store.SaveCloudNode(rec)
	}
	if err != nil {
		m.cleanup(q.ID)
		return protocol.CloudNode{}, err
	}
	delete(m.quotes, q.ID)
	m.event(protocol.HookCloudApproved, rec.Node, protocol.HookCloud{})
	m.launch(rec)
	m.o.OnChange()
	return rec.Node, nil
}

// cleanup removes the files and secrets of a node.
func (m *Manager) cleanup(id string) {
	if err := errors.Join(m.o.Secrets.DeleteInternal(setupKey(id)), os.RemoveAll(m.dir(id))); err != nil {
		m.o.Logger.Warn("remove cloud node files", "node", id, "error", err)
	}
}

// OwnsHost reports whether a connected host is a cloud node, which goes away with its machine only.
func (m *Manager) OwnsHost(host string) bool {
	id, ok := strings.CutPrefix(host, "cloud-")
	if !ok {
		return false
	}
	m.mu.RLock()
	_, owned := m.nodes[id]
	m.mu.RUnlock()
	return owned
}

// find returns a node by ID or name.
func (m *Manager) find(ref string) (*node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := m.nodes[ref]; n != nil {
		return n, nil
	}
	var found *node
	for _, n := range m.nodes {
		if ref != "" && n.rec.Node.Spec.Name == ref {
			if found != nil {
				return nil, fmt.Errorf("more than one node is called %q; use the ID", ref)
			}
			found = n
		}
	}
	if found == nil {
		return nil, fmt.Errorf("there is no cloud node %q", ref)
	}
	return found, nil
}

// Destroy starts the destruction of a node, or drops one whose machine is gone. It refuses while the node has work, unless forced.
func (m *Manager) Destroy(ctx context.Context, req protocol.CloudDestroyRequest) error {
	n, err := m.find(req.NodeID)
	if err != nil {
		return err
	}
	rec := m.record(n)
	switch rec.Node.Phase {
	case protocol.CloudNodeFailed:
		return m.drop(n)
	case protocol.CloudNodeDestroying:
		if !req.Forget {
			return nil
		}
		if rec.Node.Error == "" {
			return errors.New("the node is being destroyed and nothing has gone wrong yet; wait for it")
		}
		n.stop()
		if err := m.drop(n); err != nil {
			return err
		}
		m.event(protocol.HookCloudDestroyFailed, rec.Node, protocol.HookCloud{Error: "It was forgotten before the provider said that its machine is gone: " + rec.Node.Error})
		return nil
	case protocol.CloudNodePaused:
		if !req.Force {
			return errors.New("the node is stopped until the budget allows it to go on, and holds work that was not finished or pushed; destroy it by force if that does not matter")
		}
	case protocol.CloudNodeReady:
		if req.Forget {
			return errors.New("destroy the node first; only a node that cannot be destroyed can be forgotten")
		}
		if !req.Force {
			n.quiet.Lock()
			defer n.quiet.Unlock()
			if err := m.quiesce(ctx, n, func(a protocol.CloudActivity) error {
				if len(a.Working) > 0 {
					return fmt.Errorf("the node is working (%s); wait, or destroy it by force", strings.Join(a.Working, ", "))
				}
				if len(a.Unsaved) > 0 {
					return fmt.Errorf("the node holds work that exists nowhere else (%s); push it, or destroy the node by force", strings.Join(a.Unsaved, ", "))
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	return m.condemn(n, "")
}

// quiesce holds new work on a node, checks that it is quiet and leaves the hold in place if so. The hold ends by itself on a node that is not destroyed after all.
func (m *Manager) quiesce(ctx context.Context, n *node, check func(protocol.CloudActivity) error) error {
	id := m.record(n).Node.HostID
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// Ask first: preparing a restart ends in a refusal only after a wait.
	ask := func() error {
		var a protocol.CloudActivity
		if err := m.o.Hosts.Call(ctx, id, protocol.MsgCloudActivityReq, nil, &a); err != nil {
			return fmt.Errorf("the node cannot be asked whether it is working; destroy it by force if it does not matter: %w", err)
		}
		return check(a)
	}
	if err := ask(); err != nil {
		return err
	}
	var held protocol.DaemonPrepareRestartResponse
	if err := m.o.Hosts.Call(ctx, id, protocol.MsgDaemonPrepareRestartReq, protocol.DaemonPrepareRestartRequest{Deadline: time.Now().Add(5 * time.Second)}, &held); err != nil {
		return fmt.Errorf("the node did not stop taking new work: %w", err)
	}
	if !held.Ready {
		return errors.New("the node has just started to work")
	}
	err := ask()
	if err != nil {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
		defer cancel()
		if err := m.o.Hosts.Call(release, id, protocol.MsgDaemonPrepareRestartCancelReq, nil, nil); err != nil {
			m.o.Logger.Warn("release cloud node", "node", id, "error", err)
		}
	}
	return err
}

// condemn moves a node to its destruction; failure is why, if the user did not ask for it.
func (m *Manager) condemn(n *node, failure string) error {
	err := m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.Detail, rec.Node.Error = protocol.CloudNodeDestroying, "", failure
		rec.Failure = failure
	})
	if errors.Is(err, errDestroying) {
		return nil
	}
	if err == nil {
		n.stop()
	}
	return err
}

func (m *Manager) record(n *node) store.CloudNodeRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return n.rec
}

// change saves a change of a node before it takes effect. Once the node is to be destroyed, only its destruction changes it.
func (m *Manager) change(n *node, fn func(*store.CloudNodeRecord)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changeLocked(n, fn)
}

func (m *Manager) changeLocked(n *node, fn func(*store.CloudNodeRecord)) error {
	return m.saveLocked(n, func(rec *store.CloudNodeRecord) error {
		if rec.Node.Phase == protocol.CloudNodeDestroying {
			return errDestroying
		}
		fn(rec)
		return nil
	})
}

func (m *Manager) save(n *node, fn func(*store.CloudNodeRecord) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveLocked(n, fn)
}

func (m *Manager) saveLocked(n *node, fn func(*store.CloudNodeRecord) error) error {
	if m.nodes[n.rec.Node.ID] != n {
		return errors.New("the node is gone")
	}
	rec := n.rec
	if err := fn(&rec); err != nil {
		return err
	}
	if rec == n.rec {
		return nil
	}
	// First, so that no machine is requested whose cost is not written down.
	if err := m.o.Store.SetCloudRate(rec.Node.ID, rec.Node.Spec.Provider, time.Now(), rate(m.o.Pool(), rec)); err != nil {
		return fmt.Errorf("save what the node costs: %w", err)
	}
	if err := m.o.Store.SaveCloudNode(rec); err != nil {
		return err
	}
	n.rec = rec
	m.o.OnChange()
	return nil
}

// drop forgets a node.
func (m *Manager) drop(n *node) error {
	m.mu.Lock()
	id := n.rec.Node.ID
	// The cost ends first: once the node is forgotten, nothing would end it any more.
	err := m.o.Store.SetCloudRate(id, n.rec.Node.Spec.Provider, time.Now(), 0)
	if err == nil {
		err = m.o.Store.DeleteCloudNode(id)
	}
	if err == nil {
		delete(m.nodes, id)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if err := m.o.Hosts.Remove(hostID(id)); err != nil {
		m.o.Logger.Warn("remove cloud node host", "node", id, "error", err)
	}
	m.cleanup(id)
	m.o.OnChange()
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// drive takes a node through its life.
func (m *Manager) drive(n *node) {
	defer n.stop()
	rec := m.record(n)
	id := rec.Node.ID
	told := false
	for n.step.Err() == nil {
		switch m.record(n).Node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			if err := m.bringUp(n); err != nil && n.step.Err() == nil {
				m.o.Logger.Warn("cloud node did not come up", "node", id, "error", err)
				if m.record(n).Node.Pool {
					m.mu.Lock()
					m.growWhy, m.growAfter = "the last node did not come up: "+err.Error(), time.Now().Add(growBackoff)
					m.mu.Unlock()
				}
				failed := protocol.HookCloud{Step: "setup", Error: err.Error(), Fatal: !m.record(n).Prepared}
				if step := new(stepError); errors.As(err, &step) {
					failed.Step = step.step
				}
				// A node that was stopped is started again and again.
				if failed.Fatal || !told {
					m.event(protocol.HookCloudStepFailed, rec.Node, failed)
				}
				told = true
				if m.record(n).Prepared {
					// It holds work from before it was stopped, which is not destroyed for a machine that is slow to start.
					m.detail(n, "It could not be started again: "+err.Error())
					if m.overBudget() {
						m.hold(n, protocol.CloudActivity{Working: []string{"what it was stopped with"}})
						continue
					}
					if sleep(n.step, lostInterval) != nil {
						break
					}
					continue
				}
				m.mustCondemn(n, err.Error())
			}
		case protocol.CloudNodeReady:
			told = false
			m.watch(n)
		case protocol.CloudNodePaused:
			m.waitForBudget(n)
		default:
			n.stop()
		}
	}
	if m.ctx.Err() == nil && m.record(n).Node.Phase == protocol.CloudNodeDestroying {
		m.destroy(n)
	}
}

// mustCondemn repeats condemn until it is saved: a machine that nothing leads to destruction would cost money for good.
func (m *Manager) mustCondemn(n *node, failure string) {
	for {
		err := m.condemn(n, failure)
		if err == nil {
			return
		}
		m.o.Logger.Error("save cloud node", "node", hostID(m.record(n).Node.ID), "error", err)
		if sleep(n.step, checkInterval) != nil {
			return
		}
	}
}

func (m *Manager) request(rec store.CloudNodeRecord) Request {
	return Request{NodeID: rec.Node.ID, Spec: rec.Node.Spec, Arch: rec.Node.Arch, Image: rec.Image}
}

// signedOut begins the note about a node without its EveryAPI token, which is tried again when the node goes on after a stop.
const signedOut = "The node is not signed in to EveryAPI: "

// bringUp takes a node from its approval to ready. Every step can be repeated, since a restart of the daemon begins the one it interrupted again.
func (m *Manager) bringUp(n *node) error {
	ctx := n.step
	rec := m.record(n)
	id := rec.Node.ID
	p, err := m.provider(rec.Node.Spec.Provider)
	if err != nil {
		return err
	}
	if rec.Node.Phase == protocol.CloudNodeCreating {
		if err := m.create(ctx, n, p); err != nil {
			return failedStep("create the machine", fmt.Errorf("the machine could not be created: %w", err))
		}
		m.event(protocol.HookCloudCreated, rec.Node, protocol.HookCloud{})
	}
	if m.record(n).Node.Phase == protocol.CloudNodeBooting {
		if err := m.boot(ctx, n, p); err != nil {
			return failedStep("start the machine", err)
		}
	}
	rec = m.record(n)
	target, err := nodeTarget(m.dir(id), rec.Node.Address)
	if err != nil {
		return err
	}
	if rec.Provision != "" && !rec.ProvisionDone {
		if err := m.provision(ctx, n, target); err != nil {
			return failedStep("install the tools", fmt.Errorf("the tools of the image %s could not be installed: %w", rec.Provision, err))
		}
	}
	// A node without the token still runs what needs no EveryAPI, so this does not end it.
	var notes []string
	lacks := func(step string, more ...string) {
		if len(more) > 0 {
			notes = append(notes, more...)
		}
		if len(more) > 0 && ctx.Err() == nil {
			m.event(protocol.HookCloudStepFailed, rec.Node, protocol.HookCloud{Step: step, Error: strings.Join(more, " ")})
		}
	}
	if rec.TokenQuotaUSD > 0 && !rec.TokenDone {
		if err := m.signIn(ctx, n, target); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			m.o.Logger.Warn("cloud node without EveryAPI", "node", id, "error", err)
			lacks("sign in to EveryAPI", signedOut+err.Error()+".")
		}
	}
	pool := m.o.Pool()
	repos := nodeRepos(rec.Node.Spec, pool)
	if !rec.Prepared {
		lacks("open the repositories", m.openRepos(ctx, n, target, pool, repos)...)
	}
	if !rec.SetupDone {
		if err := m.setup(ctx, n, target); err != nil {
			return failedStep("run the setup script", fmt.Errorf("the setup script failed: %w", err))
		}
	}
	installCtx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	if err := m.o.Install(installCtx, target, func(line string) { m.detail(n, line) }); err != nil {
		return failedStep("install Kaji", fmt.Errorf("kaji could not be installed: %w", err))
	}
	m.detail(n, "Connecting to the node's daemon")
	if err := m.o.Hosts.Add(hostID(id), displayName(rec.Node), target.URI()); err != nil {
		return err
	}
	if err := m.link(ctx, id); err != nil {
		return failedStep("connect to the node", fmt.Errorf("the node's daemon does not answer: %w", err))
	}
	want := wantedProviders(rec, pool)
	if rec.Prepared {
		// It has its projects, and work that exists nowhere else, which a provider that is out of order is no reason to destroy.
		repos, want = nil, nil
		if old := rec.Node.Missing; old != "" && !strings.HasPrefix(old, signedOut) {
			notes = append(notes, old)
		}
	}
	lacks("clone the repositories", m.cloneRepos(ctx, n, repos)...)
	missing, err := m.checkProviders(ctx, n, want)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		// Why there is no sign-in explains why no provider works.
		return failedStep("check the agents", errors.New(strings.Join(append([]string{err.Error() + "."}, notes...), " ")))
	}
	if len(missing) > 0 {
		lacks("check the agents", "Not ready: "+strings.Join(missing, "; ")+".")
	}
	err = m.change(n, func(rec *store.CloudNodeRecord) {
		now := time.Now().UTC()
		rec.Prepared, rec.Node.Missing = true, strings.Join(notes, " ")
		rec.Node.Phase, rec.Node.Detail, rec.Node.ReadyAt, rec.Node.IdleSince, rec.CheckedAt = protocol.CloudNodeReady, "", &now, &now, now
	})
	if err == nil {
		m.event(protocol.HookCloudReady, m.record(n).Node, protocol.HookCloud{})
	}
	return err
}

// stepError is a failure that ends the setup of a node, with the step it happened in.
type stepError struct {
	step string
	error
}

func (e *stepError) Unwrap() error { return e.error }

func failedStep(step string, err error) error { return &stepError{step, err} }

// event tells OnEvent about a node; more has what the event adds.
func (m *Manager) event(eventType string, n protocol.CloudNode, more protocol.HookCloud) {
	if m.o.OnEvent == nil {
		return
	}
	more.Provider, more.NodeID, more.Name, more.Region, more.InstanceType, more.Missing = n.Spec.Provider, n.ID, displayName(n), n.Spec.Region, n.Spec.InstanceType, n.Missing
	more.Price, more.Pool = &n.Price, n.Pool
	if n.Phase == protocol.CloudNodeReady {
		more.HostID = n.HostID
	}
	m.o.OnEvent(eventType, more)
}

// detail shows progress; it is not worth failing for.
func (m *Manager) detail(n *node, text string) {
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.Node.Detail = text }); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Warn("save cloud node", "error", err)
	}
}

func (m *Manager) create(ctx context.Context, n *node, p Provider) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	rec := m.record(n)
	req := m.request(rec)
	var err error
	if req.UserData, req.PublicKey, err = userData(m.dir(rec.Node.ID)); err != nil {
		return err
	}
	var machine *Machine
	if !rec.RequestedAt.IsZero() {
		if machine, err = p.Find(ctx, req); err != nil {
			return err
		}
	}
	if machine == nil {
		// Saved first, so that a machine from a request whose answer is lost is looked for and destroyed.
		if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.RequestedAt = time.Now().UTC() }); err != nil {
			return err
		}
		err := p.Create(ctx, req)
		// Again, because the client retries for minutes and its last try can be the one that arrived: the time for which a machine may be missing from the list counts from then. A node that is to be destroyed meanwhile needs it most.
		saved := m.save(n, func(rec *store.CloudNodeRecord) error {
			rec.RequestedAt = time.Now().UTC()
			return nil
		})
		if err = errors.Join(err, saved); err != nil {
			return err
		}
	}
	return m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.Detail = protocol.CloudNodeBooting, "Waiting for the machine's address"
	})
}

// readyScript waits for cloud-init, which installs the packages the node needs. Status 2 is a recoverable error, such as a mirror that did not answer at first.
const readyScript = `cloud-init status --wait >/dev/null 2>&1
code=$?
if [ "$code" -ne 0 ] && [ "$code" -ne 2 ]; then cloud-init status --long; exit 1; fi
git --version`

func (m *Manager) boot(ctx context.Context, n *node, p Provider) error {
	ctx, cancel := context.WithTimeout(ctx, bootTimeout)
	defer cancel()
	rec := m.record(n)
	var last error
	late := func() error {
		if last == nil {
			last = errors.New("it has no public address")
		}
		return fmt.Errorf("the machine was not ready after %s: %w", bootTimeout, last)
	}
	address := ""
	for address == "" {
		machine, err := p.Find(ctx, m.request(rec))
		switch {
		case err != nil:
			if ctx.Err() == nil {
				last = err
			}
		case machine == nil:
			if time.Since(rec.RequestedAt) > listedAfter {
				return errors.New("the provider accepted the request but lists no machine")
			}
		case machine.Failure != "":
			return errors.New(machine.Failure)
		default:
			address, last = machine.Address, nil
			if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.Seen = true }); err != nil {
				return err
			}
		}
		if address == "" && sleep(ctx, pollInterval) != nil {
			return late()
		}
	}
	dir := m.dir(rec.Node.ID)
	if err := writeKnownHosts(dir, address); err != nil {
		return err
	}
	target, err := nodeTarget(dir, address)
	if err != nil {
		return err
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Address, rec.Node.Detail = address, "Waiting for the machine to start"
	}); err != nil {
		return err
	}
	for {
		_, err := m.o.Run(ctx, target, readyScript)
		if err == nil {
			break
		}
		var script *sshtunnel.ScriptError
		if errors.As(err, &script) {
			return fmt.Errorf("the machine did not start properly: %w", err)
		}
		// While it boots, a machine refuses connections, and then logins until cloud-init has written the keys.
		if ctx.Err() == nil {
			last = err
		}
		if sleep(ctx, pollInterval) != nil {
			return late()
		}
	}
	return m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.Detail = protocol.CloudNodeInstalling, ""
	})
}

// fileScript returns a script that writes content to a file and runs command with it as $f, so that a command in it that reads its input does not swallow the rest. The content is a here-document, because an argument could not hold a script of this size.
func fileScript(content, command string) string {
	return "umask 077\nf=$(mktemp) || exit 1\ntrap 'rm -f \"$f\"' EXIT\nbase64 -d >\"$f\" <<'KAJI_SETUP'\n" + wrap(base64.StdEncoding.EncodeToString([]byte(content))) + "KAJI_SETUP\n" + command + " </dev/null\n"
}

// provision installs the tools that an image would have had.
func (m *Manager) provision(ctx context.Context, n *node, target sshtunnel.Target) error {
	layer := m.record(n).Provision
	m.detail(n, "Installing the tools of the image "+layer)
	if err := m.install(ctx, target, provisionLayers(layer)...); err != nil {
		return err
	}
	return m.change(n, func(rec *store.CloudNodeRecord) { rec.ProvisionDone = true })
}

// install puts the tools of image layers on a node.
func (m *Manager) install(ctx context.Context, target sshtunnel.Target, layers ...string) error {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	// The account exists already, so what belongs to a user goes into its home folder.
	_, err := m.o.Run(ctx, target, fileScript(provisionScript, `sudo KAJI_SEED="$HOME" bash "$f" install `+strings.Join(layers, " ")))
	return err
}

// tokenName names the EveryAPI token and the deploy keys of a node.
func tokenName(id string) string { return "kaji-node-" + id }

// signIn gives a new node its own EveryAPI token, once. It goes over SSH, because programs on the machine can read the user data at any time, and it is stored on the node only.
func (m *Manager) signIn(ctx context.Context, n *node, target sshtunnel.Target) error {
	rec := m.record(n)
	m.detail(n, "Signing in to EveryAPI")
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	// Ends the token of an attempt that was interrupted, and shows that the account can be used: from here on, the node stays listed until its token is revoked.
	if err := m.o.Tokens.Revoke(ctx, tokenName(rec.Node.ID)); err != nil {
		return err
	}
	// Saved first, so that a token from a request whose answer is lost is revoked with the node.
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.TokenRequested = true }); err != nil {
		return err
	}
	token, err := m.o.Tokens.Issue(ctx, tokenName(rec.Node.ID), rec.Node.Address, rec.TokenQuotaUSD)
	if err != nil {
		return err
	}
	script, err := tokenScript(token)
	if err != nil {
		return err
	}
	if _, err := m.o.Run(ctx, target, script); err != nil {
		// What a tool prints about a key could contain it.
		return errors.New(strings.ReplaceAll(err.Error(), token.Key, "[key]"))
	}
	return m.change(n, func(rec *store.CloudNodeRecord) { rec.TokenDone = true })
}

// revokeToken ends the EveryAPI token of a node that is to be destroyed.
func (m *Manager) revokeToken(n *node) error {
	rec := m.record(n)
	if !rec.TokenRequested || m.o.Tokens == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	if err := m.o.Tokens.Revoke(ctx, tokenName(rec.Node.ID)); err != nil {
		return fmt.Errorf("the EveryAPI token %s could not be revoked: %w", tokenName(rec.Node.ID), err)
	}
	return m.save(n, func(rec *store.CloudNodeRecord) error {
		rec.TokenRequested = false
		return nil
	})
}

// setup runs the user's script.
func (m *Manager) setup(ctx context.Context, n *node, target sshtunnel.Target) error {
	id := m.record(n).Node.ID
	script, ok, err := m.o.Secrets.GetInternal(setupKey(id))
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("it is no longer there")
	}
	m.detail(n, "Running the setup script")
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	if _, err := m.o.Run(ctx, target, fileScript(script, `bash "$f"`)); err != nil {
		return err
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.SetupDone = true }); err != nil {
		return err
	}
	return m.o.Secrets.DeleteInternal(setupKey(id))
}

// wrap breaks base64 into lines.
func wrap(s string) string {
	if len(s) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s) + (len(s)+75)/76)
	for i := 0; i < len(s); i += 76 {
		end := min(i+76, len(s))
		b.WriteString(s[i:end])
		b.WriteByte('\n')
	}
	return b.String()
}

// link waits until the node answers over the connection placement uses.
func (m *Manager) link(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, linkTimeout)
	defer cancel()
	for {
		_, err := m.activity(ctx, id)
		if err == nil {
			return nil
		}
		if sleep(ctx, pollInterval) != nil {
			return err
		}
	}
}

func (m *Manager) activity(ctx context.Context, id string) (protocol.CloudActivity, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var a protocol.CloudActivity
	return a, m.o.Hosts.Call(ctx, hostID(id), protocol.MsgCloudActivityReq, nil, &a)
}

// watch destroys a ready node once it was idle for long enough, and notices when its machine is gone.
func (m *Manager) watch(n *node) {
	id := m.record(n).Node.ID
	var askedProvider time.Time
	missing := 0
	for sleep(n.step, checkInterval) == nil {
		a, err := m.activity(n.step, id)
		if n.step.Err() != nil {
			return
		}
		if err != nil {
			// Not idle: it may be working behind a broken connection.
			m.detail(n, "The node does not answer: "+err.Error())
			if m.record(n).Node.Pool && m.overBudget() {
				if m.hold(n, protocol.CloudActivity{Working: []string{"unknown"}}); m.record(n).Node.Phase != protocol.CloudNodeReady {
					return
				}
			}
			if time.Since(askedProvider) < lostInterval {
				continue
			}
			askedProvider = time.Now()
			rec := m.record(n)
			p, err := m.provider(rec.Node.Spec.Provider)
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(n.step, callTimeout)
			machine, err := p.Find(ctx, m.request(rec))
			cancel()
			if err == nil && machine == nil {
				if missing++; missing > 1 {
					m.mustCondemn(n, "the provider no longer lists the machine; it was deleted outside Kaji")
				}
			} else {
				missing = 0
			}
			continue
		}
		missing = 0
		if m.record(n).Node.Pool && m.overBudget() {
			if m.hold(n, a); m.record(n).Node.Phase != protocol.CloudNodeReady {
				return
			}
		}
		m.observe(n, a)
	}
}

// observe updates the idle time of a node with what it answered, and destroys the node when it is due.
func (m *Manager) observe(n *node, a protocol.CloudActivity) {
	now := time.Now().UTC()
	due := false
	err := m.change(n, func(rec *store.CloudNodeRecord) {
		stale := now.Sub(rec.CheckedAt) > staleCheck
		rec.CheckedAt, rec.Node.Detail = now, ""
		if len(a.Working) > 0 {
			rec.Node.IdleSince, rec.Node.Detail = nil, "Working: "+strings.Join(a.Working, ", ")
			return
		}
		if rec.Node.IdleSince == nil || stale {
			rec.Node.IdleSince = &now
		} else if last := now.Add(-time.Duration(a.QuietSeconds) * time.Second); last.After(*rec.Node.IdleSince) {
			rec.Node.IdleSince = &last // something ran between two checks
		}
		if len(a.Unsaved) > 0 {
			rec.Node.Detail = "Kept for work that exists nowhere else: " + strings.Join(a.Unsaved, ", ")
			return
		}
		limit := rec.Node.Spec.IdleMinutes
		due = limit != protocol.CloudIdleNever && now.Sub(*rec.Node.IdleSince) >= time.Duration(limit)*time.Minute
	})
	if err != nil {
		if !errors.Is(err, errDestroying) {
			m.o.Logger.Warn("save cloud node", "error", err)
		}
		return
	}
	if !due {
		return
	}
	n.quiet.Lock()
	defer n.quiet.Unlock()
	err = m.quiesce(n.step, n, func(a protocol.CloudActivity) error {
		if len(a.Working)+len(a.Unsaved) > 0 {
			return errors.New("the node has work again")
		}
		return nil
	})
	if err == nil {
		m.o.Logger.Info("destroying idle cloud node", "node", m.record(n).Node.ID)
		err = m.condemn(n, "")
	}
	if err != nil {
		m.o.Logger.Info("idle cloud node kept", "reason", err)
	}
}

// destroy deletes the machine and does not give up before the provider no longer lists it.
func (m *Manager) destroy(n *node) {
	rec := m.record(n)
	id := rec.Node.ID
	// First, so that nothing is placed there any more.
	if err := m.o.Hosts.Remove(hostID(id)); err != nil {
		m.o.Logger.Warn("remove cloud node host", "node", id, "error", err)
	}
	tries := 0
	for delay := destroyRetry; ; delay = min(delay*2, destroyRetryMax) {
		// Before the machine, but a token or key that cannot be revoked does not keep the machine and its cost.
		tokenErr := errors.Join(m.revokeToken(n), m.removeDeployKeys(n))
		gone, err := m.destroyOnce(rec)
		if m.ctx.Err() != nil {
			return
		}
		waiting := "Waiting for the provider to delete the machine"
		if err == nil && gone {
			waiting = "The machine is gone"
			// Without a request there is no machine, so nothing is counted or looked for any more while the keys cannot be revoked.
			err = m.save(n, func(r *store.CloudNodeRecord) error {
				r.RequestedAt, rec.RequestedAt = time.Time{}, time.Time{}
				return nil
			})
			if err == nil && tokenErr == nil {
				err = m.finish(n)
			}
			if err == nil && tokenErr == nil {
				m.event(protocol.HookCloudDestroyed, rec.Node, protocol.HookCloud{Error: rec.Failure})
				return
			}
		}
		err = errors.Join(err, tokenErr)
		message := ""
		if err != nil {
			message = err.Error()
			m.o.Logger.Warn("destroy cloud node", "node", id, "error", err)
			if tries++; tries == destroyFailures {
				m.event(protocol.HookCloudDestroyFailed, rec.Node, protocol.HookCloud{Error: message})
			}
		}
		if err := m.save(n, func(rec *store.CloudNodeRecord) error {
			rec.Node.Error, rec.Node.Detail = message, waiting
			return nil
		}); err != nil {
			m.o.Logger.Warn("save cloud node", "node", id, "error", err)
		}
		if sleep(m.ctx, delay) != nil {
			return
		}
		m.mu.Lock()
		forgotten := m.nodes[id] != n
		m.mu.Unlock()
		if forgotten {
			return
		}
	}
}

func (m *Manager) destroyOnce(rec store.CloudNodeRecord) (gone bool, err error) {
	if rec.RequestedAt.IsZero() {
		return true, nil
	}
	p, err := m.provider(rec.Node.Spec.Provider)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(m.ctx, requestTimeout)
	defer cancel()
	if err := p.Destroy(ctx, m.request(rec)); err != nil {
		return false, err
	}
	machine, err := p.Find(ctx, m.request(rec))
	if err != nil || machine != nil {
		return false, err
	}
	return rec.Seen || time.Since(rec.RequestedAt) > listedAfter, nil
}

// finish ends a node whose machine is gone. One that failed stays listed with the reason.
func (m *Manager) finish(n *node) error {
	rec := m.record(n)
	if rec.Failure == "" {
		return m.drop(n)
	}
	m.cleanup(rec.Node.ID)
	return m.save(n, func(rec *store.CloudNodeRecord) error {
		rec.Node.Phase, rec.Node.Error, rec.Node.Detail, rec.Node.HostID = protocol.CloudNodeFailed, rec.Failure, "", ""
		return nil
	})
}
