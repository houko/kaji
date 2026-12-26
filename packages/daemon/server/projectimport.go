//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth"
	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GitHubOptions replaces GitHub (tests).
type GitHubOptions struct {
	WebURL, APIURL string
}

// projectImports is the daemon's GitHub sign-in and the imports that run.
type projectImports struct {
	github *githubauth.Service

	mu sync.Mutex
	// running holds a channel for each repository that is being imported, closed when that is over.
	running map[string]chan struct{}
}

func (d *Daemon) newProjectImports() *projectImports {
	o := githubauth.Options{
		Store:    internalSecretStore{svc: d.secrets},
		ClientID: func() string { return d.cfgMgr.Config().Projects.GitHubClientID },
		Log:      d.logger(),
	}
	if g := d.opts.GitHub; g != nil {
		o.WebURL, o.APIURL = g.WebURL, g.APIURL
	}
	gh := githubauth.New(o)
	d.git.GitHubURL = gh.WebURL()
	d.git.GitHubToken = func(ctx context.Context) string {
		token, err := gh.Token(ctx)
		if err != nil && !errors.Is(err, githubauth.ErrNotConnected) {
			d.logger().Warn("the GitHub sign-in is not usable", "err", err)
		}
		return token
	}
	return &projectImports{github: gh, running: make(map[string]chan struct{})}
}

func (p *projectImports) close() {
	if p != nil {
		p.github.Cancel()
	}
}

func (p *projectImports) activeWork() []protocol.DaemonBusyWork {
	p.mu.Lock()
	defer p.mu.Unlock()
	var work []protocol.DaemonBusyWork
	for name := range p.running {
		work = append(work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkGit, ID: "import:" + name, Title: "Importing " + name})
	}
	return work
}

// begin waits until no other import of the repository runs, so that a second one finds the project of the first.
func (p *projectImports) begin(ctx context.Context, name string) (end func(), err error) {
	for {
		p.mu.Lock()
		other := p.running[name]
		if other == nil {
			done := make(chan struct{})
			p.running[name] = done
			p.mu.Unlock()
			return func() {
				p.mu.Lock()
				delete(p.running, name)
				p.mu.Unlock()
				close(done)
			}, nil
		}
		p.mu.Unlock()
		select {
		case <-other:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (d *Daemon) handleProjectImportRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	gh := d.imports.github
	decode := func(req any) error {
		if len(sm.Data) == 0 {
			return nil
		}
		return json.Unmarshal(sm.Data, req)
	}
	switch sm.Type {
	case protocol.MsgGitHubStatusReq:
		st, err := gh.Status()
		d.sendSessionReply(client, protocol.MsgGitHubStatusResp, sm.RequestID, st, err)
	case protocol.MsgGitHubConnectStartReq:
		var req protocol.GitHubConnectStartRequest
		err := decode(&req)
		var code protocol.GitHubDeviceCode
		if err == nil {
			code, err = d.startGitHubSignIn(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgGitHubConnectStartResp, sm.RequestID, code, err)
	case protocol.MsgGitHubConnectCancelReq:
		gh.Cancel()
		d.sendSessionReply(client, protocol.MsgGitHubConnectCancelResp, sm.RequestID, nil, nil)
	case protocol.MsgGitHubDisconnectReq:
		d.sendSessionReply(client, protocol.MsgGitHubDisconnectResp, sm.RequestID, nil, gh.Disconnect())
	case protocol.MsgGitHubRepoListReq:
		var req protocol.GitHubRepoListRequest
		err := decode(&req)
		var resp protocol.GitHubRepoListResponse
		if err == nil {
			resp, err = gh.Repos(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgGitHubRepoListResp, sm.RequestID, resp, err)
	case protocol.MsgProjectImportReq:
		var req protocol.ProjectImportRequest
		err := decode(&req)
		var resp protocol.ProjectImportResponse
		if err == nil {
			resp, err = d.importProject(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgProjectImportResp, sm.RequestID, resp, err)
	case protocol.MsgProjectSyncReq:
		var req protocol.ProjectSyncRequest
		err := decode(&req)
		var resp protocol.ProjectSyncResponse
		if err == nil {
			resp, err = d.syncProject(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgProjectSyncResp, sm.RequestID, resp, err)
	default:
		return false
	}
	return true
}

func (d *Daemon) startGitHubSignIn(ctx context.Context, req protocol.GitHubConnectStartRequest) (protocol.GitHubDeviceCode, error) {
	if d.restartHeld() {
		return protocol.GitHubDeviceCode{}, errRestartHold
	}
	if id := strings.TrimSpace(req.ClientID); id != "" {
		if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.Projects.GitHubClientID = id }); err != nil {
			return protocol.GitHubDeviceCode{}, err
		}
	}
	return d.imports.github.Start(ctx)
}

// importProject makes a repository a project of this host, cloned into a folder of the daemon's choice unless the host has it.
func (d *Daemon) importProject(ctx context.Context, req protocol.ProjectImportRequest) (protocol.ProjectImportResponse, error) {
	var resp protocol.ProjectImportResponse
	if d.restartHeld() {
		return resp, errRestartHold
	}
	address, remote, err := git.RemoteAddress(req.Repo, req.Protocol)
	if err != nil {
		return resp, err
	}
	if remote.Host == "github.com" && remote.Owner() == "" {
		return resp, fmt.Errorf("%s does not say whose repository it is: name it as owner/repo", remote.Path)
	}
	name := strings.ToLower(strings.TrimPrefix(remote.Host+"/"+remote.Path, "/"))
	end, err := d.imports.begin(ctx, name)
	if err != nil {
		return resp, err
	}
	defer end()
	existing, err := d.findMoveProject(ctx, address)
	if err != nil {
		return resp, err
	}
	if existing != nil {
		return protocol.ProjectImportResponse{Project: *existing, Existing: true}, nil
	}
	dir, found, err := d.importFolder(ctx, address, remote)
	if err != nil {
		return resp, err
	}
	if !found {
		if dir, err = d.git.CloneRepo(ctx, address, dir, ""); err != nil {
			return resp, err
		}
	}
	proj, err := d.createProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: remote.Repo()})
	if err != nil {
		return resp, fmt.Errorf("the repository is in %s, but it could not be added as a project: %w", dir, err)
	}
	return protocol.ProjectImportResponse{Project: proj, Existing: found}, nil
}

// importFolder is where the repository goes: <root>/<host>/<owner>/<repo>, with a number when something else has that name. found is set when the repository lies there already, as after its project was deleted.
func (d *Daemon) importFolder(ctx context.Context, address string, remote gitremote.Remote) (dir string, found bool, err error) {
	root := expandHome(strings.TrimSpace(d.cfgMgr.Config().Projects.Root))
	if root == "" {
		root = filepath.Join(d.cfgMgr.HomeDir(), "projects")
	}
	parts := []string{root}
	if remote.Local() {
		parts = append(parts, "local")
	} else {
		parts = append(parts, folderName(remote.Host))
		for _, p := range strings.Split(remote.Owner(), "/") {
			if p != "" {
				parts = append(parts, folderName(p))
			}
		}
	}
	base := filepath.Join(append(parts, folderName(remote.Repo()))...)
	for n := 1; ; n++ {
		dir = base
		if n > 1 {
			dir += "-" + strconv.Itoa(n)
		}
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) || err == nil && len(entries) == 0 {
			return dir, false, nil
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil && gitremote.Same(d.git.RemoteURL(ctx, dir), address) {
			return dir, true, nil
		}
		if n == 100 {
			return "", false, fmt.Errorf("%s and the names after it are taken", base)
		}
	}
}

// folderName is a part of a repository's address as the name of one folder that every system accepts.
func folderName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, s)
	if trimmed := strings.TrimRight(s, ". "); trimmed != "" {
		s = trimmed
	}
	// "..", and on Windows names such as nul.
	if s == "." || !filepath.IsLocal(s) {
		s = "_" + strings.Trim(s, ".")
	}
	return s
}

// syncProject has another host import the repository of a project ahead of the work that placement gives it.
func (d *Daemon) syncProject(ctx context.Context, req protocol.ProjectSyncRequest) (protocol.ProjectSyncResponse, error) {
	var resp protocol.ProjectSyncResponse
	proj, ok, err := d.store.GetProject(req.ProjectID)
	if err != nil {
		return resp, err
	}
	if !ok {
		return resp, fmt.Errorf("project not found: %s", req.ProjectID)
	}
	if d.conn.links.IsLocal(req.HostID) {
		return resp, errors.New("the project is on this host already: choose another one")
	}
	host, ok := d.conn.links.Resolve(req.HostID)
	if !ok {
		return resp, fmt.Errorf("connected host %q not found", req.HostID)
	}
	remote := d.git.RemoteURL(ctx, proj.Path)
	if remote == "" {
		return resp, fmt.Errorf("%s has no remote named origin that %s could clone", proj.Name, host.Name)
	}
	resp.Host = protocol.PlacedHost{ID: host.ID, ServerID: host.ServerID, Name: host.Name}
	resp.ProjectImportResponse, err = d.importProjectOn(ctx, host.ID, remote)
	if err != nil {
		return resp, fmt.Errorf("%s could not import %s: %w", host.Name, proj.Name, err)
	}
	return resp, nil
}

// importProjectOn has a connected host make the repository at remote a project of its own, which clones it unless the host has it. The host uses its own access: a login in the address does not go there.
func (d *Daemon) importProjectOn(ctx context.Context, hostID, remote string) (protocol.ProjectImportResponse, error) {
	cli, _, err := d.conn.links.Client(hostID)
	if err != nil {
		return protocol.ProjectImportResponse{}, err
	}
	if !cli.ServerInfo().Features.ProjectImport {
		return protocol.ProjectImportResponse{}, errors.New("its Kaji is too old to import a project: update it there first")
	}
	// The host ends a clone after GitCloneTimeout and then says so.
	ctx, cancel := context.WithTimeout(ctx, protocol.GitCloneTimeout+time.Minute)
	defer cancel()
	return cli.ImportProject(ctx, protocol.ProjectImportRequest{Repo: withoutLogin(remote)})
}

// withoutLogin is address without a password, and without a user name unless ssh needs it.
func withoutLogin(address string) string {
	if !strings.Contains(address, "://") {
		return address
	}
	u, err := url.Parse(address)
	if err != nil || u.User == nil {
		return address
	}
	if strings.HasSuffix(u.Scheme, "ssh") {
		u.User = url.User(u.User.Username())
	} else {
		u.User = nil
	}
	return u.String()
}
