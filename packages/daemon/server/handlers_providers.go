//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const acpLookPathCacheTTL = 5 * time.Second

// handleProviderCatalogRPC serves provider catalog refresh, diagnostics, update checks and updates, provider-native commands, and the ACP preset catalog.
func (d *Daemon) handleProviderCatalogRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSessionPreferencesGetReq:
		raw, err := d.sessionPreferencesRaw()
		d.sendSessionReply(client, protocol.MsgSessionPreferencesGetResp, sm.RequestID, raw, err)
		return true
	case protocol.MsgSessionPreferencesUpdateReq:
		var change protocol.SessionPreferenceChange
		if err := json.Unmarshal(sm.Data, &change); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionPreferencesUpdateResp, sm.RequestID, nil, err)
			return true
		}
		prefs, err := d.sessionPreferences(&change)
		d.sendSessionReply(client, protocol.MsgSessionPreferencesUpdateResp, sm.RequestID, prefs, err)
		return true
	case protocol.MsgProviderVerifyReq:
		var req protocol.ProviderVerifyRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderVerifyResp, sm.RequestID, nil, err)
			return true
		}
		result := metadata.VerifyProvider(ctx, d.providers, req)
		d.sendSessionReply(client, protocol.MsgProviderVerifyResp, sm.RequestID, result, nil)
		return true

	case protocol.MsgProviderRefreshReq:
		var req protocol.ProviderTargetRequest
		_ = json.Unmarshal(sm.Data, &req)
		snap, err := d.providers.RefreshIn(ctx, req.Provider, req.Cwd)
		d.sendSessionReply(client, protocol.MsgProviderRefreshResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgProviderDiagnosticReq:
		var req protocol.ProviderTargetRequest
		_ = json.Unmarshal(sm.Data, &req)
		diag, err := d.providers.Diagnostic(ctx, req.Provider)
		d.sendSessionReply(client, protocol.MsgProviderDiagnosticResp, sm.RequestID, diag, err)
		return true

	case protocol.MsgProviderUpdateCheckReq:
		var req protocol.ProviderTargetRequest
		_ = json.Unmarshal(sm.Data, &req)
		check, err := d.providers.CheckUpdate(ctx, req.Provider, req.Force)
		d.sendSessionReply(client, protocol.MsgProviderUpdateCheckResp, sm.RequestID, check, err)
		return true

	case protocol.MsgProviderUpdateReq:
		var req protocol.ProviderTargetRequest
		_ = json.Unmarshal(sm.Data, &req)
		if req.WhenIdle && d.providerAtWork(req.Provider) {
			d.sendSessionReply(client, protocol.MsgProviderUpdateResp, sm.RequestID, protocol.ProviderUpdateResult{Provider: req.Provider, Busy: true}, nil)
			return true
		}
		res, err := d.providers.UpdateProvider(ctx, req.Provider)
		d.sendSessionReply(client, protocol.MsgProviderUpdateResp, sm.RequestID, res, err)
		return true

	case protocol.MsgProviderCommandsReq:
		var req protocol.ProviderCommandsRequest
		_ = json.Unmarshal(sm.Data, &req)
		cmds, err := d.providers.ListCommands(ctx, req.Provider, req.Cwd)
		d.sendSessionReply(client, protocol.MsgProviderCommandsResp, sm.RequestID, cmds, err)
		return true

	case protocol.MsgSubagentDefinitionsReq:
		var req protocol.SubagentDefinitionsRequest
		_ = json.Unmarshal(sm.Data, &req)
		list, err := d.providers.ListSubagentDefinitions(ctx, req.Provider, req.Cwd)
		d.sendSessionReply(client, protocol.MsgSubagentDefinitionsResp, sm.RequestID, list, err)
		return true

	case protocol.MsgACPCatalogListReq:
		d.sendSessionReply(client, protocol.MsgACPCatalogListResp, sm.RequestID, d.acpCatalog(), nil)
		return true

	case protocol.MsgACPCatalogAddReq:
		var req protocol.ACPCatalogAddRequest
		_ = json.Unmarshal(sm.Data, &req)
		cfg, err := d.addACPCatalogEntry(req.ID)
		d.sendSessionReply(client, protocol.MsgACPCatalogAddResp, sm.RequestID, d.clientConfig(cfg), err)
		return true

	case protocol.MsgProviderAccountAddReq:
		var req protocol.ProviderAccountAddRequest
		_ = json.Unmarshal(sm.Data, &req)
		id, cfg, err := d.addProviderAccount(req.Provider, req.Name)
		d.sendSessionReply(client, protocol.MsgProviderAccountAddResp, sm.RequestID, protocol.ProviderAccountAddResult{Provider: id, Config: d.clientConfig(cfg)}, err)
		return true
	}
	return false
}

// providerSlashCommands returns the provider-native commands for an optional {provider, cwd} commands.list payload.
func (d *Daemon) providerSlashCommands(ctx context.Context, data json.RawMessage) []protocol.SlashCommand {
	var req protocol.ProviderCommandsRequest
	if len(data) == 0 || json.Unmarshal(data, &req) != nil || req.Provider == "" {
		return nil
	}
	cmds, _ := d.providers.ListCommands(ctx, req.Provider, req.Cwd)
	return cmds
}

func (d *Daemon) acpInstalledBins(entries []protocol.ACPCatalogEntry) map[string]bool {
	pathEnv := os.Getenv("PATH")
	now := time.Now()
	d.acpPathMu.Lock()
	if d.acpPathCached != nil && d.acpPathEnv == pathEnv && now.Before(d.acpPathExpires) {
		cached := d.acpPathCached
		d.acpPathMu.Unlock()
		return cached
	}
	d.acpPathMu.Unlock()

	// Deduplicate Command[0] binaries (many presets share npx/uvx/node) and probe PATH in parallel.
	uniqueBins := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for i := range entries {
		if len(entries[i].Command) == 0 || entries[i].Command[0] == "" {
			continue
		}
		bin := entries[i].Command[0]
		if _, ok := seen[bin]; !ok {
			seen[bin] = struct{}{}
			uniqueBins = append(uniqueBins, bin)
		}
	}
	installedSlice := make([]bool, len(uniqueBins))
	if len(uniqueBins) > 0 {
		workers := min(len(uniqueBins), 8)
		if workers == 1 {
			_, err := exec.LookPath(uniqueBins[0])
			installedSlice[0] = err == nil
		} else {
			ch := make(chan int, len(uniqueBins))
			for i := range uniqueBins {
				ch <- i
			}
			close(ch)
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					for idx := range ch {
						_, err := exec.LookPath(uniqueBins[idx])
						installedSlice[idx] = err == nil
					}
				}()
			}
			wg.Wait()
		}
	}
	result := make(map[string]bool, len(uniqueBins))
	for i, bin := range uniqueBins {
		result[bin] = installedSlice[i]
	}

	d.acpPathMu.Lock()
	d.acpPathEnv = pathEnv
	d.acpPathExpires = now.Add(acpLookPathCacheTTL)
	d.acpPathCached = result
	d.acpPathMu.Unlock()
	return result
}

func (d *Daemon) acpCatalog() []protocol.ACPCatalogEntry {
	cfg := d.cfgMgr.Config()
	entries := providers.ACPCatalog()
	installed := d.acpInstalledBins(entries)

	var customAdded map[string]struct{}
	if len(cfg.CustomACP) > 0 {
		customAdded = make(map[string]struct{}, len(cfg.CustomACP))
		for _, c := range cfg.CustomACP {
			customAdded[c.ID] = struct{}{}
		}
	}

	for i := range entries {
		e := &entries[i]
		if len(e.Command) > 0 && e.Command[0] != "" {
			e.Installed = installed[e.Command[0]]
		}
		if e.Plugin != "" {
			e.Added = d.plugins.IsEnabled(e.Plugin)
			continue
		}
		if _, ok := cfg.Providers[e.ID]; ok {
			e.Added = true
		} else if customAdded != nil {
			if _, ok := customAdded[e.ID]; ok {
				e.Added = true
			}
		}
	}
	return entries
}

// addACPCatalogEntry writes an `extends: acp` profile for the preset (or enables its bundled plugin) and re-registers providers.
func (d *Daemon) addACPCatalogEntry(id string) (protocol.DaemonConfig, error) {
	entry, ok := providers.FindACPCatalogEntry(id)
	if !ok {
		return protocol.DaemonConfig{}, fmt.Errorf("unknown ACP preset %q", id)
	}
	if entry.Plugin != "" {
		if _, err := d.plugins.SetEnabled(entry.Plugin, true); err != nil {
			return protocol.DaemonConfig{}, err
		}
		d.plugins.SyncProviders(d.providers, d.cfgMgr.Config())
		return d.cfgMgr.Config(), nil
	}
	if providers.IsBuiltinProvider(entry.ID) {
		return protocol.DaemonConfig{}, fmt.Errorf("%s is already a built-in provider", entry.Title)
	}
	saved, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		if c.Providers == nil {
			c.Providers = make(map[string]protocol.ProviderUserConf)
		}
		conf := c.Providers[entry.ID]
		conf.Extends = cmp.Or(entry.Extends, "acp")
		conf.Label = entry.Title
		conf.Description = entry.Description
		conf.Command = entry.Command
		conf.Disabled = false
		if len(entry.Env) > 0 {
			conf.Env = providers.MergeEnv(conf.Env, entry.Env)
		}
		if len(entry.Options) > 0 {
			conf.Options = providers.MergeProviderOptions(entry.Options, conf.Options)
		}
		c.Providers[entry.ID] = conf
	})
	if err != nil {
		return protocol.DaemonConfig{}, err
	}
	d.replaceProviders()
	return saved, nil
}

// maxAccountName bounds the name of an account, which every list of agents shows.
const maxAccountName = 40

// addProviderAccount adds a profile of the agent kind that signs in to an account of its own, and makes the folder for it.
func (d *Daemon) addProviderAccount(kind, name string) (string, protocol.DaemonConfig, error) {
	name = strings.Join(strings.Fields(name), " ")
	if protocol.ProviderAccountEnv(kind) == "" {
		return "", protocol.DaemonConfig{}, fmt.Errorf("provider %q cannot have a second account", kind)
	}
	if name == "" || utf8.RuneCountInString(name) > maxAccountName {
		return "", protocol.DaemonConfig{}, fmt.Errorf("an account needs a name of at most %d characters", maxAccountName)
	}
	var id, dir string
	saved, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		var conf protocol.ProviderUserConf
		id, conf = providers.NewAccount(kind, name, func(id string) bool {
			if _, ok := c.Providers[id]; ok {
				return true
			}
			_, ok := d.providers.Get(id)
			return ok
		})
		dir = providers.AccountDir(conf)
		if c.Providers == nil {
			c.Providers = make(map[string]protocol.ProviderUserConf)
		}
		c.Providers[id] = conf
	})
	if err != nil {
		return "", protocol.DaemonConfig{}, err
	}
	// Codex refuses to start with a folder that is not there.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", protocol.DaemonConfig{}, fmt.Errorf("make the folder of the account: %w", err)
	}
	d.replaceProviders()
	return id, saved, nil
}

// registerOptionProviders adds the providers Options brought to reg.
func (d *Daemon) registerOptionProviders(reg *providers.Registry) {
	for _, p := range d.opts.Providers {
		reg.Register(p)
	}
}

// replaceProviders rebuilds the provider registry from the current config and retires the previous one: its background probes stop, and its helper processes stop once the turns still running on them finish. Requests that change the config run beside each other, so the config is read here: the registry that is made last has every change.
func (d *Daemon) replaceProviders() {
	d.replaceProvidersMu.Lock()
	defer d.replaceProvidersMu.Unlock()
	cfg := d.cfgMgr.Config()
	old := d.providers
	d.providers = d.opts.providerRegistry(cfg, d.cfgMgr.HomeDir(), d.agentWorkers)
	d.plugins.SyncProviders(d.providers, cfg)
	d.registerOptionProviders(d.providers)
	d.sessions.SetProviders(d.providers)
	if old != nil {
		old.Retire()
	}
	d.broadcastSessionEvent(protocol.MsgProviderSettingsChanged, struct{}{})
}

// providerAtWork reports whether a session is working with the provider's program, which an update would replace under it.
func (d *Daemon) providerAtWork(id string) bool {
	shared := d.providers.SharedProgram(id)
	return slices.ContainsFunc(d.sessions.List("", false), func(s protocol.SessionSnapshot) bool {
		return slices.Contains(shared, s.Provider) && protocol.SessionHasOwnWork(s)
	})
}
