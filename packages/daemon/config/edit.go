//go:build !js

package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

func toLowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func hasFoldPrefix(s string, idx int, lowerPrefix string) bool {
	if idx+len(lowerPrefix) > len(s) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		if toLowerASCII(s[idx+i]) != lowerPrefix[i] {
			return false
		}
	}
	return true
}

var sensitiveStartMask = func() [256]uint8 {
	var t [256]uint8
	t['p'], t['P'] = 1, 1
	t['a'], t['A'] = 2, 2
	t['t'], t['T'] = 3, 3
	t['s'], t['S'] = 4, 4
	return t
}()

// IsSensitiveKey reports whether a dotted config path names a credential.
// Equivalent to (?i)password|(?:api|private|access)[_-]?key|token|secret|authorization.
func IsSensitiveKey(path string) bool {
	n := len(path)
	if n < 5 {
		return false
	}
	for i := 0; i < n; i++ {
		switch sensitiveStartMask[path[i]] {
		case 0:
			continue
		case 1: // p
			if hasFoldPrefix(path, i, "password") {
				return true
			}
			if hasFoldPrefix(path, i, "private") {
				j := i + len("private")
				if j < n && (path[j] == '_' || path[j] == '-') {
					j++
				}
				if hasFoldPrefix(path, j, "key") {
					return true
				}
			}
		case 2: // a
			if hasFoldPrefix(path, i, "authorization") {
				return true
			}
			if hasFoldPrefix(path, i, "api") {
				j := i + len("api")
				if j < n && (path[j] == '_' || path[j] == '-') {
					j++
				}
				if hasFoldPrefix(path, j, "key") {
					return true
				}
			}
			if hasFoldPrefix(path, i, "access") {
				j := i + len("access")
				if j < n && (path[j] == '_' || path[j] == '-') {
					j++
				}
				if hasFoldPrefix(path, j, "key") {
					return true
				}
			}
		case 3: // t
			if hasFoldPrefix(path, i, "token") {
				return true
			}
		case 4: // s
			if hasFoldPrefix(path, i, "secret") {
				return true
			}
		}
	}
	return false
}

// RedactConfigValue replaces every credential-looking key's value in a decoded config tree with "[redacted]", and hides the password in an address.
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
	case string:
		if strings.Contains(t, "://") && strings.Contains(t, "@") {
			if u, err := url.Parse(t); err == nil {
				if _, has := u.User.Password(); has {
					return u.Redacted()
				}
			}
		}
		return v
	default:
		return v
	}
}

// retiredKeys are settings Kaji no longer has but that existing config.yaml files still hold. Reads hide them and edits drop them, because an edited file must decode with only known keys.
var retiredKeys = []string{"relay_enabled", "relay_url", "relay_use_tls"}

func dropRetiredKeys(tree map[string]any) {
	for _, k := range retiredKeys {
		delete(tree, k)
	}
}

func (m *Manager) cachedMaskedTreeRLocked() (map[string]any, error) {
	cfgSig := statFile(m.configPath())
	cached := m.treeCache.Load()
	if cached != nil && cached.configSig == cfgSig {
		if !cached.hasRef || m.statAgentStorage() == cached.agentSigs {
			return cached.tree, nil
		}
	}
	tree, ref, _, agentSigs, err := m.readConfigTree()
	if err != nil {
		return nil, err
	}
	dropRetiredKeys(tree)
	maskEnvironment(tree)
	entry := &cachedConfigTree{
		configSig: statFile(m.configPath()),
		hasRef:    ref != "",
		agentSigs: agentSigs,
		tree:      tree,
	}
	m.treeCache.Store(entry)
	return tree, nil
}

// ReadConfigTree exposes the logical configuration without returning process environment values.
func (m *Manager) ReadConfigTree() (map[string]any, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tree, err := m.cachedMaskedTreeRLocked()
	if err != nil {
		return nil, err
	}
	return cloneAnyMap(tree), nil
}

// GetConfigValue returns the value at a dotted path of config.yaml; ok is false when the path is unset.
func (m *Manager) GetConfigValue(path string) (value any, ok bool, err error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tree, err := m.cachedMaskedTreeRLocked()
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(path) == "" {
		return cloneAnyMap(tree), true, nil
	}
	var cur any = tree
	rest := path
	for {
		seg, next, hasDot := strings.Cut(rest, ".")
		obj, isMap := cur.(map[string]any)
		if !isMap {
			return nil, false, nil
		}
		cur, ok = obj[seg]
		if !ok {
			return nil, false, nil
		}
		if !hasDot {
			return cloneAnyValue(cur), true, nil
		}
		rest = next
	}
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
	tree, ref, agentData, agentSigs, err := m.readConfigTree()
	if err != nil {
		return m.config, err
	}
	dropRetiredKeys(tree)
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
	m.agentRef = ref
	if ref != "" {
		m.lastAgentYAML = agentData
		m.lastAgentSigs = agentSigs
	}
	if err := m.writeConfigTree(tree, !isAgentKey(segs[0])); err != nil {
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
