//go:build !js

package bots

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestGroupFileOfAnotherCase(t *testing.T) {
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
	upper := filepath.Join(snap.Dir, "Case.md")
	if err := os.WriteFile(upper, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(filepath.Join(snap.Dir, "case.md"))
	for _, name := range []string{"case.md", "case"} {
		// Where case counts these are files of their own.
		if _, err := svc.WriteGroupFile(protocol.BotGroupFileWriteRequest{GroupID: g.ID, Name: name, Content: "lower"}); statErr == nil && (err == nil || !strings.Contains(err.Error(), `"Case.md"`)) || statErr != nil && err != nil {
			t.Errorf("write %s: %v", name, err)
		}
	}
	if b, err := os.ReadFile(upper); err != nil || string(b) != "old" {
		t.Errorf("Case.md = %q %v", b, err)
	}
	if _, err := svc.WriteGroupFile(protocol.BotGroupFileWriteRequest{GroupID: g.ID, Name: "Case", Content: "new"}); err != nil {
		t.Error(err)
	}
}

// A Mac's disks take both spellings of an accented letter for one name, others keep two files.
func TestGroupFileOfAnotherUnicodeForm(t *testing.T) {
	svc, _ := newTestBotsService(t)
	ann, err := svc.CreateBot(protocol.BotCreateRequest{Name: "Ann"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := svc.UpsertGroup(protocol.BotGroup{Name: "Team", MemberBotIDs: []string{ann.Handle}})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := svc.WriteGroupFile(protocol.BotGroupFileWriteRequest{GroupID: g.ID, Name: "caf\u00e9.md", Content: "one"})
	if err != nil {
		t.Fatal(err)
	}
	const decomposed = "cafe\u0301.md"
	_, statErr := os.Stat(filepath.Join(snap.Dir, decomposed))
	_, err = svc.WriteGroupFile(protocol.BotGroupFileWriteRequest{GroupID: g.ID, Name: decomposed, Content: "two"})
	if statErr == nil && (err == nil || !strings.Contains(err.Error(), `caf\u00e9.md`)) || statErr != nil && err != nil {
		t.Errorf("write the other spelling: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(snap.Dir, "caf\u00e9.md")); err != nil || string(b) != "one" {
		t.Errorf("the file = %q %v", b, err)
	}
}
