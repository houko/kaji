//go:build !js

package config

import (
	"os"
	"slices"
	"strings"
)

// HostnamePolicy merges config.yaml `hostnames` with the KAJI_HOSTNAMES / PASEO_HOSTNAMES / PASEO_ALLOWED_HOSTS environment overrides. allowAny is true when any source says "true" or "*"; patterns are the extra allowed hostnames on top of the built-in loopback/IP defaults.
func (m *Manager) HostnamePolicy() (allowAny bool, patterns []string) {
	m.mu.RLock()
	cfgHosts := m.config.Hostnames
	m.mu.RUnlock()

	for _, raw := range cfgHosts {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if v == "*" || strings.EqualFold(v, "true") {
			return true, nil
		}
		if !slices.Contains(patterns, v) {
			patterns = append(patterns, v)
		}
	}
	for _, key := range [3]string{"KAJI_HOSTNAMES", "PASEO_HOSTNAMES", "PASEO_ALLOWED_HOSTS"} {
		envVal := strings.TrimSpace(os.Getenv(key))
		if envVal == "" {
			continue
		}
		for rest := envVal; rest != ""; {
			var part string
			if comma := strings.IndexByte(rest, ','); comma >= 0 {
				part, rest = rest[:comma], rest[comma+1:]
			} else {
				part, rest = rest, ""
			}
			v := strings.TrimSpace(part)
			if v == "" {
				continue
			}
			if v == "*" || strings.EqualFold(v, "true") {
				return true, nil
			}
			if !slices.Contains(patterns, v) {
				patterns = append(patterns, v)
			}
		}
		break
	}
	return false, patterns
}

// CORSAllowedOrigins merges config.yaml `cors_allowed_origins` with the KAJI_CORS_ORIGINS / PASEO_CORS_ORIGINS environment overrides.
func (m *Manager) CORSAllowedOrigins() []string {
	m.mu.RLock()
	cfgOrigins := m.config.CORSAllowedOrigins
	m.mu.RUnlock()

	out := make([]string, 0, len(cfgOrigins))
	for _, raw := range cfgOrigins {
		v := strings.TrimSpace(raw)
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, key := range [2]string{"KAJI_CORS_ORIGINS", "PASEO_CORS_ORIGINS"} {
		envVal := strings.TrimSpace(os.Getenv(key))
		if envVal == "" {
			continue
		}
		for rest := envVal; rest != ""; {
			var part string
			if comma := strings.IndexByte(rest, ','); comma >= 0 {
				part, rest = rest[:comma], rest[comma+1:]
			} else {
				part, rest = rest, ""
			}
			v := strings.TrimSpace(part)
			if v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		break
	}
	return out
}

// PasswordConfigured reports whether the daemon requires a password (config hash or KAJI_PASSWORD / PASEO_PASSWORD).
func (m *Manager) PasswordConfigured() bool {
	if os.Getenv("KAJI_PASSWORD") != "" || os.Getenv("PASEO_PASSWORD") != "" {
		return true
	}
	m.mu.RLock()
	hasHash := m.config.PasswordHash != ""
	m.mu.RUnlock()
	return hasHash
}
