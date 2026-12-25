package lab

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newLab(t *testing.T) *Lab {
	t.Helper()
	l, err := openLab(t.TempDir(), "test-host")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.lock.Release)
	return l
}

func TestPublishDoesNotAdvancePartialRelease(t *testing.T) {
	l := newLab(t)
	if err := os.MkdirAll(filepath.Join(l.Root, "versions"), 0700); err != nil {
		t.Fatal(err)
	}
	m := devrelease.Manifest{Channel: "development", Platform: runtime.GOOS + "/" + runtime.GOARCH, Protocol: protocol.ProtocolVersion, Source: "github.com/yldm-ai/kaji", Revision: strings.Repeat("a", 40)}
	stage := func(server string) string {
		dir, err := os.MkdirTemp(l.Root, "stage-")
		if err != nil {
			t.Fatal(err)
		}
		app := []byte("app")
		if err = os.WriteFile(devrelease.Binary(dir, "kaji"), app, 0700); err != nil {
			t.Fatal(err)
		}
		m.App = devrelease.Hash(app)
		m.Server = devrelease.Hash([]byte(server))
		if server != "" {
			if err = os.WriteFile(devrelease.Binary(dir, "kaji-cli"), []byte(server), 0700); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	dir := stage("old")
	v1, err := l.Publish(dir, m)
	if err != nil {
		t.Fatal(err)
	}
	dir = stage("")
	if _, err = l.Publish(dir, m); err == nil {
		t.Fatal("partial release published")
	}
	raw, err := os.ReadFile(filepath.Join(l.Root, "latest.json"))
	if err != nil || !strings.Contains(string(raw), v1) {
		t.Fatal("lost previous build")
	}
	dir = stage("new")
	v2, err := l.Publish(dir, m)
	if err != nil || v1 == v2 {
		t.Fatal("server change was invisible", err)
	}
	l.Active = v1
	if err = os.WriteFile(devrelease.Binary(l.Release(v2), "kaji-cli"), []byte("corrupt"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = l.activate(context.Background(), v2); err == nil || l.Active != v1 {
		t.Fatal("corrupt update activated")
	}
	if _, err = l.Verify(v1); err != nil {
		t.Fatal(err)
	}
	m.Protocol++
	dir = stage("other")
	if _, err = l.Publish(dir, m); err == nil {
		t.Fatal("incompatible protocol")
	}
	m.Protocol--
	m.Channel = "stable"
	dir = stage("production")
	if _, err = l.Publish(dir, m); err == nil {
		t.Fatal("production channel accepted")
	}
}

func TestGroupIdentityAndLimits(t *testing.T) {
	root := t.TempDir()
	l, err := openLab(root, "A")
	if err != nil {
		t.Fatal(err)
	}
	if also, err := openLab(root, "A"); err == nil {
		also.lock.Release()
		t.Fatal("concurrent owner")
	}
	l.Groups["same"] = &Group{Owner: "old", Session: "a", Rounds: make([]Round, attemptLimit)}
	l.Groups["same"].Rounds[attemptLimit-1].Delivered = true
	if err = l.save(); err != nil {
		t.Fatal(err)
	}
	l.lock.Release()
	b, err := openLab(root, "B")
	if err != nil {
		t.Fatal(err)
	}
	defer b.lock.Release()
	if b.Groups["same"] != nil || b.home("same") == l.home("same") {
		t.Fatal("cross-machine route")
	}
	l, err = openLab(root, "A")
	if err != nil {
		t.Fatal(err)
	}
	defer l.lock.Release()
	if err = l.check(context.Background(), "same", "scenario", "change", []string{"unused"}); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatal("exceeded retry limit", err)
	}
	l.Groups["same"].Move = &Transfer{Phase: "prepared"}
	if _, err = l.route(context.Background(), "same"); err == nil {
		t.Fatal("prepared group accepted work")
	}
}
