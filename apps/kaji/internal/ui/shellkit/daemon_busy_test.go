package shellkit

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonBusySummaryIncludesKilnAndOAuth(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	cx.SetLocale("en")
	app := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
	app.ServerInfo.Set(protocol.ServerInfoPayload{
		Features: protocol.ServerFeatures{UpdateGate: true},
	})
	app.Lifecycle.Updates.Busy.Set(protocol.DaemonBusy{
		Busy:       true,
		KilnJobs:   2,
		OAuthFlows: 1,
		Work: []protocol.DaemonBusyWork{
			{Kind: protocol.BusyWorkKiln, ID: "kiln-1", Title: "Kiln arcade"},
			{Kind: protocol.BusyWorkOAuth, ID: "gw-1", Title: "Google Workspace OAuth"},
		},
	})

	summary := DaemonBusySummary(cx, app)
	if summary != "2 Kiln jobs, 1 OAuth flow" {
		t.Fatalf("DaemonBusySummary = %q, want %q", summary, "2 Kiln jobs, 1 OAuth flow")
	}

	workList := DaemonBusyWorkList(cx, app)
	if !strings.Contains(workList, "Kiln arcade (Kiln)") || !strings.Contains(workList, "Google Workspace OAuth (OAuth)") {
		t.Fatalf("DaemonBusyWorkList = %q", workList)
	}
}
