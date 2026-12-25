package state

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// configureScriptsPrompt asks a session to write the workspace's run commands. It spells the format out, as the session may not have the kaji skill.
const configureScriptsPrompt = `Set up this workspace's run commands: the scripts list in kaji.yaml at the root of the workspace.

- Find out from the repository how the project is installed, run, built and tested. Keep everything else that is already in kaji.yaml.
- Each script has an id and a command, and optionally a name, a cwd relative to the root, and env.
- A web server also has type: service. Its command installs missing dependencies first and listens on the port in $PORT. Set servicePort only when the port is fixed, and healthUrl, such as http://127.0.0.1:${PORT}/health, only when the project has a page that says it is up.
- Do not write secrets into the file. Tell me which ones to add under Secrets instead.

When you are done, check the file with the list_workspace_scripts tool or kaji script ls, and fix the error if it reports one.`

// ConfigureScripts asks the session on screen, or a new one, to write the selected workspace's run commands, and shows the conversation.
func (s *AppState) ConfigureScripts() {
	s.ActivePane.Set(PaneChat)
	s.dispatchPrompt(configureScriptsPrompt, nil, false, sendForeground)
}

// ReloadScripts reads the selected workspace's scripts again, with the rest of its surface: an edit made in another program that leaves the checkout's counts as they were announces nothing.
func (s *AppState) ReloadScripts() {
	if ws := s.SelectedWorkspace(); ws != nil {
		s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	}
}

// mainScriptNames are the scripts that run a project when none is a service and none has run yet, the most telling first.
var mainScriptNames = []string{"run", "dev", "start"}

// mainScript is the one of list that runs the project: its first service, else the script run last, else one named as such. It is false when list has none.
func mainScript(list []protocol.ScriptStatus) (protocol.ScriptStatus, bool) {
	if i := slices.IndexFunc(list, func(st protocol.ScriptStatus) bool { return st.Service }); i >= 0 {
		return list[i], true
	}
	last := -1
	for i, st := range list {
		if st.StartedAt != nil && (last < 0 || st.StartedAt.After(*list[last].StartedAt)) {
			last = i
		}
	}
	if last >= 0 {
		return list[last], true
	}
	for _, name := range mainScriptNames {
		if i := slices.IndexFunc(list, func(st protocol.ScriptStatus) bool {
			return strings.EqualFold(st.ScriptID, name) || strings.EqualFold(st.Name, name)
		}); i >= 0 {
			return list[i], true
		}
	}
	return protocol.ScriptStatus{}, false
}

// MainScript is the selected workspace's script that runs the project, false when it has none (tracked).
func (s *AppState) MainScript() (protocol.ScriptStatus, bool) { return mainScript(s.ScriptRuns.Get()) }

// scriptRuns are list without what changes while a script runs, so a view of what can be run and what runs does not follow every line a script prints.
func scriptRuns(list []protocol.ScriptStatus) []protocol.ScriptStatus {
	out := slices.Clone(list)
	for i := range out {
		out[i].OutputTail = ""
	}
	return out
}

// StartScript runs a script of the selected workspace.
func (s *AppState) StartScript(scriptID string) {
	ws := s.SelectedWorkspace()
	if ws == nil {
		return
	}
	id, cwd := ws.ID, ws.Cwd
	s.callScript(func(ctx context.Context, cl *client.Client) error {
		_, err := cl.StartScript(ctx, id, cwd, scriptID)
		return err
	})
}

// StopScript stops the run st describes, of the selected workspace.
func (s *AppState) StopScript(st protocol.ScriptStatus) {
	if ws := s.SelectedWorkspace(); ws == nil || st.WorkspaceID != ws.ID {
		return
	}
	s.callScript(func(ctx context.Context, cl *client.Client) error { return cl.StopScriptRun(ctx, st) })
}

// ToggleScript stops st while it runs and starts it otherwise.
func (s *AppState) ToggleScript(st protocol.ScriptStatus) {
	if st.Running {
		s.StopScript(st)
	} else {
		s.StartScript(st.ScriptID)
	}
}

func (s *AppState) callScript(call func(context.Context, *client.Client) error) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := call(ctx, cl); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// RunningScriptsOf are the names of the scripts that run in a workspace, in alphabetical order (tracked).
func (s *AppState) RunningScriptsOf(workspaceID string) []string {
	var names []string
	for _, st := range s.runningScripts.Get() {
		if st.WorkspaceID == workspaceID {
			names = append(names, st.Name)
		}
	}
	slices.Sort(names)
	return names
}

// noteScriptRun keeps the scripts that run in every workspace current with a pushed status. A run's later statuses, one for each line it prints, change nothing.
func (s *AppState) noteScriptRun(st protocol.ScriptStatus) {
	list := s.runningScripts.GetUntracked()
	i := slices.IndexFunc(list, func(cur protocol.ScriptStatus) bool {
		return cur.WorkspaceID == st.WorkspaceID && cur.ScriptID == st.ScriptID
	})
	if i >= 0 && list[i].StartedAt != nil && st.StartedAt != nil {
		if since := st.StartedAt.Compare(*list[i].StartedAt); since < 0 || since == 0 && st.Running {
			return
		}
	}
	s.runningRevision++
	list = slices.Clone(list)
	if i >= 0 {
		list = slices.Delete(list, i, i+1)
	}
	if st.Running {
		st.OutputTail = ""
		list = append(list, st)
	} else if i < 0 {
		return
	}
	s.runningScripts.Set(list)
}

// loadRunningScripts asks cl's daemon which scripts run in every workspace. A script that starts or stops meanwhile makes the answer stale, so it asks again.
func (s *AppState) loadRunningScripts(cl *client.Client) {
	since := s.runningRevision
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, err := cl.RunningScripts(ctx)
		s.Scope.Post(func() {
			switch {
			case err != nil || s.Client() != cl:
			case since != s.runningRevision:
				s.loadRunningScripts(cl)
			default:
				s.runningScripts.Set(list)
			}
		})
	}()
}
