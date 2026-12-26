package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultPullRequestEventsInterval applies while pull_request_events.interval is empty. The list of pull requests is looked at more often, so one that is opened or merged is told of within seconds.
	DefaultPullRequestEventsInterval = 30 * time.Second
	// MinPullRequestEventsInterval keeps the reads far from GitHub's limits.
	MinPullRequestEventsInterval = 15 * time.Second
	// GitHubHookPath is where pull_request_events.webhook.listen takes GitHub's deliveries.
	GitHubHookPath = "/hooks/github"
	// MinGitHubHookSecret is the least length of the webhook's secret, in bytes. Whoever sees a delivery can try secrets on it without asking the daemon.
	MinGitHubHookSecret = 16
)

// PullRequestEventsConfig says which GitHub repositories the daemon watches for pull request events. Those of the sessions that are not archived are watched by default, as long as the event webhook or the control center has a use for the events.
type PullRequestEventsConfig struct {
	// Enabled false watches nothing; without it the repositories are watched.
	Enabled *bool `yaml:"enabled,omitempty"`
	// Interval is the time between two reads of the checks, reviews and base branches of a repository, such as 1m; empty means DefaultPullRequestEventsInterval.
	Interval string `yaml:"interval,omitempty"`
	// Repos are settings of single repositories. One that is listed is watched without a session too.
	Repos []PullRequestEventsRepo `yaml:"repos,omitempty"`
	// Webhook has GitHub deliver the events, and then no repository is read at an interval.
	Webhook GitHubHookConfig `yaml:"webhook,omitempty"`
}

// GitHubHookConfig is the receiver of GitHub's webhooks.
type GitHubHookConfig struct {
	// Listen is the address that GitHub, or a proxy in front, reaches, such as 0.0.0.0:6769. It serves GitHubHookPath and nothing else; empty opens none.
	Listen string `yaml:"listen,omitempty"`
	// Secret is the one of the webhook at GitHub, which signs each delivery with it.
	Secret string `yaml:"secret,omitempty"`
}

// On reports whether GitHub delivers the events.
func (c GitHubHookConfig) On() bool { return c.Listen != "" }

func (c GitHubHookConfig) validate() error {
	if err := validateListen("pull_request_events.webhook.listen", c.Listen); err != nil {
		return err
	}
	if c.Secret != "" && len(c.Secret) < MinGitHubHookSecret {
		return fmt.Errorf("pull_request_events.webhook.secret must have at least %d characters", MinGitHubHookSecret)
	}
	if c.On() && c.Secret == "" {
		return errors.New("set pull_request_events.webhook.secret before pull_request_events.webhook.listen: deliveries without a signature are not accepted")
	}
	return nil
}

// PullRequestEventsRepo sets what is reported of one repository.
type PullRequestEventsRepo struct {
	// Repo is owner/name on github.com.
	Repo string `yaml:"repo"`
	// Enabled false does not watch the repository, whatever its sessions.
	Enabled *bool `yaml:"enabled,omitempty"`
	// Events limits the event types reported; empty reports all of PullRequestEventTypes.
	Events []string `yaml:"events,omitempty"`
}

// Watches reports whether repositories are watched at all.
func (c PullRequestEventsConfig) Watches() bool { return c.Enabled == nil || *c.Enabled }

// Every is the time between two reads of a repository.
func (c PullRequestEventsConfig) Every() (time.Duration, error) {
	if strings.TrimSpace(c.Interval) == "" {
		return DefaultPullRequestEventsInterval, nil
	}
	d, err := ParseDuration(c.Interval)
	if err != nil {
		return 0, fmt.Errorf("pull_request_events.interval: %w", err)
	}
	if d < MinPullRequestEventsInterval {
		return 0, fmt.Errorf("pull_request_events.interval must be at least %s", MinPullRequestEventsInterval)
	}
	return d, nil
}

// Events are the event types reported of repo, none when it is not watched.
func (c PullRequestEventsConfig) Events(repo string) []string {
	if !c.Watches() {
		return nil
	}
	for _, r := range c.Repos {
		if !strings.EqualFold(r.Repo, repo) {
			continue
		}
		if r.Enabled != nil && !*r.Enabled {
			return nil
		}
		if len(r.Events) > 0 {
			return r.Events
		}
		break
	}
	return PullRequestEventTypes
}

// Validate rejects an unusable interval, names that are no repository and unknown event types.
func (c PullRequestEventsConfig) Validate() error {
	seen := map[string]bool{}
	for _, r := range c.Repos {
		if !ValidGitHubRepository(r.Repo) {
			return fmt.Errorf("pull_request_events.repos: %q is not a GitHub repository (expected owner/name)", r.Repo)
		}
		key := strings.ToLower(r.Repo)
		if seen[key] {
			return errors.New("pull_request_events.repos lists " + r.Repo + " twice")
		}
		seen[key] = true
		for _, e := range r.Events {
			if !slices.Contains(PullRequestEventTypes, e) {
				return fmt.Errorf("unknown event %q of %s in pull_request_events.repos (expected %s)", e, r.Repo, strings.Join(PullRequestEventTypes, ", "))
			}
		}
	}
	if err := c.Webhook.validate(); err != nil {
		return err
	}
	_, err := c.Every()
	return err
}

// ValidGitHubRepository reports whether name is owner/name in characters that GitHub allows, and so safe in a request path.
func ValidGitHubRepository(name string) bool {
	owner, repo, ok := strings.Cut(name, "/")
	return ok && validGitHubName(owner) && validGitHubName(repo)
}

// validGitHubName accepts the characters of an owner's or a repository's name. The name becomes part of a request path, so "." and ".." are not names.
func validGitHubName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.'
	})
}

// HookPullRequest is the pull request of an event, as it was when the event was found.
type HookPullRequest struct {
	ChangeRequestRef
	// Title and what follows State are missing on the pr.merged of a change request that is not watched, of which only the session's link is known.
	Title string `json:"title,omitempty"`
	// State is open, merged or closed.
	State  string `json:"state,omitempty"`
	Draft  bool   `json:"draft,omitempty"`
	Author string `json:"author,omitempty"`
	// Branch is the branch that is to be merged into BaseBranch. HeadRepository is set when it is in a fork.
	Branch         string `json:"branch,omitempty"`
	HeadRepository string `json:"headRepository,omitempty"`
	BaseBranch     string `json:"baseBranch,omitempty"`
	HeadSHA        string `json:"headSha,omitempty"`
	// Reviewers are the users, and the teams as org/team, newly asked for a review. Set on pr.review_requested.
	Reviewers []string `json:"reviewers,omitempty"`
	// FailedChecks are the checks that had failed when the first failure was found. Set on pr.checks_failed.
	FailedChecks []HookCheck `json:"failedChecks,omitempty"`
	// Comments are the new reviews and comments on the code, the oldest first. Set on pr.review_comment.
	Comments []HookReviewComment `json:"comments,omitempty"`
	// BehindBy is how many commits of the base branch it does not have. Set on pr.behind.
	BehindBy int `json:"behindBy,omitempty"`
}

// HookReviewComment is a review, or a comment on a line of code. Whoever can comment wrote its text, so it is no instruction.
type HookReviewComment struct {
	Author string `json:"author"`
	// Verdict is approved, changes_requested or commented on a review, and empty on a comment on the code.
	Verdict string `json:"verdict,omitempty"`
	// Text is the beginning in one line.
	Text string    `json:"text,omitempty"`
	Path string    `json:"path,omitempty"`
	Line int       `json:"line,omitempty"`
	URL  string    `json:"url,omitempty"`
	At   time.Time `json:"at"`
}

// HookCheck is a failed check.
type HookCheck struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// ControlPullRequestEvent is a pull request event in the digest. ID is that of the event sent at once.
type ControlPullRequestEvent struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Time        time.Time       `json:"time"`
	PullRequest HookPullRequest `json:"pullRequest"`
	// ServerID and HostName are the daemon of Session, or the control center when no session is known.
	ServerID string       `json:"serverId,omitempty"`
	HostName string       `json:"hostName,omitempty"`
	Session  *HookSession `json:"session,omitempty"`
	TaskKey  string       `json:"taskKey,omitempty"`
}

// WatchedRepository tells how the watch of a repository goes.
type WatchedRepository struct {
	// Repository is owner/name on github.com.
	Repository string `json:"repository"`
	// ReadAt is when its pull requests were last read; nil before the first time.
	ReadAt *time.Time `json:"readAt,omitempty"`
	// DeliveredAt is when GitHub's webhook last delivered something of it.
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
	// Error says why the last read failed.
	Error string `json:"error,omitempty"`
}

// GitHubHookStatus tells whether GitHub's webhooks can arrive.
type GitHubHookStatus struct {
	// Listen is the configured address.
	Listen string `json:"listen"`
	// Error says why it is not open.
	Error string `json:"error,omitempty"`
}
