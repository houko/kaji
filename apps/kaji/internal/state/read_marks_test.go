package state

import "testing"

func TestReadMarksOutliveTheApp(t *testing.T) {
	backend := mapBackend{}
	s := newComposerTestState(backend)
	s.Chat.Read.Set("se-1", ReadMark{Epoch: 2, Seq: 40})
	s.Chat.Read.Set("se-2", ReadMark{Seq: 7})
	s.ActiveHostID.Set("studio")
	if got := s.Chat.Read.At("se-1"); got != (ReadMark{}) {
		t.Fatalf("another host's session was read as far as %+v", got)
	}
	s.ActiveHostID.Set("local")
	s.Chat.Read.forget("se-2")
	if err := s.Chat.Read.store.Set(s.Chat.Read.marks); err != nil {
		t.Fatal(err)
	}

	next := newComposerTestState(backend)
	if got := next.Chat.Read.At("se-1"); got != (ReadMark{Epoch: 2, Seq: 40}) {
		t.Fatalf("after a restart the session was read as far as %+v", got)
	}
	if got := next.Chat.Read.At("se-2"); got != (ReadMark{}) {
		t.Fatalf("a session that is gone keeps %+v", got)
	}
}

func TestReadVisitLastsUntilSomethingArrives(t *testing.T) {
	read := newComposerTestState(mapBackend{}).Chat.Read
	read.Set("se-1", ReadMark{Seq: 4})
	opened := read.Open("main", "se-1", ReadMark{Seq: 9})
	if opened.Read.Seq != 4 || opened.Opened != 9 {
		t.Fatalf("opened as %+v", opened)
	}
	read.Set("se-1", ReadMark{Seq: 12})
	if again := read.Open("main", "se-1", ReadMark{Seq: 12}); again != opened {
		t.Fatalf("back without news is another visit: %+v", again)
	}
	if split := read.Open("split", "se-1", ReadMark{Seq: 12}); split.Read.Seq != 12 {
		t.Fatalf("the split shows the visit of the main chat: %+v", split)
	}
	if news := read.Open("main", "se-1", ReadMark{Seq: 14}); news.Read.Seq != 12 || news.Opened != 14 {
		t.Fatalf("back with news is %+v", news)
	}
	read.Set("se-1", ReadMark{Seq: 14})
	read.Open("main", "se-2", ReadMark{Seq: 1})
	if later := read.Open("main", "se-1", ReadMark{Seq: 14}); later.Read.Seq != 14 {
		t.Fatalf("another session in between leaves the visit %+v", later)
	}
}
