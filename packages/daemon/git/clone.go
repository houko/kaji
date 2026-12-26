//go:build !js

package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	cloneTimeout = protocol.GitCloneTimeout
	// cloneGrace is how long a clone has to stop after it was asked to.
	cloneGrace = 5 * time.Second
)

// addressLoginRe matches the user and password in an address.
var addressLoginRe = regexp.MustCompile(`://[^/\s]*@`)

// CloneRepo clones a GitHub repository (owner/repo) or any address git understands into targetDir, by default a folder in the user's home named after the repository, and returns the folder. The clone ends with ctx or after protocol.GitCloneTimeout, and one that does not finish leaves nothing behind.
func (s *Service) CloneRepo(ctx context.Context, repo, targetDir, proto string) (string, error) {
	address, remote, err := RemoteAddress(repo, proto)
	if err != nil {
		return "", err
	}
	dir, err := cloneTarget(targetDir, remote.Repo())
	if err != nil {
		return "", err
	}
	// The clone gets its name only once it is complete, so what is found under that name is never half a repository.
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, ".kaji-clone-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err := os.RemoveAll(tmp); err != nil {
			s.Log.Warn("an unfinished clone was not removed", "dir", tmp, "err", err)
		}
	}()
	part := filepath.Join(tmp, filepath.Base(dir))
	if err := s.runClone(ctx, address, remote, tmp, part); err != nil {
		return "", err
	}
	// Windows does not rename onto the empty folder that cloneTarget let pass.
	if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", folderTaken(dir)
	}
	if err := os.Rename(part, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// RemoteAddress is the address CloneRepo clones repo from.
func RemoteAddress(repo, proto string) (string, gitremote.Remote, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", gitremote.Remote{}, errors.New("repository cannot be empty")
	}
	address := cloneAddress(repo, proto)
	remote, ok := gitremote.Parse(address)
	if !ok {
		return "", remote, fmt.Errorf("%s is not the address of a repository", addressLoginRe.ReplaceAllString(repo, "://"))
	}
	return address, remote, nil
}

// cloneAddress is the address to clone repo from: repo itself unless it is GitHub's owner/repo.
func cloneAddress(repo, proto string) string {
	if r, ok := gitremote.Parse(repo); ok && !r.Local() || strings.Contains(repo, "://") || filepath.IsAbs(repo) {
		return repo
	}
	name := strings.TrimSuffix(strings.Trim(repo, "/"), ".git") + ".git"
	if strings.EqualFold(proto, "ssh") {
		return "git@github.com:" + name
	}
	return "https://github.com/" + name
}

// cloneTarget is the folder to clone into, which must be empty or not there yet.
func cloneTarget(dir, name string) (string, error) {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, name)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return dir, nil
	case err != nil || len(entries) > 0:
		return "", folderTaken(dir)
	}
	return filepath.EvalSymlinks(dir)
}

func folderTaken(dir string) error {
	return fmt.Errorf("%s already exists and is not an empty folder", dir)
}

// runClone clones address into dir with gh when that has an account for its host, and with git otherwise. Neither asks for a password. gh asks GitHub's API about the repository first, whose hourly quota agents and pollers can use up; git needs no API, so it then clones with gh's account. No other failure of one is tried again with the other. Where the host's own access was refused, the daemon's GitHub sign-in is tried.
func (s *Service) runClone(ctx context.Context, address string, remote gitremote.Remote, cwd, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	bin, args := "git", []string{"clone", "--quiet", "--", address, dir}
	env := unattendedGitEnv(ctx, cwd)
	if ghClones(ctx, address, remote) {
		bin, args = "gh", []string{"repo", "clone", address, dir, "--", "--quiet"}
		env = append(env, forgeCLIEnv...)
	}
	why, err := cloneOnce(ctx, bin, env, cwd, args...)
	if err != nil && ctx.Err() == nil && bin == "gh" && strings.Contains(strings.ToLower(why), "rate limit") {
		s.Log.Info("gh has no API quota left, so git clones with its account", "repo", remote.Path)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		// The empty helper drops the configured ones, which could sign in as someone else or keep gh's token.
		helper := "credential.https://" + remote.Host + ".helper"
		env = append(append(unattendedGitEnv(ctx, cwd), forgeCLIEnv...), gitConfigEnv([][2]string{{helper, ""}, {helper, "!gh auth git-credential"}})...)
		why, err = cloneOnce(ctx, "git", env, cwd, "clone", "--quiet", "--", address, dir)
	}
	hint := ""
	if err != nil && ctx.Err() == nil && (cloneRefused(why) || remote.SSH() && strings.Contains(why, "Host key verification failed")) {
		base := s.gitHubURL()
		if onGitHub(base, remote) {
			hint = " To clone a private GitHub repository, run gh auth login or kaji project github login on the host."
			// A host that signed in to GitHub through Kaji only has no ssh key there, so an ssh address is cloned over https.
			web := address
			if remote.SSH() {
				web = base + "/" + remote.Path + ".git"
			}
			if tokenEnv := s.gitHubTokenEnv(ctx, cwd, web); tokenEnv != nil {
				if err := os.RemoveAll(dir); err != nil {
					return err
				}
				hint = " Kaji's GitHub sign-in has no access to it either."
				why, err = cloneOnce(ctx, "git", append(unattendedGitEnv(ctx, cwd), tokenEnv...), cwd, "clone", "--quiet", "--", web, dir)
			}
		}
	}
	if err == nil {
		return nil
	}
	name := strings.TrimPrefix(remote.Host+"/"+remote.Path, "/")
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("cloning %s took longer than %.0f minutes and was stopped", name, cloneTimeout.Minutes())
	case ctx.Err() != nil:
		return fmt.Errorf("cloning %s was stopped before it finished", name)
	}
	if why == "" {
		why = err.Error()
	}
	if cloneRefused(why) {
		return fmt.Errorf("the host has no access to %s, or it does not exist.%s\n%s", name, hint, why)
	}
	return fmt.Errorf("cloning %s failed: %s", name, why)
}

// cloneOnce runs one clone and returns what it printed, without the logins in addresses.
func cloneOnce(ctx context.Context, bin string, env []string, cwd string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = cwd
	cmd.Env = env
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.WaitDelay = cloneGrace
	stopWithChildren(cmd)
	err := cmd.Run()
	// The clone is done when git is, even if something its hooks started still holds the output.
	if err == nil || errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		return "", nil
	}
	if ctx.Err() != nil {
		killChildren(cmd)
	}
	return strings.TrimSpace(addressLoginRe.ReplaceAllString(output.String(), "://")), err
}

// ghClones reports whether gh clones address: one on GitHub that it is signed in to. An address that brings its own login, or that goes over ssh, does not need gh's.
func ghClones(ctx context.Context, address string, remote gitremote.Remote) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || remote.Port != "" || remote.Owner() == "" {
		return false
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return false
	}
	// gh hands a token from its environment out for any host that is not GitHub's own, so only the hosts it has an account for count.
	hosts, err := githubHosts()
	if err != nil || !slices.Contains(hosts, remote.Host) {
		return false
	}
	signedIn := githubSignedIn(ctx, remote.Host)
	return signedIn != nil && *signedIn
}

// cloneRefused reports whether git or gh was turned away. Hosts say of a private repository that it does not exist.
func cloneRefused(output string) bool {
	output = strings.ToLower(output)
	return slices.ContainsFunc([]string{
		"authentication failed", "could not read username", "could not read password", "permission denied (", "access denied",
		"repository not found", "could not resolve to a repository", "returned error: 401", "returned error: 403", "returned error: 404",
	}, func(s string) bool { return strings.Contains(output, s) }) || strings.Contains(output, "repository '") && strings.Contains(output, "' not found")
}
