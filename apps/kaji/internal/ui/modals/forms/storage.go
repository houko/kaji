package forms

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StorageName is a part of what the daemon keeps on the disk, in the words of the app.
func StorageName(cx *core.Scope, kind protocol.StorageKind) string {
	switch kind {
	case protocol.StorageConversations:
		return locales.StorageConversations(cx)
	case protocol.StorageSearch:
		return locales.StorageSearch(cx)
	case protocol.StorageDatabase:
		return locales.StorageDatabase(cx)
	case protocol.StorageCopies:
		return locales.StorageCopies(cx)
	case protocol.StorageVersions:
		return locales.StorageVersions(cx)
	case protocol.StorageProjects:
		return locales.StorageProjects(cx)
	case protocol.StorageBots:
		return locales.StorageBots(cx)
	case protocol.StorageModels:
		return locales.StorageModels(cx)
	case protocol.StorageLogs:
		return locales.DaemonLogs(cx)
	}
	return locales.StorageOther(cx)
}

func StorageBytes(n int64) string { return protocol.FormatBytes(uint64(max(0, n))) }

// StorageTotal is the size of all parts, as at least so much when not everything could be measured.
func StorageTotal(cx *core.Scope, usage protocol.StorageUsage) string {
	if usage.Partial {
		return locales.StorageAtLeast(cx, StorageBytes(usage.Total))
	}
	return StorageBytes(usage.Total)
}
