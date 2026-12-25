//go:build !js

package server

import (
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireLiveUsage points the usage sources that start local CLIs (Muse, Antigravity) at the configured executables, and merges account usage that running sessions observe into the usage cache and pushes the updated snapshot to every client, so the Usage view and sidebar summary refresh without polling the vendor endpoints. The session manager reads the cached windows back to find when a usage limit resets, and the auto-compact setting to decide when a session compacts its context.
func (d *Daemon) wireLiveUsage() {
	providerByCommand := map[string]string{"muse": "muse", "agy": "antigravity"}
	d.usage.SetBinaryLookup(func(name string) string {
		return d.cfgMgr.Config().Providers[providerByCommand[name]].BinaryPath
	})
	d.sessions.SetUsageObserver(func(_ string, obs usage.Observation) {
		if snap, ok := d.usage.Observe(obs); ok {
			d.broadcastSessionEvent(protocol.MsgUsageUpdateEvent, snap)
		}
	})
	d.sessions.SetUsageWindows(d.usage.Windows)
	d.sessions.SetUsageLimitAutoResume(func() bool { return d.cfgMgr.Config().UsageLimitAutoResume })
	d.sessions.SetAutoCompactDefault(func() protocol.AutoCompactConfig { return d.cfgMgr.Config().AutoCompact })
}
