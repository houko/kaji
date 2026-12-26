package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SharedDirectoryStatus says whether a shared directory was linked, or why it was skipped.
func SharedDirectoryStatus(cx *core.Scope, d protocol.WorktreeSharedDirectory) string {
	if d.Linked {
		return locales.SetupSharedLinked(cx)
	}
	switch d.Reason {
	case protocol.SharedDirSkipUnsafe:
		return locales.SetupSharedSkipUnsafe(cx)
	case protocol.SharedDirSkipMissing:
		return locales.SetupSharedSkipMissing(cx)
	case protocol.SharedDirSkipNotDirectory:
		return locales.SetupSharedSkipNotDirectory(cx)
	case protocol.SharedDirSkipNotIgnored:
		return locales.SetupSharedSkipNotIgnored(cx)
	case protocol.SharedDirSkipExists:
		return locales.SetupSharedSkipExists(cx)
	}
	return locales.SetupSharedSkipFailed(cx)
}
