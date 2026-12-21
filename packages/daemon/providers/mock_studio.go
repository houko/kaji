//go:build !js

package providers

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoWording is the business-specific vocabulary of the demo team for one company type.
type demoWording struct {
	topics     [8]string
	groups     [3]string
	trial      string
	discussion string
	minutes    string
}

var demoWordings = map[string]demoWording{
	protocol.StudioKindGame: {
		topics:     [8]string{"movement", "camera", "input", "save data", "dialogue", "audio", "interface", "performance"},
		groups:     [3]string{"Development", "Server", "Art"},
		trial:      "a playtest",
		discussion: "Confirm the playable path and send a review build to QA. Block release on any reproducible crash.",
		minutes:    "Agreement: prepare the playable path first, review the test build, then verify the release checklist. Each lead owns the handoffs on the task board.",
	},
	protocol.StudioKindSoftware: {
		topics:     [8]string{"sign-in", "search", "settings", "sync", "notifications", "billing", "accessibility", "performance"},
		groups:     [3]string{"Development", "Backend", "Design"},
		trial:      "a usability session",
		discussion: "Confirm the main user flow and send a review build to QA. Block release on any reproducible crash or data loss.",
		minutes:    "Agreement: build the main user flow first, review the release candidate, then verify the release checklist. Each lead owns the handoffs on the task board.",
	},
	protocol.StudioKindAgency: {
		topics:     [8]string{"brand audit", "moodboard", "wireframes", "copy deck", "visual system", "layouts", "asset handoff", "accessibility"},
		groups:     [3]string{"Production", "Build", "Art"},
		trial:      "a client walkthrough",
		discussion: "Confirm the approved concept and send review proofs to QA. Block delivery on any unresolved client comment.",
		minutes:    "Agreement: settle the approved concept first, review the proofs, then verify the delivery checklist. Each lead owns the handoffs on the task board.",
	},
	protocol.StudioKindContent: {
		topics:     [8]string{"outline", "script", "footage", "voice-over", "captions", "thumbnail", "edit", "distribution"},
		groups:     [3]string{"Production", "Post-production", "Graphics"},
		trial:      "a screening",
		discussion: "Confirm the rough cut and send a review copy to QA. Block publishing on any playback or rights issue.",
		minutes:    "Agreement: lock the rough cut first, review the screening copy, then verify the publishing checklist. Each lead owns the handoffs on the task board.",
	},
}

// demoKind recognizes the company type from the business noun the daemon writes into every non-game brief. A prompt without one belongs to the game studio.
func demoKind(prompt string) demoWording {
	for _, kind := range protocol.StudioKinds {
		if kind != protocol.StudioKindGame && strings.Contains(prompt, "in a "+protocol.StudioKindNoun(kind)) {
			return demoWordings[kind]
		}
	}
	return demoWordings[protocol.StudioKindGame]
}

// studioDemo is a deterministic practice team. It returns text only, so a
// demo assignment can never change checkout files or invoke a real provider.
func studioDemo(prompt string) string {
	header, body, _ := strings.Cut(prompt, "\n")
	if !strings.HasPrefix(header, "[Studio ") {
		return ""
	}
	_, brief, _ := strings.Cut(body, "CEO: ")
	brief, _, _ = strings.Cut(brief, "\n")
	kind := demoKind(body)
	if header == "[Studio strategy]" {
		_, payload, _ := strings.Cut(body, "\n")
		var goal struct{ Round int }
		if json.Unmarshal([]byte(payload), &goal) == nil && goal.Round == 1 {
			return `{"action":"propose","reason":"The practice release has no rehearsal record.","brief":"Rehearse the launch with the support team","criteria":"Record one rehearsal and a named owner for each follow-up."}`
		}
		return `{"action":"hold","reason":"Review the rehearsal before assigning more work."}`
	}
	if header == "[Studio manager]" {
		return "{\"action\":\"approve\",\"reason\":\"Practice handoff reviewed.\"}"
	}
	if strings.HasPrefix(header, "[Studio plan ") {
		var room string
		var seats int
		if n, _ := fmt.Sscanf(header, "[Studio plan %s %d]", &room, &seats); n != 2 || seats < 1 || seats > protocol.MaxSwarmMembers {
			return ""
		}
		roles := map[string][][2]string{
			"product":     {{"Researcher", "Identify the audience and the unmet need."}, {"Designer", "Define a one-screen prototype."}, {"Analyst", "Define a measurable outcome."}},
			"design":      {{"UX Designer", "Map the first-run flow."}, {"Visual Designer", "Define the palette, type and key screens."}, {"Prototyper", "Assemble a clickable prototype."}},
			"engineering": {{"Engineer", "Implement the first user flow."}, {"QA", "Exercise the success and failure paths."}, {"Reviewer", "Review the delivery."}},
			"launch":      {{"Tester", "Rehearse the launch checklist."}, {"Writer", "Prepare a release note."}, {"Support", "Plan a rollback."}},
			"data":        {{"Metrics Lead", "Define the success metric."}, {"Data Engineer", "Verify the tracking events."}, {"Data Analyst", "Read the first results."}},
			"marketing":   {{"Strategist", "Write the positioning."}, {"Copywriter", "Draft the launch copy."}, {"Growth Marketer", "Plan the first channels."}},
			"support":     {{"Support Lead", "List the likely questions."}, {"Tech Writer", "Write the troubleshooting guide."}, {"Community Manager", "Draft reply templates."}},
			"ops":         {{"SRE", "Add health checks and alerts."}, {"Release Engineer", "Tighten the CI pipeline."}, {"Platform Engineer", "Review the configuration."}},
			"security":    {{"Security Engineer", "Review input handling."}, {"Auditor", "Check dependencies and secrets."}, {"Privacy Reviewer", "Review what data is stored."}},
			"meeting":     {{"Facilitator", "Frame the decision and the options."}, {"Skeptic", "Challenge the riskiest assumption."}, {"Note-taker", "Record decisions, owners and open questions."}},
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
		if strings.Contains(body, "Assign exactly ") {
			// Practice plans use a concrete release scenario. Real teams come from the coordinator.
			team = nil
			topics := kind.topics
			checks := []string{"Define scope", "List edge cases", "Identify risks", "Outline a test", "Specify acceptance criteria", "Map dependencies", "Estimate effort", "Plan follow-up"}
			for i := range seats {
				group, role, task := "Design", roles[0][0], roles[0][1]
				if i == 1 {
					role, task = roles[1][0], roles[1][1]
				}
				if i >= 2 {
					j := i - 2
					group, role, task = kind.groups[0], topics[j%8], checks[j/8]+" for "+topics[j%8]+"."
				}
				if seats >= 16 && i >= seats/3 && i < seats*3/4 {
					if i < seats*9/16 {
						group = kind.groups[1]
					} else {
						group = kind.groups[2]
					}
				}
				if i >= max(2, seats*3/4) {
					group, role, task = "QA", "QA", "Test "+topics[i%8]+" · "+checks[i/8]+"."
				}
				if i == seats-1 && seats >= 6 {
					group, role, task = "Release", "Release Engineer", "Check the release checklist and rollback plan."
				}
				team = append(team, map[string]string{"group": group, "role": role, "task": task})
			}
		}
		if _, rest, ok := strings.Cut(body, "\nExact team sizes: "); ok {
			raw, _, _ := strings.Cut(rest, "\n")
			quotas, err := protocol.StudioQuotas(raw, seats)
			if err == nil && len(quotas) > 0 {
				var groups []string
				for k := range quotas {
					groups = append(groups, k)
				}
				sort.Strings(groups)
				i := 0
				for _, k := range groups {
					for range quotas[k] {
						team[i]["group"] = k
						i++
					}
				}
				for ; i < len(team); i++ {
					if quotas[team[i]["group"]] > 0 {
						team[i]["group"] = "Support " + team[i]["group"]
					}
				}
			}
		}
		data, _ := json.Marshal(team)
		return string(data)
	}
	if strings.HasPrefix(header, "[Studio work ") {
		if _, peer, ok := strings.Cut(body, "\nPeer assignment: "); ok {
			task, _, _ := strings.Cut(peer, "\n")
			return "Demo · " + task + " — Check this proposal against the acceptance criteria in " + kind.trial + ". No build was executed."
		}
		_, role, _ := strings.Cut(body, "Your role: ")
		role, _, _ = strings.Cut(role, "\n")
		report := map[string]string{
			"Project coordinator": "Kickoff: product defines acceptance, engineering builds and QA verifies before release.",
			"Product analyst":     "Scope: one end-to-end interaction with a visible success state and a retry path.",
			"QA analyst":          "Check first use, invalid input and retry before requesting release approval.",
			"Release coordinator": "Review the candidate locally and keep the previous checkpoint for rollback.",
			"Operations engineer": "Inspect health checks and rehearse recovery from the last approved checkpoint.",
			"Support specialist":  "Record the steps to reproduce and escalate unresolved failures to engineering.",
			"Data analyst":        "No production usage data is available. Measure first-run completion after release.",
			"Finance controller":  "Practice runs have no provider charges. No purchase or transaction was made.",
			"Researcher":          "A first-time visitor should reach the main action without signing up.",
			"Designer":            "Prototype: title, one primary action, then a visible confirmation.",
			"Analyst":             "Track completion of the first action in under a minute.",
			"Engineer":            "Proposed flow: ready → pending → confirmed. Keep input on error.",
			"QA":                  "Test cases: first run, empty input, duplicate submission and offline retry.",
			"Reviewer":            "Verify that retries do not create duplicate records.",
			"Tester":              "Check onboarding and the main action on desktop and mobile before release.",
			"Writer":              "Release draft: try the new first-run flow and send feedback from the result screen.",
			"Support":             "Keep the previous build available until the first-run checks pass.",
			"UX Designer":         "Flow: landing → one primary action → confirmation, with an empty state for first visits.",
			"Visual Designer":     "Palette: one accent on neutral surfaces; headings at 24 pt and body text at 15 pt.",
			"Prototyper":          "Prototype: three linked screens covering the success path and an error state.",
			"Facilitator":         "Decision: ship the smallest flow first and revisit sign-up after a week of data.",
			"Skeptic":             "Risk: users may not trust the result without a preview. Add one before launch.",
			"Note-taker":          "Owners: design drafts the preview, engineering builds it, launch verifies it.",
			"Metrics Lead":        "Metric: share of first visits that complete the main action within a minute.",
			"Data Engineer":       "Tracking: one event per step, with no personal data in the properties.",
			"Data Analyst":        "Read the funnel after a week; flag any step that loses more than half the users.",
			"Strategist":          "Positioning: the fastest way to finish the main task, no sign-up required.",
			"Copywriter":          "Headline draft: Get it done in one step. Body: try it now, no account needed.",
			"Growth Marketer":     "Channels: start with the existing community and a short demo video.",
			"Support Lead":        "Likely questions: where data is saved, how to undo, and what happens offline.",
			"Tech Writer":         "Guide: reproduce, check the connection, retry, then contact support with the log.",
			"Community Manager":   "Template: thank the user, restate the issue, give the fix and a follow-up date.",
			"SRE":                 "Add a health endpoint and alert after three failed checks in a row.",
			"Release Engineer":    "CI: run lint, tests and a build on every push; block merges on failure.",
			"Platform Engineer":   "Move hard-coded settings into one config file with safe defaults.",
			"Security Engineer":   "Validate and length-limit every input; escape output in the result screen.",
			"Auditor":             "No secrets in the repository; pin dependency versions and review updates.",
			"Privacy Reviewer":    "Store only what the feature needs and document how users delete it.",
		}[role]
		if report == "" {
			_, assignment, _ := strings.Cut(body, "\nYour assignment: ")
			report, _, _ = strings.Cut(assignment, "\n")
		}
		return "Demo · " + brief + " — " + report
	}
	if header == "[Studio discussion]" {
		_, team, _ := strings.Cut(body, "\nTeam: ")
		team, _, _ = strings.Cut(team, "\n")
		return "Demo · " + team + " — " + kind.discussion
	}
	if header == "[Studio minutes]" {
		return "Demo · " + kind.minutes
	}
	if header == "[Studio review]" {
		return "Demo · " + brief + " — Review the team's proposals below. No code was changed or published."
	}
	return ""
}
