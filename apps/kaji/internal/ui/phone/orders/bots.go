package orders

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The phone's pages of a bot and of a group: who it is and the actions under ⋯ in the header, the tabs as a segmented control, and the message field at the foot. The Team tab lists them.

// BotAvatar is the bot as every list draws it.
func BotAvatar(app *state.AppState, bot func() protocol.Bot, size core.Points, badge func() phone.Badge) phone.FaceAvatar {
	return phone.FaceAvatar{Face: func() string { return phone.BotFace(app, bot()) }, Size: size, Badge: badge}
}
