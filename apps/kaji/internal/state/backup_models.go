package state

import (
	"cmp"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetBackupModels saves the models that go on with a turn whose own model fails.
func (s *AppState) SetBackupModels(list []protocol.BackupModel) {
	if s.Client() == nil {
		return
	}
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.BackupModels = list }, nil)
}

// ModelTitle names a provider with one of its models as "Claude Code · Opus" (tracked).
func (s *AppState) ModelTitle(provider, model string) string {
	p := s.ProviderByID(provider)
	if p == nil {
		return protocol.BackupModel{Provider: provider, Model: model}.String()
	}
	if m := findModelDef(*p, model); m != nil && m.Label != "" && (m.ID == model || slices.Contains(m.Aliases, model)) {
		model = m.Label
	}
	return protocol.BackupModel{Provider: cmp.Or(p.Label, provider), Model: model}.String()
}
