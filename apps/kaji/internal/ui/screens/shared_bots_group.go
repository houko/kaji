package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BotGroupPage is what the page of an open group keeps, on the desktop and on a phone.
type BotGroupPage struct {
	Draft              *core.Signal[string]
	ReplyTo            *core.Signal[*protocol.BotGroupMessage]
	EditName, EditDesc *core.Signal[string]
	MemDraft           *core.Signal[string]
	Members            *core.Memo[[]protocol.Bot]
	Active             *core.Memo[[]protocol.SessionSnapshot]
	NeedsYou           func() int
	Mention            func(handle string)
	Send               func()
	Update             func(func(*protocol.BotGroup))
	ToggleMember       func(botID string)
}
