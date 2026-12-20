package protocol

import "strings"

const StudioQualityThreshold = 8

var StudioQualityRoles = [...]string{"art director", "game producer", "independent QA"}

type StudioCritique struct {
	Role        string `json:"role"`
	Score       int    `json:"score"`
	Action      string `json:"action"`
	Observation string `json:"observation"`
	Fix         string `json:"fix,omitempty"`
}

type StudioQualityRound struct {
	Tree     string           `json:"tree"`
	Playtest string           `json:"playtest,omitempty"`
	Frames   []string         `json:"frames,omitempty"`
	Verdicts []StudioCritique `json:"verdicts,omitempty"`
	Failure  string           `json:"failure,omitempty"`
}

// Only the latest complete panel can certify the checked tree.
func (m *StudioMission) QualityApproved() bool {
	if m.QualityCheck == "" || m.Stage < StudioEngineeringStage || m.Stage > StudioReleaseStage {
		return true
	}
	if len(m.QualityRounds) == 0 || !m.Evidence.Passed() {
		return false
	}
	q := m.QualityRounds[len(m.QualityRounds)-1]
	if q.Tree == "" || q.Tree != m.Evidence.Tree || q.Failure != "" || len(q.Frames) < 2 || strings.TrimSpace(q.Playtest) == "" || len(q.Verdicts) != len(StudioQualityRoles) {
		return false
	}
	for i, v := range q.Verdicts {
		if v.Role != StudioQualityRoles[i] || v.Action != "approve" || v.Score < StudioQualityThreshold || v.Score > 10 || strings.TrimSpace(v.Observation) == "" {
			return false
		}
	}
	return true
}
