package settingsdata

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProviderStatusBadge is what a provider's row says about whether it can run.
func ProviderStatusBadge(cx *core.Scope, p protocol.ProviderSnapshotEntry) string {
	switch {
	case p.Status == protocol.ProviderStatusReady:
		return locales.SettingsProviderAvailable(cx)
	case p.NeedsNoProgram():
		return locales.SettingsProviderNotSetUp(cx)
	default:
		return locales.SettingsProviderUnavailable(cx)
	}
}
