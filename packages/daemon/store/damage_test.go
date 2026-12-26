//go:build !js

package store

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// One record that does not parse must not hide the others, nor be changed or dropped.
func TestUnreadableRecordLeavesTheOthersListed(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"good", "bad"} {
		if _, err := st.SaveProject(protocol.Project{ID: id, Name: id, Path: "/work/" + id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveWorkspace(protocol.Workspace{ID: id, ProjectID: id, Cwd: "/work/" + id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: id, WorkspaceID: id, Cwd: "/work/" + id}); err != nil {
			t.Fatal(err)
		}
	}
	const broken = `{"id":"bad","title":"cut o`
	tables := []string{"projects", "workspaces", "sessions"}
	for _, table := range tables {
		if _, err := st.db.Exec(`UPDATE `+table+` SET data = ? WHERE id = 'bad'`, broken); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	if st, err = Open(home); err != nil {
		t.Fatal("a damaged record keeps the database from opening: ", err)
	}
	defer st.Close()
	if list, err := st.ListProjects(); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("projects = %+v, %v", list, err)
	}
	if list, err := st.ListWorkspaces(true); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("workspaces = %+v, %v", list, err)
	}
	if list, err := st.ListSessions("", true); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("sessions = %+v, %v", list, err)
	}
	if _, _, err := st.GetProject("bad"); err == nil {
		t.Fatal("reading the damaged project itself must fail")
	}
	if _, _, err := st.GetWorkspace("bad"); err == nil {
		t.Fatal("reading the damaged workspace itself must fail")
	}
	if _, _, err := st.GetSession("bad"); err == nil {
		t.Fatal("reading the damaged session itself must fail")
	}
	for _, table := range tables {
		var raw string
		if err := st.db.QueryRow(`SELECT data FROM ` + table + ` WHERE id = 'bad'`).Scan(&raw); err != nil || raw != broken {
			t.Fatalf("the damaged row in %s became %q, %v", table, raw, err)
		}
	}
	// Whoever asks whether every session has stopped must hear that one is unknown.
	if _, err := ReadStoppedSessions(home); err == nil {
		t.Fatal("a stopped daemon's sessions were listed without the damaged one")
	}
}

func TestScanNamesWhatTheListsLeaveOut(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws", ProjectID: "proj", Cwd: "/work/tree", Archived: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE workspaces SET data = ''`); err != nil {
		t.Fatal(err)
	}
	list, unreadable, err := st.ScanWorkspaces(true)
	if err != nil || len(list) != 0 || len(unreadable) != 1 || unreadable[0] != (UnreadableRow{ID: "ws", ParentID: "proj", Cwd: "/work/tree"}) {
		t.Fatalf("scan = %+v, %+v, %v", list, unreadable, err)
	}
	if _, unreadable, err := st.ScanWorkspaces(false); err != nil || len(unreadable) != 0 {
		t.Fatalf("an archived workspace showed up among the active ones: %+v, %v", unreadable, err)
	}
}

// A session goes on although the record of its workspace is damaged.
func TestSessionOfAnUnreadableWorkspaceIsStillSaved(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws", Cwd: "/work/tree"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE workspaces SET data = '{'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "session", WorkspaceID: "ws", Title: "Fix the parser"}); err != nil {
		t.Fatal(err)
	}
}

// The same holds for schedules, their runs, boards, cards and plugins.
func TestUnreadableRowLeavesTheOtherSchedulesBoardsAndPluginsListed(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const broken = `{"id":"bad","name":"cut o`
	for _, id := range []string{"good", "bad"} {
		if _, err := st.SaveSchedule(protocol.Schedule{ID: id}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: id, ScheduleID: "good"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveBoard(protocol.Board{ID: id, ProjectID: "project"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveBoardCard(protocol.BoardCard{ID: id, BoardID: "good", SessionID: "session"}); err != nil {
			t.Fatal(err)
		}
		if err := st.SavePlugin(protocol.PluginManifest{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	tables := []string{"schedules", "schedule_runs", "boards", "board_cards", "plugins"}
	for _, table := range tables {
		if _, err := st.db.Exec(`UPDATE `+table+` SET data = ? WHERE id = 'bad'`, broken); err != nil {
			t.Fatal(err)
		}
	}
	st.cache.clearAll()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	// Twice, as the second reading comes from the cache where there is one.
	for range 2 {
		schedules, err := st.ListSchedules()
		if err != nil || len(schedules) != 1 || schedules[0].ID != "good" {
			t.Errorf("schedules = %+v, %v", schedules, err)
		}
		runs, err := st.ListScheduleRuns("good", 0)
		if err != nil || len(runs) != 1 || runs[0].ID != "good" {
			t.Errorf("schedule runs = %+v, %v", runs, err)
		}
		for _, project := range []string{"", "project"} {
			boards, err := st.ListBoards(project)
			if err != nil || len(boards) != 1 || boards[0].ID != "good" {
				t.Errorf("boards of %q = %+v, %v", project, boards, err)
			}
		}
		cards, err := st.ListBoardCards("good")
		if err != nil || len(cards) != 1 || cards[0].ID != "good" {
			t.Errorf("cards = %+v, %v", cards, err)
		}
		cards, err = st.BoardCardsForSession("session")
		if err != nil || len(cards) != 1 || cards[0].ID != "good" {
			t.Errorf("cards of the session = %+v, %v", cards, err)
		}
		plugins, err := st.ListPlugins()
		if err != nil || len(plugins) != 1 || plugins[0].ID != "good" {
			t.Errorf("plugins = %+v, %v", plugins, err)
		}
	}
	for _, table := range tables {
		if n := strings.Count(logged.String(), "left out "+table+" bad,"); n != 1 {
			t.Errorf("%s: logged %d times", table, n)
		}
		var raw string
		if err := st.db.QueryRow(`SELECT data FROM ` + table + ` WHERE id = 'bad'`).Scan(&raw); err != nil || raw != broken {
			t.Errorf("the damaged row in %s became %q, %v", table, raw, err)
		}
	}
}
