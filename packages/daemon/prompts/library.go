//go:build !js

package prompts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxDiffFiles caps the {{diff_files}} list; the rest is summarized in one line.
const maxDiffFiles = 200

// Library resolves, renders and runs saved prompts for the daemon's RPC handlers and MCP tools, so every surface renders a prompt the same way.
type Library struct {
	store    *store.Store
	git      *git.Service
	sessions *session.Manager
	config   func() protocol.DaemonConfig
}

// NewLibrary builds the library over the daemon's store, git service and sessions; config supplies the default provider of sessions a prompt starts.
func NewLibrary(st *store.Store, gitSvc *git.Service, am *session.Manager, config func() protocol.DaemonConfig) *Library {
	return &Library{store: st, git: gitSvc, sessions: am, config: config}
}

func isStrictlySortedPrompts(list []protocol.SavedPrompt) bool {
	for i := 1; i < len(list); i++ {
		if list[i-1].Name >= list[i].Name {
			return false
		}
	}
	return true
}

// Merge resolves prompts of the three scopes by name, repository over daemon over built-in, recording on each winner the scopes it shadows; the result is sorted by name.
func Merge(repo, daemon, builtin []protocol.SavedPrompt) []protocol.SavedPrompt {
	capHint := len(builtin) + len(daemon) + len(repo)
	if capHint == 0 {
		return []protocol.SavedPrompt{}
	}
	// Fast path: when all three layers are already strictly sorted by Name (the normal case from
	// Builtins, LoadRepo, and SQLite), perform a linear 3-way merge with zero hash maps and zero sorting.
	if isStrictlySortedPrompts(builtin) && isStrictlySortedPrompts(daemon) && isStrictlySortedPrompts(repo) {
		out := make([]protocol.SavedPrompt, 0, capHint)
		ib, id, ir := 0, 0, 0
		nb, nd, nr := len(builtin), len(daemon), len(repo)
		for ib < nb || id < nd || ir < nr {
			var minName string
			hasMin := false
			if ib < nb {
				minName = builtin[ib].Name
				hasMin = true
			}
			if id < nd && (!hasMin || daemon[id].Name < minName) {
				minName = daemon[id].Name
				hasMin = true
			}
			if ir < nr && (!hasMin || repo[ir].Name < minName) {
				minName = repo[ir].Name
			}
			var winner protocol.SavedPrompt
			var s0, s1 protocol.PromptScope
			nShadow := 0
			if ib < nb && builtin[ib].Name == minName {
				winner = builtin[ib]
				ib++
				if id < nd && daemon[id].Name == minName {
					s0 = winner.Scope
					nShadow = 1
					winner = daemon[id]
					id++
				}
				if ir < nr && repo[ir].Name == minName {
					if nShadow == 0 {
						s0 = winner.Scope
						nShadow = 1
					} else {
						s1 = winner.Scope
						nShadow = 2
					}
					winner = repo[ir]
					ir++
				}
			} else if id < nd && daemon[id].Name == minName {
				winner = daemon[id]
				id++
				if ir < nr && repo[ir].Name == minName {
					s0 = winner.Scope
					nShadow = 1
					winner = repo[ir]
					ir++
				}
			} else {
				winner = repo[ir]
				ir++
			}
			switch nShadow {
			case 0:
				winner.Shadows = nil
			case 1:
				winner.Shadows = []protocol.PromptScope{s0}
			case 2:
				winner.Shadows = []protocol.PromptScope{s0, s1}
			}
			out = append(out, winner)
		}
		return out
	}

	type mergeEntry struct {
		name         string
		layer        uint8
		srcIdx       int32
		shadow0      protocol.PromptScope
		shadow1      protocol.PromptScope
		nShadow      uint8
		extraShadows []protocol.PromptScope
	}
	var stackEntries [128]mergeEntry
	var entries []mergeEntry
	if capHint <= len(stackEntries) {
		entries = stackEntries[:0]
	} else {
		entries = make([]mergeEntry, 0, capHint)
	}
	indexByName := make(map[string]int, capHint)
	layers := [3][]protocol.SavedPrompt{builtin, daemon, repo}
	for li, layer := range layers {
		for pi := range layer {
			p := &layer[pi]
			if idx, seen := indexByName[p.Name]; seen {
				prev := &entries[idx]
				prevScope := layers[prev.layer][prev.srcIdx].Scope
				switch prev.nShadow {
				case 0:
					prev.shadow0 = prevScope
					prev.nShadow = 1
				case 1:
					prev.shadow1 = prevScope
					prev.nShadow = 2
				case 2:
					prev.extraShadows = []protocol.PromptScope{prev.shadow0, prev.shadow1, prevScope}
					prev.nShadow = 3
				default:
					prev.extraShadows = append(prev.extraShadows, prevScope)
				}
				prev.layer = uint8(li)
				prev.srcIdx = int32(pi)
			} else {
				indexByName[p.Name] = len(entries)
				entries = append(entries, mergeEntry{
					name:   p.Name,
					layer:  uint8(li),
					srcIdx: int32(pi),
				})
			}
		}
	}
	sorted := true
	for i := 1; i < len(entries); i++ {
		if entries[i-1].name > entries[i].name {
			sorted = false
			break
		}
	}
	if !sorted {
		slices.SortFunc(entries, func(a, b mergeEntry) int { return strings.Compare(a.name, b.name) })
	}
	out := make([]protocol.SavedPrompt, len(entries))
	for i := range entries {
		e := &entries[i]
		p := layers[e.layer][e.srcIdx]
		switch e.nShadow {
		case 0:
			p.Shadows = nil
		case 1:
			p.Shadows = []protocol.PromptScope{e.shadow0}
		case 2:
			p.Shadows = []protocol.PromptScope{e.shadow0, e.shadow1}
		default:
			p.Shadows = e.extraShadows
		}
		out[i] = p
	}
	return out
}

// List returns the prompts ws can use, or the daemon's and the built-in ones when ws is nil. repoErr describes repository prompts that could not be read; they are left out.
func (l *Library) List(ws *protocol.Workspace) (prompts []protocol.SavedPrompt, repoErr error, err error) {
	daemon, err := l.store.ListSavedPrompts()
	if err != nil {
		return nil, nil, err
	}
	var repo []protocol.SavedPrompt
	if ws != nil {
		repo, repoErr = LoadRepo(ws.Cwd)
	}
	return Merge(repo, daemon, Builtins()), repoErr, nil
}

// Resolve finds the prompt name resolves to for ws.
func (l *Library) Resolve(ws *protocol.Workspace, name string) (protocol.SavedPrompt, error) {
	all, _, err := l.List(ws)
	if err != nil {
		return protocol.SavedPrompt{}, err
	}
	for _, p := range all {
		if p.Name == name {
			return p, nil
		}
	}
	return protocol.SavedPrompt{}, fmt.Errorf("no saved prompt named %q", name)
}

// Save validates p and stores it in the daemon's library; a built-in prompt's name stores an edited copy that shadows it.
func (l *Library) Save(p protocol.SavedPrompt) (protocol.SavedPrompt, error) {
	p.Name = strings.TrimSpace(p.Name)
	if err := p.Validate(); err != nil {
		return protocol.SavedPrompt{}, err
	}
	saved, err := l.store.SaveSavedPrompt(p)
	if err != nil {
		return protocol.SavedPrompt{}, err
	}
	if isBuiltinName(saved.Name) {
		saved.Shadows = []protocol.PromptScope{protocol.PromptScopeBuiltin}
	}
	return saved, nil
}

// Delete removes the daemon library's prompt name; for an edited built-in prompt this resets it to the default.
func (l *Library) Delete(name string) error {
	ok, err := l.store.DeleteSavedPrompt(name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the daemon has no saved prompt named %q", name)
	}
	return nil
}

// Workspace loads a workspace by ID; an empty ID gives nil.
func (l *Library) Workspace(id string) (*protocol.Workspace, error) {
	if id == "" {
		return nil, nil
	}
	ws, ok, err := l.store.GetWorkspace(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("workspace %q not found", id)
	}
	return &ws, nil
}

// Render resolves and renders req's prompt for its workspace.
func (l *Library) Render(ctx context.Context, req protocol.PromptRenderRequest) (protocol.PromptRenderResponse, error) {
	ws, err := l.Workspace(req.WorkspaceID)
	if err != nil {
		return protocol.PromptRenderResponse{}, err
	}
	cwd := ""
	if ws != nil {
		cwd = ws.Cwd
	}
	return l.render(ctx, ws, cwd, req.Name, req.Fields, req.Selection)
}

func (l *Library) render(ctx context.Context, ws *protocol.Workspace, cwd, name string, fields map[string]string, selection string) (protocol.PromptRenderResponse, error) {
	p, err := l.Resolve(ws, name)
	if err != nil {
		return protocol.PromptRenderResponse{}, err
	}
	text, err := Render(p, fields, l.Variables(ctx, ws, cwd, p.Body, selection))
	if err != nil {
		return protocol.PromptRenderResponse{}, err
	}
	return protocol.PromptRenderResponse{Text: text, Settings: p.PromptRunSettings, Scope: p.Scope}, nil
}

// Variables computes the built-in variables body uses for a checkout at cwd of ws (nil outside a workspace). Git state is read only for variables the body mentions, and the pull request URL, which asks the forge, only when body uses {{pr_url}}.
func (l *Library) Variables(ctx context.Context, ws *protocol.Workspace, cwd, body, selection string) map[string]string {
	vars := map[string]string{protocol.PromptVarCwd: cwd, protocol.PromptVarSelection: selection}
	base := ""
	if ws != nil {
		vars[protocol.PromptVarWorkspace] = ws.Title
		base = ws.BaseBranch
	}
	if cwd == "" || l.git == nil || !strings.Contains(body, "{{") {
		return vars
	}
	if TemplateUses(body, protocol.PromptVarBranch) ||
		TemplateUses(body, protocol.PromptVarBase) ||
		TemplateUses(body, protocol.PromptVarMergeBase) ||
		TemplateUses(body, protocol.PromptVarDiffFiles) {
		pc := l.git.PromptContext(ctx, cwd, base)
		vars[protocol.PromptVarBranch] = pc.Branch
		vars[protocol.PromptVarBase] = pc.Base
		vars[protocol.PromptVarMergeBase] = pc.MergeBase
		vars[protocol.PromptVarDiffFiles] = DiffFileList(pc.Files)
	}
	if TemplateUses(body, protocol.PromptVarPRURL) {
		if st := l.git.Status(ctx, cwd, base); st.PullRequest != nil {
			vars[protocol.PromptVarPRURL] = st.PullRequest.URL
		}
	}
	return vars
}

// DiffFileList formats changed files one per line as "- path (+added -deleted)", at most maxDiffFiles of them.
func DiffFileList(files []git.DiffStat) string {
	if len(files) == 0 {
		return ""
	}
	limit := min(len(files), maxDiffFiles)
	totalBytes := 0
	for i := range limit {
		totalBytes += len(files[i].Path) + 18
	}
	if len(files) > maxDiffFiles {
		totalBytes += 32
	}
	var b strings.Builder
	b.Grow(totalBytes)
	var numBuf [32]byte
	for i := range limit {
		f := &files[i]
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("- ")
		b.WriteString(f.Path)
		b.WriteString(" (+")
		b.Write(strconv.AppendInt(numBuf[:0], int64(f.Additions), 10))
		b.WriteString(" -")
		b.Write(strconv.AppendInt(numBuf[:0], int64(f.Deletions), 10))
		b.WriteByte(')')
	}
	if len(files) > maxDiffFiles {
		b.WriteString("\n- … and ")
		b.Write(strconv.AppendInt(numBuf[:0], int64(len(files)-maxDiffFiles), 10))
		b.WriteString(" more")
	}
	return b.String()
}

// RunOptions qualify a run for its caller: Source is the calling session ("" for people and outside clients), ClampMode caps the mode of a session the run starts (nil keeps it), and MessageID becomes the ID of the prompt's user row (and of its queued entry), so the caller can find the turn the prompt starts (Ship and Restack).
type RunOptions struct {
	Source    string
	ClampMode func(mode string) (string, error)
	MessageID string
}

// Run renders req's prompt and sends it to the session req.SessionID, or with req.NewSession starts a session in req.WorkspaceID with it. A session that runs a prompt on itself gets it queued behind its running turn; a prompt sent to another session reports back to the calling session when that work finishes.
func (l *Library) Run(ctx context.Context, req protocol.PromptRunRequest, opts RunOptions) (protocol.PromptRunResponse, error) {
	if req.SessionID != "" {
		return l.runOnSession(ctx, req, opts)
	}
	if req.NewSession {
		return l.runNewSession(ctx, req, opts)
	}
	return protocol.PromptRunResponse{}, errors.New("prompt run needs sessionId, or workspaceId with newSession")
}

func (l *Library) runOnSession(ctx context.Context, req protocol.PromptRunRequest, opts RunOptions) (protocol.PromptRunResponse, error) {
	target, ok := l.sessions.Get(req.SessionID)
	if !ok {
		return protocol.PromptRunResponse{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	ws, err := l.Workspace(target.WorkspaceID)
	if err != nil {
		return protocol.PromptRunResponse{}, err
	}
	rendered, err := l.render(ctx, ws, target.Cwd, req.Name, req.Fields, req.Selection)
	if err != nil {
		return protocol.PromptRunResponse{}, err
	}
	msg := protocol.SendSessionMessageRequest{SessionID: target.ID, Text: rendered.Text, ActiveTurnBehavior: req.ActiveTurnBehavior, ClientMessageID: opts.MessageID}
	switch opts.Source {
	case "":
	case target.ID:
		// The session is inside its own turn as it asks, so its prompt waits for that turn to end.
		msg.ActiveTurnBehavior = protocol.ActiveTurnQueue
	default:
		msg.SourceSessionID, msg.NotifyOnFinish = opts.Source, true
	}
	receipt, err := l.sessions.Deliver(msg)
	if err != nil {
		return protocol.PromptRunResponse{}, err
	}
	return protocol.PromptRunResponse{Session: receipt.Session, Text: rendered.Text}, nil
}

func (l *Library) runNewSession(ctx context.Context, req protocol.PromptRunRequest, opts RunOptions) (protocol.PromptRunResponse, error) {
	wsID := req.WorkspaceID
	if wsID == "" && opts.Source != "" {
		if caller, ok := l.sessions.Get(opts.Source); ok {
			wsID = caller.WorkspaceID
		}
	}
	if wsID == "" {
		return protocol.PromptRunResponse{}, errors.New("a new session needs workspaceId")
	}
	ws, err := l.Workspace(wsID)
	if err != nil {
		return protocol.PromptRunResponse{}, err
	}
	p, err := l.Resolve(ws, req.Name)
	if err != nil {
		return protocol.PromptRunResponse{}, err
	}
	text, err := Render(p, req.Fields, l.Variables(ctx, ws, ws.Cwd, p.Body, req.Selection))
	if err != nil {
		return protocol.PromptRunResponse{}, err
	}
	settings := l.newSessionSettings(p.PromptRunSettings, req.Defaults)
	profileID := req.ProfileID
	if p.Provider != "" {
		profileID = ""
	}
	if opts.ClampMode != nil {
		if settings.ModeID, err = opts.ClampMode(settings.ModeID); err != nil {
			return protocol.PromptRunResponse{}, err
		}
	}
	create := protocol.CreateSessionRequest{
		WorkspaceID: ws.ID,
		Cwd:         ws.Cwd,
		Config: protocol.SessionConfig{
			ProfileID:      profileID,
			Provider:       settings.Provider,
			Model:          settings.Model,
			Mode:           settings.ModeID,
			ThinkingOption: settings.ThinkingOptionID,
			Title:          p.DisplayTitle(),
		},
		Prompt:          text,
		CallerSessionID: opts.Source,
		NotifyOnFinish:  opts.Source != "",
	}
	if opts.MessageID != "" {
		// The first prompt of a new session gets a generated row ID, so a prompt that must keep the caller's ID is sent once the session exists.
		create.Prompt = ""
	}
	ag, err := l.sessions.Create(create)
	if err != nil {
		return protocol.PromptRunResponse{}, err
	}
	if opts.MessageID != "" {
		receipt, err := l.sessions.Deliver(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: text, ClientMessageID: opts.MessageID})
		if err != nil {
			return protocol.PromptRunResponse{}, err
		}
		ag = receipt.Session
	}
	return protocol.PromptRunResponse{Session: ag, Text: text, Created: true}, nil
}

// newSessionSettings picks a new session's settings: the prompt's when it names a provider; otherwise each empty one falls back to defaults, and the provider and model last to the daemon's defaults. Settings belong to a provider, so a prompt that names one takes none from the caller.
func (l *Library) newSessionSettings(prompt, defaults protocol.PromptRunSettings) protocol.PromptRunSettings {
	if prompt.Provider != "" {
		return prompt
	}
	out := prompt
	if defaults.Provider == "" && l.config != nil {
		cfg := l.config()
		defaults.Provider = cfg.DefaultProvider
		if defaults.Model == "" {
			defaults.Model = cfg.DefaultModel
		}
	}
	out.Provider = defaults.Provider
	if out.Model == "" {
		out.Model = defaults.Model
	}
	if out.ThinkingOptionID == "" {
		out.ThinkingOptionID = defaults.ThinkingOptionID
	}
	if out.ModeID == "" {
		out.ModeID = defaults.ModeID
	}
	return out
}
