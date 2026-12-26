package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
)

// ruleLook draws the review of a rule where the app gave it another look than the dialog. Only UseSheets names the phone's, so the desktop's app links none of it.
var ruleLook = core.NewKey[func(cx *core.Scope, f *reviewdata.RuleForm, open func() bool) core.Node]("kaji.workspace.rule", nil)

// UseSheets has what shows under cx ask about rules in the phone's sheet.
func UseSheets(cx *core.Scope) { ruleLook.Provide(cx, reviewui.RuleSheet) }
