package protocol

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
)

// Rollout targets: how a build of `kaji rollout` gets to the nodes.
const (
	RolloutSSH     = "ssh"     // each node receives it over its SSH connection
	RolloutR2      = "r2"      // the nodes download it from a Cloudflare R2 bucket
	RolloutGitHub  = "github"  // it becomes the next GitHub release of Kaji, from which the nodes download it; in any other repository it is a prerelease
	RolloutRelease = "release" // like github, but always signed, so that also daemons that are no nodes update themselves to it
)

// RolloutTargets lists every rollout target.
var RolloutTargets = []string{RolloutSSH, RolloutR2, RolloutGitHub, RolloutRelease}

// RolloutPlatforms are the platforms `kaji rollout` can build the CLI for. Windows is none of them: no host with Windows takes a build, and the Windows CLI of a release belongs to the Windows app, which only CI builds.
var RolloutPlatforms = []string{"darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64"}

// RolloutConfig says what `kaji rollout` builds and where it puts it. It holds no credentials.
type RolloutConfig struct {
	// Target is one of RolloutTargets; empty means RolloutSSH.
	Target string `yaml:"target,omitempty"`
	// Platforms are those of RolloutPlatforms that are built for the nodes; empty means those the nodes have.
	Platforms []string            `yaml:"platforms,omitempty"`
	R2        RolloutR2Config     `yaml:"r2,omitempty"`
	GitHub    RolloutGitHubConfig `yaml:"github,omitempty"`
}

// RolloutR2Config names a bucket. It can stay private: the nodes get links that expire.
type RolloutR2Config struct {
	// Endpoint is the S3 API address of the account, https://<account id>.r2.cloudflarestorage.com.
	Endpoint string `yaml:"endpoint,omitempty"`
	Bucket   string `yaml:"bucket,omitempty"`
	// Prefix is the folder of the builds in the bucket; "kaji-rollout" when empty.
	Prefix string `yaml:"prefix,omitempty"`
}

// RolloutGitHubConfig names the repository whose releases hold the builds.
type RolloutGitHubConfig struct {
	// Repo is owner/name; empty means the repository that is followed. Another one gets development builds as prereleases, because its tags cannot number the commits.
	Repo string `yaml:"repo,omitempty"`
}

// Validate rejects values that can never work. What is only missing is reported when the target is used, because `kaji daemon config set` sets one key at a time.
func (c RolloutConfig) Validate() error {
	if c.Target != "" && !slices.Contains(RolloutTargets, c.Target) {
		return fmt.Errorf("unknown rollout.target %q (expected %s)", c.Target, strings.Join(RolloutTargets, ", "))
	}
	for _, p := range c.Platforms {
		if !slices.Contains(RolloutPlatforms, p) {
			return fmt.Errorf("unknown platform %q in rollout.platforms (expected some of %s)", p, strings.Join(RolloutPlatforms, ", "))
		}
	}
	if c.R2.Endpoint != "" {
		u, err := url.Parse(c.R2.Endpoint)
		if err != nil || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
			return errors.New("rollout.r2.endpoint must be like https://<account id>.r2.cloudflarestorage.com, without the bucket")
		}
	}
	return nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
