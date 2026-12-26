//go:build !js

package cloud

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const day = 24 * time.Hour

// configured returns a provider with the daemon's configuration in place of its built-in defaults.
func (m *Manager) configured(e catalogEntry) (catalogEntry, protocol.CloudProviderConfig) {
	c := m.o.Config()[e.ID]
	if c.Region != "" {
		e.Region = c.Region
	}
	if c.InstanceType != "" {
		e.InstanceType = c.InstanceType
	}
	if len(c.AllowedTypes) > 0 {
		e.AllowedTypes = c.AllowedTypes
	}
	return e, c
}

// allows checks a machine type against the list of the provider; without a list every type may be created.
func (e catalogEntry) allows(machineType string) error {
	if len(e.AllowedTypes) == 0 || slices.Contains(e.AllowedTypes, protocol.CloudAnyType) || slices.Contains(e.AllowedTypes, machineType) {
		return nil
	}
	return fmt.Errorf("%s is not one of the machine types allowed at %s (%s); change cloud.%s.allowed_types with `kaji daemon config set`", machineType, e.Name, strings.Join(e.AllowedTypes, ", "), e.ID)
}

// charge is what a node costs. Only prices in USD count against a budget, because no exchange rate is known here.
func charge(n protocol.CloudNode) (store.CloudCharge, bool) {
	return store.CloudCharge{NodeID: n.ID, Provider: n.Spec.Provider, HourlyUSD: n.Price.Hourly, StartedAt: n.CreatedAt}, n.Price.Known && n.Price.Currency == "USD"
}

// loadCharges reads the charges of earlier runs and brings them in line with the nodes. It needs m.mu.
func (m *Manager) loadCharges(now time.Time) error {
	list, err := m.o.Store.ListCloudCharges(now.Truncate(day))
	if err != nil {
		return err
	}
	for _, c := range list {
		if n := m.nodes[c.NodeID]; c.EndedAt.IsZero() && (n == nil || n.rec.Node.Phase == protocol.CloudNodeFailed) {
			// The daemon stopped before the node was saved, so its machine was never requested.
			c.EndedAt = c.StartedAt
			if err := m.o.Store.SaveCloudCharge(c); err != nil {
				return err
			}
		}
		m.charges[c.NodeID] = c
	}
	for id, n := range m.nodes {
		c, counts := charge(n.rec.Node)
		if _, ok := m.charges[id]; ok || !counts || n.rec.Node.Phase == protocol.CloudNodeFailed {
			continue
		}
		// A node of a version that kept no charges.
		if err := m.o.Store.SaveCloudCharge(c); err != nil {
			return err
		}
		m.charges[id] = c
	}
	m.charged = true
	return nil
}

// endCharge stops counting a node whose machine is gone.
func (m *Manager) endCharge(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.charges[id]
	if !ok || !c.EndedAt.IsZero() {
		return nil
	}
	c.EndedAt = time.Now().UTC()
	if err := m.o.Store.SaveCloudCharge(c); err != nil {
		return err
	}
	m.charges[id] = c
	return nil
}

// spending returns what the machines of one provider have cost in the UTC day so far, and what those that exist cost per hour. It needs m.mu.
func (m *Manager) spending(provider string, now time.Time) (spent, hourly float64) {
	today := now.UTC().Truncate(day)
	for id, c := range m.charges {
		if !c.EndedAt.IsZero() && c.EndedAt.Before(today) {
			delete(m.charges, id)
			continue
		}
		if c.Provider != provider {
			continue
		}
		from, to := c.StartedAt, now
		if from.Before(today) {
			from = today
		}
		if c.EndedAt.IsZero() {
			hourly += c.HourlyUSD
		} else {
			to = c.EndedAt
		}
		spent += max(to.Sub(from).Hours(), 0) * c.HourlyUSD
	}
	return spent, hourly
}

// reserved is what a day costs if the machines that exist run to its end.
func reserved(spent, hourly float64, now time.Time) float64 {
	return spent + hourly*(day-now.UTC().Sub(now.UTC().Truncate(day))).Hours()
}

// budget describes the budget of one provider, or returns nil when the charges could not be read: a sum without them would be too low. It needs m.mu.
func (m *Manager) budget(provider string, c protocol.CloudProviderConfig, now time.Time) *protocol.CloudBudget {
	if !m.charged {
		return nil
	}
	spent, hourly := m.spending(provider, now)
	b := &protocol.CloudBudget{DailyUSD: c.DailyBudget(), SpentUSD: spent, ReservedUSD: reserved(spent, hourly, now)}
	for _, n := range m.nodes {
		if _, counts := charge(n.rec.Node); !counts && n.rec.Node.Spec.Provider == provider && n.rec.Node.Phase != protocol.CloudNodeFailed {
			b.Uncounted++
		}
	}
	return b
}

// admit checks that a new machine fits into its provider's budget today and on every later day, even if no machine is destroyed. It needs m.mu.
func (m *Manager) admit(n protocol.CloudNode, e catalogEntry, c protocol.CloudProviderConfig, now time.Time) error {
	if !m.charged {
		return errors.New("what the cloud nodes have cost could not be read, so the budget is unknown; see the daemon's log")
	}
	limit := c.DailyBudget()
	cost, counts := charge(n)
	if !counts {
		if limit == 0 {
			return fmt.Errorf("the daily budget for %s is 0", e.Name)
		}
		return nil
	}
	spent, hourly := m.spending(e.ID, now)
	hourly += cost.HourlyUSD
	// The margin absorbs the rounding of the sums.
	if today, full := reserved(spent, hourly, now), hourly*day.Hours(); max(today, full) > limit+1e-9 {
		return fmt.Errorf("the daily budget for %s is %.2f USD, and with this machine its nodes could cost %.2f USD today and %.2f USD on a full day; destroy a node, or raise cloud.%s.daily_budget_usd with `kaji daemon config set`", e.Name, limit, today, full, e.ID)
	}
	return nil
}

// Budgets returns the budgets of the providers that have machines, or had some today.
func (m *Manager) Budgets(now time.Time) []protocol.HookCloud {
	var out []protocol.HookCloud
	for _, e := range catalog {
		e, c := m.configured(e)
		m.mu.Lock()
		b := m.budget(e.ID, c, now)
		m.mu.Unlock()
		if b != nil && (b.SpentUSD > 0 || b.ReservedUSD > 0 || b.Uncounted > 0) {
			out = append(out, protocol.HookCloud{Provider: e.ID, Budget: b})
		}
	}
	return out
}
