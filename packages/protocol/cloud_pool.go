package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

// CloudPoolConfig is what every cloud node gets besides the tools of its image. A setting that is left out takes its default, so config.yaml holds only what differs.
type CloudPoolConfig struct {
	// Providers are the agent providers a node is meant for. It takes work once at least one is ready, and only for those that are.
	Providers *[]string `yaml:"providers,omitempty"`
	// Projects are repositories every node clones, besides the one of the work it is created for.
	Projects *[]string `yaml:"projects,omitempty"`
	// GitHub is deploy_key, which gives each node a key of its own for each of its repositories, or off.
	GitHub string `yaml:"github,omitempty"`
	// SetupFile is a shell script on the daemon's computer that runs on every new node before it takes work.
	SetupFile string `yaml:"setup_file,omitempty"`
}

// Values of cloud_pool.github.
const (
	CloudGitHubDeployKey = "deploy_key"
	CloudGitHubOff       = "off"
)

// CloudPool holds the settings in force.
type CloudPool struct {
	Providers []string
	Projects  []string
	GitHub    string
	SetupFile string
}

// Resolve fills in the defaults.
func (c CloudPoolConfig) Resolve() (CloudPool, error) {
	p := CloudPool{
		Providers: []string{EveryAPIClaudeProviderID, EveryAPICodexProviderID, EveryAPIAntigravityProviderID},
		GitHub:    cmp.Or(c.GitHub, CloudGitHubDeployKey), SetupFile: c.SetupFile,
	}
	var err error
	list := func(key string, set *[]string, into *[]string) {
		if set != nil {
			*into = *set
		}
		if slices.Contains(*into, "") {
			err = errors.Join(err, fmt.Errorf("cloud_pool.%s has an empty entry", key))
		}
	}
	list("providers", c.Providers, &p.Providers)
	list("projects", c.Projects, &p.Projects)
	if p.GitHub != CloudGitHubDeployKey && p.GitHub != CloudGitHubOff {
		err = errors.Join(err, fmt.Errorf("cloud_pool.github must be %s or %s", CloudGitHubDeployKey, CloudGitHubOff))
	}
	return p, err
}

// Validate rejects settings that nodes cannot be prepared with.
func (c CloudPoolConfig) Validate() error {
	_, err := c.Resolve()
	return err
}
