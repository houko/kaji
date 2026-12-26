//go:build !js

package cloud

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// toolchain installs the layers of a node. deploy/node-image builds images with the same script, and what an image has is not installed again.
//
//go:embed toolchain.sh
var toolchain string

const (
	toolsTimeout = 20 * time.Minute
	// providersTimeout is how long the providers of a new daemon may take to be checked.
	providersTimeout = 2 * time.Minute
	keysTimeout      = 3 * time.Minute
)

// keyName is what the keys of a node are called at EveryAPI and GitHub.
func keyName(id string) string { return "kaji-node-" + id }

// onNode is a shell script that puts content in a file, whose path is "$f" in command. Content goes over standard input like the script itself, so it shows in no argument list, and a command that reads its input does not swallow the rest.
func onNode(content, command string) string {
	return "umask 077\nf=$(mktemp) || exit 1\ntrap 'rm -f \"$f\"' EXIT\nbase64 -d >\"$f\" <<'KAJI_FILE'\n" + wrap(base64.StdEncoding.EncodeToString([]byte(content))) + "KAJI_FILE\n" + command + "\n"
}

// installLayers installs the base tools and layers on a node, and returns the tools that could not be installed.
func (m *Manager) installLayers(ctx context.Context, target sshtunnel.Target, layers string, say func(string)) (missing []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, toolsTimeout)
	defer cancel()
	all := append([]string{"base"}, protocol.SplitCloudLayers(layers)...)
	for i, layer := range all {
		if layer == "base" {
			say(fmt.Sprintf("Installing the base tools and agent CLIs (%d of %d)", i+1, len(all)))
		} else {
			say(fmt.Sprintf("Installing the %s toolchain (%d of %d)", layer, i+1, len(all)))
		}
		// Status 1 is a tool that is missing, which the output names.
		out, err := m.o.Run(ctx, target, onNode(toolchain, `sudo bash "$f" install `+layer+` </dev/null || [ $? -eq 1 ]`))
		if err != nil {
			return missing, fmt.Errorf("the %s tools could not be installed: %w", layer, err)
		}
		for line := range strings.Lines(out) {
			if tool, ok := strings.CutPrefix(strings.TrimSpace(line), "missing: "); ok {
				missing = append(missing, tool)
			}
		}
	}
	return missing, nil
}

// signIn gives a node an EveryAPI key of its own.
func (m *Manager) signIn(ctx context.Context, n *node, target sshtunnel.Target, pool protocol.CloudPool) error {
	if !needsEveryAPI(pool) {
		return nil
	}
	m.detail(n, "Signing in to EveryAPI with a key of its own")
	ctx, cancel := context.WithTimeout(ctx, keysTimeout)
	defer cancel()
	// Saved first, so that a key is revoked whatever happens next.
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.Keyed = true }); err != nil {
		return err
	}
	credentials, err := m.o.Access.EveryAPIKey(ctx, keyName(m.record(n).Node.ID), time.Now().Add(time.Duration(pool.EveryAPIKeyDays)*24*time.Hour))
	if err != nil {
		return err
	}
	_, err = m.o.Run(ctx, target, onNode(credentials, `mkdir -p ~/.config/everyapi && mv "$f" ~/.config/everyapi/credentials.json`))
	return err
}

func needsEveryAPI(pool protocol.CloudPool) bool {
	return pool.EveryAPIKeyDays > 0 && slices.ContainsFunc(pool.Providers, func(id string) bool { return strings.HasPrefix(id, "everyapi-") })
}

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
	out, err := m.o.Run(ctx, target, onNode(gitSSH, `set -e
dir=~/.config/kaji-node
mkdir -p "$dir/keys" ~/.ssh
mv "$f" "$dir/git-ssh"
chmod 700 "$dir/git-ssh"
grep -qsF '`+gitHubHostKey+`' ~/.ssh/known_hosts || echo '`+gitHubHostKey+`' >>~/.ssh/known_hosts
[ -f "$dir/keys/`+file+`" ] || ssh-keygen -q -t ed25519 -N '' -C `+keyName(id)+` -f "$dir/keys/`+file+`"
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
	if err := m.o.Access.RemoveDeployKeys(ctx, repo, keyName(id)); err != nil {
		return err
	}
	if err := m.o.Access.AddDeployKey(ctx, repo, keyName(id), public); err != nil {
		return err
	}
	_, err = m.o.Run(ctx, target, `git config --global core.sshCommand "$HOME/.config/kaji-node/git-ssh" && git config --global --replace-all url."git@github.com:`+repo+`".insteadOf "https://github.com/`+repo+`"`+"\n")
	return err
}

func hasRepo(repos, repo string) bool {
	return slices.ContainsFunc(strings.Fields(repos), func(r string) bool { return strings.EqualFold(r, repo) })
}

// openRepos gives a node access to those of repos that are on GitHub, and returns the ones without. They may still be public.
func (m *Manager) openRepos(ctx context.Context, n *node, target sshtunnel.Target, pool protocol.CloudPool, repos []string) (missing []string) {
	if pool.GitHub != protocol.CloudGitHubDeployKey {
		return nil
	}
	for _, address := range repos {
		repo := gitHubRepo(address)
		if repo == "" {
			continue
		}
		m.detail(n, "Getting access to "+repo)
		if err := m.openRepo(ctx, n, target, repo); err != nil {
			missing = append(missing, "write access to "+repo+" ("+err.Error()+")")
		}
	}
	return missing
}

// cloneRepos clones repos on a linked node.
func (m *Manager) cloneRepos(ctx context.Context, n *node, repos []string) (missing []string) {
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
			missing = append(missing, "a clone of "+repo+" ("+err.Error()+")")
		}
	}
	return missing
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

// revoke takes back what a node was given.
func (m *Manager) revoke(rec store.CloudNodeRecord) error {
	ctx, cancel := context.WithTimeout(m.ctx, keysTimeout)
	defer cancel()
	name := keyName(rec.Node.ID)
	if rec.Keyed {
		if err := m.o.Access.RevokeEveryAPIKey(ctx, name); err != nil {
			return fmt.Errorf("the node's EveryAPI key %s could not be revoked: %w", name, err)
		}
	}
	for _, repo := range strings.Fields(rec.DeployRepos) {
		if err := m.o.Access.RemoveDeployKeys(ctx, repo, name); err != nil {
			return fmt.Errorf("the node's deploy key %s for %s could not be removed: %w", name, repo, err)
		}
	}
	return nil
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

// Prepare gives a ready node what work for another repository needs: its toolchains and access to it. Hosts that are no cloud nodes, and nodes that have everything, need nothing.
func (m *Manager) Prepare(ctx context.Context, host, repo string, say func(string)) error {
	n := m.byHost(host)
	if n == nil {
		return nil
	}
	n.prepare.Lock()
	defer n.prepare.Unlock()
	rec, pool := m.record(n), m.o.Pool()
	if rec.Node.Phase != protocol.CloudNodeReady {
		return errors.New("the node is not ready")
	}
	have := protocol.SplitCloudLayers(rec.Node.Spec.Layers)
	want, _ := m.o.Layers(ctx, repo)
	layers := protocol.JoinCloudLayers(have, want)
	name := gitHubRepo(repo)
	open := pool.GitHub == protocol.CloudGitHubDeployKey && name != "" && !hasRepo(rec.DeployRepos, name)
	if layers == rec.Node.Spec.Layers && !open {
		return nil
	}
	target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
	if err != nil {
		return err
	}
	var missing []string
	if layers != rec.Node.Spec.Layers {
		if missing, err = m.installLayers(ctx, target, layers, say); err != nil {
			return err
		}
	}
	if open {
		say("Getting access to " + name)
		if err := m.openRepo(ctx, n, target, name); err != nil {
			missing = append(missing, "write access to "+name+" ("+err.Error()+")")
		}
	}
	return m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Spec.Layers = layers
		if len(missing) > 0 {
			rec.Node.Missing = strings.TrimPrefix(rec.Node.Missing+"; "+strings.Join(missing, "; "), "; ")
		}
	})
}
