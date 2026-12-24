package hosting

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// IssueRule matches issue or ticket identifiers in commit messages and expands
// them into clickable web URLs, matching Fork's Repository Settings rules.
// Pattern is a Go regular expression (RE2) and URLTemplate supports capture
// group references such as $1, $2, or ${name}.
type IssueRule struct {
	Pattern     string `yaml:"pattern" json:"pattern"`
	URLTemplate string `yaml:"url_template" json:"urlTemplate"`
}

// TextLink is a matched clickable issue link located at byte range [Start, End)
// in the original text.
type TextLink struct {
	Start int
	End   int
	Label string
	URL   string
}

// ValidateIssueRule verifies that rule has a non-empty valid regular expression
// and a non-empty HTTP(S) URL template.
func ValidateIssueRule(rule IssueRule) error {
	pattern := strings.TrimSpace(rule.Pattern)
	if pattern == "" {
		return errors.New("issue rule pattern is empty")
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return fmt.Errorf("invalid issue rule pattern: %w", err)
	}
	tmpl := strings.TrimSpace(rule.URLTemplate)
	if tmpl == "" {
		return errors.New("issue rule URL template is empty")
	}
	lower := strings.ToLower(tmpl)
	if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return errors.New("issue rule URL template must start with http:// or https://")
	}
	return nil
}

// DefaultIssueRules returns the built-in Fork-style issue tracker regex rules
// for repo's hosting provider, or nil when repo has no recognized provider.
func DefaultIssueRules(repo RepoRef) []IssueRule {
	if repo.WebURL == "" {
		return nil
	}
	switch repo.Provider {
	case ProviderGitHub:
		return []IssueRule{
			{Pattern: `\B#(\d+)\b`, URLTemplate: repo.WebURL + "/issues/$1"},
		}
	case ProviderGitLab:
		return []IssueRule{
			{Pattern: `\B#(\d+)\b`, URLTemplate: repo.WebURL + "/-/issues/$1"},
			{Pattern: `\B!(\d+)\b`, URLTemplate: repo.WebURL + "/-/merge_requests/$1"},
		}
	case ProviderBitbucket:
		return []IssueRule{
			{Pattern: `\B#(\d+)\b`, URLTemplate: repo.WebURL + "/issues/$1"},
		}
	case ProviderAzureDevOps:
		base := azureWorkItemsBaseURL(repo)
		if base == "" {
			return nil
		}
		return []IssueRule{
			{Pattern: `\B#(\d+)\b`, URLTemplate: base + "/edit/$1"},
		}
	default:
		return nil
	}
}

func azureWorkItemsBaseURL(repo RepoRef) string {
	// repo.WebURL is https://<host>/<owner>/_git/<name>; strip /_git/<name>.
	if prefix, _, ok := strings.Cut(repo.WebURL, "/_git/"); ok && prefix != "" {
		return prefix + "/_workitems"
	}
	return ""
}

type linkCandidate struct {
	link      TextLink
	ruleIndex int
}

// FindLinks scans text against rules and returns sorted, non-overlapping byte
// spans for clickable issue links. Invalid regular expressions, empty patterns,
// empty matches, and non-HTTP(S) expanded URLs are safely ignored.
//
// When two matches overlap, the earlier starting span wins; ties at the same
// start offset favor the earlier rule in rules, then the longer match.
func FindLinks(text string, rules []IssueRule) []TextLink {
	if text == "" || len(rules) == 0 {
		return nil
	}

	var candidates []linkCandidate
	for ruleIdx, rule := range rules {
		if strings.TrimSpace(rule.Pattern) == "" || strings.TrimSpace(rule.URLTemplate) == "" {
			continue
		}
		re, err := regexp.Compile(rule.Pattern)
		if err != nil {
			continue
		}
		matches := re.FindAllStringSubmatchIndex(text, -1)
		for _, m := range matches {
			if len(m) < 2 {
				continue
			}
			start, end := m[0], m[1]
			if start < 0 || end <= start {
				continue
			}
			expanded := string(re.ExpandString(nil, rule.URLTemplate, text, m))
			if !isSafeHTTPURL(expanded) {
				continue
			}
			candidates = append(candidates, linkCandidate{
				link: TextLink{
					Start: start,
					End:   end,
					Label: text[start:end],
					URL:   expanded,
				},
				ruleIndex: ruleIdx,
			})
		}
	}

	if len(candidates) == 0 {
		return nil
	}

	slices.SortFunc(candidates, func(a, b linkCandidate) int {
		if a.link.Start != b.link.Start {
			if a.link.Start < b.link.Start {
				return -1
			}
			return 1
		}
		if a.ruleIndex != b.ruleIndex {
			if a.ruleIndex < b.ruleIndex {
				return -1
			}
			return 1
		}
		if a.link.End != b.link.End {
			if a.link.End > b.link.End {
				return -1
			}
			return 1
		}
		return 0
	})

	result := make([]TextLink, 0, len(candidates))
	lastEnd := 0
	for _, c := range candidates {
		if c.link.Start < lastEnd {
			continue
		}
		result = append(result, c.link)
		lastEnd = c.link.End
	}
	return result
}

func isSafeHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "https" || scheme == "http") && u.Host != ""
}
