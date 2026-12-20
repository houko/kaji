//go:build !js

package providers

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStudioDemoKinds(t *testing.T) {
	game := "You lead Engine in a game studio. Work within this discipline on the brief."
	software := "You lead Frontend in a software company. Work within this discipline on the brief."
	content := "Chair the executive meeting. Record decisions, owners and deadlines. You work in a content studio."
	discussion := func(brief string) string {
		return studioDemo("[Studio discussion]\n" + brief + "\nCEO: Ship it\nTeam: Art\n")
	}
	if got := discussion(game); got != "Demo · Art — Confirm the playable path and send a review build to QA. Block release on any reproducible crash." {
		t.Fatalf("game discussion changed: %q", got)
	}
	if got := studioDemo("[Studio minutes]\n" + game + "\nCEO: Ship it\n"); got != "Demo · Agreement: prepare the playable path first, review the test build, then verify the release checklist. Each lead owns the handoffs on the task board." {
		t.Fatalf("game minutes changed: %q", got)
	}
	if got := studioDemo("[Studio work design]\n" + game + "\nCEO: Ship it\nPeer assignment: Review the art\n"); got != "Demo · Review the art — Check this proposal against the acceptance criteria in a playtest. No build was executed." {
		t.Fatalf("game peer review changed: %q", got)
	}
	for _, brief := range []string{software, content} {
		for _, prompt := range []string{discussion(brief), studioDemo("[Studio minutes]\n" + brief + "\nCEO: Ship it\n"), studioDemo("[Studio work design]\n" + brief + "\nCEO: Ship it\nPeer assignment: Review\n")} {
			if prompt == "" || strings.Contains(prompt, "playable") || strings.Contains(prompt, "playtest") {
				t.Fatalf("game wording outside a game studio: %q", prompt)
			}
		}
	}
	plan := func(brief string) []map[string]string {
		var team []map[string]string
		if err := json.Unmarshal([]byte(studioDemo("[Studio plan engineering 8]\n"+brief+"\nCEO: Ship it\nAssign exactly 8 roles.")), &team); err != nil || len(team) != 8 {
			t.Fatalf("plan %v %v", team, err)
		}
		return team
	}
	if team := plan(game); team[2]["role"] != "movement" || team[2]["group"] != "Development" {
		t.Fatalf("game practice topics changed: %v", team)
	}
	for _, member := range plan(software) {
		for _, topic := range []string{"movement", "camera", "save data", "dialogue"} {
			if member["role"] == topic || strings.Contains(member["task"], topic) {
				t.Fatalf("game topic in a software plan: %v", member)
			}
		}
	}
}
