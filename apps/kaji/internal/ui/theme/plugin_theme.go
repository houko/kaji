package theme

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PluginThemeChoice is one plugin-contributed color theme the user can pick.
type PluginThemeChoice struct {
	Value string // "<pluginId>/<themeId>"
	Label string
}

// PluginThemeChoices lists the themes of enabled plugins.
func PluginThemeChoices(plugins []protocol.PluginManifest) []PluginThemeChoice {
	var out []PluginThemeChoice
	for _, p := range plugins {
		if !p.Enabled || p.Status == protocol.PluginStatusDisabled {
			continue
		}
		for _, t := range p.Themes {
			if t.ID == "" {
				continue
			}
			label := t.Name
			if label == "" {
				label = t.ID
			}
			out = append(out, PluginThemeChoice{Value: p.ID + "/" + t.ID, Label: label + " · " + p.Name})
		}
	}
	return out
}

// PluginTheme builds the NSGo theme for selection, NSGo's default palettes with the plugin's role overrides; nil means no plugin theme (unknown selection, or its plugin is disabled or removed).
func PluginTheme(selection string, plugins []protocol.PluginManifest) *core.Theme {
	if selection == "" {
		return nil
	}
	pluginID, themeID, ok := strings.Cut(selection, "/")
	if !ok {
		return nil
	}
	for i := range plugins {
		p := &plugins[i]
		if !p.Enabled || p.Status == protocol.PluginStatusDisabled || p.ID != pluginID {
			continue
		}
		for j := range p.Themes {
			t := &p.Themes[j]
			if t.ID != themeID {
				continue
			}
			th := baseDefaultTheme().Clone()
			applyRoles(&th.Light, t.Light)
			applyRoles(&th.Dark, t.Dark)
			return th
		}
	}
	return nil
}

// applyRoles sets each named palette role whose value parses as a color; invalid values are ignored so a bad token cannot break the app.
func applyRoles(p *core.Palette, roles map[string]string) {
	for name, value := range roles {
		if c, err := core.ParseColor(value); err == nil {
			p.SetColor(name, c)
		}
	}
}
