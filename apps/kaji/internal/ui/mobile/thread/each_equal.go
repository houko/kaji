package thread

import (
	"slices"
	"unsafe"

	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
)

func equalPhoneEntry(a, b chatview.PhoneEntry) bool {
	if a.Kind != b.Kind ||
		a.Key != b.Key ||
		a.Turn != b.Turn ||
		a.Live != b.Live ||
		a.Elapsed != b.Elapsed ||
		!reviewdata.EqualTime(a.At, b.At) ||
		!reviewdata.EqualTimelineRow(a.Row, b.Row) {
		return false
	}
	if len(a.Steps) != len(b.Steps) {
		return false
	}
	if len(a.Steps) == 0 || unsafe.SliceData(a.Steps) == unsafe.SliceData(b.Steps) {
		return true
	}
	return slices.EqualFunc(a.Steps, b.Steps, reviewdata.EqualTimelineRow)
}

func equalSlotCard(a, b state.SlotCard) bool {
	return a.Origin == b.Origin &&
		a.HostID == b.HostID &&
		a.ServerID == b.ServerID &&
		a.Key == b.Key &&
		a.Kind == b.Kind &&
		workspace.EqualSessionSnapshot(a.Session, b.Session) &&
		workspace.EqualPermissionRequest(a.Permission, b.Permission) &&
		workspace.EqualQuestionRequest(a.Question, b.Question) &&
		reviewdata.EqualTime(a.Since, b.Since)
}
