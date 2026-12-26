//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// CloudOptions replace the outside world of cloud nodes (tests).
type CloudOptions struct {
	Open        cloud.Opener
	Installable func(arch string) error
	Install     func(ctx context.Context, t sshtunnel.Target, progress func(string)) error
	Run         func(ctx context.Context, t sshtunnel.Target, script string) (string, error)
	// HostURL replaces the address under which a node is registered.
	HostURL func(url string) string
	Access  cloud.Access
}

// startCloud takes up the cloud nodes of this daemon.
func (d *Daemon) startCloud() error {
	o := cloud.Options{
		Store: d.store, Secrets: d.secrets, Hosts: cloudHosts{d}, Dir: filepath.Join(d.cfgMgr.HomeDir(), "cloud"), Logger: d.logger(),
		Open: cloud.Open, Installable: d.cloudInstallable, Install: d.cloudInstall, Run: sshtunnel.Run,
		Config:   func() map[string]protocol.CloudProviderConfig { return d.cfgMgr.Config().Cloud },
		OnChange: func() { d.broadcastSessionEvent(protocol.MsgCloudNodesChanged, struct{}{}) },
		Pool:     d.cloudPool, Access: cloud.NewAccess(providers.EveryAPICredentials()), Layers: d.cloudLayers,
		OnAlert: func(b protocol.CloudBudget) {
			d.eventHooks.publish(protocol.HookEvent{Type: protocol.HookCloudBudget, Budget: &protocol.HookBudget{SpentUSD: b.SpentUSD, HourlyUSD: b.HourlyUSD, DailyUSD: b.DailyUSD}})
		},
	}
	if t := d.opts.Cloud; t != nil {
		o.Open, o.Installable, o.Install, o.Run = t.Open, t.Installable, t.Install, t.Run
		o.Access = cmp.Or(t.Access, o.Access)
	}
	d.cloud = cloud.NewManager(o)
	return d.cloud.Start()
}

// cloudPool returns the pool's settings. A practice daemon has none that spend money.
func (d *Daemon) cloudPool() protocol.CloudPool {
	// Loading the config checked them already.
	cfg := d.cfgMgr.Config()
	pool, _, _ := cfg.CloudPool.Resolve(cfg.Cloud)
	pool.Enabled = pool.Enabled && !d.opts.StudioPractice
	return pool
}

// cloudLayers returns the toolchains of a repository, as its project on this computer shows them.
func (d *Daemon) cloudLayers(ctx context.Context, repo string) (layers []string, from string) {
	address, _, err := git.RemoteAddress(repo, "")
	if err != nil {
		return nil, err.Error()
	}
	proj, err := d.findMoveProject(ctx, address)
	if err != nil {
		return nil, err.Error()
	}
	if proj == nil {
		return nil, "the repository is no project on this computer; name its toolchains with --layers"
	}
	layers, from, err = worktree.LoadCloudLayers(proj.Path)
	if err != nil {
		d.logger().Warn("read the cloud layers of a project", "project", proj.Path, "error", err)
		return nil, err.Error()
	}
	return layers, from
}

// cloudHosts lets the node manager register nodes as connected hosts, which is all that placement needs to use them.
type cloudHosts struct{ d *Daemon }

func (h cloudHosts) Add(id, name, url string) error {
	if t := h.d.opts.Cloud; t != nil && t.HostURL != nil {
		url = t.HostURL(url)
	}
	if _, err := h.d.hub.AddHost(protocol.ConnectedHost{ID: id, Name: name, URL: url}); err != nil {
		return err
	}
	h.d.conn.links.Sync()
	return nil
}

func (h cloudHosts) Remove(id string) error {
	err := h.d.hub.RemoveHost(id)
	h.d.conn.links.Sync()
	return err
}

func (h cloudHosts) Call(ctx context.Context, id, msgType string, req, out any) error {
	return h.d.conn.links.Call(ctx, id, msgType, req, out)
}

// cloudBootstrap describes how kaji gets onto a node: the same ways as onto an SSH host.
func (d *Daemon) cloudBootstrap(t sshtunnel.Target) sshtunnel.BootstrapOptions {
	remote := d.cfgMgr.Config().RemoteInstall
	opts := sshtunnel.BootstrapOptions{
		Target: t, Version: Version, URLTemplate: remote.URLTemplate, ChecksumURLTemplate: remote.ChecksumURLTemplate,
		Release: backendrelease.ForHost(d.cfgMgr.HomeDir(), Version), Service: true,
	}
	if exe := cmp.Or(d.opts.WorkerBinary, resolvePTYWorkerBinary()); exe != "" {
		opts.Local, _ = sshtunnel.LocalCLI(exe, Version)
	}
	return opts
}

func (d *Daemon) cloudInstallable(arch string) error {
	node := sshtunnel.Platform{OS: "linux", Arch: arch}
	_, err := sshtunnel.PlanInstall(sshtunnel.ProbeResult{Platform: node}, d.cloudBootstrap(sshtunnel.Target{}))
	return err
}

func (d *Daemon) cloudInstall(ctx context.Context, t sshtunnel.Target, progress func(string)) error {
	_, err := sshtunnel.Bootstrap(ctx, d.cloudBootstrap(t), func(ev sshtunnel.BootstrapEvent) {
		if ev.Kind == "progress" {
			progress(ev.Message)
		}
	})
	return err
}

// handleCloudRPC serves cloud.*. The requests wait for a provider or a node, so they run off the client's read loop.
func (d *Daemon) handleCloudRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	serve := func(respType string, req any, fn func() (any, error)) {
		if req != nil {
			if err := json.Unmarshal(sm.Data, req); err != nil {
				d.sendSessionReply(client, respType, sm.RequestID, nil, err)
				return
			}
		}
		go func() {
			data, err := fn()
			d.sendSessionReply(client, respType, sm.RequestID, data, err)
		}()
	}
	switch sm.Type {
	case protocol.MsgCloudStatusReq:
		serve(protocol.MsgCloudStatusResp, nil, func() (any, error) {
			st, err := d.cloud.Status()
			cfg := d.cfgMgr.Config()
			_, st.Pool.Settings, _ = cfg.CloudPool.Resolve(cfg.Cloud)
			return st, err
		})
	case protocol.MsgCloudLoginReq:
		var req protocol.CloudLoginRequest
		serve(protocol.MsgCloudLoginResp, &req, func() (any, error) { return nil, d.cloud.Login(ctx, req) })
	case protocol.MsgCloudLogoutReq:
		var req protocol.CloudLogoutRequest
		serve(protocol.MsgCloudLogoutResp, &req, func() (any, error) { return nil, d.cloud.Logout(req) })
	case protocol.MsgCloudQuoteReq:
		var req protocol.CloudQuoteRequest
		serve(protocol.MsgCloudQuoteResp, &req, func() (any, error) { return d.cloud.Quote(ctx, req) })
	case protocol.MsgCloudApproveReq:
		var req protocol.CloudApproveRequest
		serve(protocol.MsgCloudApproveResp, &req, func() (any, error) {
			if d.opts.StudioPractice {
				return nil, errors.New("a practice daemon creates no cloud nodes")
			}
			return d.cloud.Approve(req)
		})
	case protocol.MsgCloudDestroyReq:
		var req protocol.CloudDestroyRequest
		serve(protocol.MsgCloudDestroyResp, &req, func() (any, error) { return nil, d.cloud.Destroy(ctx, req) })
	case protocol.MsgCloudActivityReq:
		serve(protocol.MsgCloudActivityResp, nil, func() (any, error) { return d.cloudActivity(ctx) })
	default:
		return false
	}
	return true
}

// cloudActivity answers whether this machine could be destroyed without a loss.
func (d *Daemon) cloudActivity(ctx context.Context) (protocol.CloudActivity, error) {
	var a protocol.CloudActivity
	busy := d.daemonBusy()
	if busy.Busy {
		a.Working = append(a.Working, busy.Reasons...)
	}
	add := func(n int, one, many string) {
		if n == 1 {
			a.Working = append(a.Working, "1 "+one)
		} else if n > 1 {
			a.Working = append(a.Working, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(busy.DetachedTurns, "turn", "turns")
	add(busy.Terminals, "terminal", "terminals")
	add(len(d.scripts.Running()), "script", "scripts")
	load := d.hostLoad(ctx)
	add(load.Queued, "queued message or run", "queued messages or runs")
	add(load.Reserved, "session about to start", "sessions about to start")
	schedules, err := d.store.ListSchedules()
	if err != nil {
		return a, err
	}
	active := 0
	for _, s := range schedules {
		if !s.Paused {
			active++
		}
	}
	add(active, "active schedule", "active schedules")
	last := d.startedAt
	for _, s := range d.sessions.List("", true) {
		if s.UpdatedAt.After(last) {
			last = s.UpdatedAt
		}
	}
	a.QuietSeconds = max(int64(time.Since(last).Seconds()), 0)
	if len(a.Working) > 0 {
		return a, nil
	}
	a.Unsaved, err = d.unsavedWork(ctx)
	return a, err
}

// toolDirs are where agents and tools keep their own settings and caches, which a new machine makes again.
var toolDirs = map[string]bool{".claude": true, ".codex": true, ".config": true, ".kaji": true, ".cache": true, ".local": true, ".npm": true, ".gemini": true, ".antigravity": true, ".git-credentials": true, ".gitconfig": true}

// homeDepth is how many folders below a home folder may lie between it and a repository that an agent cloned there.
const homeDepth = 3

// homeRepos lists the repositories below a home folder, without the hidden folders, which are those of tools.
func homeRepos(home string) (repos []string) {
	_ = filepath.WalkDir(home, func(path string, e os.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		if path == home {
			return nil
		}
		if name := e.Name(); strings.HasPrefix(name, ".") || name == "node_modules" {
			return filepath.SkipDir
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			repos = append(repos, path)
			return filepath.SkipDir
		}
		if rel, _ := filepath.Rel(home, path); strings.Count(rel, string(filepath.Separator)) >= homeDepth-1 {
			return filepath.SkipDir
		}
		return nil
	})
	return repos
}

// isWithin reports whether path is dir or lies below it.
func isWithin(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func realPath(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return filepath.Clean(path)
}

// unsavedWork lists the checkouts of all projects and workspaces, the worktrees that agents made themselves included, whose content exists nowhere else. The home folder is no project, even when a session ran in it: only the repositories in it count, not its loose files and the folders of tools.
func (d *Daemon) unsavedWork(ctx context.Context) ([]string, error) {
	projects, err := d.store.ListProjects()
	if err != nil {
		return nil, err
	}
	workspaces, err := d.store.ListWorkspaces(true)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	home, _ := os.UserHomeDir()
	home = realPath(home)
	var check func(dir string)
	check = func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) || err == nil && !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !toolDirs[e.Name()] }) {
			return
		}
		if gitDir, _ := resolveGitDirs(dir); gitDir == "" {
			real := realPath(dir)
			if isWithin(real, home) {
				for _, repo := range homeRepos(home) {
					check(repo)
				}
				return
			}
			if rel, err := filepath.Rel(home, real); err == nil && toolDirs[strings.Split(rel, string(filepath.Separator))[0]] {
				return
			}
			out = append(out, "files in "+dir+", which is not a Git repository")
			return
		}
		trees, err := d.git.ListWorktrees(ctx, dir)
		if err != nil || len(trees) == 0 {
			out = append(out, "unknown changes in "+dir)
			return
		}
		// Git lists the main checkout first.
		for _, tree := range trees {
			if tree != trees[0] && seen[tree.Path] {
				continue
			}
			if _, err := os.Stat(tree.Path); err != nil {
				continue
			}
			seen[tree.Path] = true
			work, err := d.git.UnsavedWork(ctx, tree.Path, trees[0].Path)
			if err != nil {
				work = []string{"unknown changes"}
			}
			for _, w := range work {
				out = append(out, w+" in "+tree.Path)
			}
		}
	}
	for _, p := range projects {
		check(p.Path)
	}
	for _, w := range workspaces {
		check(w.Cwd)
	}
	return out, ctx.Err()
}
