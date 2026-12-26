package company

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DispatchStatus is where a dispatched task's creation is (tracked): the step it runs, or the one it stopped on and why.
func DispatchStatus(cx *core.Scope, h *state.HomeState, r state.HomeDispatch) string {
	step := locales.CreatingWorkspace(cx)
	switch r.Stage {
	case protocol.CreationStageSession:
		step = locales.StartingSession(cx)
	case protocol.CreationStagePrompt:
		step = locales.SendingPrompt(cx)
	}
	switch {
	case h.Running(r.Key):
		return step
	case r.Error != "":
		return step + " · " + r.Error
	case len(r.Failures) > 0:
		reasons := []string{fmt.Sprintf("%d/%d", r.Count-len(r.Failures), r.Count)}
		for _, f := range r.Failures {
			reasons = append(reasons, f.Label+" · "+f.Error)
		}
		return strings.Join(reasons, "\n")
	}
	return step + " · " + locales.SchedulesRunInterrupted(cx)
}
