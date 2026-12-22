package screens

import (
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlSection is a part of the phone's control room list, in the order they show.
type controlSection uint8

const (
	sectionNeeds controlSection = iota
	sectionFailed
	sectionReady
	sectionWorking
	sectionIdle
	sectionDone // the orders accepted today, which are not people
	controlSections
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
	Permission protocol.AgentPermissionRequest
	Question   protocol.AgentQuestionRequest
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
		// An agent that stopped with a result or an error waits to be read, not answered.
		if k := protocol.AttentionKind(e.WaitReason); k != protocol.AttentionFinished && k != protocol.AttentionError {
			return controlNeed{Kind: needLook, ID: e.ID}
		}
	}
	return controlNeed{}
}

// Text is what a permission would do, in full: its command, else the file or description it names. The title line above it already says a text equal to it.
func (n controlNeed) Text() (text string, mono bool) {
	p := n.Permission
	title := n.Title()
	for _, c := range []struct {
		text string
		mono bool
	}{{p.Command, true}, {p.FilePath, true}, {p.Description, false}} {
		if t := strings.TrimSpace(c.text); t != "" && t != title {
			return t, c.mono
		}
	}
	return "", false
}

// Title is the request in a line.
func (n controlNeed) Title() string {
	switch n.Kind {
	case needPermission:
		return nonEmptyStr(n.Permission.Title, n.Permission.ToolName)
	case needQuestion:
		if qs := n.Question.Questions; len(qs) > 0 && qs[0].Question != "" {
			return qs[0].Question
		}
		return n.Question.Title
	case needPlan:
		return nonEmptyStr(n.Question.Title, n.Question.PlanText)
	}
	return ""
}

// Choices are the options one tap answers the question with: those of a single question with one choice. A form of several questions, or a free answer, opens the employee's page.
func (n controlNeed) Choices() []protocol.AgentQuestionOption {
	qs := n.Question.Questions
	if n.Kind != needQuestion || len(qs) != 1 || qs[0].MultiSelect || len(qs[0].Options) > 6 {
		return nil
	}
	return qs[0].Options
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

// speakForOrders leaves an order's own wait, to be accepted or resumed, with one of its team, so a decision is asked once: its lead, else the first in the list. The others rest until it is made. What an agent asks or failed at itself stays with that agent.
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

// controlRow places an employee in the list.
type controlRow struct {
	ID      string
	Section controlSection
}

// arrangeControlRows orders list by section, what waited longest first. While still, a row keeps the place it had in prev and a new one joins the end of its section, so nothing moves under a finger reading further down; a row that no longer needs an answer always leaves that section.
func arrangeControlRows(prev []controlRow, list []controlEmployee, still bool) []controlRow {
	since := map[string]time.Time{}
	rows := make([]controlRow, 0, len(list))
	for _, e := range list {
		rows = append(rows, controlRow{ID: e.ID, Section: controlSectionOf(e)})
		since[e.ID] = controlNeedOf(e).Since
	}
	rank := map[string]int{}
	if still {
		was := map[string]controlSection{}
		for i, r := range prev {
			rank[r.ID], was[r.ID] = i, r.Section
		}
		for i, r := range rows {
			if s, ok := was[r.ID]; ok && s != sectionNeeds && r.Section != sectionNeeds {
				rows[i].Section = s
			} else if !ok || s != r.Section {
				rank[r.ID] = len(prev)
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b controlRow) int {
		if a.Section != b.Section {
			return int(a.Section) - int(b.Section)
		}
		if still {
			return rank[a.ID] - rank[b.ID]
		}
		if a.Section != sectionNeeds {
			return 0
		}
		sa, sb := since[a.ID], since[b.ID]
		if sa.IsZero() != sb.IsZero() {
			// What has no time waits behind what has one.
			if sa.IsZero() {
				return 1
			}
			return -1
		}
		return sa.Compare(sb)
	})
	return rows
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

// ordersAcceptedOn are the orders accepted on now's day, the latest first.
func ordersAcceptedOn(items []protocol.BotItem, now time.Time) []protocol.BotItem {
	var out []protocol.BotItem
	for _, it := range items {
		if acceptedToday(it, now) {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.BotItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out
}
