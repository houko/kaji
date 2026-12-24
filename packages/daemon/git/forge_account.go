//go:build !js

package git

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	ghconfig "github.com/cli/go-gh/v2/pkg/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

const (
	// A sign-in is kept in mind for longer than its absence, which the user is likely to be fixing.
	signedInTTL    = 5 * time.Minute
	notSignedInTTL = 5 * time.Second
)

// signInCache remembers whether gh has an account for a host, since every checkout status asks.
type signInCache struct {
	mu     sync.Mutex
	byHost map[string]signInState
}

type signInState struct {
	signedIn *bool
	expires  time.Time
}

func (c *signInCache) get(ctx context.Context, host string) *bool {
	c.mu.Lock()
	if st, ok := c.byHost[host]; ok && time.Now().Before(st.expires) {
		c.mu.Unlock()
		return st.signedIn
	}
	c.mu.Unlock()
	st := signInState{signedIn: githubSignedIn(ctx, host), expires: time.Now().Add(notSignedInTTL)}
	if st.signedIn == nil || *st.signedIn {
		st.expires = time.Now().Add(signedInTTL)
	}
	if ctx.Err() != nil {
		return st.signedIn
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byHost == nil {
		c.byHost = make(map[string]signInState)
	}
	c.byHost[host] = st
	return st.signedIn
}

// githubSignedIn reports whether gh has a token for host, nil when it cannot tell. It asks for the token rather than for `gh auth status`, which calls the host and fails offline too.
func githubSignedIn(ctx context.Context, host string) *bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	token, err := forgeCLI(ctx, "", "gh", "auth", "token", "--hostname", host)
	switch {
	case err == nil:
		return new(strings.TrimSpace(token) != "")
	case strings.Contains(err.Error(), "no oauth token"):
		return new(false)
	}
	return nil
}

// GitHubAccounts reports whether gh is installed and which GitHub hosts it is signed in to. github.com is always listed.
func (s *Service) GitHubAccounts(ctx context.Context) (protocol.ForgeAccounts, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return protocol.ForgeAccounts{}, nil
	}
	hosts, err := githubHosts()
	if err != nil {
		return protocol.ForgeAccounts{}, err
	}
	out := protocol.ForgeAccounts{CLIInstalled: true}
	for _, host := range hosts {
		out.Accounts = append(out.Accounts, protocol.ForgeAccount{Host: host, SignedIn: githubSignedIn(ctx, host)})
	}
	return out, nil
}

// githubHosts reads the hosts gh knows an account for from its configuration, and adds github.com.
func githubHosts() ([]string, error) {
	hosts := map[string]any{}
	data, err := os.ReadFile(filepath.Join(ghconfig.ConfigDir(), "hosts.yml"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := yaml.Unmarshal(data, &hosts); err != nil {
		// The file holds tokens, which a parser's error may quote.
		return nil, errors.New("gh's hosts.yml could not be read")
	}
	hosts["github.com"] = nil
	return slices.Sorted(maps.Keys(hosts)), nil
}
