package gitstats

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
)

const (
	defaultStatsTimeout     = 60 * time.Second
	defaultBenchmarkTimeout = 60 * time.Second
	fieldSep                = "\x1f"
	recordSep               = '\x1e'
)

// Options configures repository statistics collection via git log.
type Options struct {
	// MaxCommits limits the number of commits read (0 means unlimited).
	MaxCommits int
	// Since restricts statistics to commits made on or after this instant.
	Since time.Time
	// Ref selects the commit range or ref to inspect (e.g. "HEAD", "main",
	// "v1.0..HEAD", or "--all"). Empty defaults to HEAD.
	Ref string
	// ExcludeMerges omits merge commits when true.
	ExcludeMerges bool
	// Timeout bounds the git command when ctx has no deadline (default 60s).
	Timeout time.Duration
	// Host runs git; nil runs it on the local machine.
	Host host.Host
}

// AuthorStat aggregates commit volume for one author.
type AuthorStat struct {
	Name       string  `json:"name"`
	Email      string  `json:"email"`
	Commits    int     `json:"commits"`
	Percentage float64 `json:"percentage"`
}

// MonthStat aggregates commit volume for a single calendar month ("YYYY-MM").
type MonthStat struct {
	Month   string `json:"month"`
	Commits int    `json:"commits"`
}

// RepoStats holds aggregated commit statistics for a Git repository.
type RepoStats struct {
	TotalCommits int          `json:"totalCommits"`
	TotalAuthors int          `json:"totalAuthors"`
	FirstCommit  time.Time    `json:"firstCommit"`
	LastCommit   time.Time    `json:"lastCommit"`
	Authors      []AuthorStat `json:"authors"`
	ByWeekday    [7]int       `json:"byWeekday"` // 0=Sunday .. 6=Saturday
	ByHour       [24]int      `json:"byHour"`    // 0..23 in commit author's timezone
	ByMonth      []MonthStat  `json:"byMonth"`   // chronological YYYY-MM
}

// BenchmarkResult records timing measurements for core local Git commands,
// matching Fork's Repository Benchmark.
type BenchmarkResult struct {
	StatusDuration     time.Duration `json:"statusDuration"`
	RevListDuration    time.Duration `json:"revListDuration"`
	ForEachRefDuration time.Duration `json:"forEachRefDuration"`
	TotalDuration      time.Duration `json:"totalDuration"`
	CommitCount        int           `json:"commitCount"`
	RefCount           int           `json:"refCount"`
}

// Collect runs git log in repoPath with a clean Git environment and aggregates
// repository commit statistics. An empty repository with no commits yet returns
// a zero RepoStats and a nil error.
func Collect(ctx context.Context, repoPath string, opts Options) (RepoStats, error) {
	if strings.TrimSpace(repoPath) == "" {
		return RepoStats{}, errors.New("repository path is empty")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = defaultStatsTimeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	args := buildLogArgs(repoPath, opts)
	// The log streams into the parser rather than buffering whole.
	pr, pw := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		err := host.Run(ctx, opts.Host, host.Command{Name: "git", Args: args, Env: gitEnv, Stdout: pw, Stderr: &stderr})
		pw.Close()
		done <- err
	}()
	stats, parseErr := ParseLogReader(pr)
	io.Copy(io.Discard, pr)
	if waitErr := <-done; waitErr != nil {
		if ctx.Err() != nil {
			return RepoStats{}, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if isEmptyRepoError(msg) {
			return RepoStats{}, nil
		}
		if msg != "" {
			return RepoStats{}, errors.New(msg)
		}
		return RepoStats{}, waitErr
	}
	if parseErr != nil {
		return RepoStats{}, parseErr
	}
	return stats, nil
}

func buildLogArgs(repoPath string, opts Options) []string {
	args := []string{"-C", repoPath, "log", "--format=%aN%x1f%aE%x1f%aI%x1e"}
	if opts.MaxCommits > 0 {
		args = append(args, "-n", strconv.Itoa(opts.MaxCommits))
	}
	if !opts.Since.IsZero() {
		args = append(args, "--since="+opts.Since.Format(time.RFC3339))
	}
	if opts.ExcludeMerges {
		args = append(args, "--no-merges")
	}
	if ref := strings.TrimSpace(opts.Ref); ref != "" {
		args = append(args, ref)
	}
	args = append(args, "--")
	return args
}

func isEmptyRepoError(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "does not have any commits yet") ||
		strings.Contains(lower, "bad default revision")
}

// ParseLog parses git log output formatted with "%aN%x1f%aE%x1f%aI%x1e" into
// aggregated RepoStats.
func ParseLog(data []byte) (RepoStats, error) {
	return ParseLogReader(bytes.NewReader(data))
}

// ParseLogReader streams git log output formatted with "%aN%x1f%aE%x1f%aI%x1e"
// and aggregates it into RepoStats.
func ParseLogReader(r io.Reader) (RepoStats, error) {
	type authorAccum struct {
		name    string
		email   string
		commits int
	}

	var stats RepoStats
	authors := map[string]*authorAccum{}
	months := map[string]int{}

	br := bufio.NewReader(r)
	for {
		rec, err := br.ReadString(recordSep)
		if err != nil && !errors.Is(err, io.EOF) {
			return RepoStats{}, fmt.Errorf("read git log: %w", err)
		}
		rec = strings.TrimRight(rec, string(recordSep))
		rec = strings.TrimLeft(rec, "\r\n")
		if rec != "" {
			parts := strings.Split(rec, fieldSep)
			if len(parts) < 3 {
				return RepoStats{}, fmt.Errorf("malformed git log record: %q", rec)
			}
			name := strings.TrimSpace(parts[0])
			email := strings.TrimSpace(parts[1])
			rawTime := strings.TrimSpace(parts[2])
			ts, parseErr := time.Parse(time.RFC3339, rawTime)
			if parseErr != nil {
				return RepoStats{}, fmt.Errorf("parse commit timestamp %q: %w", rawTime, parseErr)
			}

			stats.TotalCommits++
			if stats.FirstCommit.IsZero() || ts.Before(stats.FirstCommit) {
				stats.FirstCommit = ts
			}
			if stats.LastCommit.IsZero() || ts.After(stats.LastCommit) {
				stats.LastCommit = ts
			}

			stats.ByWeekday[ts.Weekday()]++
			stats.ByHour[ts.Hour()]++
			months[ts.Format("2006-01")]++

			key := strings.ToLower(email)
			if key == "" {
				key = strings.ToLower(name)
			}
			acc, ok := authors[key]
			if !ok {
				acc = &authorAccum{name: name, email: email}
				authors[key] = acc
			} else if acc.name == "" && name != "" {
				acc.name = name
			}
			acc.commits++
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}

	if stats.TotalCommits == 0 {
		return stats, nil
	}

	stats.TotalAuthors = len(authors)
	stats.Authors = make([]AuthorStat, 0, len(authors))
	for _, acc := range authors {
		stats.Authors = append(stats.Authors, AuthorStat{
			Name:       acc.name,
			Email:      acc.email,
			Commits:    acc.commits,
			Percentage: float64(acc.commits) * 100 / float64(stats.TotalCommits),
		})
	}
	slices.SortFunc(stats.Authors, func(a, b AuthorStat) int {
		if a.Commits != b.Commits {
			if a.Commits > b.Commits {
				return -1
			}
			return 1
		}
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Email), strings.ToLower(b.Email))
	})

	stats.ByMonth = make([]MonthStat, 0, len(months))
	for month, count := range months {
		stats.ByMonth = append(stats.ByMonth, MonthStat{Month: month, Commits: count})
	}
	slices.SortFunc(stats.ByMonth, func(a, b MonthStat) int {
		return strings.Compare(a.Month, b.Month)
	})

	return stats, nil
}

// Benchmark measures local Git operation latencies (status, rev-list count,
// and for-each-ref) for repoPath on opts.Host. Only Host and Timeout apply.
func Benchmark(ctx context.Context, repoPath string, opts Options) (BenchmarkResult, error) {
	if strings.TrimSpace(repoPath) == "" {
		return BenchmarkResult{}, errors.New("repository path is empty")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = defaultBenchmarkTimeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	h := opts.Host
	var res BenchmarkResult

	start := time.Now()
	if _, err := runGit(ctx, h, "-C", repoPath, "status", "--porcelain=v1"); err != nil {
		return BenchmarkResult{}, err
	}
	res.StatusDuration = time.Since(start)

	start = time.Now()
	revOut, err := runGit(ctx, h, "-C", repoPath, "rev-list", "--count", "--all")
	if err != nil {
		return BenchmarkResult{}, err
	}
	res.RevListDuration = time.Since(start)
	if n, convErr := strconv.Atoi(strings.TrimSpace(string(revOut))); convErr == nil {
		res.CommitCount = n
	}

	start = time.Now()
	refOut, err := runGit(ctx, h, "-C", repoPath, "for-each-ref", "--format=%(refname)")
	if err != nil {
		return BenchmarkResult{}, err
	}
	res.ForEachRefDuration = time.Since(start)
	for _, line := range strings.Split(strings.TrimSpace(string(refOut)), "\n") {
		if strings.TrimSpace(line) != "" {
			res.RefCount++
		}
	}

	res.TotalDuration = res.StatusDuration + res.RevListDuration + res.ForEachRefDuration
	return res, nil
}

func runGit(ctx context.Context, h host.Host, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	if err := host.Run(ctx, h, host.Command{Name: "git", Args: args, Env: gitEnv, Stdout: &stdout, Stderr: &stderr}); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// gitEnv makes reads non-interactive and lock-free.
var gitEnv = []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}
