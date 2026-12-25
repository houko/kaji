//go:build !js

package store

import (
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
		if _, err := st.SaveAgent(protocol.AgentSnapshot{ID: id, WorkspaceID: id, Cwd: "/work/" + id}); err != nil {
			t.Fatal(err)
		}
	}
	const broken = `{"id":"bad","title":"cut o`
	tables := []string{"projects", "workspaces", "agents"}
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
	if list, err := st.ListAgents("", true); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("agents = %+v, %v", list, err)
	}
	if _, _, err := st.GetProject("bad"); err == nil {
		t.Fatal("reading the damaged project itself must fail")
	}
	if _, _, err := st.GetWorkspace("bad"); err == nil {
		t.Fatal("reading the damaged workspace itself must fail")
	}
	if _, _, err := st.GetAgent("bad"); err == nil {
		t.Fatal("reading the damaged agent itself must fail")
	}
	for _, table := range tables {
		var raw string
		if err := st.db.QueryRow(`SELECT data FROM ` + table + ` WHERE id = 'bad'`).Scan(&raw); err != nil || raw != broken {
			t.Fatalf("the damaged row in %s became %q, %v", table, raw, err)
		}
	}
	// Whoever asks whether every agent has stopped must hear that one is unknown.
	if _, err := ReadStoppedAgents(home); err == nil {
		t.Fatal("a stopped daemon's agents were listed without the damaged one")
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

// An agent goes on although the record of its workspace is damaged.
func TestAgentOfAnUnreadableWorkspaceIsStillSaved(t *testing.T) {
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
	if _, err := st.SaveAgent(protocol.AgentSnapshot{ID: "agent", WorkspaceID: "ws", Title: "Fix the parser"}); err != nil {
		t.Fatal(err)
	}
}
