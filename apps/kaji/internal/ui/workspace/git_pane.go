package workspace

import (
	"fmt"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PullLabel is Pull with the number of commits it brings.
func PullLabel(cx *core.Scope, app *state.AppState) string {
	if st := app.CheckoutStatus.Get(); st != nil && st.Behind > 0 {
		return locales.GitPullCount(cx, strconv.Itoa(st.Behind))
	}
	return locales.GitPull(cx)
}

func NonEmptyIssueID(issue protocol.ForgeIssue) string {
	if issue.Identifier != "" {
		return issue.Identifier
	}
	return fmt.Sprintf("#%d", issue.Number)
}
