package protocol

const (
	MsgStudioOrderReq  = "bot.studio.order.request"
	MsgStudioOrderResp = "bot.studio.order.response"
)

// StudioOrder gives one bot a product brief. ContinueFrom keeps later stages
// on the same checkout. A blank project starts a fresh practice directory.
type StudioOrder struct {
	BotID        string `json:"botId"`
	ProjectID    string `json:"projectId,omitempty"`
	ContinueFrom string `json:"continueFrom,omitempty"`
	Room         string `json:"room"`
	Brief        string `json:"brief"`
	Seats        int    `json:"seats"`
}

type StudioHire struct {
	Role    string `json:"role"`
	Task    string `json:"task"`
	AgentID string `json:"agentId,omitempty"`
	Report  string `json:"report,omitempty"`
}

// StudioMission is stored with its BotItem and streamed on the existing item feed.
type StudioMission struct {
	Room      string       `json:"room"`
	ProjectID string       `json:"projectId,omitempty"`
	Previous  string       `json:"previous,omitempty"`
	Seats     int          `json:"seats"`
	Lead      string       `json:"lead"`
	Provider  string       `json:"provider"`
	Phase     string       `json:"phase"`
	ActiveID  string       `json:"activeId,omitempty"`
	Hires     []StudioHire `json:"hires,omitempty"`
}
