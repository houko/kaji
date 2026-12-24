package gitview

import (
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/nsgo-dev/nsgo-onegit/gitview/hosting"
)

// opRepoConfig is the Git write updating repository-local config.
const opRepoConfig = "repo-config"

// UserConfig holds repository-local and effective Git user identity values.
type UserConfig struct {
	LocalName      string
	LocalEmail     string
	EffectiveName  string
	EffectiveEmail string
}

// LocalUserConfig reads local and effective user.name and user.email for path.
func (g Git) LocalUserConfig(path string) (UserConfig, error) {
	var cfg UserConfig
	cfg.LocalName, _ = g.Run(path, "config", "--local", "--get", "user.name")
	cfg.LocalEmail, _ = g.Run(path, "config", "--local", "--get", "user.email")
	cfg.EffectiveName, _ = g.Run(path, "config", "--get", "user.name")
	cfg.EffectiveEmail, _ = g.Run(path, "config", "--get", "user.email")
	return cfg, nil
}

// SetLocalUserConfig sets or unsets repository-local user.name and user.email.
func (g Git) SetLocalUserConfig(path, name, email string) error {
	setOrUnset := func(key, value string) error {
		value = strings.TrimSpace(value)
		if value != "" {
			_, err := g.Run(path, "config", "--local", key, value)
			return err
		}
		// Only unset when currently configured locally, avoiding exit code 5.
		if cur, err := g.Run(path, "config", "--local", "--get", key); err == nil && cur != "" {
			_, err = g.Run(path, "config", "--local", "--unset", key)
			return err
		}
		return nil
	}
	if err := setOrUnset("user.name", name); err != nil {
		return err
	}
	return setOrUnset("user.email", email)
}

// defaultHostingRepo parses the tracked or default remote URL into a hosting.RepoRef.
func (v *View) defaultHostingRepo() (hosting.RepoRef, bool) {
	remote := refRemote(v.repo.github, v.tracking.Upstream)
	if remote == "" {
		remote = (Remotes{Names: slices.Sorted(maps.Keys(v.repo.remoteURLs))}).DefaultRemote()
	}
	url := v.repo.remoteURLs[remote]
	if url == "" {
		return hosting.RepoRef{}, false
	}
	return hosting.ParseRemoteURL(url)
}

// effectiveIssueRules returns the repository's configured issue tracker rules,
// falling back to hosting.DefaultIssueRules when no custom rules are stored.
func (v *View) effectiveIssueRules() []hosting.IssueRule {
	root := v.pinnedRoot()
	if root != "" && v.state.IssueRules != nil {
		if rules, ok := v.state.IssueRules[root]; ok {
			return rules
		}
	}
	if repo, ok := v.defaultHostingRepo(); ok {
		return hosting.DefaultIssueRules(repo)
	}
	return nil
}

// openURL opens rawURL through Options.OpenURL when provided, else Scope.OpenURL.
func (v *View) openURL(cx *core.Scope, rawURL string) {
	if rawURL == "" {
		return
	}
	if v.opts.OpenURL != nil {
		v.opts.OpenURL(rawURL)
		return
	}
	if cx != nil {
		cx.OpenURL(rawURL, nil)
		return
	}
	if v.opts.OpenFile != nil {
		go func() { _ = v.opts.OpenFile(rawURL) }()
	}
}
