//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskRecordsSurviveAndSync(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	save := func(id, session, title string) {
		t.Helper()
		if err := st.SaveTaskRecord(protocol.TaskRecord{ServerID: "own", ID: id, SessionID: session, Title: title, Status: protocol.TaskRunning}); err != nil {
			t.Fatal(err)
		}
	}
	save("tk-1", "se-1", "one")
	save("tk-2", "se-2", "two")
	st.Close()
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	page, revs, err := st.TaskRecordsAfter("own", 0, 1)
	if err != nil || len(page) != 1 || page[0].ID != "tk-1" {
		t.Fatalf("first page %+v, %v", page, err)
	}
	save("tk-1", "se-1", "one again")
	page, revs, err = st.TaskRecordsAfter("own", revs[0], 10)
	if err != nil || len(page) != 2 || page[0].ID != "tk-2" || page[1].Title != "one again" || revs[0] >= revs[1] {
		t.Fatalf("the rest %+v %v, %v", page, revs, err)
	}
	if r, ok, err := st.TaskRecordOfSession("own", "se-2"); err != nil || !ok || r.ID != "tk-2" {
		t.Errorf("by session: %+v, %v", r, err)
	}
	if _, ok, _ := st.TaskRecordOfSession("other", "se-2"); ok {
		t.Error("a session of another daemon was found")
	}

	// A copy keeps the revisions of the original, and a check that was made while its host was gone.
	if err := st.CopyTaskRecords("other", page, revs); err != nil {
		t.Fatal(err)
	}
	if rev, err := st.TaskRevision("other"); err != nil || rev != revs[1] {
		t.Errorf("revision %d, %v; want %d", rev, err, revs[1])
	}
	r, ok, err := st.TaskRecord("other", "tk-2")
	if err != nil || !ok || r.ServerID != "other" {
		t.Fatalf("copy %+v, %v", r, err)
	}
	now := time.Now().UTC()
	r.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskAccepted, By: "me", At: now}
	if err := st.ReplaceTaskCopy(r); err != nil {
		t.Fatal(err)
	}
	check := func(at time.Time, want string) {
		t.Helper()
		in := page[0]
		if !at.IsZero() {
			in.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "host", At: at}
		}
		if err := st.CopyTaskRecords("other", []protocol.TaskRecord{in}, []int64{revs[1] + 1}); err != nil {
			t.Fatal(err)
		}
		if r, _, _ := st.TaskRecord("other", "tk-2"); r.Acceptance == nil || r.Acceptance.By != want {
			t.Errorf("acceptance %+v, want that of %s", r.Acceptance, want)
		}
	}
	check(time.Time{}, "me")
	check(now.Add(-time.Hour), "me")
	check(now.Add(time.Hour), "host")
	if all, err := st.TaskRecords(); err != nil || len(all) != 4 {
		t.Errorf("%d records, %v", len(all), err)
	}
	if st.CopyTaskRecords("other", page, revs[:1]) == nil {
		t.Error("a page without its revisions was taken")
	}
}
