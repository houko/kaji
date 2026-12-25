//go:build !js

// Package review runs the review session (Amp's code review): a reviewer session separate from the one that made the changes reads them against the repository's checks, writes its findings as durable diff review notes through the add_review_note tool and ends with a verdict through finish_review; the findings then go back to the reviewed session.
package review

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// Check directories relative to the checkout root, in precedence order: Amp's, then Kaji's own.
const (
	SessionsChecksDir = ".agents/checks"
	KajiChecksDir     = ".kaji/checks"
)

// maxCheckFileBytes caps one check file read from a checkout.
const maxCheckFileBytes = 64 * 1024

// builtinCheckSource is the Source of the built-in check.
const builtinCheckSource = "builtin"

// DefaultCheck is the built-in check every review applies unless the repository replaces it by name.
func DefaultCheck() protocol.ReviewCheck {
	return protocol.ReviewCheck{
		Name:        protocol.ReviewDefaultCheck,
		Description: "Correctness, edge cases and tests",
		Severity:    protocol.ReviewSeverityWarning,
		Body:        "Look for bugs: wrong logic, unhandled errors, races, broken contracts with callers, and inputs the code does not handle (empty, missing, very large, concurrent). Check that new behaviour is covered by tests and that changed behaviour updates the tests that pin it. Report only real problems in the changed code, with the line, why it matters and how to fix it; do not report style preferences.",
		Source:      builtinCheckSource,
	}
}

// checkMeta is a check as written in a .md file's front matter or a kaji.yaml `review.checks` entry. Severity also reads Amp's severity-default; Globs takes one pattern or a list.
type checkMeta struct {
	Name            string `yaml:"name"`
	Description     string `yaml:"description"`
	Severity        string `yaml:"severity"`
	SeverityDefault string `yaml:"severity-default"`
	Globs           any    `yaml:"globs"`
	Provider        string `yaml:"provider"`
	Model           string `yaml:"model"`
	Body            string `yaml:"body"`
}

func (m checkMeta) check(source string) (protocol.ReviewCheck, error) {
	c := protocol.ReviewCheck{
		Name:        strings.TrimSpace(m.Name),
		Description: strings.TrimSpace(m.Description),
		Provider:    strings.TrimSpace(m.Provider),
		Model:       strings.TrimSpace(m.Model),
		Body:        strings.TrimSpace(m.Body),
		Source:      source,
	}
	if err := protocol.ValidateReviewCheckName(c.Name); err != nil {
		return c, err
	}
	sev := m.Severity
	if strings.TrimSpace(sev) == "" {
		sev = m.SeverityDefault
	}
	var err error
	if c.Severity, err = protocol.ParseReviewSeverity(sev); err != nil {
		return c, err
	}
	switch g := m.Globs.(type) {
	case nil:
	case string:
		c.Globs = []string{g}
	case []any:
		for _, v := range g {
			s, ok := v.(string)
			if !ok {
				return c, errors.New("globs must be strings")
			}
			c.Globs = append(c.Globs, s)
		}
	default:
		return c, errors.New("globs must be a pattern or a list of patterns")
	}
	c.Globs = slices.DeleteFunc(c.Globs, func(s string) bool { return strings.TrimSpace(s) == "" })
	for i, g := range c.Globs {
		c.Globs[i] = strings.TrimSpace(g)
		if !doublestar.ValidatePattern(c.Globs[i]) {
			return c, fmt.Errorf("invalid glob %q", g)
		}
	}
	if c.Body == "" {
		return c, errors.New("check has no criteria")
	}
	if n := utf8.RuneCountInString(c.Body); n > protocol.ReviewCheckBodyMaxChars {
		return c, fmt.Errorf("check criteria have %d characters, more than %d", n, protocol.ReviewCheckBodyMaxChars)
	}
	return c, nil
}

// RepoConfig is what a checkout's kaji.yaml `review` section sets: its checks, the reviewer profile and whether findings send themselves (nil leaves the daemon's setting).
type RepoConfig struct {
	Checks   []checkMeta            `yaml:"checks"`
	Profile  protocol.ReviewProfile `yaml:"profile"`
	AutoSend *bool                  `yaml:"auto_send"`
}

// LoadRepoConfig reads the `review` section of the checkout's kaji.yaml; a checkout without one gives an empty config.
func LoadRepoConfig(dir string) (RepoConfig, error) {
	if dir == "" {
		return RepoConfig{}, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "kaji.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return RepoConfig{}, nil
	}
	if err != nil {
		return RepoConfig{}, err
	}
	var doc struct {
		Review *RepoConfig `yaml:"review"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return RepoConfig{}, fmt.Errorf("failed to parse kaji.yaml review section: %w", err)
	}
	if doc.Review == nil {
		return RepoConfig{}, nil
	}
	return *doc.Review, nil
}

// LoadChecks returns the checks a checkout's reviews can apply, merged by name with the later source winning: the built-in check, .agents/checks/*.md (Amp's format), .kaji/checks/*.md, then the `review.checks` list of kaji.yaml. A check that does not parse or validate is left out and reported in the returned error, which joins every problem; the rest are still returned, sorted by name and capped at protocol.ReviewChecksMax.
func LoadChecks(dir string, cfg RepoConfig) ([]protocol.ReviewCheck, error) {
	byName := map[string]protocol.ReviewCheck{protocol.ReviewDefaultCheck: DefaultCheck()}
	var errs []error
	if dir != "" {
		for _, sub := range []string{SessionsChecksDir, KajiChecksDir} {
			checks, err := readCheckDir(dir, sub)
			if err != nil {
				errs = append(errs, err)
			}
			for _, c := range checks {
				byName[c.Name] = c
			}
		}
	}
	for i, m := range cfg.Checks {
		c, err := m.check("kaji.yaml")
		if err != nil {
			errs = append(errs, fmt.Errorf("kaji.yaml: review.checks[%d]: %w", i, err))
			continue
		}
		byName[c.Name] = c
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	slices.Sort(names)
	if len(names) > protocol.ReviewChecksMax {
		errs = append(errs, fmt.Errorf("%d checks declared, only the first %d by name are used", len(names), protocol.ReviewChecksMax))
		names = names[:protocol.ReviewChecksMax]
	}
	out := make([]protocol.ReviewCheck, 0, len(names))
	for _, n := range names {
		out = append(out, byName[n])
	}
	return out, errors.Join(errs...)
}

// readCheckDir parses the <name>.md check files of one directory of the checkout; the front matter's name, when given, replaces the file name.
func readCheckDir(dir, sub string) ([]protocol.ReviewCheck, error) {
	entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(sub)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []protocol.ReviewCheck
	var errs []error
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		source := path.Join(sub, e.Name())
		if len(out) >= protocol.ReviewChecksMax {
			errs = append(errs, fmt.Errorf("%s: more than %d check files, the rest are skipped", sub, protocol.ReviewChecksMax))
			break
		}
		info, err := e.Info()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", source, err))
			continue
		}
		if !info.Mode().IsRegular() || info.Size() > maxCheckFileBytes {
			errs = append(errs, fmt.Errorf("%s: not a regular file of at most %d bytes", source, maxCheckFileBytes))
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(source)))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", source, err))
			continue
		}
		c, err := parseCheckFile(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())), b, source)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", source, err))
			continue
		}
		out = append(out, c)
	}
	return out, errors.Join(errs...)
}

// parseCheckFile reads a check Markdown file: optional YAML front matter with its name, description, severity, globs, provider and model, then the criteria.
func parseCheckFile(name string, content []byte, source string) (protocol.ReviewCheck, error) {
	var meta checkMeta
	front, body, ok := frontmatter.Split(content)
	if ok {
		if err := yaml.Unmarshal(front, &meta); err != nil {
			return protocol.ReviewCheck{}, fmt.Errorf("front matter: %w", err)
		}
	}
	if strings.TrimSpace(meta.Name) == "" {
		meta.Name = name
	}
	meta.Body = string(body)
	return meta.check(source)
}

// Applies reports whether c covers any of the changed files: a check without globs covers every file, and a pattern without a slash also matches a file's base name, so "*.go" covers Go files in every directory.
func Applies(c protocol.ReviewCheck, files []string) bool {
	if len(c.Globs) == 0 {
		return true
	}
	for _, f := range files {
		for _, g := range c.Globs {
			if ok, _ := doublestar.Match(g, f); ok {
				return true
			}
			if !strings.Contains(g, "/") {
				if ok, _ := doublestar.Match(g, path.Base(f)); ok {
					return true
				}
			}
		}
	}
	return false
}

// Select picks the checks of a review: the named ones (an unknown name is an error), or without names every check that applies to the changed files.
func Select(all []protocol.ReviewCheck, names []string, files []string) ([]protocol.ReviewCheck, error) {
	if len(names) == 0 {
		var out []protocol.ReviewCheck
		for _, c := range all {
			if Applies(c, files) {
				out = append(out, c)
			}
		}
		return out, nil
	}
	var out []protocol.ReviewCheck
	for _, n := range names {
		i := slices.IndexFunc(all, func(c protocol.ReviewCheck) bool { return c.Name == strings.TrimSpace(n) })
		if i < 0 {
			return nil, fmt.Errorf("no review check named %q", n)
		}
		if !slices.ContainsFunc(out, func(c protocol.ReviewCheck) bool { return c.Name == all[i].Name }) {
			out = append(out, all[i])
		}
	}
	return out, nil
}
