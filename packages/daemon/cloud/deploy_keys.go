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

// DeployKeys gives a node access to single GitHub repositories, with keys that end with the node. The account behind them never leaves this computer.
type DeployKeys interface {
	// AddKey lets a public key read and write one repository, named owner/repo.
	AddKey(ctx context.Context, repo, title, publicKey string) error
	// RemoveKey removes the keys called title from a repository; it succeeds when there is none.
	RemoveKey(ctx context.Context, repo, title string) error
}

// GitHub manages deploy keys with the gh CLI of this computer, under the account that is signed in there.
type GitHub struct {
	// Run replaces the CLI (tests).
	Run func(ctx context.Context, args ...string) (string, error)
}

// NewGitHub uses the installed CLI.
func NewGitHub() GitHub { return GitHub{Run: runGH} }

func runGH(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if text := strings.TrimSpace(string(exit.Stderr)); text != "" {
			err = errors.New(text)
		}
	}
	return string(out), err
}

func (g GitHub) gh(ctx context.Context, args ...string) (string, error) {
	out, err := g.Run(ctx, append([]string{"api"}, args...)...)
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("the gh CLI is not installed on this computer")
	}
	return out, err
}

func (g GitHub) AddKey(ctx context.Context, repo, title, publicKey string) error {
	_, err := g.gh(ctx, "repos/"+repo+"/keys", "-f", "title="+title, "-f", "key="+publicKey, "-F", "read_only=false")
	return err
}

func (g GitHub) RemoveKey(ctx context.Context, repo, title string) error {
	out, err := g.gh(ctx, "--paginate", "repos/"+repo+"/keys", "--jq", ".[] | [.id, .title] | @tsv")
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return nil // the repository is gone, and its keys with it
		}
		return err
	}
	for line := range strings.Lines(out) {
		if id, name, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t"); name == title {
			if _, e := g.gh(ctx, "-X", "DELETE", "repos/"+repo+"/keys/"+id); e != nil && !strings.Contains(e.Error(), "HTTP 404") {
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
