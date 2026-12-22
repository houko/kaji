//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// opencodeDefaultVariant is the thinking choice that omits `variant` and lets OpenCode resolve it.
const opencodeDefaultVariant = "default"

func (o *OpenCodeProvider) getJSON(ctx context.Context, baseURL, path, dir string, out any) error {
	u := baseURL + path
	if dir != "" {
		u += "?directory=" + url.QueryEscape(dir)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := o.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("opencode GET %s: HTTP %d", path, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// FetchCatalog lists the models of every configured OpenCode provider (GET /config/providers) and its selectable primary agents as modes (GET /agent).
func (o *OpenCodeProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	if o.isV2(ctx, launch) {
		return o.acp.FetchCatalog(ctx, openCodeACPLaunch(launch))
	}
	baseURL, release, err := o.probeServer(ctx, launch)
	if err != nil {
		return ProviderCatalog{}, err
	}
	defer release()
	dir := probeDir()
	var cfg struct {
		Providers []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Models map[string]struct {
				ID       string         `json:"id"`
				Name     string         `json:"name"`
				Family   string         `json:"family"`
				Variants map[string]any `json:"variants"`
				Limit    struct {
					Context int `json:"context"`
				} `json:"limit"`
			} `json:"models"`
		} `json:"providers"`
		Default map[string]string `json:"default"`
	}
	if err := o.getJSON(ctx, baseURL, "/config/providers", dir, &cfg); err != nil {
		return ProviderCatalog{}, err
	}
	var models []protocol.AgentModelDefinition
	defaultSet := false
	for _, p := range cfg.Providers {
		ids := make([]string, 0, len(p.Models))
		for id := range p.Models {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			m := p.Models[id]
			label := m.Name
			if label == "" {
				label = id
			}
			md := protocol.AgentModelDefinition{
				Provider:               "opencode",
				ID:                     p.ID + "/" + id,
				Label:                  label,
				Description:            strings.TrimSpace(p.Name + " " + m.Family),
				IsSelectable:           true,
				ContextWindowMaxTokens: m.Limit.Context,
			}
			if !defaultSet && cfg.Default[p.ID] == id {
				md.IsDefault = true
				defaultSet = true
			}
			if len(m.Variants) > 0 {
				variants := make([]string, 0, len(m.Variants))
				for v := range m.Variants {
					if v != opencodeDefaultVariant {
						variants = append(variants, v)
					}
				}
				sort.Strings(variants)
				md.ThinkingOptions = []protocol.AgentSelectOption{{ID: opencodeDefaultVariant, Label: "Default", IsDefault: true}}
				for _, v := range variants {
					md.ThinkingOptions = append(md.ThinkingOptions, protocol.AgentSelectOption{ID: v, Label: v})
				}
				md.DefaultThinkingOptionID = opencodeDefaultVariant
			}
			models = append(models, md)
		}
	}
	var agents []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Mode        string `json:"mode"`
		Hidden      bool   `json:"hidden"`
	}
	var modes []protocol.AgentMode
	if o.getJSON(ctx, baseURL, "/agent", dir, &agents) == nil {
		for _, a := range agents {
			if a.Hidden || a.Mode == "subagent" || a.Name == "" {
				continue
			}
			label := strings.ToUpper(a.Name[:1]) + a.Name[1:]
			modes = append(modes, protocol.AgentMode{ID: a.Name, Label: label, Description: a.Description})
		}
	}
	return ProviderCatalog{Models: models, Modes: withAutoMode(modes)}, nil
}

// ListCommands lists OpenCode commands and skills for the directory (GET /command).
func (o *OpenCodeProvider) ListCommands(ctx context.Context, cwd string, launch LaunchOverride) ([]protocol.SlashCommand, error) {
	if o.isV2(ctx, launch) {
		return o.acp.ListCommands(ctx, cwd, launch)
	}
	baseURL, release, err := o.probeServer(ctx, launch)
	if err != nil {
		return nil, err
	}
	defer release()
	var cmds []struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Hints       []string `json:"hints"`
	}
	if err := o.getJSON(ctx, baseURL, "/command", cwd, &cmds); err != nil {
		return nil, err
	}
	out := make([]protocol.SlashCommand, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, protocol.SlashCommand{Name: "/" + strings.TrimPrefix(c.Name, "/"), Description: c.Description, Source: "provider", ArgsHint: strings.Join(c.Hints, " ")})
	}
	return out, nil
}
