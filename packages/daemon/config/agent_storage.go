//go:build !js

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"go.yaml.in/yaml/v3"
)

const agentRefKey = "agent_settings_ref"

var errNoConfig = errors.New("config.yaml does not exist")

var agentKeys = []string{"default_provider", "default_model", "providers", "custom_acp", "terminal_profiles"}

// readConfig reconstructs the logical YAML for the daemon and the offline CLI. A broken reference must never become an empty provider list.
func (m *Manager) readConfig() ([]byte, string, error) {
	raw, err := os.ReadFile(m.configPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", errNoConfig
	}
	if err != nil {
		return nil, "", err
	}
	var tree map[string]any
	if err = yaml.Unmarshal(raw, &tree); err != nil {
		return nil, "", fmt.Errorf("parse %s: %w", m.configPath(), err)
	}
	if _, ok := tree[agentRefKey]; !ok {
		return raw, "", nil
	}
	ref, ok := tree[agentRefKey].(string)
	if !ok || uuid.Validate(ref) != nil {
		return nil, "", errors.New("invalid agent settings reference")
	}
	if _, err = os.Stat(filepath.Join(m.homeDir, secrets.KeyFileName)); err != nil {
		return nil, "", fmt.Errorf("agent settings require the original host key: %w", err)
	}
	if _, err = os.Stat(filepath.Join(m.homeDir, "kaji.db")); err != nil {
		return nil, "", fmt.Errorf("agent settings require the original database: %w", err)
	}
	st, err := store.OpenSecrets(m.homeDir)
	if err != nil {
		return nil, "", err
	}
	defer st.Close()
	data, found, err := secrets.NewService(st, m.homeDir).GetInternal("agents/" + ref)
	if err != nil {
		return nil, "", fmt.Errorf("open agent settings: %w", err)
	}
	if !found {
		return nil, "", errors.New("agent settings missing from kaji.db")
	}
	var settings map[string]any
	if err = yaml.Unmarshal([]byte(data), &settings); err != nil {
		return nil, "", errors.New("invalid sealed agent settings")
	}
	delete(tree, agentRefKey)
	for _, key := range agentKeys {
		if _, ok := tree[key]; ok {
			return nil, "", fmt.Errorf("edit %s through daemon config, not config.yaml", key)
		}
		if value, ok := settings[key]; ok {
			tree[key] = value
		}
	}
	out, err := yaml.Marshal(tree)
	return out, ref, err
}

// Publish a new sealed record before switching the YAML pointer. A failed file write leaves the previous record usable.
func (m *Manager) writeConfig(raw []byte) error {
	var tree map[string]any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return err
	}
	settings := make(map[string]any)
	for _, key := range agentKeys {
		if value, ok := tree[key]; ok {
			settings[key] = value
			delete(tree, key)
		}
	}
	data, err := yaml.Marshal(settings)
	if err != nil {
		return err
	}
	st, err := store.OpenSecrets(m.homeDir)
	if err != nil {
		return err
	}
	defer st.Close()
	vault := secrets.NewService(st, m.homeDir)
	if m.agentRef != "" {
		if _, err := os.Stat(filepath.Join(m.homeDir, secrets.KeyFileName)); err != nil {
			return err
		}
		old, ok, err := vault.GetInternal("agents/" + m.agentRef)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("agent settings changed on disk, reload before saving")
		}
		if old == string(data) {
			tree[agentRefKey] = m.agentRef
			b, err := yaml.Marshal(tree)
			if err != nil {
				return err
			}
			return WriteFileAtomic(m.configPath(), b, 0o600)
		}
	}
	ref := uuid.NewString()
	tree[agentRefKey] = ref
	b, err := yaml.Marshal(tree)
	if err != nil {
		return err
	}
	if err = vault.SetInternal("agents/"+ref, string(data)); err != nil {
		return err
	}
	if err = WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
		_ = vault.DeleteInternal("agents/" + ref)
		return err
	}
	if m.agentRef != "" {
		_ = vault.DeleteInternal("agents/" + m.agentRef)
	}
	m.agentRef = ref
	return nil
}

func maskEnvironment(value any) {
	switch v := value.(type) {
	case map[string]any:
		for name, item := range v {
			if env, ok := item.(map[string]any); ok && name == "env" {
				for key := range env {
					env[key] = "[redacted]"
				}
			} else {
				maskEnvironment(item)
			}
		}
	case []any:
		for _, item := range v {
			maskEnvironment(item)
		}
	}
}
