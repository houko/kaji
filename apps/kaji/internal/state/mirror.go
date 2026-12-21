package state

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// localHostID is the saved host entry of the daemon on this machine.
const localHostID = "local"

// MirrorState follows the mirrors of the daemon on this machine (Amp `amp sync`): a workspace of a connected host followed in a local checkout. Mirrors always live on the local daemon, so while another host is active they are read through its background session. It also drives the Mirror to local checkout sheet.
type MirrorState struct {
	app *AppState

	// Mirrors are the local daemon's mirrors; Hosts are its connected hosts, whose workspaces can be mirrored.
	Mirrors *core.Signal[[]protocol.MirrorSnapshot]
	Hosts   *core.Signal[[]protocol.ConnectedHost]

	// Source is the workspace the sheet mirrors; the sheet is open while it is set.
	Source *core.Signal[*MirrorSource]
	Target *core.Signal[string]
	Mode   *core.Signal[string]
	// Plan is the daemon's dry run of the sheet's choices: the checkout and branch the mirror would use.
	Plan     *core.Signal[*protocol.MirrorSnapshot]
	Checking *core.Signal[bool]
	Err      *core.Signal[string]
	Starting *core.Signal[bool]

	checkSeq int
	// checked is the folder the last check was for.
	checked string
}

// MirrorSource is a workspace of a connected host, named by the host's serverId.
type MirrorSource struct {
	ServerID  string
	HostName  string
	Workspace protocol.Workspace
}

func newMirrorState(cx *core.Scope, app *AppState) *MirrorState {
	return &MirrorState{
		app:      app,
		Mirrors:  core.NewSignalFunc(cx, []protocol.MirrorSnapshot(nil), nil),
		Hosts:    core.NewSignalFunc(cx, []protocol.ConnectedHost(nil), nil),
		Source:   core.NewSignal(cx, (*MirrorSource)(nil)),
		Target:   core.NewSignal(cx, ""),
		Mode:     core.NewSignal(cx, protocol.MirrorModeLive),
		Plan:     core.NewSignal(cx, (*protocol.MirrorSnapshot)(nil)),
		Checking: core.NewSignal(cx, false),
		Err:      core.NewSignal(cx, ""),
		Starting: core.NewSignal(cx, false),
	}
}

// localClient returns the session to the daemon on this machine: the app's client while it is active, its background session otherwise. Runs on the UI goroutine.
func (m *MirrorState) localClient() *client.Client {
	if m.app.ActiveHostID.GetUntracked() == localHostID {
		return m.app.Client()
	}
	m.app.hostExt.mu.Lock()
	defer m.app.hostExt.mu.Unlock()
	if b := m.app.hostExt.bg[localHostID]; b != nil {
		return b.cli
	}
	return nil
}

// Refresh reloads the local daemon's mirrors and connected hosts. Runs on the UI goroutine.
func (m *MirrorState) Refresh() {
	if cl := m.localClient(); cl != nil {
		m.load(cl)
	}
}

// load reads the mirrors and connected hosts through cl, a session to the local daemon.
func (m *MirrorState) load(cl *client.Client) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		mirrors, merr := cl.ListMirrors(ctx)
		hosts, herr := cl.ListHubHosts(ctx)
		m.app.Scope.Post(func() {
			if merr == nil {
				m.Mirrors.Set(mirrors)
			}
			if herr == nil {
				m.Hosts.Set(hosts)
			}
		})
	}()
}

// handleLocalEvent applies the local daemon's mirror and host events. Runs on the UI goroutine.
func (m *MirrorState) handleLocalEvent(sm protocol.SessionMessage) {
	switch sm.Type {
	case protocol.MsgMirrorChanged:
		var snap protocol.MirrorSnapshot
		if json.Unmarshal(sm.Data, &snap) == nil {
			m.apply(snap)
		}
	case protocol.MsgHubHostsChanged:
		var hosts []protocol.ConnectedHost
		if json.Unmarshal(sm.Data, &hosts) == nil {
			m.Hosts.Set(hosts)
		}
	}
}

func (m *MirrorState) apply(snap protocol.MirrorSnapshot) {
	cur := m.Mirrors.GetUntracked()
	next := make([]protocol.MirrorSnapshot, 0, len(cur)+1)
	found := false
	for _, x := range cur {
		if x.ID != snap.ID {
			next = append(next, x)
			continue
		}
		found = true
		if snap.State != protocol.MirrorStopped {
			next = append(next, snap)
		}
	}
	if !found && snap.State != protocol.MirrorStopped {
		next = append(next, snap)
	}
	m.Mirrors.Set(next)
}

// CanMirror reports whether the local daemon has an online link to the host with serverID, so its workspaces can be mirrored here. Reactive.
func (m *MirrorState) CanMirror(serverID string) bool {
	if serverID == "" {
		return false
	}
	for _, h := range m.Hosts.Get() {
		if h.ServerID == serverID && h.Status == "online" && !h.Disabled {
			return true
		}
	}
	return false
}

// ForWorkspace returns the mirror shown on a workspace of the active host: the mirror of it when the active host is its source, or the mirror into it when the workspace is the local checkout a mirror writes to. Reactive.
func (m *MirrorState) ForWorkspace(ws protocol.Workspace) *protocol.MirrorSnapshot {
	mirrors := m.Mirrors.Get()
	if len(mirrors) == 0 {
		return nil
	}
	serverID := m.app.ServerInfo.Get().ServerID
	local := m.app.ActiveHostID.Get() == localHostID
	for i := range mirrors {
		mr := mirrors[i]
		if mr.SourceServerID == serverID && mr.WorkspaceID == ws.ID {
			return &mr
		}
		if local && samePath(mr.TargetDir, ws.Cwd) {
			return &mr
		}
	}
	return nil
}

// IsTarget reports whether a mirror writes into the active host's workspace rather than copies it. Reactive.
func (m *MirrorState) IsTarget(mr protocol.MirrorSnapshot) bool {
	return mr.SourceServerID != m.app.ServerInfo.Get().ServerID
}

// samePath compares a resolved directory with one as the user gave it, which may run through symlinks (/tmp on macOS).
func samePath(resolved, dir string) bool {
	if resolved == "" || dir == "" {
		return false
	}
	if filepath.Clean(resolved) == filepath.Clean(dir) {
		return true
	}
	real, err := filepath.EvalSymlinks(dir)
	return err == nil && filepath.Clean(real) == filepath.Clean(resolved)
}

// DisplayDir shortens a directory under the home folder to ~/….
func DisplayDir(dir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return dir
	}
	for _, h := range []string{home, resolvedPath(home)} {
		if rel, err := filepath.Rel(h, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if rel == "." {
				return "~"
			}
			return "~" + string(filepath.Separator) + rel
		}
	}
	return dir
}

func resolvedPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

// Open shows the sheet for a workspace of a connected host and asks the local daemon where the mirror would go.
func (m *MirrorState) Open(src MirrorSource) {
	m.Source.Set(&src)
	m.Target.Set("")
	m.Mode.Set(protocol.MirrorModeLive)
	m.Starting.Set(false)
	m.Check()
}

// OpenActive shows the sheet for a workspace of the active host.
func (m *MirrorState) OpenActive(ws protocol.Workspace) {
	src := MirrorSource{ServerID: m.app.ServerInfo.GetUntracked().ServerID, Workspace: ws}
	for _, h := range m.app.Hosts.GetUntracked() {
		if h.ID == m.app.ActiveHostID.GetUntracked() {
			src.HostName = h.Name
		}
	}
	m.Open(src)
}

// Close hides the sheet.
func (m *MirrorState) Close() {
	m.checkSeq++
	m.Source.Set(nil)
	m.Plan.Set(nil)
	m.Err.Set("")
	m.Checking.Set(false)
	m.Starting.Set(false)
}

// SetTarget picks the local checkout and checks it again.
func (m *MirrorState) SetTarget(dir string) {
	m.Target.Set(dir)
	m.Check()
}

func (m *MirrorState) request(dryRun bool) (protocol.MirrorStartRequest, bool) {
	src := m.Source.GetUntracked()
	if src == nil {
		return protocol.MirrorStartRequest{}, false
	}
	return protocol.MirrorStartRequest{
		SourceHostID: src.ServerID,
		WorkspaceID:  src.Workspace.ID,
		TargetDir:    strings.TrimSpace(m.Target.GetUntracked()),
		Mode:         m.Mode.GetUntracked(),
		DryRun:       dryRun,
	}, true
}

// Check dry-runs the sheet's choices; an empty folder resolves to the local project with the same remote, which then fills the field. A late answer to an older check is dropped.
func (m *MirrorState) Check() {
	cl := m.localClient()
	req, ok := m.request(true)
	m.checkSeq++
	seq := m.checkSeq
	m.checked = req.TargetDir
	m.Plan.Set(nil)
	m.Err.Set("")
	if !ok || cl == nil {
		m.Checking.Set(false)
		return
	}
	m.Checking.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		plan, err := cl.StartMirror(ctx, req)
		m.app.Scope.Post(func() {
			if seq != m.checkSeq {
				return
			}
			m.Checking.Set(false)
			if err != nil {
				m.Err.Set(err.Error())
				return
			}
			m.Plan.Set(&plan)
			if strings.TrimSpace(m.Target.GetUntracked()) == "" {
				m.Target.Set(plan.TargetDir)
				m.checked = plan.TargetDir
			}
		})
	}()
}

// CheckIfChanged checks the folder again when it was edited since the last check.
func (m *MirrorState) CheckIfChanged() {
	if m.Source.GetUntracked() != nil && strings.TrimSpace(m.Target.GetUntracked()) != m.checked {
		m.Check()
	}
}

// CanStart reports whether the sheet has a checkout the daemon accepted. Reactive.
func (m *MirrorState) CanStart() bool {
	return m.Plan.Get() != nil && !m.Checking.Get() && !m.Starting.Get() && strings.TrimSpace(m.Target.Get()) != ""
}

// Start starts the mirror the sheet shows and closes it.
func (m *MirrorState) Start() {
	cl := m.localClient()
	req, ok := m.request(false)
	if cl == nil || !ok || !m.CanStart() {
		return
	}
	m.Starting.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		snap, err := cl.StartMirror(ctx, req)
		m.app.Scope.Post(func() {
			m.Starting.Set(false)
			if err != nil {
				m.Err.Set(err.Error())
				return
			}
			m.apply(snap)
			m.Close()
		})
	}()
}

// SetPaused pauses or resumes a mirror.
func (m *MirrorState) SetPaused(id string, paused bool) {
	cl := m.localClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		snap, err := cl.PauseMirror(ctx, id, paused)
		m.app.Scope.Post(func() {
			if err != nil {
				m.app.NotifyError(err.Error())
				return
			}
			m.apply(snap)
		})
	}()
}

// Stop stops a mirror; restore switches its checkout back to the branch it was on first.
func (m *MirrorState) Stop(id string, restore bool) {
	cl := m.localClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := cl.StopMirror(ctx, id, restore)
		m.app.Scope.Post(func() {
			if err != nil {
				m.app.NotifyError(err.Error())
				return
			}
			m.apply(protocol.MirrorSnapshot{ID: id, State: protocol.MirrorStopped})
		})
	}()
}
