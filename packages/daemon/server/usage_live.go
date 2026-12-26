//go:build !js

package server

import (
	"cmp"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireLiveUsage points the usage sources that start local CLIs (Muse, Antigravity) at the configured executables, and merges account usage that running sessions observe into the usage cache and pushes the updated snapshot to every client, so the Usage view and sidebar summary refresh without polling the vendor endpoints. The session manager reads the cached windows back to find when a usage limit resets, and the auto-compact setting to decide when a session compacts its context.
func (d *Daemon) wireLiveUsage() {
	providerByCommand := map[string]string{"muse": "muse", "agy": "antigravity"}
	d.usage.SetBinaryLookup(func(name string) string {
		return d.cfgMgr.Config().Providers[providerByCommand[name]].BinaryPath
	})
	d.usage.SetAccounts(func() []usage.Account {
		var out []usage.Account
		for id, conf := range d.cfgMgr.Config().Providers {
			if dir := providers.AccountDir(conf); dir != "" && !conf.Disabled {
				out = append(out, usage.Account{Provider: id, Agent: conf.Extends, Label: cmp.Or(conf.Label, id), Dir: dir})
			}
		}
		slices.SortFunc(out, func(a, b usage.Account) int { return cmp.Compare(a.Provider, b.Provider) })
		return out
	})
	d.sessions.SetUsageObserver(func(sessionID string, obs usage.Observation) {
		// An agent reports the usage of the account it is signed in to.
		if s, ok := d.sessions.Get(sessionID); ok && providers.AccountDir(d.cfgMgr.Config().Providers[s.Provider]) != "" {
			obs.Provider = s.Provider
		}
		if snap, ok := d.usage.Observe(obs); ok {
			d.broadcastSessionEvent(protocol.MsgUsageUpdateEvent, snap)
		}
	})
	d.sessions.SetUsageWindows(d.usage.Windows)
	d.sessions.SetUsageLimitAutoResume(func() bool { return d.cfgMgr.Config().UsageLimitAutoResume })
	d.sessions.SetAutoCompactDefault(func() protocol.AutoCompactConfig { return d.cfgMgr.Config().AutoCompact })
}
