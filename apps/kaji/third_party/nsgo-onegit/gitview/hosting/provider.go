package hosting

import (
	"fmt"
	"net/url"
	"strings"
)

// Provider identifies a Git hosting service.
type Provider string

const (
	ProviderUnknown     Provider = ""
	ProviderGitHub      Provider = "github"
	ProviderGitLab      Provider = "gitlab"
	ProviderBitbucket   Provider = "bitbucket"
	ProviderAzureDevOps Provider = "azure"
)

// DisplayName returns the human-readable name of the hosting provider.
func (p Provider) DisplayName() string {
	switch p {
	case ProviderGitHub:
		return "GitHub"
	case ProviderGitLab:
		return "GitLab"
	case ProviderBitbucket:
		return "Bitbucket"
	case ProviderAzureDevOps:
		return "Azure DevOps"
	default:
		return ""
	}
}

// PRTerm returns the provider's terminology for pull requests.
func (p Provider) PRTerm() string {
	if p == ProviderGitLab {
		return "Merge Request"
	}
	return "Pull Request"
}

// Valid reports whether p is one of the recognized hosting providers.
func (p Provider) Valid() bool {
	switch p {
	case ProviderGitHub, ProviderGitLab, ProviderBitbucket, ProviderAzureDevOps:
		return true
	default:
		return false
	}
}

// HostMapping maps self-hosted hostnames (case-insensitive) to a hosting
// Provider, e.g. {"git.corp.example.com": ProviderGitLab}.
type HostMapping map[string]Provider

// RepoRef describes a parsed remote Git repository hosted on a web service.
type RepoRef struct {
	Provider Provider
	Host     string
	Owner    string
	Name     string
	WebURL   string
}

// ParseRemoteURL parses a Git remote URL (HTTPS, HTTP, SSH, git://, or
// SCP-like syntax) into a RepoRef using built-in cloud host detection.
func ParseRemoteURL(rawURL string) (RepoRef, bool) {
	return ParseRemoteURLWithHosts(rawURL, nil)
}

// ParseRemoteURLWithHosts parses a Git remote URL into a RepoRef, resolving
// self-hosted domains through customHosts before falling back to built-in
// cloud host detection.
func ParseRemoteURLWithHosts(rawURL string, customHosts HostMapping) (RepoRef, bool) {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return RepoRef{}, false
	}

	var scheme, host, port, rawPath string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return RepoRef{}, false
		}
		scheme = strings.ToLower(u.Scheme)
		switch scheme {
		case "https", "http", "ssh", "git", "git+ssh", "ssh+git":
		default:
			return RepoRef{}, false
		}
		host = u.Hostname()
		if host == "" {
			return RepoRef{}, false
		}
		if scheme == "http" || scheme == "https" {
			port = u.Port()
		}
		rawPath = u.EscapedPath()
		if rawPath == "" {
			rawPath = u.Path
		}
	} else {
		// SCP-like syntax: [user@]host:path
		if strings.ContainsAny(raw, "\\ \t\r\n") {
			return RepoRef{}, false
		}
		if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, ".") || strings.HasPrefix(raw, "~") {
			return RepoRef{}, false
		}
		hostPart, pathPart, ok := strings.Cut(raw, ":")
		if !ok || hostPart == "" || pathPart == "" || strings.Contains(hostPart, "/") {
			return RepoRef{}, false
		}
		if i := strings.LastIndex(hostPart, "@"); i >= 0 {
			hostPart = hostPart[i+1:]
		}
		// Reject Windows drive letters such as C:/repo or C:repo.
		if len(hostPart) <= 1 {
			return RepoRef{}, false
		}
		scheme = "ssh"
		host = hostPart
		rawPath = pathPart
	}

	hostLower := strings.ToLower(host)
	if hostLower == "" {
		return RepoRef{}, false
	}

	cleanPath := strings.TrimPrefix(rawPath, "/")
	cleanPath = strings.TrimSuffix(cleanPath, "/")
	if cleanPath == "" {
		return RepoRef{}, false
	}

	provider := detectProvider(hostLower, port, cleanPath, customHosts)

	// Normalize well-known cloud host aliases.
	webHost := hostLower
	switch {
	case webHost == "www.github.com":
		webHost = "github.com"
	case webHost == "www.gitlab.com":
		webHost = "gitlab.com"
	case webHost == "www.bitbucket.org":
		webHost = "bitbucket.org"
	}

	webScheme := "https"
	if scheme == "http" && !isKnownCloudHost(webHost) {
		webScheme = "http"
	}

	if provider == ProviderAzureDevOps {
		return parseAzureRepo(webScheme, webHost, port, cleanPath)
	}

	cleanPath = stripGitSuffix(cleanPath)
	segments := splitNonEmpty(cleanPath)
	if len(segments) < 2 {
		return RepoRef{}, false
	}

	hostWithPort := webHost
	if port != "" {
		hostWithPort = webHost + ":" + port
	}

	switch provider {
	case ProviderGitLab:
		// GitLab supports arbitrary nested groups/subgroups before the repo name.
		owner := strings.Join(segments[:len(segments)-1], "/")
		name := segments[len(segments)-1]
		return RepoRef{
			Provider: ProviderGitLab,
			Host:     webHost,
			Owner:    owner,
			Name:     name,
			WebURL:   fmt.Sprintf("%s://%s/%s/%s", webScheme, hostWithPort, owner, name),
		}, true

	case ProviderBitbucket:
		// Bitbucket Server / Data Center HTTPS clone URLs use /scm/<project>/<repo>.git.
		if len(segments) >= 3 && strings.EqualFold(segments[0], "scm") {
			owner := segments[1]
			name := segments[2]
			var webURL string
			if strings.HasPrefix(owner, "~") {
				webURL = fmt.Sprintf("%s://%s/users/%s/repos/%s", webScheme, hostWithPort, strings.TrimPrefix(owner, "~"), name)
			} else {
				webURL = fmt.Sprintf("%s://%s/projects/%s/repos/%s", webScheme, hostWithPort, owner, name)
			}
			return RepoRef{
				Provider: ProviderBitbucket,
				Host:     webHost,
				Owner:    owner,
				Name:     name,
				WebURL:   webURL,
			}, true
		}
		if len(segments) != 2 {
			return RepoRef{}, false
		}
		owner, name := segments[0], segments[1]
		return RepoRef{
			Provider: ProviderBitbucket,
			Host:     webHost,
			Owner:    owner,
			Name:     name,
			WebURL:   fmt.Sprintf("%s://%s/%s/%s", webScheme, hostWithPort, owner, name),
		}, true

	default:
		// GitHub and unknown providers expect owner/name (allow nested owner for unknown hosts).
		if provider == ProviderGitHub && len(segments) != 2 {
			return RepoRef{}, false
		}
		owner := strings.Join(segments[:len(segments)-1], "/")
		name := segments[len(segments)-1]
		return RepoRef{
			Provider: provider,
			Host:     webHost,
			Owner:    owner,
			Name:     name,
			WebURL:   fmt.Sprintf("%s://%s/%s/%s", webScheme, hostWithPort, owner, name),
		}, true
	}
}

func detectProvider(hostLower, port, cleanPath string, customHosts HostMapping) Provider {
	if len(customHosts) > 0 {
		hostWithPort := hostLower
		if port != "" {
			hostWithPort = hostLower + ":" + port
		}
		for k, v := range customHosts {
			kl := strings.ToLower(strings.TrimSpace(k))
			if kl == hostWithPort || kl == hostLower {
				return v
			}
		}
	}

	switch hostLower {
	case "github.com", "www.github.com":
		return ProviderGitHub
	case "gitlab.com", "www.gitlab.com":
		return ProviderGitLab
	case "bitbucket.org", "www.bitbucket.org":
		return ProviderBitbucket
	case "dev.azure.com", "ssh.dev.azure.com", "vs-ssh.visualstudio.com":
		return ProviderAzureDevOps
	}
	if strings.HasSuffix(hostLower, ".visualstudio.com") {
		return ProviderAzureDevOps
	}
	// Self-hosted Azure DevOps Server paths contain /_git/.
	for _, seg := range splitNonEmpty(cleanPath) {
		if seg == "_git" {
			return ProviderAzureDevOps
		}
	}
	return ProviderUnknown
}

func isKnownCloudHost(host string) bool {
	switch host {
	case "github.com", "gitlab.com", "bitbucket.org",
		"dev.azure.com", "ssh.dev.azure.com", "vs-ssh.visualstudio.com":
		return true
	}
	return strings.HasSuffix(host, ".visualstudio.com")
}

// parseAzureRepo parses Azure DevOps cloud (dev.azure.com, ssh.dev.azure.com,
// *.visualstudio.com, vs-ssh.visualstudio.com) and self-hosted Server URLs.
func parseAzureRepo(webScheme, host, port, cleanPath string) (RepoRef, bool) {
	segments := splitNonEmpty(cleanPath)
	if len(segments) < 2 {
		return RepoRef{}, false
	}

	// Cloud SSH: git@ssh.dev.azure.com:v3/<org>/<project>/<repo>
	// Legacy SSH: <org>@vs-ssh.visualstudio.com:v3/<org>/<project>/<repo>
	if host == "ssh.dev.azure.com" || host == "vs-ssh.visualstudio.com" {
		if len(segments) >= 4 && strings.EqualFold(segments[0], "v3") {
			org := segments[1]
			project := segments[2]
			name := stripGitSuffix(segments[3])
			if org == "" || project == "" || name == "" {
				return RepoRef{}, false
			}
			owner := org + "/" + project
			return RepoRef{
				Provider: ProviderAzureDevOps,
				Host:     "dev.azure.com",
				Owner:    owner,
				Name:     name,
				WebURL:   fmt.Sprintf("https://dev.azure.com/%s/_git/%s", owner, name),
			}, true
		}
		return RepoRef{}, false
	}

	// Find the "_git" segment used by HTTPS Azure DevOps URLs.
	gitIdx := -1
	for i, seg := range segments {
		if seg == "_git" {
			gitIdx = i
			break
		}
	}
	if gitIdx < 0 || gitIdx+1 >= len(segments) {
		return RepoRef{}, false
	}
	name := stripGitSuffix(segments[gitIdx+1])
	if name == "" {
		return RepoRef{}, false
	}
	prefix := segments[:gitIdx]

	// Legacy <org>.visualstudio.com/[DefaultCollection/][<project>/]_git/<repo>
	if strings.HasSuffix(host, ".visualstudio.com") {
		org := strings.TrimSuffix(host, ".visualstudio.com")
		if org == "" {
			return RepoRef{}, false
		}
		if len(prefix) > 0 && strings.EqualFold(prefix[0], "DefaultCollection") {
			prefix = prefix[1:]
		}
		project := name
		if len(prefix) >= 1 {
			project = prefix[len(prefix)-1]
		}
		owner := org + "/" + project
		return RepoRef{
			Provider: ProviderAzureDevOps,
			Host:     "dev.azure.com",
			Owner:    owner,
			Name:     name,
			WebURL:   fmt.Sprintf("https://dev.azure.com/%s/_git/%s", owner, name),
		}, true
	}

	// Cloud dev.azure.com/<org>[/<project>]/_git/<repo>
	if host == "dev.azure.com" {
		if len(prefix) == 1 {
			// Short form where project name matches repository name.
			owner := prefix[0] + "/" + name
			return RepoRef{
				Provider: ProviderAzureDevOps,
				Host:     "dev.azure.com",
				Owner:    owner,
				Name:     name,
				WebURL:   fmt.Sprintf("https://dev.azure.com/%s/_git/%s", owner, name),
			}, true
		}
		if len(prefix) >= 2 {
			owner := strings.Join(prefix, "/")
			return RepoRef{
				Provider: ProviderAzureDevOps,
				Host:     "dev.azure.com",
				Owner:    owner,
				Name:     name,
				WebURL:   fmt.Sprintf("https://dev.azure.com/%s/_git/%s", owner, name),
			}, true
		}
		return RepoRef{}, false
	}

	// Self-hosted Azure DevOps Server: https://<host>/<collection>/<project>/_git/<repo>
	if len(prefix) < 1 {
		return RepoRef{}, false
	}
	owner := strings.Join(prefix, "/")
	hostWithPort := host
	if port != "" {
		hostWithPort = host + ":" + port
	}
	return RepoRef{
		Provider: ProviderAzureDevOps,
		Host:     host,
		Owner:    owner,
		Name:     name,
		WebURL:   fmt.Sprintf("%s://%s/%s/_git/%s", webScheme, hostWithPort, owner, name),
	}, true
}

func stripGitSuffix(s string) string {
	if len(s) >= 4 && strings.EqualFold(s[len(s)-4:], ".git") {
		return s[:len(s)-4]
	}
	return s
}

func splitNonEmpty(path string) []string {
	raw := strings.Split(path, "/")
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

// HomeURL returns the repository's web home page URL.
func (r RepoRef) HomeURL() string {
	return r.WebURL
}

// CommitURL returns the web URL for a specific commit SHA.
func (r RepoRef) CommitURL(sha string) string {
	sha = strings.TrimSpace(sha)
	if r.WebURL == "" || sha == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		return r.WebURL + "/commit/" + url.PathEscape(sha)
	case ProviderGitLab:
		return r.WebURL + "/-/commit/" + url.PathEscape(sha)
	case ProviderBitbucket:
		return r.WebURL + "/commits/" + url.PathEscape(sha)
	case ProviderAzureDevOps:
		return r.WebURL + "/commit/" + url.PathEscape(sha)
	default:
		return ""
	}
}

// BranchURL returns the web URL for a branch.
func (r RepoRef) BranchURL(branch string) string {
	branch = strings.TrimSpace(branch)
	if r.WebURL == "" || branch == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		return r.WebURL + "/tree/" + escapePathSegments(branch)
	case ProviderGitLab:
		return r.WebURL + "/-/tree/" + escapePathSegments(branch)
	case ProviderBitbucket:
		if r.isBitbucketServer() {
			return r.WebURL + "/browse?at=" + url.QueryEscape("refs/heads/"+branch)
		}
		return r.WebURL + "/src/" + escapePathSegments(branch)
	case ProviderAzureDevOps:
		return r.WebURL + "?version=GB" + url.QueryEscape(branch)
	default:
		return ""
	}
}

// TagURL returns the web URL for a tag.
func (r RepoRef) TagURL(tag string) string {
	tag = strings.TrimSpace(tag)
	if r.WebURL == "" || tag == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		return r.WebURL + "/releases/tag/" + escapePathSegments(tag)
	case ProviderGitLab:
		return r.WebURL + "/-/tags/" + escapePathSegments(tag)
	case ProviderBitbucket:
		if r.isBitbucketServer() {
			return r.WebURL + "/browse?at=" + url.QueryEscape("refs/tags/"+tag)
		}
		return r.WebURL + "/src/" + escapePathSegments(tag)
	case ProviderAzureDevOps:
		return r.WebURL + "?version=GT" + url.QueryEscape(tag)
	default:
		return ""
	}
}

// FileURL returns the web URL for viewing filePath at revision rev.
// When line > 0, the URL anchors directly to that 1-based line number.
func (r RepoRef) FileURL(rev, filePath string, line int) string {
	rev = strings.TrimSpace(rev)
	filePath = strings.TrimPrefix(strings.TrimSpace(filePath), "/")
	if r.WebURL == "" || rev == "" || filePath == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		u := r.WebURL + "/blob/" + escapePathSegments(rev) + "/" + escapePathSegments(filePath)
		if line > 0 {
			u += fmt.Sprintf("#L%d", line)
		}
		return u
	case ProviderGitLab:
		u := r.WebURL + "/-/blob/" + escapePathSegments(rev) + "/" + escapePathSegments(filePath)
		if line > 0 {
			u += fmt.Sprintf("#L%d", line)
		}
		return u
	case ProviderBitbucket:
		if r.isBitbucketServer() {
			u := r.WebURL + "/browse/" + escapePathSegments(filePath) + "?at=" + url.QueryEscape(rev)
			if line > 0 {
				u += fmt.Sprintf("#%d", line)
			}
			return u
		}
		u := r.WebURL + "/src/" + escapePathSegments(rev) + "/" + escapePathSegments(filePath)
		if line > 0 {
			u += fmt.Sprintf("#lines-%d", line)
		}
		return u
	case ProviderAzureDevOps:
		u := r.WebURL + "?path=" + url.QueryEscape("/"+filePath) + "&version=" + url.QueryEscape(azureVersion(rev))
		if line > 0 {
			u += fmt.Sprintf("&line=%d", line)
		}
		return u
	default:
		return ""
	}
}

// BlameURL returns the web URL for the blame/annotate view of filePath at rev.
// When line > 0, the URL anchors directly to that 1-based line number.
func (r RepoRef) BlameURL(rev, filePath string, line int) string {
	rev = strings.TrimSpace(rev)
	filePath = strings.TrimPrefix(strings.TrimSpace(filePath), "/")
	if r.WebURL == "" || rev == "" || filePath == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		u := r.WebURL + "/blame/" + escapePathSegments(rev) + "/" + escapePathSegments(filePath)
		if line > 0 {
			u += fmt.Sprintf("#L%d", line)
		}
		return u
	case ProviderGitLab:
		u := r.WebURL + "/-/blame/" + escapePathSegments(rev) + "/" + escapePathSegments(filePath)
		if line > 0 {
			u += fmt.Sprintf("#L%d", line)
		}
		return u
	case ProviderBitbucket:
		if r.isBitbucketServer() {
			u := r.WebURL + "/browse/" + escapePathSegments(filePath) + "?at=" + url.QueryEscape(rev) + "&blame=1"
			if line > 0 {
				u += fmt.Sprintf("#%d", line)
			}
			return u
		}
		u := r.WebURL + "/annotate/" + escapePathSegments(rev) + "/" + escapePathSegments(filePath)
		if line > 0 {
			u += fmt.Sprintf("#lines-%d", line)
		}
		return u
	case ProviderAzureDevOps:
		u := r.WebURL + "?path=" + url.QueryEscape("/"+filePath) + "&version=" + url.QueryEscape(azureVersion(rev)) + "&_a=annotate"
		if line > 0 {
			u += fmt.Sprintf("&line=%d", line)
		}
		return u
	default:
		return ""
	}
}

// CompareURL returns the web URL comparing two refs (base and head).
func (r RepoRef) CompareURL(base, head string) string {
	base = strings.TrimSpace(base)
	head = strings.TrimSpace(head)
	if r.WebURL == "" || base == "" || head == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		return r.WebURL + "/compare/" + escapePathSegments(base) + "..." + escapePathSegments(head)
	case ProviderGitLab:
		return r.WebURL + "/-/compare/" + escapePathSegments(base) + "..." + escapePathSegments(head)
	case ProviderBitbucket:
		if r.isBitbucketServer() {
			return r.WebURL + "/compare/commits?sourceBranch=" + url.QueryEscape(head) + "&targetBranch=" + url.QueryEscape(base)
		}
		return r.WebURL + "/branches/compare/" + url.QueryEscape(head) + "%0D" + url.QueryEscape(base)
	case ProviderAzureDevOps:
		return r.WebURL + "/branchCompare?baseVersion=" + url.QueryEscape(azureVersion(base)) + "&targetVersion=" + url.QueryEscape(azureVersion(head))
	default:
		return ""
	}
}

// ComparePRURL returns the web URL to open a new Pull Request or Merge Request
// merging head into base. Either base or head may be empty to let the provider
// use its default branch.
func (r RepoRef) ComparePRURL(base, head string) string {
	base = strings.TrimSpace(base)
	head = strings.TrimSpace(head)
	if r.WebURL == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		switch {
		case base != "" && head != "":
			return r.WebURL + "/compare/" + escapePathSegments(base) + "..." + escapePathSegments(head) + "?expand=1"
		case head != "":
			return r.WebURL + "/compare/" + escapePathSegments(head) + "?expand=1"
		default:
			return r.WebURL + "/compare"
		}
	case ProviderGitLab:
		u := r.WebURL + "/-/merge_requests/new"
		params := url.Values{}
		if head != "" {
			params.Set("merge_request[source_branch]", head)
		}
		if base != "" {
			params.Set("merge_request[target_branch]", base)
		}
		if q := params.Encode(); q != "" {
			return u + "?" + q
		}
		return u
	case ProviderBitbucket:
		if r.isBitbucketServer() {
			u := r.WebURL + "/pull-requests?create"
			if head != "" {
				u += "&sourceBranch=" + url.QueryEscape(head)
			}
			if base != "" {
				u += "&targetBranch=" + url.QueryEscape(base)
			}
			return u
		}
		u := r.WebURL + "/pull-requests/new"
		params := url.Values{}
		if head != "" {
			params.Set("source", head)
		}
		if base != "" {
			params.Set("dest", base)
		}
		if q := params.Encode(); q != "" {
			return u + "?" + q
		}
		return u
	case ProviderAzureDevOps:
		u := r.WebURL + "/pullrequestcreate"
		params := url.Values{}
		if head != "" {
			params.Set("sourceRef", head)
		}
		if base != "" {
			params.Set("targetRef", base)
		}
		if q := params.Encode(); q != "" {
			return u + "?" + q
		}
		return u
	default:
		return ""
	}
}

// ListPRsURL returns the web URL listing pull or merge requests for the repo.
func (r RepoRef) ListPRsURL() string {
	if r.WebURL == "" {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		return r.WebURL + "/pulls"
	case ProviderGitLab:
		return r.WebURL + "/-/merge_requests"
	case ProviderBitbucket:
		return r.WebURL + "/pull-requests"
	case ProviderAzureDevOps:
		return r.WebURL + "/pullrequests"
	default:
		return ""
	}
}

// PullRequestURL returns the web URL for a specific pull or merge request number.
func (r RepoRef) PullRequestURL(number int) string {
	if r.WebURL == "" || number <= 0 {
		return ""
	}
	switch r.Provider {
	case ProviderGitHub:
		return fmt.Sprintf("%s/pull/%d", r.WebURL, number)
	case ProviderGitLab:
		return fmt.Sprintf("%s/-/merge_requests/%d", r.WebURL, number)
	case ProviderBitbucket:
		return fmt.Sprintf("%s/pull-requests/%d", r.WebURL, number)
	case ProviderAzureDevOps:
		return fmt.Sprintf("%s/pullrequest/%d", r.WebURL, number)
	default:
		return ""
	}
}

func (r RepoRef) isBitbucketServer() bool {
	return r.Provider == ProviderBitbucket &&
		(strings.Contains(r.WebURL, "/projects/") || strings.Contains(r.WebURL, "/users/"))
}

func escapePathSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// azureVersion formats rev for Azure DevOps version query parameters:
// GC for commit SHAs (7–40 hex chars) and GB for branch names.
func azureVersion(rev string) string {
	if isHexSHA(rev) {
		return "GC" + rev
	}
	return "GB" + rev
}

func isHexSHA(s string) bool {
	if len(s) < 7 || len(s) > 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}
