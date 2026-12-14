package lab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm/kaji/packages/daemon/config"
)

func TestSyncSeparatesManualAndIncompleteGroups(t *testing.T) {
	l := newLab(t)
	l.Active = "current"
	l.Groups["manual"] = &Group{Owner: "old", Agent: "a", Move: &Transfer{Phase: "prepared", To: "current", From: "old"}}
	l.Groups["starting"] = &Group{Owner: "old"}
	l.Groups["already"] = &Group{Owner: "current", Agent: "b"}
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
		if err := writeJSON(filepath.Join(l.root, "latest.json"), id); err != nil {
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
	g := &Group{Agent: "a", Owner: "v1"}
	l.Groups["task"] = g
	for _, r := range []Round{{Result: "pass", Delivered: true}, {Result: "fail", Delivered: false}, {Result: "fail", Delivered: true, Build: "v2"}} {
		g.Rounds = []Round{r}
		if err := l.retest(t.Context(), "task", "v2", "change"); err == nil || l.Active != "" || len(g.Rounds) != 1 {
			t.Fatal("unexpected activation")
		}
	}
	if _, err := os.Stat(filepath.Join(l.root, "groups.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid retest changed registry")
	}
}
