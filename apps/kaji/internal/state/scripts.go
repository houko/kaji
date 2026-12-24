package state

// configureScriptsPrompt asks an agent to write the workspace's run commands. It spells the format out, as the agent may not have the kaji skill.
const configureScriptsPrompt = `Set up this workspace's run commands: the scripts list in kaji.yaml at the root of the workspace.

- Find out from the repository how the project is installed, run, built and tested. Keep everything else that is already in kaji.yaml.
- Each script has an id and a command, and optionally a name, a cwd relative to the root, and env.
- A web server also has type: service. Its command installs missing dependencies first and listens on the port in $PORT. Set servicePort only when the port is fixed, and healthUrl, such as http://127.0.0.1:${PORT}/health, only when the project has a page that says it is up.
- Do not write secrets into the file. Tell me which ones to add under Secrets instead.

When you are done, check the file with the list_workspace_scripts tool or kaji script ls, and fix the error if it reports one.`

// ConfigureScripts asks the agent on screen, or a new one, to write the selected workspace's run commands, and shows the conversation.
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
