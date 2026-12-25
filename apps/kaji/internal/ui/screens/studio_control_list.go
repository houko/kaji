package screens

import (
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlSection is what an employee is doing, in the order the lists of the staff show it.
type controlSection uint8

const (
	sectionNeeds controlSection = iota
	sectionFailed
	sectionReady
	sectionWorking
	sectionIdle
)

// controlNeedKind is what an employee waits for.
type controlNeedKind uint8

const (
	needNothing controlNeedKind = iota
	needPermission
	needQuestion
	needPlan
	needAccept
	// needLook is a wait the room cannot answer, such as an order stopped for its owner; opening the employee or the chat does.
	needLook
)

// controlNeed is the first thing an employee waits for, as the list and the employee's page ask it.
type controlNeed struct {
	Kind controlNeedKind
	// ID is the request's, or the order's.
	ID         string
	Permission protocol.SessionPermissionRequest
	Question   protocol.SessionQuestionRequest
	Since      time.Time
}

// controlNeedOf is what e waits for. A permission comes before a question, which comes before its order.
func controlNeedOf(e controlEmployee) controlNeed {
	switch {
	case len(e.Permissions) > 0:
		p := e.Permissions[0]
		return controlNeed{Kind: needPermission, ID: p.ID, Permission: p, Since: p.CreatedAt}
	case len(e.Questions) > 0:
		q := e.Questions[0]
		kind := needQuestion
		if q.Kind == "plan" {
			kind = needPlan
		}
		return controlNeed{Kind: kind, ID: q.ID, Question: q, Since: q.CreatedAt}
	case e.HasMission && e.MissionPhase == "review" && e.MissionStatus == protocol.BotItemNeedsYou && e.Status == ctrlAttention:
		return controlNeed{Kind: needAccept, ID: e.MissionID}
	case e.Status == ctrlAttention:
		// A session that stopped with a result or an error waits to be read, not answered.
		if k := protocol.AttentionKind(e.WaitReason); k != protocol.AttentionFinished && k != protocol.AttentionError {
			return controlNeed{Kind: needLook, ID: e.ID}
		}
	}
	return controlNeed{}
}

func controlSectionOf(e controlEmployee) controlSection {
	if controlNeedOf(e).Kind != needNothing {
		return sectionNeeds
	}
	switch e.Status {
	case ctrlError:
		return sectionFailed
	case ctrlAttention:
		if protocol.AttentionKind(e.WaitReason) == protocol.AttentionError {
			return sectionFailed
		}
		return sectionReady
	case ctrlWorking, ctrlThinking:
		return sectionWorking
	}
	return sectionIdle
}

// speakForOrders leaves an order's own wait, to be accepted or resumed, with one of its team, so a decision is asked once: its lead, else the first in the list. The others rest until it is made. What a session asks or failed at itself stays with that session.
func speakForOrders(list []controlEmployee, lead func(missionID string) string) []controlEmployee {
	type wait struct {
		order, reason string
		section       controlSection
	}
	waits := func(e controlEmployee) (wait, bool) {
		if !e.HasMission || e.MissionID == "" || len(e.Permissions)+len(e.Questions) > 0 {
			return wait{}, false
		}
		s := controlSectionOf(e)
		return wait{e.MissionID, e.WaitReason, s}, s == sectionNeeds || s == sectionFailed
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
			out[i].Status, out[i].WaitReason, out[i].SpokenFor = ctrlIdle, "", true
		}
	}
	return out
}

// resumable reports whether e's order stopped in a way Resume continues.
func (e controlEmployee) resumable() bool {
	return e.HasMission && !e.SpokenFor && (e.MissionPhase == "stopped" || e.MissionPhase == "queue-error" || e.Status == ctrlError)
}

// matchControl reports whether e answers a search for query in its name, role, department or task.
func matchControl(e controlEmployee, department, query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, s := range []string{e.Name, e.Role, department, e.TaskLabel} {
		if strings.Contains(strings.ToLower(s), query) {
			return true
		}
	}
	return false
}
