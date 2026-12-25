//go:build !js

package cmdutil

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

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
	return protocol.ProviderSnapshotEntry{}, fmt.Errorf("unknown provider %q (see kaji provider ls%s)", id, OnArg())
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
	return fmt.Errorf("provider %q is not installed or not set up on the daemon's computer (see kaji provider ls%s)", p.Provider, OnArg())
}

// ProviderCheckTimeout bounds a command that checks a provider choice, which can have to wait for the provider to report its models first.
const ProviderCheckTimeout = providerRefreshTimeout + RequestTimeout

// providerRefreshTimeout bounds asking a provider for its models before a choice is refused.
const providerRefreshTimeout = 90 * time.Second

// ProviderChoice is what a command was asked to run a provider with; an empty field was not asked for.
type ProviderChoice struct {
	Model, Mode, Thinking string
	// Options are the --option flags, each a key=value.
	Options []string
	// RemoveOptions lets key= take an option away.
	RemoveOptions bool
	// CurrentModel is the model that Thinking and Options are for when Model is empty, itself empty for the provider's default. It is in use already, so it is not checked.
	CurrentModel string
	// Dir is where the session will work, whose configuration can add models and modes to the listed ones; empty when that is not known.
	Dir string
	// CatalogAsked says that the provider was asked for its models just now (see WithCatalog), so one that still cannot tell is not asked again.
	CatalogAsked bool
}

// defaultModel leaves the model to the provider, whether it is listed or not.
const defaultModel = "default"

// CheckProviderChoice rejects what the provider does not offer and returns the options as the daemon stores them, a nil value for one to take away. A provider that has not reported its models yet is asked for them before anything is refused, and while it cannot tell there is nothing to check against. A model that is not listed is rejected only when the provider says that it runs no other. What the configuration of a project can add is rejected only by a session in Dir, and without one it is let through with a warning.
func CheckProviderChoice(ctx context.Context, cl *client.Client, p protocol.ProviderSnapshotEntry, c ProviderChoice) (map[string]any, error) {
	options, err := c.check(p)
	if err != nil && p.CatalogPending && !c.CatalogAsked {
		p = WithCatalog(ctx, cl, p)
		options, err = c.check(p)
	}
	if err == nil {
		return options, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if p.CatalogPending {
		return c.parseOptions(p)
	}
	options, optionErr := c.parseOptions(p)
	if optionErr != nil || !p.ProjectCatalog {
		return nil, err
	}
	if c.Dir == "" {
		fmt.Fprintf(os.Stderr, "Warning: %v. It is kept, because the configuration of a project may add it.\n", err)
		return options, nil
	}
	askCtx, cancel := refreshContext(ctx)
	defer cancel()
	here, askErr := cl.ProviderInDirectory(askCtx, p.Provider, c.Dir)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if askErr != nil {
		return options, nil
	}
	return c.check(here)
}

// CheckProviderAndModel refuses a provider the daemon does not have and a model the provider does not offer, for a setting that is only kept, of which a later session would be the first to show the mistake. Without a provider the model is for the daemon's default one. dir is as in ProviderChoice.
func CheckProviderAndModel(ctx context.Context, cl *client.Client, provider, model, dir string) error {
	if provider == "" && model == "" {
		return nil
	}
	if provider == "" {
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			return err
		}
		// The daemon falls back to demo as well.
		provider = FirstNonEmpty(cfg.DefaultProvider, "demo")
	}
	p, err := FindProvider(ctx, cl, provider)
	if err != nil {
		return err
	}
	_, err = CheckProviderChoice(ctx, cl, p, ProviderChoice{Model: model, Dir: dir})
	return err
}

// refreshContext bounds asking a provider for its models. It ends before ctx does, so that a command whose provider does not answer still has the time to go on.
func refreshContext(ctx context.Context) (context.Context, context.CancelFunc) {
	limit := time.Now().Add(providerRefreshTimeout)
	if end, ok := ctx.Deadline(); ok && end.Add(-RequestTimeout).Before(limit) {
		limit = end.Add(-RequestTimeout)
	}
	return context.WithDeadline(ctx, limit)
}

// WithCatalog returns p with the models its provider reports, asking for them when it has not yet; p stays pending while the provider cannot tell.
func WithCatalog(ctx context.Context, cl *client.Client, p protocol.ProviderSnapshotEntry) protocol.ProviderSnapshotEntry {
	if !p.CatalogPending {
		return p
	}
	ctx, cancel := refreshContext(ctx)
	defer cancel()
	if fresh, err := cl.RefreshProvider(ctx, p.Provider); err == nil {
		return fresh
	}
	return p
}

func (c ProviderChoice) check(p protocol.ProviderSnapshotEntry) (map[string]any, error) {
	if c.Mode != "" && len(p.Modes) > 0 && protocol.ResolveSessionMode(p.Modes, c.Mode) == "" {
		ids := make([]string, len(p.Modes))
		for i, m := range p.Modes {
			ids[i] = m.ID
		}
		return nil, fmt.Errorf("%s has no mode %q (available: %s)", p.Provider, c.Mode, strings.Join(ids, ", "))
	}
	m, listed := c.listedModel(p)
	if !listed && c.Model != "" && c.Model != defaultModel && (p.ModelsComplete && len(p.Models) > 0 || p.CatalogPending) {
		return nil, fmt.Errorf("%s has no model %q (see kaji provider models %s)", p.Provider, c.Model, p.Provider+OnArg())
	}
	if c.Thinking != "" && len(m.ThinkingOptions) > 0 && !slices.ContainsFunc(m.ThinkingOptions, func(o protocol.AgentSelectOption) bool { return o.ID == c.Thinking }) {
		return nil, fmt.Errorf("model %s has no thinking option %q (see kaji provider models %s --thinking)", m.ID, c.Thinking, p.Provider+OnArg())
	}
	return c.parseOptions(p)
}

// listedModel is the provider's entry for the model the choice is about, and whether it has one.
func (c ProviderChoice) listedModel(p protocol.ProviderSnapshotEntry) (protocol.AgentModelDefinition, bool) {
	id := FirstNonEmpty(c.Model, c.CurrentModel)
	i := slices.IndexFunc(p.Models, func(m protocol.AgentModelDefinition) bool {
		return id != "" && (m.ID == id || slices.Contains(m.Aliases, id))
	})
	if i < 0 && (id == "" || id == defaultModel) {
		i = slices.IndexFunc(p.Models, func(m protocol.AgentModelDefinition) bool { return m.IsDefault })
	}
	if i < 0 {
		return protocol.AgentModelDefinition{}, false
	}
	return p.Models[i], true
}

func (c ProviderChoice) parseOptions(p protocol.ProviderSnapshotEntry) (map[string]any, error) {
	if len(c.Options) == 0 {
		return nil, nil
	}
	listed, _ := c.listedModel(p)
	model := FirstNonEmpty(c.Model, c.CurrentModel, listed.ID)
	var offered []protocol.AgentOptionControl
	var keys []string
	for _, control := range p.Controls {
		if control.AppliesTo(model) || listed.ID != "" && control.AppliesTo(listed.ID) {
			offered = append(offered, control)
			keys = append(keys, control.Key)
		}
	}
	out := make(map[string]any, len(c.Options))
	for _, raw := range c.Options {
		key, value, ok := strings.Cut(raw, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" {
			return nil, fmt.Errorf("--option %q must be key=value", raw)
		}
		if value == "" {
			if !c.RemoveOptions {
				return nil, fmt.Errorf("--option %s needs a value", key)
			}
			out[key] = nil
			continue
		}
		i := slices.Index(keys, key)
		if i < 0 {
			on := p.Provider
			if model != "" {
				on = "model " + model + " of " + p.Provider
			}
			if len(keys) == 0 {
				return nil, fmt.Errorf("%s has no options, so --option %s cannot be set", on, key)
			}
			return nil, fmt.Errorf("%s has no option %q (available: %s)", on, key, strings.Join(keys, ", "))
		}
		v, err := optionValue(offered[i], value)
		if err != nil {
			return nil, err
		}
		out[key] = v
	}
	return out, nil
}

// OptionsLabel writes provider options as the --option flags that set them.
func OptionsLabel(options map[string]any) string {
	out := make([]string, 0, len(options))
	for _, key := range slices.Sorted(maps.Keys(options)) {
		value := fmt.Sprint(options[key])
		if on, ok := options[key].(bool); ok {
			value = map[bool]string{true: "on", false: "off"}[on]
		}
		out = append(out, key+"="+value)
	}
	return strings.Join(out, ", ")
}

// optionValue is the value of one --option flag in the type its control stores.
func optionValue(control protocol.AgentOptionControl, value string) (any, error) {
	if control.Type == "toggle" {
		switch strings.ToLower(value) {
		case "on", "true":
			return true, nil
		case "off", "false":
			return false, nil
		}
		return nil, fmt.Errorf("--option %s must be on or off, not %q", control.Key, value)
	}
	values := make([]string, len(control.Choices))
	for i, choice := range control.Choices {
		values[i] = choice.Value
	}
	if len(values) > 0 && !slices.Contains(values, value) {
		return nil, fmt.Errorf("--option %s must be one of %s, not %q", control.Key, strings.Join(values, ", "), value)
	}
	return value, nil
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
	ids := make([]string, len(named))
	for i, p := range named {
		ids[i] = p.ID
	}
	return protocol.SessionProfile{}, fmt.Errorf("several session profiles are named %q; name one by its ID (%s)", ref, strings.Join(ids, ", "))
}
