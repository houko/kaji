package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// provenanceTextFromSummary matches state.WorkspaceProvenanceText without subscribing every row to the full session index.
func provenanceTextFromSummary(cx *core.Scope, app *state.AppState, w protocol.Workspace, st sidebar.WsSessionSummary) string {
	switch sidebar.ProvenanceOfSummary(w, st) {
	case protocol.ProvenanceCLI:
		return locales.WorkspaceCreatedByCLI(cx)
	case protocol.ProvenanceMCPSession:
		if w.CreatorSessionID != "" {
			for _, a := range app.Sessions.Get() {
				if a.ID == w.CreatorSessionID && a.Title != "" {
					return locales.WorkspaceCreatedByNamedSession(cx, a.Title)
				}
			}
		}
		return locales.WorkspaceCreatedBySession(cx)
	case protocol.ProvenanceOtherClient:
		return locales.WorkspaceCreatedByOtherClient(cx)
	case protocol.ProvenanceSchedule:
		return locales.WorkspaceCreatedBySchedule(cx)
	case protocol.ProvenanceArena:
		return locales.WorkspaceCreatedByArena(cx)
	}
	return locales.WorkspaceCreatedByUser(cx)
}
