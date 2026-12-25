//go:build !js

package bots

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot may leave any file in the group's folder, so a request means the file of exactly that name before one the service would name itself.
func TestGroupFileOfTheExactName(t *testing.T) {
	svc, _ := newTestBotsService(t)
	ann, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Ann"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := svc.UpsertGroup(protocol.BotGroup{Name: "Team", MemberBotIDs: []string{ann.Handle}})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := svc.GetGroupMemory(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TODO", "TODO.md", " notes.md", "notes.md", "LOG"} {
		if err := os.WriteFile(filepath.Join(snap.Dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"TODO", " notes.md"} {
		if snap, err = svc.DeleteGroupFile(protocol.BotGroupFileDeleteRequest{GroupID: g.ID, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"LOG", "plan"} {
		if snap, err = svc.WriteGroupFile(protocol.BotGroupFileWriteRequest{GroupID: g.ID, Name: name, Content: "new"}); err != nil {
			t.Fatal(err)
		}
	}
	var left []string
	for _, f := range snap.Files {
		left = append(left, f.Name+"="+f.Content)
	}
	slices.Sort(left)
	if want := []string{"LOG=new", "TODO.md=old", "notes.md=old", "plan.md=new"}; !slices.Equal(left, want) {
		t.Fatalf("files = %q, want %q", left, want)
	}
	if err := os.MkdirAll(filepath.Join(snap.Dir, "data.d", "full"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeleteGroupFile(protocol.BotGroupFileDeleteRequest{GroupID: g.ID, Name: "data.d"}); err == nil {
		t.Fatal("a file that was not deleted was reported as deleted")
	}
}
