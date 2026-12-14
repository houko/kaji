//go:build !js

package providers

import (
	"encoding/json"
	"fmt"
	"strings"
)

// studioDemo is a deterministic practice team. It returns text only, so a
// demo assignment can never change checkout files or invoke a real provider.
func studioDemo(prompt string) string {
	header, body, _ := strings.Cut(prompt, "\n")
	if !strings.HasPrefix(header, "[Studio ") {
		return ""
	}
	_, brief, _ := strings.Cut(body, "CEO: ")
	brief, _, _ = strings.Cut(brief, "\n")
	if strings.HasPrefix(header, "[Studio plan ") {
		var room string
		var seats int
		if n, _ := fmt.Sscanf(header, "[Studio plan %s %d]", &room, &seats); n != 2 || seats < 1 || seats > 3 {
			return ""
		}
		roles := map[string][][2]string{
			"product":     {{"Researcher", "Identify the audience and the unmet need."}, {"Designer", "Define a one-screen prototype."}, {"Analyst", "Define a measurable outcome."}},
			"engineering": {{"Engineer", "Implement the first user flow."}, {"QA", "Exercise the success and failure paths."}, {"Reviewer", "Review the delivery."}},
			"launch":      {{"Tester", "Rehearse the launch checklist."}, {"Writer", "Prepare a release note."}, {"Support", "Plan a rollback."}},
		}[room]
		if strings.Contains(strings.ToLower(brief), "test") || strings.Contains(brief, "测试") {
			roles = [][2]string{{"QA", "Verify the acceptance criteria."}, {"Reviewer", "Check the regression risks."}}
		}
		if len(roles) == 0 {
			return ""
		}
		var team []map[string]string
		for _, role := range roles[:min(len(roles), seats)] {
			team = append(team, map[string]string{"role": role[0], "task": role[1]})
		}
		data, _ := json.Marshal(team)
		return string(data)
	}
	if strings.HasPrefix(header, "[Studio work ") {
		_, role, _ := strings.Cut(body, "Your role: ")
		role, _, _ = strings.Cut(role, "\n")
		report := map[string]string{
			"Researcher": "A first-time visitor should reach the main action without signing up.",
			"Designer":   "Prototype: title, one primary action, then a visible confirmation.",
			"Analyst":    "Track completion of the first action in under a minute.",
			"Engineer":   "Proposed flow: ready → pending → confirmed. Keep input on error.",
			"QA":         "Test cases: first run, empty input, duplicate submission and offline retry.",
			"Reviewer":   "Verify that retries do not create duplicate records.",
			"Tester":     "Check onboarding and the main action on desktop and mobile before release.",
			"Writer":     "Release draft: try the new first-run flow and send feedback from the result screen.",
			"Support":    "Keep the previous build available until the first-run checks pass.",
		}[role]
		return "Demo · " + brief + " — " + report
	}
	if header == "[Studio review]" {
		return "Demo · " + brief + " — Review the team's proposals below. No code was changed or published."
	}
	return ""
}
