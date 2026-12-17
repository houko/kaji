package protocol

import (
	"fmt"
	"hash/fnv"
	"strings"
	"time"
)

const (
	MsgStudioStaffReq   = "bot.studio.staff.request"
	MsgStudioStaffResp  = "bot.studio.staff.response"
	MsgStudioEmployReq  = "bot.studio.employ.request"
	MsgStudioEmployResp = "bot.studio.employ.response"
	MsgStudioOrderReq   = "bot.studio.order.request"
	MsgStudioOrderResp  = "bot.studio.order.response"
)

// StudioOrder gives one bot a product brief. ContinueFrom keeps later stages
// on the same checkout. A blank project starts a fresh practice directory.
type StudioOrder struct {
	Delivery     bool   `json:"delivery,omitempty"`
	BotID        string `json:"botId"`
	ProjectID    string `json:"projectId,omitempty"`
	ContinueFrom string `json:"continueFrom,omitempty"`
	Room         string `json:"room"`
	Brief        string `json:"brief"`
	Criteria     string `json:"criteria,omitempty"`
	Feedback     string `json:"feedback,omitempty"`
	Seats        int    `json:"seats"`
}

// StudioEmployee is a permanent office identity. Seat zero belongs to a manager bot.
type StudioEmployee struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Room      string    `json:"room"`
	Skill     string    `json:"skill"`
	Seat      int       `json:"seat"`
	Look      int       `json:"look"`
	OffDuty   bool      `json:"offDuty,omitempty"`
	HiredAt   time.Time `json:"hiredAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// DefaultStudioLeadLook returns the zero-based look used before a manager has a saved profile. The low digit in base six identifies the face. A department selects the initial office outfit.
func DefaultStudioLeadLook(room, name string) int {
	face := -1
	for n, model := range [...]string{"Mira", "Ken", "Luna", "Scout", "Pilot", "Maker"} {
		if strings.EqualFold(strings.TrimSpace(name), model) {
			face = n
			break
		}
	}
	if face < 0 {
		h := fnv.New32a()
		h.Write([]byte(name))
		face = int(h.Sum32() % 6)
	}
	switch room {
	case "support", "ops", "design":
		return 12 + face
	case "launch", "marketing", "data":
		return 18 + face
	default:
		return 6 + face
	}
}

// DefaultStudioHireLook keeps the rotating outfit but avoids faces already assigned in this room. Explicit wardrobe choices always take precedence.
func DefaultStudioHireLook(room string, staff []StudioEmployee) int {
	var used [6]bool
	for _, p := range staff {
		if p.Room == room && p.Look >= 0 {
			used[p.Look%len(used)] = true
		}
	}
	start := len(staff) * 7 % 24
	for i := range used {
		face := (start + i) % len(used)
		if !used[face] {
			return start - start%len(used) + face
		}
	}
	return start
}

type StudioStep struct {
	Room    string `json:"room"`
	AgentID string `json:"agentId"`
	Report  string `json:"report,omitempty"`
}

type StudioHire struct {
	EmployeeID string `json:"employeeId,omitempty"`
	Name       string `json:"name,omitempty"`
	Skill      string `json:"skill,omitempty"`
	Department string `json:"department,omitempty"`
	Role       string `json:"role"`
	Task       string `json:"task"`
	AgentID    string `json:"agentId,omitempty"`
	Report     string `json:"report,omitempty"`
}

// StudioCharge records only the provider-reported increase for one settled turn.
type StudioCharge struct {
	At  time.Time `json:"at"`
	USD float64   `json:"usd"`
}

// StudioEmployeeID keeps the employee distinct from the per-assignment conversation. Repeated roles on a team get separate seats.
func (it BotItem) StudioEmployeeID(seat int) string {
	if seat == 0 {
		return it.BotID
	}
	if it.Studio == nil || seat < 1 || seat > len(it.Studio.Hires) {
		return ""
	}
	if id := it.Studio.Hires[seat-1].EmployeeID; id != "" {
		return id
	}
	// Older assignments have no durable staff ID.
	role := strings.ToLower(strings.TrimSpace(it.Studio.Hires[seat-1].Role))
	rank := 1
	for _, h := range it.Studio.Hires[:seat-1] {
		if strings.ToLower(strings.TrimSpace(h.Role)) == role {
			rank++
		}
	}
	return fmt.Sprintf("staff/%s/%s/%d/%s", it.WorkspaceID, it.BotID, rank, role)
}

// StudioMission is stored with its BotItem and streamed on the existing item feed.
type StudioMission struct {
	Delivery  bool           `json:"delivery,omitempty"`
	Steps     []StudioStep   `json:"steps,omitempty"`
	Room      string         `json:"room"`
	ProjectID string         `json:"projectId,omitempty"`
	Previous  string         `json:"previous,omitempty"`
	Criteria  string         `json:"criteria,omitempty"`
	Feedback  string         `json:"feedback,omitempty"`
	Seats     int            `json:"seats"`
	Lead      string         `json:"lead"`
	Provider  string         `json:"provider"`
	Phase     string         `json:"phase"`
	ActiveID  string         `json:"activeId,omitempty"`
	Charges   []StudioCharge `json:"charges,omitempty"`
	Hires     []StudioHire   `json:"hires,omitempty"`
}
