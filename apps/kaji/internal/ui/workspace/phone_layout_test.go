//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pushed mounts page as the shell mounts a page over the tabs, whose back closes what is open in it first.
func pushed(page func(*core.Scope, *state.AppState) core.Node) func(*core.Scope, *state.AppState) core.Node {
	return func(cx *core.Scope, app *state.AppState) core.Node {
		phone.ProvideLevels(cx, true)
		return page(cx, app)
	}
}

// TestPhoneBackClosesTheFindBarOfAFile finds in a file: back closes the bar and not the file, and the next file opens without it.
func TestPhoneBackClosesTheFindBarOfAFile(t *testing.T) {
	var shown *core.Signal[bool]
	s, host := startLive(t, nil, pushed(func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, false)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return phoneFilesPage(cx, app) }}
	}))
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "a.go", Path: "a.go"}, {Name: "b.go", Path: "b.go"}})
	open := func(name string) {
		t.Helper()
		host.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{Path: name, Content: "one\ntwo\n"})
		s.WaitFor("id:explorer-entry-"+name, 5*time.Second)
		s.Press("id:explorer-entry-" + name)
		s.WaitFor("id:editor-more", 5*time.Second)
	}
	find := func() {
		t.Helper()
		s.Press("id:editor-more")
		s.WaitFor("id:editor-find-toggle", 3*time.Second)
		s.Press("id:editor-find-toggle")
		s.WaitFor("id:editor-find-input", 3*time.Second)
		s.WaitForGone("id:editor-find-toggle", 3*time.Second)
	}
	shown.Set(true)
	s.Settle()
	open("a.go")
	find()
	s.Press("id:btn-mobile-back")
	s.WaitForGone("id:editor-find", 3*time.Second)
	if !s.Exists("id:editor-more") {
		t.Fatal("back left the file with its find bar")
	}

	find()
	s.Press("id:editor-open-files")
	open("b.go")
	if s.Exists("id:editor-find") {
		t.Error("the next file opens with the find bar of the last one")
	}
}

func TestPhoneBackClosesTheFindBarOfATerminal(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, nil, pushed(phoneTerminalPage))
	s.state.Terminals.Set([]protocol.TerminalInfo{{ID: "term", WorkspaceID: "w", Title: "zsh"}})
	s.state.ActiveTerminalID.Set("term")
	s.Settle()
	s.Press("id:terminal-more")
	s.WaitFor("id:btn-terminal-find", 3*time.Second)
	s.Press("id:btn-terminal-find")
	s.WaitFor("id:terminal-find", 3*time.Second)
	s.Press("id:btn-mobile-back")
	s.WaitForGone("id:terminal-find", 3*time.Second)
	if !s.Exists("id:pane-terminal") {
		t.Error("back left the terminal with its find bar")
	}
}

// spoken fails unless assistive technology reads want for id, whose button is read by its label alone.
func (s phoneScene) spoken(t *testing.T, id, want string) {
	t.Helper()
	if got := s.Find("id:" + id).Props.Label; got != want {
		t.Errorf("%s is read as %q, want %q", id, got, want)
	}
}

func TestPhoneFileRowsSayTheFolderAndTheGitMark(t *testing.T) {
	var shown *core.Signal[bool]
	s, host := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, false)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return phoneFilesPage(cx, app) }}
	})
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "main.go", Path: "main.go"}, {Name: "new.go", Path: "new.go", GitState: "?"}})
	host.answer(protocol.MsgFileSearchReq, []protocol.FileEntry{{Name: "index.ts", Path: "site/src/index.ts", GitState: "M"}})
	shown.Set(true)
	s.WaitFor("id:explorer-entry-new.go", 5*time.Second)
	s.spoken(t, "explorer-entry-main.go", "main.go")
	s.spoken(t, "explorer-entry-new.go", "new.go, Untracked")
	s.Press("id:explorer-filter")
	s.WaitFor("id:explorer-filter-input", 3*time.Second)
	s.Type("id:explorer-filter-input", "index")
	s.WaitFor("id:explorer-entry-index.ts", 5*time.Second)
	s.spoken(t, "explorer-entry-index.ts", "index.ts, site/src, Modified")
}

func TestPhoneRowsBesideTheTurnSayHowTheyStand(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		a := all[0]
		a.ProviderSubagents = []protocol.ProviderSubagent{{ID: "sub", ParentSessionID: "a", Description: "Read the session package", Title: "Explore", Status: protocol.ProviderSubagentRunning}}
		return []protocol.SessionSnapshot{a, {ID: "child", ParentSessionID: "a", WorkspaceID: "w", Cwd: "/work", Title: "Write the tests", Provider: "claude", Status: protocol.SessionStatusError}}
	})
	s.WaitFor("id:thread-beside", 3*time.Second)
	s.Press("id:thread-beside")
	s.WaitFor("id:subagent-open-child", 3*time.Second)
	s.spoken(t, "subagent-open-child", "Write the tests, Failed")
	s.spoken(t, "provider-subagent-open-sub", "Read the session package, Running · Explore")
}

func TestPhoneScriptRowsSayHowTheyStand(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, nil, phoneScriptsPage)
	s.state.WorkspaceSetups.Set(map[string]protocol.WorkspaceSetupSnapshot{"w": {Status: protocol.SetupFailed, Detail: protocol.WorktreeSetupDetail{Commands: []protocol.WorktreeSetupCommand{{Command: "npm ci", Log: "npm error", Status: protocol.SetupCommandFailed, DurationMs: 4000}}}}})
	s.state.WorkspaceScripts.Set([]protocol.ScriptStatus{{ScriptID: "dev", WorkspaceID: "w", Name: "Dev server", Command: "npm run dev", Running: true, Health: protocol.ScriptHealthUnhealthy, OutputTail: "listening"}})
	s.Settle()
	s.spoken(t, "setup-command-0-toggle", "npm ci, Failed, 4 sec")
	s.spoken(t, "toggle-script-log-dev", "Dev server, Unreachable")
}

// TestPhoneMessageFilesKeepTheirNames opens the actions of a reply that names long paths, which are cut in the folder and never in the file's name.
func TestPhoneMessageFilesKeepTheirNames(t *testing.T) {
	links := []string{"apps/kaji/internal/ui/workspace/phone_composer.go:246", "apps/site/src/components/workspace/phone_composer.go:246"}
	var thread *phoneThread
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, []protocol.TimelineItem{{Type: protocol.TimelineAssistantMessage, ID: "m1", Text: "See `" + links[0] + "` and `" + links[1] + "`."}}, func(cx *core.Scope, app *state.AppState) core.Node {
		thread = newPhoneThread(cx, app)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{thread.transcript(cx), thread.composer.render(cx), thread.sheets(cx)}}
	})
	thread.menu.show(s.state.TimelineSignal("a").GetUntracked()[0])
	for i, id := range []string{"message-file-0", "message-file-1"} {
		s.WaitFor("id:"+id, 3*time.Second)
		text := s.Find("id:" + id + " >> text:" + links[i])
		if text.MaxLines != 1 || text.Ellipsize != core.EllipsizeHead {
			t.Errorf("%s is cut with mode %v after %d lines", links[i], text.Ellipsize, text.MaxLines)
		}
		s.spoken(t, id, links[i])
	}
}
