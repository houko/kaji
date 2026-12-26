//go:build !js

package cloud

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
)

// Access gives a node deploy keys of its own and takes them back. The account behind them stays on this computer: a node never sees more than its own keys, which end with it.
type Access interface {
	// AddDeployKey lets a public key read and write one GitHub repository, named owner/repo.
	AddDeployKey(ctx context.Context, repo, title, publicKey string) error
	// RemoveDeployKeys removes the keys called title from a repository.
	RemoveDeployKeys(ctx context.Context, repo, title string) error
}

// cliAccess uses the gh CLI of this computer, with the account it is signed in to.
type cliAccess struct {
	// run replaces the commands in tests.
	run func(ctx context.Context, name string, args ...string) (string, error)
}

// NewAccess returns the Access of the gh CLI on this computer.
func NewAccess() Access { return cliAccess{run: runCLI} }

func runCLI(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if text := strings.TrimSpace(string(exit.Stderr)); text != "" {
			err = errors.New(text)
		}
	}
	return string(out), err
}

func (a cliAccess) gh(ctx context.Context, args ...string) (string, error) {
	out, err := a.run(ctx, "gh", append([]string{"api"}, args...)...)
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("the gh CLI is not installed on this computer")
	}
	return out, err
}

func (a cliAccess) AddDeployKey(ctx context.Context, repo, title, publicKey string) error {
	_, err := a.gh(ctx, "repos/"+repo+"/keys", "-f", "title="+title, "-f", "key="+publicKey, "-F", "read_only=false")
	return err
}

func (a cliAccess) RemoveDeployKeys(ctx context.Context, repo, title string) error {
	out, err := a.gh(ctx, "--paginate", "repos/"+repo+"/keys", "--jq", ".[] | [.id, .title] | @tsv")
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return nil // the repository is gone, and its keys with it
		}
		return err
	}
	for line := range strings.Lines(out) {
		if id, name, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t"); name == title {
			if _, e := a.gh(ctx, "-X", "DELETE", "repos/"+repo+"/keys/"+id); e != nil && !strings.Contains(e.Error(), "HTTP 404") {
				err = errors.Join(err, e)
			}
		}
	}
	return err
}

var gitHubName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// gitHubRepo returns the owner/repo of a GitHub address, which may also be written that short, or "" for any other.
func gitHubRepo(address string) string {
	owner, repo := "", ""
	if r, ok := gitremote.Parse(address); ok && !r.Local() {
		if !gitremote.Same(address, "https://github.com/"+r.Owner()+"/"+r.Repo()) {
			return ""
		}
		owner, repo = r.Owner(), r.Repo()
	} else {
		owner, repo, _ = strings.Cut(strings.TrimSuffix(strings.Trim(address, "/"), ".git"), "/")
	}
	if !gitHubName.MatchString(owner) || !gitHubName.MatchString(repo) {
		return ""
	}
	return strings.ToLower(owner + "/" + repo)
}
