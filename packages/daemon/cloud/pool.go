//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	budgetInterval = time.Minute
	imagesInterval = time.Hour
	// budgetReserve is how far ahead of the daily cap the nodes are stopped, since each looks once per budgetInterval and stopping takes a while.
	budgetReserve = 5 * time.Minute
	// budgetAhead is how much running time has to be left in the day's budget for a node to be worth starting.
	budgetAhead = time.Hour

	growTimeout = 3 * time.Minute
	// growBackoff follows a node that failed, budgetBackoff one that the budget did not cover.
	growBackoff   = 10 * time.Minute
	budgetBackoff = time.Minute
	// waitingFor is how long work that waits is remembered after it last asked for a node.
	waitingFor = 15 * time.Second
	alertedKey = "cloud.alerted"
	// settling is how long a node that became ready still counts as on its way, until placement has seen it and given it the work it was made for.
	settling = 30 * time.Second
)

// Imager is a provider that can tell which node images the account stores, since those cost money too.
type Imager interface {
	Images(ctx context.Context, region string, configured []string) ([]StoredImage, error)
}

// StoredImage is one image. GB is the size of its disks, which is the most its snapshots can take.
type StoredImage struct {
	ID string
	GB int
}

// notAllowed reports why the pool's list of machine types does not cover a node.
func notAllowed(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) string {
	listed, ok := pool.Types[spec.InstanceType]
	switch {
	case !pool.Enabled:
		return "the pool is off; `kaji cloud pool enable` approves its machine types and budget once"
	case spec.Provider != pool.Provider || spec.Region != pool.Region:
		return fmt.Sprintf("the pool covers %s in %s only", pool.Provider, pool.Region)
	case !ok:
		return spec.InstanceType + " is not in cloud_pool.types"
	case price.Known && price.Currency != usd:
		return "its price is in " + price.Currency + ", and the budget is in US dollars"
	case price.Known && price.Hourly > listed*1.001:
		return fmt.Sprintf("it costs %s USD per hour, more than the %s in cloud_pool.types", protocol.FormatUSD(price.Hourly), protocol.FormatUSD(listed))
	}
	return ""
}

// coversLocked reports why the pool may not create a node, or "". It needs m.mu.
func (m *Manager) coversLocked(pool protocol.CloudPool, spec protocol.CloudNodeSpec, price protocol.CloudPrice) (string, error) {
	if why := notAllowed(pool, spec, price); why != "" {
		return why, nil
	}
	b, err := m.budgetLocked(pool.Provider, time.Now())
	if err != nil {
		return "", err
	}
	return b.admitsNode(pool, spec, price), nil
}

// poolStatus needs m.mu.
func (m *Manager) poolStatus() protocol.CloudPoolStatus {
	pool := m.o.Pool()
	st := protocol.CloudPoolStatus{Enabled: pool.Enabled, Provider: pool.Provider, DailyAlertUSD: pool.DailyAlertUSD, HourlyCapUSD: pool.HourlyCapUSD}
	if !pool.Enabled {
		return st
	}
	b, err := m.budgetLocked(pool.Provider, time.Now())
	if err != nil {
		st.Blocked = err.Error()
		return st
	}
	spec := protocol.CloudNodeSpec{Provider: pool.Provider, DiskGB: pool.DiskGB}
	price := protocol.CloudPrice{Known: true, Hourly: pool.Types[pool.DefaultType], Currency: usd}
	if st.Blocked = b.admitsNode(pool, spec, price); st.Blocked == "" && time.Now().Before(m.growAfter) {
		st.Blocked = m.growWhy
	}
	return st
}

// govern keeps the size of the stored images and reports once a day that the budget is running out.
func (m *Manager) govern() {
	var asked time.Time
	for {
		if time.Since(asked) >= imagesInterval {
			asked = time.Now()
			m.countImages()
		}
		m.alert()
		if sleep(m.ctx, budgetInterval) != nil {
			return
		}
	}
}

func (m *Manager) countImages() {
	pool := m.o.Pool()
	p, err := m.provider(pool.Provider)
	if err != nil {
		return // no credentials, so no images either
	}
	imager, ok := p.(Imager)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	images, err := imager.Images(ctx, pool.Region, slices.Sorted(maps.Values(m.o.Config()[pool.Provider].Images)))
	if err != nil {
		if m.ctx.Err() == nil {
			m.o.Logger.Warn("list node images", "error", err)
		}
		return
	}
	gb := 0
	for _, i := range images {
		gb += i.GB
	}
	m.mu.Lock()
	m.images, m.imagesGB = len(images), gb
	m.mu.Unlock()
}

func (m *Manager) alert() {
	pool := m.o.Pool()
	m.mu.Lock()
	b := m.budgetStatus(pool.Provider, m.o.Config()[pool.Provider], time.Now())
	m.mu.Unlock()
	if b == nil || pool.DailyAlertUSD == 0 || b.SpentUSD < pool.DailyAlertUSD {
		return
	}
	today := time.Now().UTC().Format(time.DateOnly)
	if last, _, err := m.o.Secrets.GetInternal(alertedKey); err != nil || last == today {
		return
	}
	if err := m.o.Secrets.SetInternal(alertedKey, today); err != nil {
		m.o.Logger.Warn("save cloud alert", "error", err)
		return
	}
	m.o.Logger.Warn("cloud nodes passed the daily alert", "provider", pool.Provider, "spentUsd", fmt.Sprintf("%.2f", b.SpentUSD), "budgetUsd", b.DailyUSD)
	m.o.OnAlert(*b)
}

// overBudget reports whether the nodes of the pool have to stop now. Those the user approved one by one go on, and what they cost until the end of the day is kept for them.
func (m *Manager) overBudget() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.o.Pool()
	b, err := m.budgetLocked(pool.Provider, time.Now())
	return err == nil && b.ahead(budgetReserve) >= pool.DailyCapUSD
}

// hold stops a ready node of the pool because the budget is used up: one without work or unsaved changes is destroyed, any other is stopped with its disk and goes on later.
func (m *Manager) hold(n *node, a protocol.CloudActivity) {
	rec := m.record(n)
	if len(a.Working)+len(a.Unsaved) == 0 {
		n.quiet.Lock()
		err := m.quiesce(n.step, n, func(a protocol.CloudActivity) error {
			if len(a.Working)+len(a.Unsaved) > 0 {
				return errors.New("the node has work again")
			}
			return nil
		})
		if err == nil {
			err = m.condemn(n, "")
		}
		n.quiet.Unlock()
		if err == nil {
			m.o.Logger.Info("destroying cloud node, as the budget is used up", "node", rec.Node.ID)
		}
		return
	}
	p, err := m.provider(rec.Node.Spec.Provider)
	if err == nil {
		pauser, ok := p.(Pauser)
		if !ok {
			err = errors.New("its provider cannot stop machines")
		} else {
			ctx, cancel := context.WithTimeout(n.step, callTimeout)
			err = pauser.Stop(ctx, m.request(rec))
			cancel()
		}
	}
	if err != nil {
		m.o.Logger.Error("stop cloud node over budget", "node", rec.Node.ID, "error", err)
		return
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.IdleSince = protocol.CloudNodePaused, nil
		rec.Node.Detail = "Stopped because today's budget is used up; it goes on when the budget allows"
	}); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Error("save cloud node", "node", rec.Node.ID, "error", err)
	}
	m.o.Logger.Info("stopped cloud node, as the budget is used up", "node", rec.Node.ID)
}

// waitForBudget returns once a stopped node may run again and its machine was started, or when the node is to be destroyed.
func (m *Manager) waitForBudget(n *node) {
	for sleep(n.step, budgetInterval) == nil {
		rec := m.record(n)
		p, err := m.provider(rec.Node.Spec.Provider)
		if err != nil {
			continue
		}
		pauser, ok := p.(Pauser)
		if !ok {
			return
		}
		if !m.resume(n) {
			continue
		}
		ctx, cancel := context.WithTimeout(n.step, callTimeout)
		err = pauser.Start(ctx, m.request(rec))
		cancel()
		if err == nil {
			return
		}
		// Such as a machine that is still stopping.
		if err := m.change(n, func(r *store.CloudNodeRecord) {
			r.Node.Phase, r.Node.Detail = rec.Node.Phase, "It could not be started: "+err.Error()
		}); err != nil && !errors.Is(err, errDestroying) {
			m.o.Logger.Warn("save cloud node", "node", rec.Node.ID, "error", err)
		}
	}
}

// resume takes the room for a stopped node in the budget, if there is any.
func (m *Manager) resume(n *node) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.o.Pool()
	b, err := m.budgetLocked(pool.Provider, time.Now())
	if err != nil || b.admits(pool, nodeHourly(pool, n.rec.Node.Spec, n.rec.Node.Price)-rate(pool, n.rec)) != "" {
		return false
	}
	return m.changeLocked(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.Address, rec.Node.Detail = protocol.CloudNodeBooting, "", "Starting again"
		// The token works from the old address only.
		rec.TokenDone = false
	}) == nil
}

// Want is work that waits for a host.
type Want struct {
	// Key tells one piece of waiting work from another.
	Key string
	// Repo is the address of its repository, Provider the agent provider it needs, if it names one.
	Repo, Provider string
}

// Grow asks for a node for work that no host can take, and is repeated while the work waits. It reports whether one is on its way, and otherwise why not; an empty reason means that the pool is off.
func (m *Manager) Grow(w Want) (coming bool, why string) {
	pool := m.o.Pool()
	if !pool.Enabled {
		return false, ""
	}
	if w.Provider != "" && len(pool.Providers) > 0 && !slices.Contains(pool.Providers, w.Provider) {
		return false, w.Provider + " is not in cloud_pool.providers"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, "the daemon is stopping"
	}
	now := time.Now()
	m.waiting[w.Key] = now
	waiting := 0
	for key, at := range m.waiting {
		if now.Sub(at) > waitingFor {
			delete(m.waiting, key)
		} else {
			waiting++
		}
	}
	nodes := 0
	for _, n := range m.nodes {
		node := n.rec.Node
		if !node.Pool || node.Spec.Exclusive {
			continue
		}
		switch node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			nodes++
		case protocol.CloudNodeReady:
			if node.ReadyAt != nil && now.Sub(*node.ReadyAt) < settling {
				nodes++
			}
		}
	}
	// One at a time, so that each sees what the one before it costs.
	if m.growing || nodes*pool.SessionsPerNode >= waiting {
		return true, ""
	}
	if now.Before(m.growAfter) {
		return nodes > 0, m.growWhy
	}
	m.growing = true
	m.wg.Go(func() { m.grow(w, pool) })
	return true, ""
}

// canSignIn finds out before a machine costs anything whether its agents could be signed in.
func (m *Manager) canSignIn(ctx context.Context, pool protocol.CloudPool) error {
	if m.o.Tokens == nil || m.o.Config()[pool.Provider].EveryAPIQuota() == 0 {
		return nil
	}
	if err := m.o.Tokens.Ready(ctx); err != nil {
		return fmt.Errorf("nodes get EveryAPI tokens from this computer's account, which cannot be used (%w); sign in with `everyapi auth login`", err)
	}
	return nil
}

func (m *Manager) grow(w Want, pool protocol.CloudPool) {
	ctx, cancel := context.WithTimeout(m.ctx, growTimeout)
	defer cancel()
	q, err := protocol.CloudQuote{}, m.canSignIn(ctx, pool)
	if err == nil {
		q, err = m.Quote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Repo: w.Repo, InstanceType: pool.DefaultType}})
	}
	why, wait := "", growBackoff
	switch {
	case err != nil:
		why = err.Error()
	case !q.Covered:
		why, wait = q.NotCovered, budgetBackoff
	default:
		if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true}); err != nil {
			why, wait = err.Error(), budgetBackoff
		}
	}
	m.mu.Lock()
	m.growing = false
	if why != "" {
		m.growWhy, m.growAfter = why, time.Now().Add(wait)
	}
	m.mu.Unlock()
	if why != "" && m.ctx.Err() == nil {
		m.o.Logger.Warn("no cloud node for waiting work", "reason", why)
	}
}

// Placeable reports whether placement may choose a host. A node that is not ready would turn work away, and an exclusive one takes only work that names it.
func (m *Manager) Placeable(host string) bool {
	n := m.byHost(host)
	if n == nil {
		return true
	}
	rec := m.record(n)
	return rec.Node.Phase == protocol.CloudNodeReady && !rec.Node.Spec.Exclusive
}

// Coming describes the pool's nodes that are not ready yet.
func (m *Manager) Coming() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, n := range m.nodes {
		switch node := n.rec.Node; node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			if node.Pool {
				detail := node.Detail
				if detail == "" {
					detail = string(node.Phase)
				}
				out = append(out, displayName(node)+": "+detail)
			}
		}
	}
	slices.Sort(out)
	return strings.Join(out, "; ")
}

func (m *Manager) byHost(host string) *node {
	id, ok := strings.CutPrefix(host, "cloud-")
	if !ok {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nodes[id]
}
