package protocol

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Forge-neutral session messages. The older checkout.forge.* list/check messages in extensions.go route through the same forge resolver, so they work for every forge listed in ForgeDefinitions.
const (
	MsgForgeInfoReq       = "checkout.forge.info.request"
	MsgForgeInfoResp      = "checkout.forge.info.response"
	MsgForgeAccountsReq   = "forge.accounts.request"
	MsgForgeAccountsResp  = "forge.accounts.response"
	MsgForgeSearchReq     = "checkout.forge.search.request"
	MsgForgeSearchResp    = "checkout.forge.search.response"
	MsgForgeItemReq       = "checkout.forge.item.request"
	MsgForgeItemResp      = "checkout.forge.item.response"
	MsgForgeAutoMergeReq  = "checkout.forge.pr.auto_merge.request"
	MsgForgeAutoMergeResp = "checkout.forge.pr.auto_merge.response"
)

// Attachment types for forge items attached to a prompt.
const (
	AttachmentForgeIssue         = "forge_issue"
	AttachmentForgeChangeRequest = "forge_change_request"
)

// Forge item kinds used by ForgeItem and ForgeSearchRequest.
const (
	ForgeItemIssue         = "issue"
	ForgeItemChangeRequest = "change_request"
)

// Forge-neutral CI check traits carried in CICheck.Traits.
const (
	ForgeCheckTraitManual         = "manual"
	ForgeCheckTraitActionRequired = "action_required"
	ForgeCheckTraitWarning        = "warning"
)

// ForgeDefinition is the declarative description of a forge brand, shared by the daemon (host matching, prompt labels) and clients (labels, number sigils, URL recognition).
type ForgeDefinition struct {
	ID                  string   `json:"id"`
	DisplayName         string   `json:"displayName"`
	ChangeRequestAbbrev string   `json:"changeRequestAbbrev"`
	ChangeRequestNoun   string   `json:"changeRequestNoun"`
	ChangeRequestPrefix string   `json:"changeRequestPrefix"`
	IssuePrefix         string   `json:"issuePrefix"`
	CLI                 string   `json:"cli"`
	SignInCommand       string   `json:"signInCommand"`
	SignInHostnameFlag  string   `json:"signInHostnameFlag,omitempty"`
	CloudHosts          []string `json:"cloudHosts,omitempty"`
	// IssuePath and ChangeRequestPath are the web route infixes between the repository path and the item number, e.g. "/-/issues/" on GitLab.
	IssuePath         string `json:"issuePath"`
	ChangeRequestPath string `json:"changeRequestPath"`
}

// ForgeDefinitions mirrors Paseo's forge manifest (packages/protocol/src/forge-manifest.ts).
var ForgeDefinitions = []ForgeDefinition{
	{ID: "github", DisplayName: "GitHub", ChangeRequestAbbrev: "PR", ChangeRequestNoun: "pull request", ChangeRequestPrefix: "#", IssuePrefix: "#", CLI: "gh", SignInCommand: "gh auth login", SignInHostnameFlag: "--hostname", CloudHosts: []string{"github.com", "ssh.github.com"}, IssuePath: "/issues/", ChangeRequestPath: "/pull/"},
	{ID: "gitlab", DisplayName: "GitLab", ChangeRequestAbbrev: "MR", ChangeRequestNoun: "merge request", ChangeRequestPrefix: "!", IssuePrefix: "#", CLI: "glab", SignInCommand: "glab auth login", SignInHostnameFlag: "--hostname", CloudHosts: []string{"gitlab.com"}, IssuePath: "/-/issues/", ChangeRequestPath: "/-/merge_requests/"},
	{ID: "gitea", DisplayName: "Gitea", ChangeRequestAbbrev: "PR", ChangeRequestNoun: "pull request", ChangeRequestPrefix: "#", IssuePrefix: "#", CLI: "tea", SignInCommand: "tea login add", CloudHosts: []string{"gitea.com"}, IssuePath: "/issues/", ChangeRequestPath: "/pulls/"},
	{ID: "forgejo", DisplayName: "Forgejo", ChangeRequestAbbrev: "PR", ChangeRequestNoun: "pull request", ChangeRequestPrefix: "#", IssuePrefix: "#", CLI: "tea", SignInCommand: "tea login add", IssuePath: "/issues/", ChangeRequestPath: "/pulls/"},
	{ID: "codeberg", DisplayName: "Codeberg", ChangeRequestAbbrev: "PR", ChangeRequestNoun: "pull request", ChangeRequestPrefix: "#", IssuePrefix: "#", CLI: "tea", SignInCommand: "tea login add", CloudHosts: []string{"codeberg.org"}, IssuePath: "/issues/", ChangeRequestPath: "/pulls/"},
}

// SignInCommandFor is the command that signs in to host, which a self-hosted instance has to be named for.
func (d ForgeDefinition) SignInCommandFor(host string) string {
	if d.SignInHostnameFlag == "" || host == "" || slices.Contains(d.CloudHosts, host) {
		return d.SignInCommand
	}
	return d.SignInCommand + " " + d.SignInHostnameFlag + " " + host
}

// LookupForgeDefinition returns the definition for id, or a neutral definition for an id this build does not know.
func LookupForgeDefinition(id string) ForgeDefinition {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, def := range ForgeDefinitions {
		if def.ID == id {
			return def
		}
	}
	name := id
	if name == "" {
		name = "Git"
	}
	return ForgeDefinition{ID: id, DisplayName: name, ChangeRequestAbbrev: "PR", ChangeRequestNoun: "pull request", ChangeRequestPrefix: "#", IssuePrefix: "#"}
}

// ForgeForCloudHost returns the forge id that owns host as a public cloud host, or "".
func ForgeForCloudHost(host string) string {
	host = NormalizeForgeHost(host)
	for _, def := range ForgeDefinitions {
		for _, h := range def.CloudHosts {
			if NormalizeForgeHost(h) == host {
				return def.ID
			}
		}
	}
	return ""
}

// ForgeWebHost maps a cloud SSH alias (a non-first cloud host such as ssh.github.com) to the forge's web host; other hosts pass through.
func ForgeWebHost(forge, host string) string {
	def := LookupForgeDefinition(forge)
	for i, h := range def.CloudHosts {
		if i > 0 && NormalizeForgeHost(h) == NormalizeForgeHost(host) {
			return def.CloudHosts[0]
		}
	}
	return host
}

// NormalizeForgeHost lowercases host and strips trailing dots.
func NormalizeForgeHost(host string) string {
	return lowerASCIIFast(strings.TrimRight(strings.TrimSpace(host), "."))
}

// ForgeInfo describes the forge that hosts a checkout's origin remote.
type ForgeInfo struct {
	ID string `json:"id"`
	// Host is the browsable web host (SSH aliases resolved).
	Host string `json:"host"`
	// RepoPath is the origin repository path, e.g. "owner/name" or "group/sub/name".
	RepoPath string `json:"repoPath"`
	WebURL   string `json:"webUrl,omitempty"`
	// CLIInstalled reports whether the forge's CLI (gh, glab, tea) is on the daemon's PATH.
	CLIInstalled bool `json:"cliInstalled"`
	// SignedIn reports whether the CLI has an account for Host, nil when the daemon cannot tell.
	SignedIn *bool `json:"signedIn,omitempty"`
}

// NeedsSignIn reports that the forge's CLI is known to have no account for the host.
func (f ForgeInfo) NeedsSignIn() bool { return f.CLIInstalled && f.SignedIn != nil && !*f.SignedIn }

// ForgeAccounts is what the daemon's GitHub CLI can reach.
type ForgeAccounts struct {
	CLIInstalled bool           `json:"cliInstalled"`
	Accounts     []ForgeAccount `json:"accounts,omitempty"`
}

// ForgeAccount says whether the CLI has an account for one host; SignedIn is nil when the daemon cannot tell.
type ForgeAccount struct {
	Host     string `json:"host"`
	SignedIn *bool  `json:"signedIn,omitempty"`
}

// IssueURL builds the web URL of an issue on this forge.
func (f ForgeInfo) IssueURL(number int) string {
	return f.itemURL(LookupForgeDefinition(f.ID).IssuePath, number)
}

// ChangeRequestURL builds the web URL of a change request on this forge.
func (f ForgeInfo) ChangeRequestURL(number int) string {
	return f.itemURL(LookupForgeDefinition(f.ID).ChangeRequestPath, number)
}

func (f ForgeInfo) itemURL(infix string, number int) string {
	if f.Host == "" || f.RepoPath == "" || infix == "" || number <= 0 {
		return ""
	}
	return "https://" + f.Host + "/" + f.RepoPath + infix + strconv.Itoa(number)
}

// ForgeRef is an issue or change-request reference recognized in free text.
type ForgeRef struct {
	Kind   string `json:"kind"`
	Number int    `json:"number"`
}

// ExtractForgeRefs finds issue and change-request URLs that belong to the forge repository in text, in order of first appearance and without duplicates. Like Paseo's composer auto-attach (packages/app/src/git/forge-refs.ts) it only recognizes pasted web URLs of the current repository, never bare "#N" shorthand.
func ExtractForgeRefs(text string, forge *ForgeInfo) []ForgeRef {
	if forge == nil || forge.Host == "" || forge.RepoPath == "" || (!strings.Contains(text, "http://") && !strings.Contains(text, "https://")) {
		return nil
	}
	def := LookupForgeDefinition(forge.ID)
	normHost := NormalizeForgeHost(forge.Host)
	isCloudHost := false
	for _, h := range def.CloudHosts {
		if NormalizeForgeHost(h) == normHost {
			isCloudHost = true
			break
		}
	}
	type pathRule struct{ kind, prefix string }
	var rules [2]pathRule
	nRules := 0
	if def.ChangeRequestPath != "" {
		rules[nRules] = pathRule{ForgeItemChangeRequest, "/" + forge.RepoPath + def.ChangeRequestPath}
		nRules++
	}
	if def.IssuePath != "" {
		rules[nRules] = pathRule{ForgeItemIssue, "/" + forge.RepoPath + def.IssuePath}
		nRules++
	}
	var refs []ForgeRef
	var seen map[ForgeRef]bool
	n := len(text)
	for i := 0; i < n; {
		if _, sp, sz := nextSpaceOrLen(text, i); sp {
			i += sz
			continue
		}
		fStart := i
		for i < n {
			_, sp, sz := nextSpaceOrLen(text, i)
			if sp {
				break
			}
			i += sz
		}
		field := text[fStart:i]
		start := strings.Index(field, "http://")
		if idx := strings.Index(field, "https://"); idx >= 0 && (start < 0 || idx < start) {
			start = idx
		}
		if start < 0 {
			continue
		}
		raw := strings.TrimRight(field[start:], ".,;:!)]>\"'`")
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		uHost := NormalizeForgeHost(u.Hostname())
		hostOK := uHost == normHost
		if !hostOK && isCloudHost {
			for _, alias := range def.CloudHosts {
				if NormalizeForgeHost(alias) == uHost {
					hostOK = true
					break
				}
			}
		}
		if !hostOK {
			continue
		}
		for r := range nRules {
			prefix := rules[r].prefix
			if len(u.Path) <= len(prefix) || !strings.EqualFold(u.Path[:len(prefix)], prefix) {
				continue
			}
			rest := u.Path[len(prefix):]
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				rest = rest[:slash]
			}
			num, err := strconv.Atoi(rest)
			if err != nil || num <= 0 {
				continue
			}
			ref := ForgeRef{Kind: rules[r].kind, Number: num}
			if seen != nil {
				if !seen[ref] {
					seen[ref] = true
					refs = append(refs, ref)
				}
			} else {
				dup := false
				for j := range refs {
					if refs[j] == ref {
						dup = true
						break
					}
				}
				if !dup {
					refs = append(refs, ref)
					if len(refs) == 16 {
						seen = make(map[ForgeRef]bool, 32)
						for j := range refs {
							seen[refs[j]] = true
						}
					}
				}
			}
			break
		}
	}
	return refs
}

// ForgeItem is an issue or change request returned by forge search and lookup.
type ForgeItem struct {
	Kind        string   `json:"kind"` // ForgeItemIssue | ForgeItemChangeRequest
	Forge       string   `json:"forge"`
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	Body        string   `json:"body,omitempty"`
	URL         string   `json:"url"`
	State       string   `json:"state,omitempty"`
	ProjectPath string   `json:"projectPath,omitempty"`
	BaseBranch  string   `json:"baseBranch,omitempty"`
	HeadBranch  string   `json:"headBranch,omitempty"`
	Labels      []string `json:"labels,omitempty"`
}

// Issue is the item as the lists of issues give it.
func (it ForgeItem) Issue() ForgeIssue {
	return ForgeIssue{Provider: it.Forge, Number: it.Number, Title: it.Title, Body: it.Body, State: it.State, URL: it.URL, Labels: it.Labels}
}

// Attachment converts the item into a prompt attachment.
func (it ForgeItem) Attachment() SessionAttachment {
	t := AttachmentForgeIssue
	if it.Kind == ForgeItemChangeRequest {
		t = AttachmentForgeChangeRequest
	}
	return SessionAttachment{
		Type:        t,
		Name:        it.Title,
		MimeType:    "application/kaji-" + strings.ReplaceAll(t, "_", "-"),
		Data:        it.Body,
		Forge:       it.Forge,
		Number:      it.Number,
		URL:         it.URL,
		ProjectPath: it.ProjectPath,
		BaseBranch:  it.BaseBranch,
		HeadBranch:  it.HeadBranch,
	}
}

// ForgeItemLabel formats a short label such as "GitLab MR !12" or "GitHub Issue #4".
func ForgeItemLabel(forge, kind string, number int) string {
	def := LookupForgeDefinition(forge)
	if kind == ForgeItemChangeRequest || kind == AttachmentForgeChangeRequest {
		return def.DisplayName + " " + def.ChangeRequestAbbrev + " " + def.ChangeRequestPrefix + strconv.Itoa(number)
	}
	return def.DisplayName + " Issue " + def.IssuePrefix + strconv.Itoa(number)
}

// RenderForgeAttachment renders a forge attachment as prompt text, matching Paseo's renderPromptAttachmentAsText (packages/server/src/server/agent/prompt-attachments.ts).
func RenderForgeAttachment(a SessionAttachment) string {
	var b strings.Builder
	b.WriteString(ForgeItemLabel(a.Forge, a.Type, a.Number))
	b.WriteString(": ")
	b.WriteString(a.Name)
	b.WriteString("\n")
	b.WriteString(a.URL)
	if a.ProjectPath != "" {
		b.WriteString("\nProject: " + a.ProjectPath)
	}
	if a.BaseBranch != "" {
		b.WriteString("\nBase: " + a.BaseBranch)
	}
	if a.HeadBranch != "" {
		b.WriteString("\nHead: " + a.HeadBranch)
	}
	if strings.TrimSpace(a.Data) != "" {
		b.WriteString("\n\n" + a.Data)
	}
	return b.String()
}

// IsForgeAttachment reports whether a carries a forge issue or change request.
func IsForgeAttachment(a SessionAttachment) bool {
	return a.Type == AttachmentForgeIssue || a.Type == AttachmentForgeChangeRequest
}

// ForgeInfoRequest asks for the forge hosting cwd's origin remote.
type ForgeInfoRequest struct {
	Cwd string `json:"cwd"`
}

// ForgeSearchRequest searches open issues and change requests of cwd's forge repository. An empty Kinds means both.
type ForgeSearchRequest struct {
	Cwd   string   `json:"cwd"`
	Query string   `json:"query,omitempty"`
	Limit int      `json:"limit,omitempty"`
	Kinds []string `json:"kinds,omitempty"`
}

// ForgeItemRequest fetches one issue or change request by number.
type ForgeItemRequest struct {
	Cwd    string `json:"cwd"`
	Kind   string `json:"kind"`
	Number int    `json:"number"`
}

// ForgeAutoMergeRequest enables or disables auto-merge for a change request.
type ForgeAutoMergeRequest struct {
	Cwd     string `json:"cwd"`
	Number  int    `json:"number"`
	Method  string `json:"method,omitempty"` // "merge" | "squash" | "rebase"; default "squash"
	Enabled bool   `json:"enabled"`
}
