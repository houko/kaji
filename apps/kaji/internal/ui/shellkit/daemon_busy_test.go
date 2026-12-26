package shellkit

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonBusySummaryIncludesKilnOAuthAndDeploys(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	t.Cleanup(cx.Dispose)
	cx.SetLocale("en")
	app := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
	app.ServerInfo.Set(protocol.ServerInfoPayload{
		Features: protocol.ServerFeatures{UpdateGate: true},
	})
	app.Lifecycle.Updates.Busy.Set(protocol.DaemonBusy{
		Busy:       true,
		KilnJobs:   2,
		OAuthFlows: 1,
		Deploys:    1,
		Work: []protocol.DaemonBusyWork{
			{Kind: protocol.BusyWorkKiln, ID: "kiln-1", Title: "Kiln arcade"},
			{Kind: protocol.BusyWorkOAuth, ID: "gw-1", Title: "Google Workspace OAuth"},
			{Kind: protocol.BusyWorkDeploy, ID: "run-1", Title: "deploy web → prod"},
		},
	})

	summary := DaemonBusySummary(cx, app)
	if summary != "2 Kiln jobs, 1 OAuth flow, 1 deploy" {
		t.Fatalf("DaemonBusySummary = %q, want %q", summary, "2 Kiln jobs, 1 OAuth flow, 1 deploy")
	}

	workList := DaemonBusyWorkList(cx, app)
	if !strings.Contains(workList, "Kiln arcade (Kiln)") || !strings.Contains(workList, "Google Workspace OAuth (OAuth)") || !strings.Contains(workList, "• deploy web → prod") {
		t.Fatalf("DaemonBusyWorkList = %q", workList)
	}
}
