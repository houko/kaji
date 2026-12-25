//go:build labintegration

package lab

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestInstalledRetestCommand(t *testing.T) {
	if os.Getenv("LAB_EXPECTED_DIGEST") == "" {
		return
	}
	path := filepath.Join(os.Getenv("KAJI_HOME"), "..", "..", "groups.json")
	data, err := os.ReadFile(path)
	var reg registry
	if err != nil || json.Unmarshal(data, &reg) != nil || reg.Groups["live"] == nil {
		t.Fatal("unavailable check registry")
	}
	rounds := reg.Groups["live"].Rounds
	if len(rounds) == 0 || rounds[len(rounds)-1].Result != "interrupted" {
		t.Fatal("verification started before its durable receipt")
	}
	out, err := exec.Command(os.Getenv("KAJI_CLI_PATH"), "version", "--json").CombinedOutput()
	if err != nil || !strings.Contains(string(out), os.Getenv("LAB_EXPECTED_DIGEST")) {
		t.Fatal("installed server differs from expected build")
	}
}

func TestFollowAdoptAndRetest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base := t.TempDir()
	l, err := openLab(base, "test-machine")
	require(err)
	defer func() {
		if l != nil {
			l.lock.Release()
		}
	}()
	reload := func() { t.Helper(); l.lock.Release(); l, err = openLab(base, "test-machine"); require(err) }
	first, second := stageBuilds(t, l, require)
	latest := filepath.Join(l.Root, "latest.json")
	require(devrelease.WriteJSON(latest, first))
	require(l.follow(ctx))
	if l.Active != first {
		t.Fatal("missed first build")
	}
	original, err := l.launch(ctx, "live", t.TempDir(), "demo", "Review project")
	require(err)
	liveHome, stoppedHome := l.home("live"), l.home("stopped")
	defer func() {
		for _, h := range []string{liveHome, stoppedHome} {
			if err := devrelease.Shutdown(h, false); err != nil {
				t.Error(err)
			}
		}
	}()
	dormant, err := l.launch(ctx, "stopped", t.TempDir(), "demo", "Check project")
	require(err)
	settle := func(name string, expectRequest bool) {
		t.Helper()
		c, err := l.route(ctx, name)
		require(err)
		defer c.Close()
		end := time.Now().Add(35 * time.Second)
		for time.Now().Before(end) {
			a, err := c.GetSession(ctx, l.Groups[name].Session)
			require(err)
			if len(a.PendingPermissions) > 0 {
				if !expectRequest || a.Provider != "demo" {
					t.Fatal("unexpected permission")
				}
				require(c.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: a.ID, PermissionID: a.PendingPermissions[0].ID, Decision: protocol.PermissionDeny}))
				expectRequest = false
			} else if a.Status == protocol.SessionStatusIdle && len(a.QueuedMessages) == 0 && !expectRequest {
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
		t.Fatal("demo did not settle")
	}
	settle("live", false)
	settle("stopped", false)
	require(l.stop(ctx, "stopped"))
	m, err := l.Verify(second)
	require(err)
	t.Setenv("LAB_EXPECTED_DIGEST", m.Server)
	exe, err := os.Executable()
	require(err)
	if err = l.check(ctx, "live", "identity", "baseline", []string{exe, "-test.run=^TestInstalledRetestCommand$"}); err == nil {
		t.Fatal("first version unexpectedly has the second digest")
	}
	r := l.Groups["live"].Rounds[0]
	if !r.Delivered || !strings.Contains(r.Output, "installed server differs from expected build") {
		t.Fatalf("unexpected baseline %+v", r)
	}
	require(devrelease.WriteJSON(latest, second))
	require(l.follow(ctx))
	if l.Active != second || l.Previous != first {
		t.Fatal("missed publication")
	}
	// The failure report contains "publish", so the demo asks for a permission. The migration must not approve or bypass it.
	cl, err := l.route(ctx, "live")
	require(err)
	deadline := time.Now().Add(25 * time.Second)
	for {
		a, err := cl.GetSession(ctx, original)
		require(err)
		if len(a.PendingPermissions) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected a pending request")
		}
		time.Sleep(150 * time.Millisecond)
	}
	cl.Close()
	rows, err := l.syncGroups(ctx)
	require(err)
	if len(rows) != 2 || rows[0].State != "busy" || rows[1].State != "stopped" || l.Groups["stopped"].Owner != second {
		t.Fatalf("selective adoption %+v", rows)
	}
	if _, ok, err := control.Find(stoppedHome); err != nil || ok {
		t.Fatal("stopped group left running", err)
	}
	settle("live", true)
	require(l.prepareMove(ctx, "live", true))
	reload()
	require(l.retest(ctx, "live", second, "install the expected server"))
	reload()
	g := l.Groups["live"]
	if g.Session != original || g.Owner != second || len(g.Rounds) != 2 || g.Rounds[1].Result != "pass" || !g.Rounds[1].Delivered {
		t.Fatalf("verification lost %+v", g)
	}
	require(l.rollback(ctx))
	reload()
	require(l.follow(ctx))
	if l.Active != first {
		t.Fatal("watcher undid rollback")
	}
	settle("live", false)
	require(l.stop(ctx, "live"))
	// A previous CLI did not save a stop inventory. Recover it from the closed group without its binary.
	l.Groups["live"].StoppedSessions = nil
	require(l.save())
	reload()
	// Both groups have closed their daemons. Take them back without access to the previous executable.
	require(os.Rename(l.Release(second), l.Release(second)+".offline"))
	rows, err = l.syncGroups(ctx)
	require(err)
	for _, r := range rows {
		if r.State != "stopped" || r.Owner != first {
			t.Fatalf("stopped adoption %+v", r)
		}
	}
	if l.Groups["stopped"].Session != dormant {
		t.Fatal("task identity changed")
	}
	settle("stopped", false)
}
