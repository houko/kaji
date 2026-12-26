//go:build !js

package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

const agentRefKey = "agent_settings_ref"

var errNoConfig = errors.New("config.yaml does not exist")

var agentKeys = []string{"default_provider", "default_model", "providers", "custom_acp", "terminal_profiles"}

func isAgentKey(key string) bool {
	switch key {
	case "default_provider", "default_model", "providers", "custom_acp", "terminal_profiles":
		return true
	}
	return false
}

// loadSealedAgentYAML returns the decrypted YAML for ref, reusing the in-memory cached YAML when
// ref matches m.agentRef and neither secrets.key nor kaji.db/wal changed on disk.
func (m *Manager) loadSealedAgentYAML(ref string) (string, agentStorageSigs, error) {
	if m.agentRef != "" && ref == m.agentRef && m.lastAgentYAML != "" {
		if curSigs := m.statAgentStorage(); curSigs.keySig.exists && curSigs.dbSig.exists && curSigs == m.lastAgentSigs {
			return m.lastAgentYAML, curSigs, nil
		}
	}
	if _, err := os.Stat(filepath.Join(m.homeDir, secrets.KeyFileName)); err != nil {
		return "", agentStorageSigs{}, fmt.Errorf("agent settings require the original host key: %w", err)
	}
	if _, err := os.Stat(filepath.Join(m.homeDir, "kaji.db")); err != nil {
		return "", agentStorageSigs{}, fmt.Errorf("agent settings require the original database: %w", err)
	}
	st, err := store.OpenSecrets(m.homeDir)
	if err != nil {
		return "", agentStorageSigs{}, err
	}
	data, found, err := secrets.NewService(st, m.homeDir).GetInternal("agents/" + ref)
	_ = st.Close()
	if err != nil {
		return "", agentStorageSigs{}, fmt.Errorf("open agent settings: %w", err)
	}
	if !found {
		return "", agentStorageSigs{}, errors.New("agent settings missing from kaji.db")
	}
	return data, m.statAgentStorage(), nil
}

// decodeAgentSettingsInto decodes only the 5 agent settings fields from raw YAML into cfg,
// preserving existing defaults for fields absent from raw.
func decodeAgentSettingsInto(cfg *protocol.DaemonConfig, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return errors.New("invalid sealed agent settings")
	}
	if doc.Kind == 0 {
		return nil
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return errors.New("invalid sealed agent settings")
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return nil
	}
	if root.Kind != yaml.MappingNode {
		return errors.New("invalid sealed agent settings")
	}
	s := daemonAgentSettings{
		DefaultProvider:  cfg.DefaultProvider,
		DefaultModel:     cfg.DefaultModel,
		Providers:        cfg.Providers,
		TerminalProfiles: cfg.TerminalProfiles,
		CustomACP:        cfg.CustomACP,
	}
	if err := doc.Decode(&s); err != nil {
		return errors.New("invalid sealed agent settings")
	}
	cfg.DefaultProvider = s.DefaultProvider
	cfg.DefaultModel = s.DefaultModel
	cfg.Providers = s.Providers
	cfg.TerminalProfiles = s.TerminalProfiles
	cfg.CustomACP = s.CustomACP
	return nil
}

type fileSig struct {
	exists  bool
	mode    uint32
	size    int64
	modNano int64
	ino     uint64
}

type agentStorageSigs struct {
	keySig fileSig
	dbSig  fileSig
	walSig fileSig
}

func (m *Manager) statAgentStorage() agentStorageSigs {
	keyPath := m.keyPath
	dbPath := m.dbPath
	walPath := m.walPath
	if keyPath == "" {
		keyPath = filepath.Join(m.homeDir, secrets.KeyFileName)
		dbPath = filepath.Join(m.homeDir, "kaji.db")
		walPath = filepath.Join(m.homeDir, "kaji.db-wal")
	}
	return agentStorageSigs{
		keySig: statFile(keyPath),
		dbSig:  statFile(dbPath),
		walSig: statFile(walPath),
	}
}

type cachedConfigTree struct {
	configSig fileSig
	hasRef    bool
	agentSigs agentStorageSigs
	tree      map[string]any
}

func (m *Manager) invalidateTreeCache() {
	m.treeCache.Store(nil)
}

// readConfigTree parses config.yaml and resolves any sealed agent settings reference directly into a map, avoiding an extra YAML marshal/unmarshal round-trip when callers need a map.
func (m *Manager) readConfigTree() (map[string]any, string, string, agentStorageSigs, error) {
	raw, err := os.ReadFile(m.configPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", "", agentStorageSigs{}, errNoConfig
	}
	if err != nil {
		return nil, "", "", agentStorageSigs{}, err
	}
	tree := map[string]any{}
	if len(raw) > 0 {
		if err = yaml.Unmarshal(raw, &tree); err != nil {
			return nil, "", "", agentStorageSigs{}, fmt.Errorf("parse %s: %w", m.configPath(), err)
		}
	}
	renameOldTreeKeys(tree)
	if _, ok := tree[agentRefKey]; !ok {
		return tree, "", "", agentStorageSigs{}, nil
	}
	ref, ok := tree[agentRefKey].(string)
	if !ok || uuid.Validate(ref) != nil {
		return nil, "", "", agentStorageSigs{}, errors.New("invalid agent settings reference")
	}
	data, sigs, err := m.loadSealedAgentYAML(ref)
	if err != nil {
		return nil, "", "", agentStorageSigs{}, err
	}
	var settings map[string]any
	if err = yaml.Unmarshal([]byte(data), &settings); err != nil {
		return nil, "", "", agentStorageSigs{}, errors.New("invalid sealed agent settings")
	}
	delete(tree, agentRefKey)
	for _, key := range agentKeys {
		if _, ok := tree[key]; ok {
			return nil, "", "", agentStorageSigs{}, fmt.Errorf("edit %s through daemon config, not config.yaml", key)
		}
		if value, ok := settings[key]; ok {
			tree[key] = value
		}
	}
	return tree, ref, data, sigs, nil
}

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
	renamed := renameOldTreeKeys(tree)
	if _, ok := tree[agentRefKey]; !ok {
		if renamed {
			raw, err = yaml.Marshal(tree)
		}
		return raw, "", err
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
	data, found, err := secrets.NewService(st, m.homeDir).GetInternal("agents/" + ref)
	_ = st.Close()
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
	m.lastAgentYAML = data
	m.lastAgentSigs = m.statAgentStorage()
	out, err := yaml.Marshal(tree)
	return out, ref, err
}

type daemonAgentSettings struct {
	DefaultProvider  string                               `yaml:"default_provider,omitempty"`
	DefaultModel     string                               `yaml:"default_model,omitempty"`
	Providers        map[string]protocol.ProviderUserConf `yaml:"providers,omitempty"`
	TerminalProfiles []protocol.TerminalProfile           `yaml:"terminal_profiles,omitempty"`
	CustomACP        []protocol.CustomACPProviderConfig   `yaml:"custom_acp,omitempty"`
}

type storedDaemonConfig struct {
	protocol.DaemonConfig `yaml:",inline"`
	AgentSettingsRef      string `yaml:"agent_settings_ref,omitempty"`
}

func kajiToolsPolicyEqual(a, b *protocol.KajiToolsPolicy) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if (a.Enabled == nil) != (b.Enabled == nil) {
		return false
	}
	if a.Enabled != nil && *a.Enabled != *b.Enabled {
		return false
	}
	return a.Mode == b.Mode && slices.Equal(a.DisabledTools, b.DisabledTools)
}

func providerProfileModelEqual(a, b protocol.ProviderProfileModel) bool {
	return a.ID == b.ID &&
		a.Label == b.Label &&
		a.Description == b.Description &&
		a.IsDefault == b.IsDefault &&
		slices.Equal(a.ThinkingOptions, b.ThinkingOptions)
}

func providerConfEqual(a, b protocol.ProviderUserConf) bool {
	if a.Enabled != b.Enabled ||
		a.BinaryPath != b.BinaryPath ||
		a.DefaultModel != b.DefaultModel ||
		a.DefaultModeID != b.DefaultModeID ||
		a.Disabled != b.Disabled ||
		a.Extends != b.Extends ||
		a.Label != b.Label ||
		a.Description != b.Description ||
		a.HasSecret != b.HasSecret ||
		a.Order != b.Order ||
		len(a.Options) != len(b.Options) ||
		(a.Options == nil) != (b.Options == nil) ||
		!slices.Equal(a.ShownModels, b.ShownModels) ||
		!slices.Equal(a.Command, b.Command) ||
		!slices.Equal(a.DisallowedTools, b.DisallowedTools) ||
		!slices.EqualFunc(a.Models, b.Models, providerProfileModelEqual) ||
		!slices.EqualFunc(a.AdditionalModels, b.AdditionalModels, providerProfileModelEqual) ||
		!maps.Equal(a.Env, b.Env) ||
		!kajiToolsPolicyEqual(a.KajiTools, b.KajiTools) {
		return false
	}
	if len(a.Options) > 0 && !reflect.DeepEqual(a.Options, b.Options) {
		return false
	}
	return true
}

func customACPEqual(a, b protocol.CustomACPProviderConfig) bool {
	return a.ID == b.ID &&
		a.Label == b.Label &&
		a.Command == b.Command &&
		slices.Equal(a.Args, b.Args) &&
		maps.Equal(a.Env, b.Env)
}

func terminalProfileEqual(a, b protocol.TerminalProfile) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Shell == b.Shell &&
		a.Default == b.Default &&
		slices.Equal(a.Args, b.Args) &&
		maps.Equal(a.Env, b.Env)
}

func agentSettingsEqual(a, b protocol.DaemonConfig) bool {
	if a.DefaultProvider != b.DefaultProvider ||
		a.DefaultModel != b.DefaultModel ||
		len(a.Providers) != len(b.Providers) ||
		len(a.CustomACP) != len(b.CustomACP) ||
		len(a.TerminalProfiles) != len(b.TerminalProfiles) {
		return false
	}
	if (a.Providers == nil) != (b.Providers == nil) {
		return false
	}
	for k, va := range a.Providers {
		vb, ok := b.Providers[k]
		if !ok || !providerConfEqual(va, vb) {
			return false
		}
	}
	if (a.CustomACP == nil) != (b.CustomACP == nil) {
		return false
	}
	for i := range a.CustomACP {
		if !customACPEqual(a.CustomACP[i], b.CustomACP[i]) {
			return false
		}
	}
	if (a.TerminalProfiles == nil) != (b.TerminalProfiles == nil) {
		return false
	}
	for i := range a.TerminalProfiles {
		if !terminalProfileEqual(a.TerminalProfiles[i], b.TerminalProfiles[i]) {
			return false
		}
	}
	return true
}

var defaultProviderEmptyLine = []byte("default_provider: \"\"\n")

func marshalPublicDaemonConfig(cfg protocol.DaemonConfig, ref string) ([]byte, error) {
	cfg.DefaultProvider = ""
	cfg.DefaultModel = ""
	cfg.Providers = nil
	cfg.CustomACP = nil
	cfg.TerminalProfiles = nil
	b, err := yaml.Marshal(storedDaemonConfig{
		DaemonConfig:     cfg,
		AgentSettingsRef: ref,
	})
	if err != nil {
		return nil, err
	}
	// DaemonConfig.DefaultProvider has no omitempty tag, so strip the single top-level
	// default_provider: "" line so agent settings remain strictly outside config.yaml.
	if bytes.HasPrefix(b, defaultProviderEmptyLine) {
		b = b[len(defaultProviderEmptyLine):]
	} else {
		const needle = "\ndefault_provider: \"\"\n"
		if idx := bytes.Index(b, []byte(needle)); idx >= 0 {
			out := make([]byte, 0, len(b)-len(needle)+1)
			out = append(out, b[:idx+1]...)
			out = append(out, b[idx+len(needle):]...)
			b = out
		}
	}
	return b, nil
}

// writeDaemonConfig persists cfg directly without the marshal -> unmarshal -> marshal -> marshal
// round-trip through map[string]any, preserving identical sealed storage semantics.
func (m *Manager) writeDaemonConfig(cfg protocol.DaemonConfig) error {
	// Fast path: when agent settings are unchanged and storage files are untouched on disk,
	// reuse m.agentRef and perform a single YAML marshal of the non-agent config fields.
	if m.agentRef != "" && m.lastAgentYAML != "" && agentSettingsEqual(m.config, cfg) {
		if curSigs := m.statAgentStorage(); curSigs.keySig.exists && curSigs == m.lastAgentSigs {
			b, err := marshalPublicDaemonConfig(cfg, m.agentRef)
			if err != nil {
				return err
			}
			if err := WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
				return err
			}
			m.configSig = statFile(m.configPath())
			m.invalidateTreeCache()
			return nil
		}
	}
	settings := daemonAgentSettings{
		DefaultProvider:  cfg.DefaultProvider,
		DefaultModel:     cfg.DefaultModel,
		Providers:        cfg.Providers,
		TerminalProfiles: cfg.TerminalProfiles,
		CustomACP:        cfg.CustomACP,
	}
	data, err := yaml.Marshal(settings)
	if err != nil {
		return err
	}
	dataStr := string(data)
	if m.agentRef != "" && m.lastAgentYAML != "" && dataStr == m.lastAgentYAML {
		if curSigs := m.statAgentStorage(); curSigs.keySig.exists && curSigs == m.lastAgentSigs {
			b, err := marshalPublicDaemonConfig(cfg, m.agentRef)
			if err != nil {
				return err
			}
			if err := WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
				return err
			}
			m.configSig = statFile(m.configPath())
			m.invalidateTreeCache()
			return nil
		}
	}
	st, err := store.OpenSecrets(m.homeDir)
	if err != nil {
		return err
	}
	vault := secrets.NewService(st, m.homeDir)
	if m.agentRef != "" {
		if _, err := os.Stat(filepath.Join(m.homeDir, secrets.KeyFileName)); err != nil {
			_ = st.Close()
			return err
		}
		old, ok, err := vault.GetInternal("agents/" + m.agentRef)
		if err != nil {
			_ = st.Close()
			return err
		}
		if !ok {
			_ = st.Close()
			return errors.New("agent settings changed on disk, reload before saving")
		}
		if old == dataStr {
			_ = st.Close()
			b, err := marshalPublicDaemonConfig(cfg, m.agentRef)
			if err != nil {
				return err
			}
			if err := WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
				return err
			}
			m.configSig = statFile(m.configPath())
			m.lastAgentYAML = dataStr
			m.lastAgentSigs = m.statAgentStorage()
			m.invalidateTreeCache()
			return nil
		}
	}
	ref := uuid.NewString()
	b, err := marshalPublicDaemonConfig(cfg, ref)
	if err != nil {
		_ = st.Close()
		return err
	}
	if err = vault.SetInternal("agents/"+ref, dataStr); err != nil {
		_ = st.Close()
		return err
	}
	if err = WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
		_ = vault.DeleteInternal("agents/" + ref)
		_ = st.Close()
		return err
	}
	if m.agentRef != "" {
		_ = vault.DeleteInternal("agents/" + m.agentRef)
	}
	_ = st.Close()
	m.agentRef = ref
	m.configSig = statFile(m.configPath())
	m.lastAgentYAML = dataStr
	m.lastAgentSigs = m.statAgentStorage()
	m.invalidateTreeCache()
	return nil
}

// Publish a new sealed record before switching the YAML pointer. A failed file write leaves the previous record usable.
func (m *Manager) writeConfig(raw []byte) error {
	var tree map[string]any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return err
	}
	return m.writeConfigTree(tree, false)
}

func (m *Manager) writeConfigTree(tree map[string]any, agentUnchanged bool) error {
	if agentUnchanged && m.agentRef != "" && m.lastAgentYAML != "" {
		if curSigs := m.statAgentStorage(); curSigs.keySig.exists && curSigs.dbSig.exists && curSigs == m.lastAgentSigs {
			for _, key := range agentKeys {
				delete(tree, key)
			}
			tree[agentRefKey] = m.agentRef
			b, err := yaml.Marshal(tree)
			if err != nil {
				return err
			}
			if err := WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
				return err
			}
			m.configSig = statFile(m.configPath())
			m.invalidateTreeCache()
			return nil
		}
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
	dataStr := string(data)
	// Fast path: when the sealed agent settings are identical and neither the host key nor
	// the secrets database has changed since our last verified read/write, reuse m.agentRef
	// without reopening SQLite.
	if m.agentRef != "" && m.lastAgentYAML != "" && dataStr == m.lastAgentYAML {
		if curSigs := m.statAgentStorage(); curSigs.keySig.exists && curSigs == m.lastAgentSigs {
			tree[agentRefKey] = m.agentRef
			b, err := yaml.Marshal(tree)
			if err != nil {
				return err
			}
			if err := WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
				return err
			}
			m.configSig = statFile(m.configPath())
			m.invalidateTreeCache()
			return nil
		}
	}
	st, err := store.OpenSecrets(m.homeDir)
	if err != nil {
		return err
	}
	vault := secrets.NewService(st, m.homeDir)
	if m.agentRef != "" {
		if _, err := os.Stat(filepath.Join(m.homeDir, secrets.KeyFileName)); err != nil {
			_ = st.Close()
			return err
		}
		old, ok, err := vault.GetInternal("agents/" + m.agentRef)
		if err != nil {
			_ = st.Close()
			return err
		}
		if !ok {
			_ = st.Close()
			return errors.New("agent settings changed on disk, reload before saving")
		}
		if old == dataStr {
			_ = st.Close()
			tree[agentRefKey] = m.agentRef
			b, err := yaml.Marshal(tree)
			if err != nil {
				return err
			}
			if err := WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
				return err
			}
			m.configSig = statFile(m.configPath())
			m.lastAgentYAML = dataStr
			m.lastAgentSigs = m.statAgentStorage()
			m.invalidateTreeCache()
			return nil
		}
	}
	ref := uuid.NewString()
	tree[agentRefKey] = ref
	b, err := yaml.Marshal(tree)
	if err != nil {
		_ = st.Close()
		return err
	}
	if err = vault.SetInternal("agents/"+ref, dataStr); err != nil {
		_ = st.Close()
		return err
	}
	if err = WriteFileAtomic(m.configPath(), b, 0o600); err != nil {
		_ = vault.DeleteInternal("agents/" + ref)
		_ = st.Close()
		return err
	}
	if m.agentRef != "" {
		_ = vault.DeleteInternal("agents/" + m.agentRef)
	}
	_ = st.Close()
	m.agentRef = ref
	m.configSig = statFile(m.configPath())
	m.lastAgentYAML = dataStr
	m.lastAgentSigs = m.statAgentStorage()
	m.invalidateTreeCache()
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

func cloneAnyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = cloneAnyValue(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = cloneAnyValue(item)
		}
		return out
	default:
		return v
	}
}

func cloneAnyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAnyValue(v)
	}
	return out
}
