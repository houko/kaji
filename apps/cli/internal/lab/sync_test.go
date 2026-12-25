package lab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSyncSeparatesManualAndIncompleteGroups(t *testing.T) {
	l := newLab(t)
	l.Active = "current"
	l.Groups["manual"] = &Group{Owner: "old", Session: "a", Move: &Transfer{Phase: "prepared", To: "current", From: "old"}}
	l.Groups["starting"] = &Group{Owner: "old"}
	l.Groups["already"] = &Group{Owner: "current", Session: "b"}
	r, err := l.syncGroups(t.Context())
	if err != nil || len(r) != 3 || r[0].State != "current" || r[1].State != "manual" || r[2].State != "starting" {
		t.Fatalf("report %+v: %v", r, err)
	}
	if l.Groups["manual"].Move == nil {
		t.Fatal("watcher committed a manual transfer")
	}
}

func TestFailedReleaseIsNotRetriedUntilItChanges(t *testing.T) {
	l := newLab(t)
	l.Active = "active"
	for _, id := range []string{strings.Repeat("a", 64), strings.Repeat("b", 64)} {
		if err := devrelease.WriteJSON(filepath.Join(l.Root, "latest.json"), id); err != nil {
			t.Fatal(err)
		}
		if err := l.follow(t.Context()); err == nil || l.Active != "active" || l.Failed != id {
			t.Fatal("bad candidate displaced active release", err)
		}
		if err := l.follow(t.Context()); err != nil {
			t.Fatal("retried failed build", err)
		}
	}
	if err := l.rollback(t.Context()); err == nil {
		t.Fatal("rollback without a previous build")
	}
}

func TestForegroundCommandWaitsForWatchPass(t *testing.T) {
	base := t.TempDir()
	l, err := openLab(base, "host")
	if err != nil {
		t.Fatal(err)
	}
	release := time.AfterFunc(120*time.Millisecond, l.lock.Release)
	defer release.Stop()
	next, err := waitLab(t.Context(), base, "host")
	if err != nil {
		t.Fatal(err)
	}
	next.lock.Release()
}

func TestWatchReleasesRegistryBetweenPasses(t *testing.T) {
	base := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	l, err := openLab(base, "host")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runPass(ctx, base, "host", false); !errors.Is(err, config.ErrDaemonRunning) {
		t.Fatal("overlap", err)
	}
	l.lock.Release()
	for range 2 {
		if _, err = runPass(ctx, base, "host", false); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetestRequiresAFailedDeliveredRound(t *testing.T) {
	l := newLab(t)
	g := &Group{Session: "a", Owner: "v1"}
	l.Groups["task"] = g
	for _, r := range []Round{{Result: "pass", Delivered: true}, {Result: "fail", Delivered: false}, {Result: "fail", Delivered: true, Build: "v2"}} {
		g.Rounds = []Round{r}
		if err := l.retest(t.Context(), "task", "v2", "change"); err == nil || l.Active != "" || len(g.Rounds) != 1 {
			t.Fatal("unexpected activation")
		}
	}
	if _, err := os.Stat(filepath.Join(l.Root, "groups.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid retest changed registry")
	}
}

func TestWatcherEmitsChangesAndStops(t *testing.T) {
	base := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	done := make(chan error, 1)
	go func() {
		err := watch(ctx, base, "host", false, time.Second, writer)
		writer.CloseWithError(err)
		done <- err
	}()
	dec := json.NewDecoder(reader)
	var before, after syncResult
	if err := dec.Decode(&before); err != nil || before.Active != "" {
		t.Fatal(before, err)
	}
	l, err := openLab(base, "host")
	if err != nil {
		t.Fatal(err)
	}
	l.Active = "second"
	err = l.save()
	l.lock.Release()
	if err != nil {
		t.Fatal(err)
	}
	if err = dec.Decode(&after); err != nil || after.Active != "second" {
		t.Fatal(after, err)
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestInterruptedCheckCannotRunAgainOnReplay(t *testing.T) {
	l := newLab(t)
	g := &Group{Owner: "old", Session: "a", Rounds: []Round{{Case: "case", Change: "test", Check: []string{"never"}, Build: "old", Result: "interrupted"}}}
	l.Groups["a"] = g
	if err := l.retest(t.Context(), "a", "new", "revision"); err == nil || !strings.Contains(err.Error(), "eligible") {
		t.Fatal("automatic repeat of unknown result", err)
	}
	if len(g.Rounds) != 1 || g.Rounds[0].Delivered {
		t.Fatal("modified interrupted verification")
	}
}

func TestStoppedInventoryRefusesMissingOrBusyData(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "older #1 ?")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := stoppedInventory(dir); err == nil {
		t.Fatal("missing database accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "kaji.db")); !os.IsNotExist(err) {
		t.Fatal("initialized a new database", err)
	}
	sessions := []protocol.SessionSnapshot{{ID: "pending", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "request"}}}}
	if _, err := devrelease.IdleSessions(sessions); !errors.Is(err, devrelease.ErrBusy) {
		t.Fatal("ignored permission", err)
	}
}
