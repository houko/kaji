//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const sessionPreferencesKey = "session-preferences"

// sessionPreferencesRaw returns the pre-marshaled JSON of the current stored session preferences
// when cached, avoiding per-request json.Marshal reflection on MsgSessionPreferencesGetReq.
func (d *Daemon) sessionPreferencesRaw() (json.RawMessage, error) {
	d.preferencesMu.Lock()
	if d.preferencesLoaded && d.preferencesStored && len(d.preferencesRaw) > 0 {
		raw := d.preferencesRaw
		d.preferencesMu.Unlock()
		return raw, nil
	}
	d.preferencesMu.Unlock()
	prefs, err := d.sessionPreferences(nil)
	if err != nil {
		return nil, err
	}
	d.preferencesMu.Lock()
	if d.preferencesStored && len(d.preferencesRaw) > 0 {
		raw := d.preferencesRaw
		d.preferencesMu.Unlock()
		return raw, nil
	}
	d.preferencesMu.Unlock()
	b, err := json.Marshal(prefs)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// Serialize changes on the host so concurrent edits from paired clients cannot replace unrelated choices. Background services keep their separately configured defaults.
func (d *Daemon) sessionPreferences(change *protocol.SessionPreferenceChange) (protocol.SessionPreferences, error) {
	d.preferencesMu.Lock()
	defer d.preferencesMu.Unlock()
	var prefs protocol.SessionPreferences
	if d.preferencesLoaded {
		if d.preferencesStored {
			prefs = d.preferencesCached
		} else {
			cfg := d.cfgMgr.Config()
			prefs.Provider = cfg.DefaultProvider
			if cfg.DefaultProvider != "" && cfg.DefaultModel != "" {
				prefs.ProviderPreferences = map[string]protocol.ProviderPreference{cfg.DefaultProvider: {Model: cfg.DefaultModel}}
			}
		}
	} else {
		data, found, err := d.secrets.GetInternal(sessionPreferencesKey)
		if err != nil {
			return prefs, err
		}
		if found {
			if err := json.Unmarshal([]byte(data), &prefs); err != nil {
				return protocol.SessionPreferences{}, err
			}
			d.preferencesCached = prefs
			if encoded, merr := json.Marshal(prefs); merr == nil {
				d.preferencesRaw = json.RawMessage(encoded)
			}
			d.preferencesStored = true
		} else {
			cfg := d.cfgMgr.Config()
			prefs.Provider = cfg.DefaultProvider
			if cfg.DefaultProvider != "" && cfg.DefaultModel != "" {
				prefs.ProviderPreferences = map[string]protocol.ProviderPreference{cfg.DefaultProvider: {Model: cfg.DefaultModel}}
			}
			d.preferencesStored = false
			d.preferencesRaw = nil
		}
		d.preferencesLoaded = true
	}
	if change == nil {
		return prefs, nil
	}
	if change.Provider == "" {
		if len(change.WorktreeByProject) == 0 || len(change.WorktreeByProject) > 2 || change.Model != nil || change.Mode != "" || change.Thinking != "" {
			return prefs, errors.New("invalid project preference")
		}
		for path := range change.WorktreeByProject {
			if strings.TrimSpace(path) == "" || len(path) > 4096 || strings.ContainsRune(path, 0) {
				return prefs, errors.New("invalid project path")
			}
		}
	} else {
		if len(change.WorktreeByProject) != 0 || len(change.Provider) > 512 || len(change.Mode) > 512 || len(change.Thinking) > 512 || change.Model != nil && len(*change.Model) > 1024 {
			return prefs, errors.New("invalid session preference")
		}
	}
	next := prefs.With(*change)
	next.Revision++
	encoded, err := json.Marshal(next)
	if err != nil {
		return prefs, err
	}
	if len(encoded) > 1<<20 {
		return prefs, errors.New("session preferences exceed storage limit")
	}
	if err = d.secrets.SetInternal(sessionPreferencesKey, string(encoded)); err != nil {
		return prefs, err
	}
	d.preferencesCached = next
	d.preferencesRaw = json.RawMessage(encoded)
	d.preferencesLoaded = true
	d.preferencesStored = true
	d.broadcastSessionEvent(protocol.MsgSessionPreferencesEvent, d.preferencesRaw)
	return next, nil
}

// The provider registry needs the original environments. Never alter its maps or send their contents back to a client.
func publicDaemonConfig(cfg protocol.DaemonConfig) protocol.DaemonConfig {
	cfg.Providers = maps.Clone(cfg.Providers)
	for id, p := range cfg.Providers {
		p.HasSecret = slices.ContainsFunc(protocol.ProviderSecretEnvs, func(name string) bool { return p.Env[name] != "" })
		p.Env = nil
		cfg.Providers[id] = p
	}
	cfg.CustomACP = slices.Clone(cfg.CustomACP)
	for i := range cfg.CustomACP {
		cfg.CustomACP[i].Env = nil
	}
	cfg.TerminalProfiles = slices.Clone(cfg.TerminalProfiles)
	for i := range cfg.TerminalProfiles {
		cfg.TerminalProfiles[i].Env = nil
	}
	return cfg
}

// Omitted environments in a settings round trip keep their previous values. Removing a profile removes its environment too.
func preserveEnvironments(next *protocol.DaemonConfig, previous protocol.DaemonConfig) {
	for id, p := range next.Providers {
		p.HasSecret = false
		next.Providers[id] = p
		if p.Env == nil {
			p.Env = previous.Providers[id].Env
			next.Providers[id] = p
			continue
		}
		for _, name := range protocol.ProviderSecretEnvs {
			secret, ok := p.Env[name]
			if !ok || len(p.Env) != 1 {
				continue
			}
			// The settings form sends the secret alone, because it never sees the other variables.
			p.Env = maps.Clone(previous.Providers[id].Env)
			if p.Env == nil {
				p.Env = make(map[string]string)
			}
			p.Env[name] = secret
			if secret == "" {
				delete(p.Env, name)
			}
			next.Providers[id] = p
			break
		}
	}
	for i, p := range next.CustomACP {
		if p.Env == nil && p.ID != "" {
			for _, old := range previous.CustomACP {
				if old.ID == p.ID {
					next.CustomACP[i].Env = old.Env
					break
				}
			}
		}
	}
	for i, p := range next.TerminalProfiles {
		if p.Env == nil && p.ID != "" {
			for _, old := range previous.TerminalProfiles {
				if old.ID == p.ID {
					next.TerminalProfiles[i].Env = old.Env
					break
				}
			}
		}
	}
}
