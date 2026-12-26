//go:build !js

package config

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func newPass6BenchConfigManager(b *testing.B) *Manager {
	b.Helper()
	m := newBenchConfigManager(b)
	_, err := m.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.Hostnames = []string{"dev.example.com", "studio.local", "*.tail.ts.net"}
		c.CORSAllowedOrigins = []string{"https://app.example.com", "https://studio.local:6767"}
		c.TurnStallMinutes = 15
		c.TurnRepeatCalls = 5
		c.TurnRetries = 3
		c.SendFailedChecks = true
		c.SwarmMaxTasks = 32
		c.SwarmMaxWorkers = 8
		c.BackupModels = []protocol.BackupModel{
			{Provider: "claude", Model: "claude-sonnet-4-6"},
			{Provider: "codex", Model: "gpt-6-codex"},
		}
		c.ControlCenter = protocol.ControlCenterConfig{
			Enabled: true,
			Listen:  "0.0.0.0:6768",
		}
		c.Rollout = protocol.RolloutConfig{
			Target: "ssh",
		}
	})
	if err != nil {
		b.Fatal(err)
	}
	return m
}

func BenchmarkConfig_Reload_WithNewFields(b *testing.B) {
	m := newPass6BenchConfigManager(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cfg, err := m.Reload()
		if err != nil || cfg.TurnRepeatCalls != 5 {
			b.Fatalf("reload failed: %v", err)
		}
	}
}

func BenchmarkConfig_SetConfigValue(b *testing.B) {
	m := newPass6BenchConfigManager(b)
	i := 0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		i++
		if _, err := m.SetConfigValue("turn_stall_minutes", 10+(i%5)); err != nil {
			b.Fatalf("SetConfigValue failed: %v", err)
		}
	}
}

func BenchmarkConfig_CORSAllowedOrigins(b *testing.B) {
	m := newPass6BenchConfigManager(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		origins := m.CORSAllowedOrigins()
		if len(origins) != 2 {
			b.Fatalf("origins=%v", origins)
		}
	}
}

func BenchmarkConfig_ValidateConfig(b *testing.B) {
	m := newPass6BenchConfigManager(b)
	cfg := m.Config()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := validateConfig(cfg); err != nil {
			b.Fatal(err)
		}
	}
}
