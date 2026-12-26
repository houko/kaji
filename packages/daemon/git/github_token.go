//go:build !js

package git

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
)

// gitHubTokenVar hands the token to gitHubTokenHelper. A command line would show it to every user of the computer.
const gitHubTokenVar = "KAJI_GITHUB_TOKEN"

// gitHubTokenHelper is a credential helper in git's own shell that answers a question for a login and ignores what git asks it to store or erase.
const gitHubTokenHelper = `!f() { test "$1" = get && printf 'username=x-access-token\npassword=%s\n' "$` + gitHubTokenVar + `"; }; f`

func (s *Service) gitHubURL() string {
	return strings.TrimSuffix(cmp.Or(s.GitHubURL, "https://github.com"), "/")
}

// onGitHub reports whether remote is on the host of base, over any transport.
func onGitHub(base string, remote gitremote.Remote) bool {
	b, ok := gitremote.Parse(base + "/owner/repo")
	return ok && !remote.Local() && remote.Host == b.Host && (remote.SSH() || remote.Port == b.Port)
}

// withGitHubToken runs a command against the remote whose address is given, with the host's own access. When that is refused and the remote is on GitHub, the command runs once more with the daemon's GitHub sign-in. The host's access goes first, since it is what the user set up and what the same command in a terminal uses.
func (s *Service) withGitHubToken(ctx context.Context, cwd string, address func() string, run func(tokenEnv []string) error) error {
	err := run(nil)
	if err == nil || ctx.Err() != nil || !cloneRefused(err.Error()) {
		return err
	}
	env := s.gitHubTokenEnv(ctx, cwd, address())
	if env == nil {
		return err
	}
	return run(env)
}

// gitHubTokenEnv is the environment in which git signs in to GitHub with the daemon's token, or nil when there is none or git would not send address to GitHub over https. The token stays out of the checkout, of the command line and of the user's credential store: the empty helper drops all configured ones, which would keep it. No hook runs, and no transport but the web one, so nothing a repository names gets the environment.
func (s *Service) gitHubTokenEnv(ctx context.Context, cwd, address string) []string {
	if s.GitHubToken == nil || address == "" {
		return nil
	}
	base := s.gitHubURL()
	b, err := url.Parse(base)
	if err != nil {
		return nil
	}
	// git may rewrite the address (url.<base>.insteadOf).
	u, err := url.Parse(resolvedRemote(ctx, cwd, address))
	if err != nil || u.Scheme != b.Scheme || !strings.EqualFold(u.Host, b.Host) {
		return nil
	}
	token := s.GitHubToken(ctx)
	if token == "" {
		return nil
	}
	env := []string{gitHubTokenVar + "=" + token, "GIT_ALLOW_PROTOCOL=" + b.Scheme, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS="}
	return append(env, gitConfigEnv([][2]string{
		{"credential." + base + ".helper", ""},
		{"credential." + base + ".helper", gitHubTokenHelper},
		{"core.hooksPath", "/dev/null"},
	})...)
}

// gitConfigEnv is the environment that adds settings to the ones git reads, after those the daemon's own environment adds.
func gitConfigEnv(settings [][2]string) (env []string) {
	n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
	for _, kv := range settings {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, kv[1]))
		n++
	}
	return append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(n))
}

// resolvedRemote is the address git fetches remote, a name or an address, from.
func resolvedRemote(ctx context.Context, cwd, remote string) string {
	return strings.TrimSpace(runGitOut(ctx, cwd, "ls-remote", "--get-url", "--", remote))
}

func errOf(_ string, err error) error { return err }

// runFetch fetches the branches of remote, without tags.
func (s *Service) runFetch(ctx context.Context, cwd, remote string) error {
	return s.withGitHubToken(ctx, cwd, func() string { return resolvedRemote(ctx, cwd, remote) }, func(tokenEnv []string) error {
		return errOf(runGitWith(ctx, cwd, tokenEnv, "fetch", "--quiet", "--no-tags", remote))
	})
}

// pull runs git pull. With the daemon's GitHub sign-in it is a fetch and then integrate without the token, because integrating runs the repository's hooks and filters.
func (s *Service) pull(ctx context.Context, cwd string, pull, integrate []string) error {
	remote := s.BranchRemote(ctx, cwd, currentBranch(ctx, cwd))
	withToken := false
	err := s.withGitHubToken(ctx, cwd, func() string { return resolvedRemote(ctx, cwd, remote) }, func(tokenEnv []string) error {
		if tokenEnv == nil {
			return errOf(runGit(ctx, cwd, pull...))
		}
		withToken = true
		return errOf(runGitWith(ctx, cwd, tokenEnv, "fetch", "--quiet", remote))
	})
	if err != nil || !withToken {
		return err
	}
	return errOf(runGit(ctx, cwd, integrate...))
}

// runPush runs a git push. A repository with a pre-push hook is not pushed with the daemon's GitHub sign-in: the hook would get the token, and leaving it out would skip the user's check.
func (s *Service) runPush(ctx context.Context, cwd string, args ...string) (string, error) {
	var out string
	hooked := false
	err := s.withGitHubToken(ctx, cwd, func() string {
		address := s.pushAddress(ctx, cwd)
		hooked = hasPrePushHook(ctx, cwd)
		if hooked {
			return ""
		}
		return address
	}, func(tokenEnv []string) error {
		var err error
		out, err = runGitWith(ctx, cwd, tokenEnv, args...)
		return err
	})
	if err != nil && hooked && s.GitHubToken != nil && s.GitHubToken(ctx) != "" {
		err = fmt.Errorf("%w\nKaji's GitHub sign-in is not used for a repository with a pre-push hook. Sign git in on this host, for example with gh auth login.", err)
	}
	return out, err
}

// pushAddress is the address the current branch is pushed to.
func (s *Service) pushAddress(ctx context.Context, cwd string) string {
	config := func(key string) string { return strings.TrimSpace(runGitOut(ctx, cwd, "config", "--get", key)) }
	branch := currentBranch(ctx, cwd)
	remote := cmp.Or(config("branch."+branch+".pushRemote"), config("remote.pushDefault"), s.BranchRemote(ctx, cwd, branch))
	if out := strings.TrimSpace(firstLine(runGitOut(ctx, cwd, "remote", "get-url", "--push", remote))); out != "" {
		return out
	}
	return remote
}

func hasPrePushHook(ctx context.Context, cwd string) bool {
	for _, p := range gitPaths(ctx, cwd, []string{"rev-parse", "--git-path", "hooks/pre-push"}) {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return true
		}
	}
	return false
}
