package state

import "testing"

func TestReadMarksOutliveTheApp(t *testing.T) {
	backend, q := mapBackend{}, &postQueue{}
	s := newComposerTestStateOn(backend, q.post)
	s.Chat.Read.Set("se-1", 40)
	s.Chat.Read.Set("se-2", 7)
	s.ActiveHostID.Set("studio")
	if got := s.Chat.Read.At("se-1"); got != 0 {
		t.Fatalf("another host's session was read as far as %d", got)
	}
	s.ActiveHostID.Set("local")
	s.Chat.Read.forget(s.Chat.Read.key("se-2"))
	q.drainUntil(t, "the marks are stored", func() bool { return len(s.Chat.Read.store.GetUntracked()) > 0 })

	next := newComposerTestState(backend)
	if got := next.Chat.Read.At("se-1"); got != 40 {
		t.Fatalf("after a restart the session was read as far as %d", got)
	}
	if got := next.Chat.Read.At("se-2"); got != 0 {
		t.Fatalf("a session that is gone keeps %d", got)
	}
}

func TestReadVisitLastsUntilSomethingArrives(t *testing.T) {
	read := newComposerTestState(mapBackend{}).Chat.Read
	read.Set("se-1", 4)
	opened := read.Open("main", "se-1", 9)
	if opened.Read != 4 || opened.Opened != 9 {
		t.Fatalf("opened as %+v", opened)
	}
	read.Set("se-1", 12)
	if again := read.Open("main", "se-1", 12); again != opened {
		t.Fatalf("back without news is another visit: %+v", again)
	}
	if split := read.Open("split", "se-1", 12); split.Read != 12 {
		t.Fatalf("the split shows the visit of the main chat: %+v", split)
	}
	if news := read.Open("main", "se-1", 14); news.Read != 12 || news.Opened != 14 {
		t.Fatalf("back with news is %+v", news)
	}
	read.Set("se-1", 14)
	read.Open("main", "se-2", 1)
	if later := read.Open("main", "se-1", 14); later.Read != 14 {
		t.Fatalf("another session in between leaves the visit %+v", later)
	}
}
