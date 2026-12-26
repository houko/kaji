//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	// providersTimeout is how long the providers of a new daemon may take to be checked.
	providersTimeout = 2 * time.Minute
	keysTimeout      = 3 * time.Minute
)

// gitSSH is the SSH command of Git on a node. GitHub ties a deploy key to one repository, so it takes the key of the one Git asks for; for another repository any key at least logs in.
const gitSSH = `#!/bin/sh
for last; do :; done
dir=$HOME/.config/kaji-node
repo=$(printf %s "$last" | cut -d ' ' -f 2 | tr -d "'" | sed 's|^/||; s|\.git$||; s|/|+|' | tr A-Z a-z)
[ -f "$dir/keys/$repo" ] || repo=$(ls "$dir/keys" | grep -v '\.pub$' | head -n 1)
exec ssh -i "$dir/keys/$repo" -o IdentitiesOnly=yes "$@"
`

const gitHubHostKey = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

// openRepo gives a node a deploy key for a GitHub repository. The private key is made on the node and never leaves it.
func (m *Manager) openRepo(ctx context.Context, n *node, target sshtunnel.Target, repo string) error {
	ctx, cancel := context.WithTimeout(ctx, keysTimeout)
	defer cancel()
	id := m.record(n).Node.ID
	file := strings.ToLower(strings.ReplaceAll(repo, "/", "+"))
	out, err := m.o.Run(ctx, target, fileScript(gitSSH, `set -e
dir=~/.config/kaji-node
mkdir -p "$dir/keys" ~/.ssh
mv "$f" "$dir/git-ssh"
chmod 700 "$dir/git-ssh"
grep -qsF '`+gitHubHostKey+`' ~/.ssh/known_hosts || echo '`+gitHubHostKey+`' >>~/.ssh/known_hosts
[ -f "$dir/keys/`+file+`" ] || ssh-keygen -q -t ed25519 -N '' -C `+tokenName(id)+` -f "$dir/keys/`+file+`"
cat "$dir/keys/`+file+`.pub"`))
	if err != nil {
		return err
	}
	public := ""
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "ssh-ed25519 ") {
			public = strings.TrimSpace(line)
		}
	}
	if public == "" {
		return errors.New("the node made no key")
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		if !hasRepo(rec.DeployRepos, repo) {
			rec.DeployRepos = strings.TrimSpace(rec.DeployRepos + " " + repo)
		}
	}); err != nil {
		return err
	}
	if err := m.o.DeployKeys.RemoveKey(ctx, repo, tokenName(id)); err != nil {
		return err
	}
	if err := m.o.DeployKeys.AddKey(ctx, repo, tokenName(id), public); err != nil {
		return err
	}
	_, err = m.o.Run(ctx, target, `git config --global core.sshCommand "$HOME/.config/kaji-node/git-ssh" && git config --global --replace-all url."git@github.com:`+repo+`".insteadOf "https://github.com/`+repo+`"`+"\n")
	return err
}

func hasRepo(repos, repo string) bool {
	return slices.ContainsFunc(strings.Fields(repos), func(r string) bool { return strings.EqualFold(r, repo) })
}

func noAccess(repo string, err error) string {
	return "The node cannot push to " + repo + ": " + err.Error() + "."
}

// openRepos gives a node access to those of repos that are on GitHub, and says which it has none to. They may still be public.
func (m *Manager) openRepos(ctx context.Context, n *node, target sshtunnel.Target, pool protocol.CloudPool, repos []string) (notes []string) {
	if pool.GitHub != protocol.CloudGitHubDeployKey || m.o.DeployKeys == nil {
		return nil
	}
	for _, address := range repos {
		repo := gitHubRepo(address)
		if repo == "" {
			continue
		}
		m.detail(n, "Getting access to "+repo)
		if err := m.openRepo(ctx, n, target, repo); err != nil {
			notes = append(notes, noAccess(repo, err))
		}
	}
	return notes
}

// cloneRepos clones repos on a linked node.
func (m *Manager) cloneRepos(ctx context.Context, n *node, repos []string) (notes []string) {
	id := m.record(n).Node.HostID
	if len(repos) == 0 {
		return nil
	}
	// An earlier try may have been interrupted after some of them.
	var have []protocol.Project
	listCtx, cancel := context.WithTimeout(ctx, callTimeout)
	err := m.o.Hosts.Call(listCtx, id, protocol.MsgProjectListReq, nil, &have)
	cancel()
	if err != nil {
		m.o.Logger.Warn("list projects of cloud node", "node", id, "error", err)
	}
	for _, repo := range repos {
		if slices.ContainsFunc(have, func(p protocol.Project) bool { return sameRepo(p.RemoteURL, repo) }) {
			continue
		}
		m.detail(n, "Cloning "+repo)
		cloneCtx, cancel := context.WithTimeout(ctx, cloneTimeout)
		err := m.o.Hosts.Call(cloneCtx, id, protocol.MsgGitCloneReq, map[string]string{"repo": repo}, nil)
		cancel()
		if err != nil {
			notes = append(notes, repo+" could not be cloned: "+err.Error()+".")
		}
	}
	return notes
}

func sameRepo(remote, repo string) bool {
	name := gitHubRepo(repo)
	return remote != "" && (gitremote.Same(remote, repo) || name != "" && gitHubRepo(remote) == name)
}

// checkProviders waits until the node's daemon has looked at the providers the node is meant for. A node with none of them would only turn work away.
func (m *Manager) checkProviders(ctx context.Context, n *node, want []string) (missing []string, err error) {
	if len(want) == 0 {
		return nil, nil
	}
	m.detail(n, "Checking the agent providers")
	ctx, cancel := context.WithTimeout(ctx, providersTimeout)
	defer cancel()
	id := m.record(n).Node.HostID
	for {
		var list []protocol.ProviderSnapshotEntry
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		err := m.o.Hosts.Call(callCtx, id, protocol.MsgProvidersListReq, nil, &list)
		cancel()
		missing = nil
		loading := err != nil
		for _, provider := range want {
			i := slices.IndexFunc(list, func(p protocol.ProviderSnapshotEntry) bool { return p.Provider == provider })
			switch {
			case i < 0:
				missing = append(missing, provider+" (unknown to its daemon)")
			case !list[i].Enabled:
				missing = append(missing, provider+" (turned off)")
			case list[i].Status != protocol.ProviderStatusReady:
				loading = loading || list[i].Status == protocol.ProviderStatusLoading
				why := list[i].Error
				if why == "" {
					why = string(list[i].Status)
				}
				missing = append(missing, provider+" ("+why+")")
			}
		}
		if !loading || sleep(ctx, pollInterval) != nil {
			if len(missing) == len(want) {
				if err != nil {
					return nil, fmt.Errorf("the node's providers could not be checked: %w", err)
				}
				return nil, fmt.Errorf("no agent provider works on the node: %s", strings.Join(missing, "; "))
			}
			return missing, nil
		}
	}
}

// wantedProviders are those of pool that a node was given what they need for. Plain Ubuntu was chosen without any agent, and without a token nothing works through EveryAPI.
func wantedProviders(rec store.CloudNodeRecord, pool protocol.CloudPool) []string {
	if rec.Node.Spec.Image == protocol.CloudStockImage {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(pool.Providers), func(id string) bool {
		return rec.TokenQuotaUSD <= 0 && strings.HasPrefix(id, "everyapi-")
	})
}

// removeDeployKeys takes back the access to repositories that a node was given.
func (m *Manager) removeDeployKeys(n *node) error {
	rec := m.record(n)
	if rec.DeployRepos == "" || m.o.DeployKeys == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.ctx, keysTimeout)
	defer cancel()
	var failed []string
	var err error
	for _, repo := range strings.Fields(rec.DeployRepos) {
		if e := m.o.DeployKeys.RemoveKey(ctx, repo, tokenName(rec.Node.ID)); e != nil {
			failed = append(failed, repo)
			err = errors.Join(err, fmt.Errorf("the deploy key %s of %s could not be removed: %w", tokenName(rec.Node.ID), repo, e))
		}
	}
	return errors.Join(err, m.save(n, func(rec *store.CloudNodeRecord) error {
		rec.DeployRepos = strings.Join(failed, " ")
		return nil
	}))
}

// nodeRepos lists what a node clones: the repository it is for and those of the pool.
func nodeRepos(spec protocol.CloudNodeSpec, pool protocol.CloudPool) []string {
	var out []string
	for _, repo := range append([]string{spec.Repo}, pool.Projects...) {
		if repo != "" && !slices.Contains(out, repo) {
			out = append(out, repo)
		}
	}
	return out
}

// Prepare gives a ready node what work for another repository needs: the tools of its language and access to it. Hosts that are no cloud nodes, and nodes that have everything, need nothing.
func (m *Manager) Prepare(ctx context.Context, host, repo string, say func(string)) error {
	n := m.byHost(host)
	if n == nil {
		return nil
	}
	n.prepare.Lock()
	defer n.prepare.Unlock()
	rec := m.record(n)
	if rec.Node.Phase != protocol.CloudNodeReady {
		return errors.New("the node is not ready")
	}
	layer, err := m.missingLayer(rec, repo)
	if err != nil {
		return err
	}
	name := gitHubRepo(repo)
	open := m.o.Pool().GitHub == protocol.CloudGitHubDeployKey && m.o.DeployKeys != nil && name != "" && !hasRepo(rec.DeployRepos, name)
	if layer == "" && !open {
		return nil
	}
	target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
	if err != nil {
		return err
	}
	if layer != "" {
		say("Installing the tools of the image " + layer)
		if err := m.install(ctx, target, layer); err != nil {
			return fmt.Errorf("the tools of the image %s could not be installed: %w", layer, err)
		}
		if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.AddedLayers = strings.TrimSpace(rec.AddedLayers + " " + layer) }); err != nil {
			return err
		}
	}
	if open {
		say("Getting access to " + name)
		// The repository may be public, so a clone can still work.
		if err := m.openRepo(ctx, n, target, name); err != nil {
			m.o.Logger.Warn("cloud node without access to a repository", "node", rec.Node.ID, "repo", name, "error", err)
			return m.change(n, func(rec *store.CloudNodeRecord) {
				rec.Node.Missing = strings.TrimSpace(rec.Node.Missing + " " + noAccess(name, err))
			})
		}
	}
	return nil
}

// missingLayer returns the image layer that the project of repo names or shows by its files, when the node started from one of Kaji's layers and has not got that one.
func (m *Manager) missingLayer(rec store.CloudNodeRecord, repo string) (string, error) {
	if !slices.Contains(protocol.CloudImageLayers, rec.Node.Spec.Image) {
		return "", nil
	}
	dir, err := m.o.Project("", repo)
	if err != nil || dir == "" {
		return "", err
	}
	project, err := worktree.LoadCloud(dir)
	if err != nil {
		return "", err
	}
	layer := project.Image
	if layer == "" {
		layer, _ = detectLayer(dir)
	}
	if !slices.Contains(protocol.CloudImageLayers, layer) || slices.Contains(provisionLayers(rec.Node.Spec.Image), layer) || slices.Contains(strings.Fields(rec.AddedLayers), layer) {
		return "", nil
	}
	return layer, nil
}

// Placeable reports whether placement may choose a host. A node that is not ready would turn work away, and an exclusive one takes only work that names it.
func (m *Manager) Placeable(host string) bool {
	n := m.byHost(host)
	if n == nil {
		return true
	}
	rec := m.record(n)
	return rec.Node.Phase == protocol.CloudNodeReady && !rec.Node.Spec.Exclusive
}

func (m *Manager) byHost(host string) *node {
	id, ok := strings.CutPrefix(host, "cloud-")
	if !ok {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nodes[id]
}
