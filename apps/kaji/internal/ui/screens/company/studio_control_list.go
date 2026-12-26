package company

import (
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ControlSection is what an employee is doing, in the order the lists of the staff show it.
type ControlSection uint8

const (
	SectionNeeds ControlSection = iota
	SectionFailed
	SectionReady
	SectionWorking
	SectionIdle
)

// ControlNeedKind is what an employee waits for.
type ControlNeedKind uint8

const (
	NeedNothing ControlNeedKind = iota
	NeedPermission
	NeedQuestion
	NeedPlan
	NeedAccept
	// needLook is a wait the room cannot answer, such as an order stopped for its owner; opening the employee or the chat does.
	NeedLook
)

// controlNeed is the first thing an employee waits for, as the list and the employee's page ask it.
type controlNeed struct {
	Kind ControlNeedKind
	// ID is the request's, or the order's.
	ID         string
	Permission protocol.SessionPermissionRequest
	Question   protocol.SessionQuestionRequest
	Since      time.Time
}

// ControlNeedOf is what e waits for. A permission comes before a question, which comes before its order.
func ControlNeedOf(e ControlEmployee) controlNeed {
	switch {
	case len(e.Permissions) > 0:
		p := e.Permissions[0]
		return controlNeed{Kind: NeedPermission, ID: p.ID, Permission: p, Since: p.CreatedAt}
	case len(e.Questions) > 0:
		q := e.Questions[0]
		kind := NeedQuestion
		if q.Kind == "plan" {
			kind = NeedPlan
		}
		return controlNeed{Kind: kind, ID: q.ID, Question: q, Since: q.CreatedAt}
	case e.HasMission && e.MissionPhase == "review" && e.MissionStatus == protocol.BotItemNeedsYou && e.Status == CtrlAttention:
		return controlNeed{Kind: NeedAccept, ID: e.MissionID}
	case e.Status == CtrlAttention:
		// A session that stopped with a result or an error waits to be read, not answered.
		if k := protocol.AttentionKind(e.WaitReason); k != protocol.AttentionFinished && k != protocol.AttentionError {
			return controlNeed{Kind: NeedLook, ID: e.ID}
		}
	}
	return controlNeed{}
}

func ControlSectionOf(e ControlEmployee) ControlSection {
	if ControlNeedOf(e).Kind != NeedNothing {
		return SectionNeeds
	}
	switch e.Status {
	case CtrlError:
		return SectionFailed
	case CtrlAttention:
		if protocol.AttentionKind(e.WaitReason) == protocol.AttentionError {
			return SectionFailed
		}
		return SectionReady
	case CtrlWorking, CtrlThinking:
		return SectionWorking
	}
	return SectionIdle
}

// SpeakForOrders leaves an order's own wait, to be accepted or resumed, with one of its team, so a decision is asked once: its lead, else the first in the list. The others rest until it is made. What a session asks or failed at itself stays with that session.
func SpeakForOrders(list []ControlEmployee, lead func(missionID string) string) []ControlEmployee {
	type wait struct {
		order, reason string
		section       ControlSection
	}
	waits := func(e ControlEmployee) (wait, bool) {
		if !e.HasMission || e.MissionID == "" || len(e.Permissions)+len(e.Questions) > 0 {
			return wait{}, false
		}
		s := ControlSectionOf(e)
		return wait{e.MissionID, e.WaitReason, s}, s == SectionNeeds || s == SectionFailed
	}
	speaker := map[wait]int{}
	for i, e := range list {
		if w, ok := waits(e); ok {
			if _, taken := speaker[w]; !taken || e.Name == lead(e.MissionID) {
				speaker[w] = i
			}
		}
	}
	out := slices.Clone(list)
	for i, e := range list {
		if w, ok := waits(e); ok && speaker[w] != i {
			out[i].Status, out[i].WaitReason, out[i].SpokenFor = CtrlIdle, "", true
		}
	}
	return out
}

// resumable reports whether e's order stopped in a way Resume continues.
func (e ControlEmployee) Resumable() bool {
	return e.HasMission && !e.SpokenFor && (e.MissionPhase == "stopped" || e.MissionPhase == "queue-error" || e.Status == CtrlError)
}

// MatchControl reports whether e answers a search for query in its name, role, department or task.
func MatchControl(e ControlEmployee, department, query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, s := range []string{e.Name, e.Role, department, e.TaskLabel} {
		if strings.Contains(strings.ToLower(s), query) {
			return true
		}
	}
	return false
}
