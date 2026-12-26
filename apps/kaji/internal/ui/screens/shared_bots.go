package screens

import (
	"github.com/nsgo-dev/nsgo/core"
)

// The phone's pages of a bot and of a group: who it is and the actions under ⋯ in the header, the tabs as a segmented control, and the message field at the foot. The Team tab lists them.

// GroupConfirm names the destructive group action waiting on its alert ("delete" or "clear") and the group it applies to.
type GroupConfirm struct{ Action, GroupID, Name string }

// BotsConfirms are the delete and clear alerts of the bot or group on screen, which its header asks for, and what else a phone's ⋯ starts on an open bot's page.
type BotsConfirms struct {
	DeleteBot *core.Signal[string]
	Group     *core.Signal[GroupConfirm]
	// newChat makes the next message to the bot open a new chat, and worker shows the sheet that delegates a task.
	NewChat, Worker *core.Signal[bool]
}

func NewBotsConfirms(cx *core.Scope) BotsConfirms {
	return BotsConfirms{DeleteBot: core.NewSignal(cx, ""), Group: core.NewSignal(cx, GroupConfirm{}), NewChat: core.NewSignal(cx, false), Worker: core.NewSignal(cx, false)}
}
