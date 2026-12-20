//go:build !js

package server

import (
	"os"
	"testing"
)

func TestStudioLiveCompany(t *testing.T) {
	if os.Getenv("KAJI_LIVE_COMPANY") != "1" {
		t.Skip("opt in with KAJI_LIVE_COMPANY=1 to spend ChatGPT subscription quota")
	}
	result, err := DeliverStudio(t.Context(), StudioDelivery{
		Output: os.Getenv("KAJI_TURN_LEDGER"), MaxTurns: 40, ApproveLocal: true,
		Brief:     "Local rehearsal only. Build just index.html containing the single line <h1>Launch day</h1>. Engineering implements it as one task. All other departments deliver short text reports only and never edit files. Do not use external services, publish, commit or install anything. No external data is required. Keep reports to two short sentences.",
		Criteria:  "For engineering and QA only, index.html contains the literal <h1>Launch day</h1>. For other stages a concise local rehearsal note with any limitations is enough.",
		Objective: "Make this local static launch page ready for internal review.", Check: `test -f index.html && grep -Fq '<h1>Launch day</h1>' index.html`}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("all stages complete in %d subscription turns, verified %s", result.Turns, result.Package.Path)
}
