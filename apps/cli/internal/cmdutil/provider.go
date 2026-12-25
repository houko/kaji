//go:build !js

package cmdutil

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SplitProviderModel splits "provider/model"; the model may hold slashes of its own and is "" when only a provider is named.
func SplitProviderModel(ref string) (provider, model string) {
	provider, model, _ = strings.Cut(strings.TrimSpace(ref), "/")
	return strings.ToLower(provider), model
}

// FindProvider returns the daemon's provider with this ID.
func FindProvider(ctx context.Context, cl *client.Client, id string) (protocol.ProviderSnapshotEntry, error) {
	list, err := cl.ListProviders(ctx)
	if err != nil {
		return protocol.ProviderSnapshotEntry{}, err
	}
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range list {
		if p.Provider == id {
			return p, nil
		}
	}
	return protocol.ProviderSnapshotEntry{}, fmt.Errorf("unknown provider %q (see kaji provider ls)", id)
}

// CheckProviderReady rejects a provider that is switched off, not installed or not set up, on which every turn fails.
func CheckProviderReady(p protocol.ProviderSnapshotEntry) error {
	if !p.Enabled {
		return fmt.Errorf("provider %q is disabled in settings", p.Provider)
	}
	if p.Status != protocol.ProviderStatusUnavailable && p.Status != protocol.ProviderStatusError {
		return nil
	}
	if p.Error != "" {
		return fmt.Errorf("provider %q is not ready: %s", p.Provider, p.Error)
	}
	return fmt.Errorf("provider %q is not installed or not set up on the daemon's computer (see kaji provider ls)", p.Provider)
}

// CheckProviderMode rejects a mode the provider does not list.
func CheckProviderMode(p protocol.ProviderSnapshotEntry, mode string) error {
	if mode == "" || len(p.Modes) == 0 || slices.ContainsFunc(p.Modes, func(m protocol.SessionMode) bool { return m.ID == mode }) {
		return nil
	}
	return fmt.Errorf("%s has no mode %q", p.Provider, mode)
}

// CheckProviderChoice rejects a model or thinking level the provider does not list. A thinking level without a model is checked against the provider's default model. Without a catalog, or a default in it, there is nothing to check against.
func CheckProviderChoice(p protocol.ProviderSnapshotEntry, model, thinking string) error {
	if model == "" && thinking != "" {
		if i := slices.IndexFunc(p.Models, func(m protocol.AgentModelDefinition) bool { return m.IsDefault }); i >= 0 {
			model = p.Models[i].ID
		}
	}
	if model == "" || len(p.Models) == 0 {
		return nil
	}
	i := slices.IndexFunc(p.Models, func(m protocol.AgentModelDefinition) bool { return m.ID == model || slices.Contains(m.Aliases, model) })
	if i < 0 {
		return fmt.Errorf("%s has no model %q (see kaji provider models %s)", p.Provider, model, p.Provider)
	}
	options := p.Models[i].ThinkingOptions
	if thinking == "" || len(options) == 0 || slices.ContainsFunc(options, func(o protocol.AgentSelectOption) bool { return o.ID == thinking }) {
		return nil
	}
	return fmt.Errorf("model %s has no thinking option %q (see kaji provider models %s --thinking)", model, thinking, p.Provider)
}

// FindProfile looks a profile up as the daemon does for a new session: by ID, else by name ignoring case, the user's own before a built-in one.
func FindProfile(ctx context.Context, cl *client.Client, ref string) (protocol.SessionProfile, error) {
	list, err := cl.ListProfiles(ctx)
	if err != nil {
		return protocol.SessionProfile{}, err
	}
	ref = strings.TrimSpace(ref)
	var own, builtin []protocol.SessionProfile
	names := make([]string, 0, len(list))
	for _, p := range list {
		if p.ID == ref {
			return p, nil
		}
		names = append(names, p.Name)
		switch {
		case !strings.EqualFold(strings.TrimSpace(p.Name), ref):
		case p.Builtin:
			builtin = append(builtin, p)
		default:
			own = append(own, p)
		}
	}
	named := own
	if len(named) == 0 {
		named = builtin
	}
	switch len(named) {
	case 0:
		return protocol.SessionProfile{}, fmt.Errorf("unknown session profile %q (available: %s)", ref, strings.Join(names, ", "))
	case 1:
		return named[0], nil
	}
	return protocol.SessionProfile{}, fmt.Errorf("several session profiles are named %q; name one by its ID (kaji profile ls)", ref)
}
