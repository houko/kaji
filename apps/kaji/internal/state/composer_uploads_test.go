package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// countToasts counts what s tells the user from now on.
func countToasts(s *AppState) func() int {
	s.Toasts.Limit = 1
	s.Toasts.Show(ui.ToastContent{Title: "before", Duration: -1})
	return s.Toasts.Waiting
}

func (d *promptDaemon) sentNothing(t *testing.T) {
	t.Helper()
	select {
	case sm := <-d.requests:
		t.Fatalf("sent %s", sm.Type)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSendWaitsForThePhotoBeingUploaded(t *testing.T) {
	disk := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(disk, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, attach := range map[string]func(*AppState){
		"photo": func(s *AppState) { s.AttachBytes("photo.png", "image/png", []byte("png")) },
		"file":  func(s *AppState) { s.AttachLocalFile(disk) },
	} {
		t.Run(name, func(t *testing.T) {
			s, d, q := newPromptTestState(t)
			s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
			toasts := countToasts(s)
			attach(s)
			if up := s.Chat.Uploads(); len(up) != 1 || up[0].Name != "photo.png" {
				t.Fatalf("on its way: %+v", up)
			}
			s.ComposerDraft.Set("fix this layout")
			s.SendPrompt("fix this layout")
			s.SendRawPrompt("Continue")
			d.sentNothing(t)
			if got := s.ComposerDraft.GetUntracked(); got != "fix this layout" {
				t.Fatalf("the draft became %q", got)
			}
			if toasts() != 2 {
				t.Fatal("nothing says what the message waits for")
			}

			d.upload(t, "")
			q.drainUntil(t, "the photo", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
			if n := len(s.Chat.Uploads()); n != 0 {
				t.Fatalf("%d uploads are left", n)
			}
			s.SendPrompt("fix this layout")
			var req protocol.SendSessionMessageRequest
			d.next(t, &req)
			if req.Text != "fix this layout" || len(req.Attachments) != 1 || req.Attachments[0].Name != "photo.png" {
				t.Fatalf("sent %+v", req)
			}
		})
	}
}

func TestSplitSendWaitsForItsUpload(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", WorkspaceID: "ws-1"}, {ID: "se-2", WorkspaceID: "ws-1", Cwd: "/work"}})
	s.SplitSessionID.Set("se-2")
	s.SplitPane.Set(PaneSessionChat)
	disk := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(disk, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.AttachSplitFile(disk)
	if len(s.Chat.Uploads()) != 0 || len(s.Chat.SessionUploads("se-2")) != 1 {
		t.Fatal("the upload belongs to the split composer")
	}
	s.SendSplitPrompt("read this")
	d.sentNothing(t)
	d.upload(t, "")
	q.drainUntil(t, "the file", func() bool { return len(s.SplitAttachments.GetUntracked()) == 1 })
}

func TestAFailedUploadHoldsTheMessageUntilItIsSentAgainOrRemoved(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	toasts := countToasts(s)
	failed := func() bool { up := s.Chat.Uploads(); return len(up) == 1 && up[0].Error != "" }
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	d.upload(t, "disk full")
	q.drainUntil(t, "the failure", failed)
	if toasts() != 1 {
		t.Fatal("nothing says that the photo did not arrive")
	}
	s.ComposerDraft.Set("fix this layout")
	s.SendPrompt("fix this layout")
	d.sentNothing(t)
	if toasts() != 2 || s.ComposerDraft.GetUntracked() != "fix this layout" {
		t.Fatal("nothing says that the message waits for the photo")
	}

	id := s.Chat.Uploads()[0].ID
	s.Chat.RetryUpload(id)
	if up := s.Chat.Uploads(); len(up) != 1 || up[0].ID != id || up[0].Error != "" {
		t.Fatalf("after trying again: %+v", up)
	}
	// Pressed twice, it goes out once.
	s.Chat.RetryUpload(id)
	d.upload(t, "still full")
	q.drainUntil(t, "the second failure", failed)
	s.Chat.RetryUpload(id)
	d.upload(t, "")
	q.drainUntil(t, "the photo", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
	if n := len(s.Chat.Uploads()); n != 0 {
		t.Fatalf("%d uploads are left", n)
	}
}

func TestAnUploadTakenBackDoesNotCome(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	toasts := countToasts(s)
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	d.upload(t, "disk full")
	q.drainUntil(t, "the failure", func() bool { return toasts() == 1 })
	s.Chat.CancelUpload(s.Chat.Uploads()[0].ID)

	// One taken back does not come after all.
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	s.Chat.CancelUpload(s.Chat.Uploads()[0].ID)
	d.upload(t, "")
	s.SendPrompt("go on")
	var req protocol.SendSessionMessageRequest
	d.next(t, &req)
	time.Sleep(50 * time.Millisecond)
	q.drain()
	if len(req.Attachments) != 0 || len(s.PendingAttachments.GetUntracked()) != 0 || toasts() != 1 {
		t.Fatalf("sent %+v, attached %+v, %d notices", req, s.PendingAttachments.GetUntracked(), toasts())
	}
}

func TestAPhotoTakenOfflineIsNotDroppedInSilence(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	toasts := countToasts(s)
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	if toasts() != 1 {
		t.Fatal("the photo is gone and nothing says so")
	}
	if up := s.Chat.Uploads(); len(up) != 1 || up[0].Error == "" {
		t.Fatalf("the photo does not wait to be sent again: %+v", up)
	}
}

func TestStashWaitsForTheUpload(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	s.ComposerDraft.Set("fix this layout")
	s.AttachBytes("photo.png", "image/png", []byte("png"))
	if s.Chat.StashComposer() || s.ComposerDraft.GetUntracked() != "fix this layout" {
		t.Fatal("the prompt went into the stash without its photo")
	}
	d.upload(t, "")
	q.drainUntil(t, "the photo", func() bool { return len(s.PendingAttachments.GetUntracked()) == 1 })
	if !s.Chat.StashComposer() {
		t.Fatal("the prompt cannot be stashed once the photo is there")
	}
	if e := s.Chat.stashUntracked(); len(e) != 1 || len(e[0].Attachments) != 1 {
		t.Fatalf("stashed %+v", e)
	}
}
