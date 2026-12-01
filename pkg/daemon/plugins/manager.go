//go:build !js

package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
	"go.yaml.in/yaml/v3"
)

// Manager manages local directory Kaji/Paseo plugins and their slash commands / UI contributions.
type Manager struct {
	store *store.Store
}

func NewManager(st *store.Store) *Manager {
	return &Manager{store: st}
}

func (m *Manager) List() ([]protocol.PluginManifest, error) {
	return m.store.ListPlugins()
}

// InstallFromDirectory inspects a local plugin directory for kaji-plugin.yaml or paseo-plugin.json and registers it.
func (m *Manager) InstallFromDirectory(dir string) (protocol.PluginManifest, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return protocol.PluginManifest{}, fmt.Errorf("plugin directory %q does not exist", dir)
	}
	var manifest protocol.PluginManifest
	loaded := false
	for _, candidate := range []string{"kaji-plugin.yaml", "plugin.yaml"} {
		if b, err := os.ReadFile(filepath.Join(abs, candidate)); err == nil {
			if err := yaml.Unmarshal(b, &manifest); err != nil {
				return protocol.PluginManifest{}, err
			}
			loaded = true
			break
		}
	}
	if !loaded {
		for _, candidate := range []string{"paseo-plugin.json", "manifest.json", "package.json"} {
			if b, err := os.ReadFile(filepath.Join(abs, candidate)); err == nil {
				if err := json.Unmarshal(b, &manifest); err != nil {
					return protocol.PluginManifest{}, err
				}
				loaded = true
				break
			}
		}
	}
	if !loaded {
		manifest = protocol.PluginManifest{
			ID:          filepath.Base(abs),
			Name:        filepath.Base(abs),
			Version:     "0.1.0",
			Description: "Local directory plugin",
		}
	}
	if manifest.ID == "" {
		manifest.ID = filepath.Base(abs)
	}
	if manifest.Name == "" {
		manifest.Name = manifest.ID
	}
	manifest.Path = abs
	manifest.Source = "directory"
	manifest.Enabled = true
	if err := m.store.SavePlugin(manifest); err != nil {
		return protocol.PluginManifest{}, err
	}
	return manifest, nil
}

func (m *Manager) SetEnabled(id string, enabled bool) (protocol.PluginManifest, error) {
	list, err := m.store.ListPlugins()
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	for _, p := range list {
		if p.ID == id {
			p.Enabled = enabled
			if err := m.store.SavePlugin(p); err != nil {
				return p, err
			}
			return p, nil
		}
	}
	return protocol.PluginManifest{}, fmt.Errorf("plugin %q not found", id)
}

func (m *Manager) Remove(id string) error {
	return m.store.DeletePlugin(id)
}

// SlashCommands aggregates all slash commands contributed by enabled plugins.
func (m *Manager) SlashCommands() []protocol.SlashCommand {
	list, err := m.store.ListPlugins()
	if err != nil {
		return nil
	}
	var out []protocol.SlashCommand
	for _, p := range list {
		if !p.Enabled {
			continue
		}
		for _, cmd := range p.Commands {
			cmd.Source = "plugin"
			out = append(out, cmd)
		}
	}
	return out
}
