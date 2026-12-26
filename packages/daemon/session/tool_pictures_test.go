//go:build !js

package session

import (
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The pictures of a session's tools stay with its forks and go with the session.
func TestToolPicturesFollowTheirSession(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	mgr.getRegistry().Register(providers.NewMockProvider())
	dir := t.TempDir()
	mgr.SetPictureDir(dir)
	ag := runTurns(t, mgr, "demo", "Take screenshots of the page")
	pictures := func(id string) []protocol.ToolPicture {
		t.Helper()
		for _, r := range activeRows(t, mgr, id) {
			if d := r.Item.Detail; d != nil && len(d.Pictures) > 0 {
				if d.Output != "Took 2 screenshots of the page." {
					t.Fatalf("output %q", d.Output)
				}
				return d.Pictures
			}
		}
		t.Fatal("no row has pictures")
		return nil
	}
	shots := pictures(ag.ID)
	if len(shots) != 2 || shots[0].Width != 1280 || shots[1].Height != 844 {
		t.Fatalf("pictures %+v", shots)
	}
	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Delete(ag.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ag.ID, "*")); len(left) != 0 {
		t.Fatalf("a deleted session left %v", left)
	}
	if _, err := mgr.Pictures(forked.ID).Read(pictures(forked.ID)[0].ID, 0); err != nil {
		t.Fatalf("the fork lost its picture: %v", err)
	}
	if mgr.Pictures("../x") != "" {
		t.Error("a session ID leads out of the folder")
	}

	// A folder of a session deleted while nobody cleaned up goes when the daemon starts.
	if err := mgr.Pictures(forked.ID).CopyTo(mgr.Pictures("gone")); err != nil {
		t.Fatal(err)
	}
	mgr.SetPictureDir(dir)
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 1 || filepath.Base(left[0]) != forked.ID {
		t.Fatalf("folders after a start: %v", left)
	}
}
