//go:build !js

package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// sensitiveKeyRe matches config keys whose values are never printed.
var sensitiveKeyRe = regexp.MustCompile(`(?i)password|(?:api|private|access)[_-]?key|token|secret|authorization`)

// IsSensitiveKey reports whether a dotted config path names a credential.
func IsSensitiveKey(path string) bool { return sensitiveKeyRe.MatchString(path) }

// RedactConfigValue replaces every credential-looking key's value in a decoded config tree with "[redacted]".
func RedactConfigValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			if IsSensitiveKey(k) {
				out[k] = "[redacted]"
				continue
			}
			out[k] = RedactConfigValue(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = RedactConfigValue(item)
		}
		return out
	default:
		return v
	}
}

// ReadConfigTree decodes config.yaml into a generic tree keyed by its YAML names (listen_addr, providers.claude.enabled, ...).
func (m *Manager) ReadConfigTree() (map[string]any, error) {
	b, err := os.ReadFile(m.configPath())
	if err != nil {
		return nil, err
	}
	tree := map[string]any{}
	if err := yaml.Unmarshal(b, &tree); err != nil {
		return nil, fmt.Errorf("parse %s: %w", m.configPath(), err)
	}
	return tree, nil
}

// GetConfigValue returns the value at a dotted path of config.yaml; ok is false when the path is unset.
func (m *Manager) GetConfigValue(path string) (value any, ok bool, err error) {
	tree, err := m.ReadConfigTree()
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(path) == "" {
		return tree, true, nil
	}
	var cur any = tree
	for _, seg := range strings.Split(path, ".") {
		obj, isMap := cur.(map[string]any)
		if !isMap {
			return nil, false, nil
		}
		cur, ok = obj[seg]
		if !ok {
			return nil, false, nil
		}
	}
	return cur, true, nil
}

// SetConfigValue writes value at a dotted path of config.yaml, creating intermediate maps, and reloads the manager. The result must still decode into protocol.DaemonConfig with only known keys.
func (m *Manager) SetConfigValue(path string, value any) (protocol.DaemonConfig, error) {
	return m.editConfigTree(path, func(parent map[string]any, key string) { parent[key] = value }, true)
}

// UnsetConfigValue removes the value at a dotted path of config.yaml, so its default applies again.
func (m *Manager) UnsetConfigValue(path string) (protocol.DaemonConfig, error) {
	return m.editConfigTree(path, func(parent map[string]any, key string) { delete(parent, key) }, false)
}

func (m *Manager) editConfigTree(path string, apply func(parent map[string]any, key string), create bool) (protocol.DaemonConfig, error) {
	segs := strings.Split(strings.TrimSpace(path), ".")
	for _, s := range segs {
		if s == "" {
			return protocol.DaemonConfig{}, fmt.Errorf("invalid config path %q", path)
		}
	}
	if segs[len(segs)-1] == "password_hash" {
		return protocol.DaemonConfig{}, errors.New("use `kaji daemon set-password` to change the daemon password")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := os.ReadFile(m.configPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return m.config, err
	}
	tree := map[string]any{}
	if len(b) > 0 {
		if err := yaml.Unmarshal(b, &tree); err != nil {
			return m.config, fmt.Errorf("parse %s: %w", m.configPath(), err)
		}
	}
	parent := tree
	for _, seg := range segs[:len(segs)-1] {
		next, ok := parent[seg].(map[string]any)
		if !ok {
			if !create {
				return m.config, nil
			}
			if _, exists := parent[seg]; exists {
				return m.config, fmt.Errorf("config path %q crosses non-map value %q", path, seg)
			}
			next = map[string]any{}
			parent[seg] = next
		}
		parent = next
	}
	apply(parent, segs[len(segs)-1])

	out, err := yaml.Marshal(tree)
	if err != nil {
		return m.config, err
	}
	cfg := DefaultConfig()
	dec := yaml.NewDecoder(bytes.NewReader(out))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return m.config, fmt.Errorf("invalid value for %s: %w", path, err)
	}
	if err := validateConfig(cfg); err != nil {
		return m.config, fmt.Errorf("invalid value for %s: %w", path, err)
	}
	if err := WriteFileAtomic(m.configPath(), out, 0o600); err != nil {
		return m.config, err
	}
	m.config = cfg
	return cfg, nil
}

// ParseConfigScalar interprets raw CLI input as a YAML value (true, 42, [a, b], {k: v}), falling back to the literal string.
func ParseConfigScalar(raw string) any {
	var v any
	if err := yaml.Unmarshal([]byte(raw), &v); err != nil || v == nil {
		return raw
	}
	return v
}
