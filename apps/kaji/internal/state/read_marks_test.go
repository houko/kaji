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
