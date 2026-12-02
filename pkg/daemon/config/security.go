//go:build !js

package config

import (
	"os"
	"slices"
	"strings"
)

// HostnamePolicy merges config.yaml `hostnames` with the KAJI_HOSTNAMES / PASEO_HOSTNAMES / PASEO_ALLOWED_HOSTS environment overrides. allowAny is true when any source says "true" or "*"; patterns are the extra allowed hostnames on top of the built-in loopback/IP defaults.
func (m *Manager) HostnamePolicy() (allowAny bool, patterns []string) {
	cfg := m.Config()
	sources := [][]string{cfg.Hostnames}
	for _, key := range []string{"KAJI_HOSTNAMES", "PASEO_HOSTNAMES", "PASEO_ALLOWED_HOSTS"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			sources = append(sources, splitList(v))
			break
		}
	}
	for _, src := range sources {
		for _, raw := range src {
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
	}
	return false, patterns
}

// CORSAllowedOrigins merges config.yaml `cors_allowed_origins` with the KAJI_CORS_ORIGINS / PASEO_CORS_ORIGINS environment overrides.
func (m *Manager) CORSAllowedOrigins() []string {
	out := make([]string, 0)
	add := func(vals []string) {
		for _, raw := range vals {
			v := strings.TrimSpace(raw)
			if v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	add(m.Config().CORSAllowedOrigins)
	for _, key := range []string{"KAJI_CORS_ORIGINS", "PASEO_CORS_ORIGINS"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			add(splitList(v))
			break
		}
	}
	return out
}

// PasswordConfigured reports whether the daemon requires a password (config hash or KAJI_PASSWORD / PASEO_PASSWORD).
func (m *Manager) PasswordConfigured() bool {
	if os.Getenv("KAJI_PASSWORD") != "" || os.Getenv("PASEO_PASSWORD") != "" {
		return true
	}
	return m.Config().PasswordHash != ""
}

func splitList(v string) []string {
	return strings.Split(v, ",")
}
