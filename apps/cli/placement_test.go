package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func machineAt(cpu float64) func() protocol.MachineStatus {
	return func() protocol.MachineStatus {
		total, free := uint64(16<<30), uint64(12<<30)
		return protocol.MachineStatus{Cores: 4, CPUBusyPercent: &cpu, MemoryTotal: &total, MemoryAvailable: &free}
	}
}

// kaji run --on auto lets the daemon choose the host and does the whole run there.
func TestCLIRunOnTheLeastLoadedHost(t *testing.T) {
	d, remote := startLoadedCLIDaemon(t, machineAt(95)), startLoadedCLIDaemon(t, machineAt(10))
	repo, origin := newShipRepo(t)
	// Both checkouts pull from the bare repository on disk.
	testGit(t, repo, "remote", "set-url", "origin", origin)
	testGit(t, repo, "push", "--quiet", "origin", "main")
	there := filepath.Join(t.TempDir(), "checkout")
	testGit(t, repo, "clone", "--quiet", "-b", "main", origin, there)
	if _, err := remote.cl.CreateProject(remote.ctx, protocol.CreateProjectRequest{Path: there}); err != nil {
		t.Fatal(err)
	}
	host := linkHost(t, d, remote, buildServer)

	st := cliJSON[protocol.PlacementStatus](t, d.Addr(), "cluster", "load")
	if len(st.Hosts) != 2 || st.Hosts[0].Reason != protocol.PlacementCPU || st.Hosts[1].ID != host.ID || !st.Hosts[1].Next {
		t.Fatalf("cluster load: %+v", st)
	}
	out, err := runCLI(t, "--host", d.Addr(), "cluster", "load")
	if err != nil || !strings.Contains(out, "no: cpu") || !strings.Contains(out, "95% / 80%") || !strings.Contains(out, "0 / 4") {
		t.Errorf("the table is\n%s%v", out, err)
	}

	res := cliJSON[struct{ SessionID, Status, Host string }](t, d.Addr(), "run", "--on", "auto", "--cwd", repo, "--provider", "demo", "Say hello")
	if res.Host != host.ID || res.Status != "completed" {
		t.Fatalf("run: %+v", res)
	}
	ag, err := remote.cl.GetSession(remote.ctx, res.SessionID)
	if err != nil || strings.HasPrefix(ag.Cwd, repo) {
		t.Errorf("the session on the host: %+v, %v", ag.Cwd, err)
	}
	if list, err := d.cl.ListSessions(d.ctx, "", true); err != nil || len(list) != 0 {
		t.Errorf("this host has %d sessions, %v", len(list), err)
	}

	for _, args := range [][]string{{"--workspace", "ws-1"}, {"--profile", "Reviewer"}} {
		if err := runCLIError(d.Addr(), append([]string{"run", "--on", "auto", "Say hello"}, args...)...); err == nil || !strings.Contains(err.Error(), "--on auto") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
