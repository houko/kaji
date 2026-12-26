//go:build !js

package session

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A rule the user declined is not offered again by any session of the project, also after the daemon restarted.
func TestDeclinedRuleStaysDeclined(t *testing.T) {
	home := t.TempDir()
	open := func() (*Manager, *store.Store) {
		t.Helper()
		st, err := store.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		return mgr, st
	}
	mgr, st := open()
	now := time.Now().UTC()
	for _, id := range []string{"p-1", "p-2"} {
		if _, err := st.SaveProject(protocol.Project{ID: id, Name: id, Path: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	for id, project := range map[string]string{"ws-1": "p-1", "ws-2": "p-1", "ws-3": "p-2"} {
		if _, err := st.SaveWorkspace(protocol.Workspace{ID: id, ProjectID: project, Title: id, Cwd: t.TempDir(), Kind: protocol.WorkspaceKindDirectory, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	create := func(ws string) string {
		t.Helper()
		a, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: ws, Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	const rule = "Run make generate before the tests."
	first, second, other := create("ws-1"), create("ws-2"), create("ws-3")
	p, err := mgr.ProposeRule(first, rule, "Because.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ProposeRule(second, rule, "Because."); err == nil || !strings.Contains(err.Error(), "waits for the user") {
		t.Fatalf("another session of the project offers a rule that waits: %v", err)
	}
	if _, err := mgr.ResolveRuleProposal(first, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	mgr, st = open()
	defer st.Close()
	for _, id := range []string{first, second} {
		if _, err := mgr.ProposeRule(id, strings.ToUpper(rule), "Because."); err == nil || !strings.Contains(err.Error(), "decided about this rule") {
			t.Errorf("%s offers a declined rule after a restart: %v", id, err)
		}
	}
	if _, err := mgr.ProposeRule(other, rule, "Because."); err != nil {
		t.Errorf("another project: %v", err)
	}
	if err := st.DeleteProject("p-1"); err != nil {
		t.Fatal(err)
	}
	if settled, err := st.RuleSettled("p-1", ruleKey(rule)); err != nil || settled {
		t.Errorf("a removed project keeps its rules: %v, %v", settled, err)
	}
}
