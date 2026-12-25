package state

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Prompt links (kaji://new?prompt=…, kaji://h/<serverId>/session/<sessionId>?prompt=…), ported from T3 Code docs/user/prompt-links.md and packages/shared/src/promptLinks.ts ---

// PromptLinkMaxChars caps a linked prompt, in characters; a longer one is refused rather than cut.
const PromptLinkMaxChars = 8000

// Prompt link errors, each shown to the user as a notice.
var (
	ErrPromptLinkTooLong    = errors.New("prompt link: prompt too long")
	ErrPromptLinkOnlyHidden = errors.New("prompt link: prompt holds only hidden characters")
	ErrPromptLinkRepo       = errors.New("prompt link: unreadable repository")
)

// PromptLink is a link that opens a prefilled draft. It never sends the prompt and never changes the permission mode, branch or worktree. With SessionID set it prefills that session's composer on ServerID; otherwise it opens a new-session draft in the most recent project matching Repo (owner/name), with Provider and Model when they are available.
type PromptLink struct {
	Prompt    string
	Repo      string
	Provider  string
	Model     string
	ServerID  string
	SessionID string
	// Hidden counts the invisible characters stripped from the prompt.
	Hidden int
}

// hiddenPromptChars are characters a person reviewing a prompt cannot see but a model reads: controls, zero-width and joiner characters, bidi controls, variation selectors and the tag block (T3 Code HIDDEN_CHARACTERS).
var hiddenPromptChars = regexp.MustCompile(`[\x{0000}-\x{0008}\x{000B}\x{000C}\x{000E}-\x{001F}\x{007F}-\x{009F}\x{00AD}\x{034F}\x{061C}\x{115F}\x{1160}\x{17B4}\x{17B5}\x{180B}-\x{180F}\x{200B}\x{200C}\x{200E}\x{200F}\x{202A}-\x{202E}\x{2060}-\x{206F}\x{3164}\x{FE00}-\x{FE0D}\x{FEFF}\x{FFA0}\x{FFF0}-\x{FFFB}\x{1BCA0}-\x{1BCA3}\x{1D173}-\x{1D17A}\x{E0000}-\x{E0FFF}]`)

var promptLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n")

func isEmojiPart(r rune) bool {
	return (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2190 && r <= 0x2BFF) || r == 0xFE0F
}

// SanitizeLinkedPrompt strips the hidden characters of a linked prompt and reports how many it removed. A zero-width joiner stays only between two emoji parts, where it draws one emoji.
func SanitizeLinkedPrompt(raw string) (text string, hidden int) {
	cleaned := hiddenPromptChars.ReplaceAllStringFunc(promptLineBreaks.Replace(raw), func(m string) string {
		hidden++
		return ""
	})
	runes := []rune(cleaned)
	var b strings.Builder
	b.Grow(len(cleaned))
	for i, r := range runes {
		if r == '\u200D' && (i == 0 || i == len(runes)-1 || !isEmojiPart(runes[i-1]) || !isEmojiPart(runes[i+1])) {
			hidden++
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String()), hidden
}

var (
	repoOwnerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	repoNamePattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ParseRepoRef reads a repository as owner/name from "owner/name", a web URL such as https://github.com/owner/name/pull/3, or a git remote (https or scp-like ssh); ok is false for anything else.
func ParseRepoRef(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	path, exact := raw, true
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", false
		}
		path, exact = u.Path, false
	} else if at, colon := strings.Index(raw, "@"), strings.Index(raw, ":"); at >= 0 && colon > at {
		path, exact = raw[colon+1:], false
	}
	var segs []string
	for _, seg := range strings.Split(path, "/") {
		if seg != "" {
			segs = append(segs, seg)
		}
	}
	if len(segs) < 2 || (exact && len(segs) != 2) {
		return "", false
	}
	owner, name := segs[0], strings.TrimSuffix(segs[1], ".git")
	if !repoOwnerPattern.MatchString(owner) || !repoNamePattern.MatchString(name) {
		return "", false
	}
	return owner + "/" + name, true
}

// ParsePromptLink parses kaji://new?prompt=&repo=&provider=&model= and kaji://h/<serverId>/session/<sessionId>?prompt=. It returns nil and no error for a link that is not a prompt link, and an error for a prompt link it refuses.
func ParsePromptLink(raw string) (*PromptLink, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "kaji" || u.User != nil || u.Port() != "" || u.Fragment != "" {
		return nil, nil
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, nil
	}
	var link PromptLink
	switch {
	case u.Host == "new" && strings.Trim(u.Path, "/") == "":
		if r := q.Get("repo"); strings.TrimSpace(r) != "" {
			repo, ok := ParseRepoRef(r)
			if !ok {
				return nil, ErrPromptLinkRepo
			}
			link.Repo = repo
		}
		link.Provider = strings.TrimSpace(q.Get("provider"))
		link.Model = strings.TrimSpace(q.Get("model"))
	case u.Host == "h" && q.Has("prompt"):
		sessionLink := ParseSessionDeepLink((&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String())
		if sessionLink == nil {
			return nil, nil
		}
		link.ServerID, link.SessionID = sessionLink.ServerID, sessionLink.SessionID
	default:
		return nil, nil
	}
	if raw := q.Get("prompt"); raw != "" {
		if utf8.RuneCountInString(raw) > PromptLinkMaxChars {
			return nil, ErrPromptLinkTooLong
		}
		link.Prompt, link.Hidden = SanitizeLinkedPrompt(raw)
		if link.Prompt == "" && link.Hidden > 0 {
			return nil, ErrPromptLinkOnlyHidden
		}
	}
	if link.SessionID != "" && link.Prompt == "" {
		return nil, nil
	}
	return &link, nil
}

// BuildPromptLink returns the link that opens l: the session form when it names a session, else the new-session form.
func BuildPromptLink(l PromptLink) string {
	if l.SessionID != "" {
		return BuildSessionDeepLink(l.ServerID, l.SessionID) + "?" + url.Values{"prompt": {l.Prompt}}.Encode()
	}
	q := url.Values{}
	if l.Prompt != "" {
		q.Set("prompt", l.Prompt)
	}
	if l.Repo != "" {
		q.Set("repo", l.Repo)
	}
	if l.Provider != "" {
		q.Set("provider", l.Provider)
	}
	if l.Model != "" {
		q.Set("model", l.Model)
	}
	if len(q) == 0 {
		return "kaji://new"
	}
	return "kaji://new?" + q.Encode()
}

// PromptLinkErrorText words a refused prompt link for a notice.
func PromptLinkErrorText(cx *core.Scope, err error) string {
	switch {
	case errors.Is(err, ErrPromptLinkTooLong):
		return locales.PromptLinkTooLong(cx, strconv.Itoa(PromptLinkMaxChars))
	case errors.Is(err, ErrPromptLinkOnlyHidden):
		return locales.PromptLinkOnlyHidden(cx)
	case errors.Is(err, ErrPromptLinkRepo):
		return locales.PromptLinkBadRepo(cx)
	}
	return err.Error()
}

// projectRepo returns a project's origin repository as owner/name, or "".
func projectRepo(p protocol.Project) string {
	repo, _ := ParseRepoRef(p.RemoteURL)
	return repo
}

// pickPromptLinkWorkspace chooses where a new-session prompt link opens. Without a repository it is the selected workspace, else the most recently updated one; with one it is the most recently updated workspace of a project whose origin is that repository. project is the matching project when it has no open workspace yet.
func pickPromptLinkWorkspace(repo, selectedWS string, projects []protocol.Project, workspaces []protocol.Workspace) (ws *protocol.Workspace, project *protocol.Project) {
	matches := func(w protocol.Workspace) bool { return true }
	if repo != "" {
		var hits []protocol.Project
		for _, p := range projects {
			if strings.EqualFold(projectRepo(p), repo) {
				hits = append(hits, p)
			}
		}
		if len(hits) == 0 {
			return nil, nil
		}
		matches = func(w protocol.Workspace) bool {
			for _, p := range hits {
				if (w.ProjectID != "" && w.ProjectID == p.ID) || sameDir(w.Cwd, p.Path) {
					return true
				}
			}
			return false
		}
		recent := hits[0]
		for _, p := range hits[1:] {
			if p.UpdatedAt.After(recent.UpdatedAt) {
				recent = p
			}
		}
		project = &recent
	}
	var best *protocol.Workspace
	for i := range workspaces {
		w := workspaces[i]
		if w.Archived || !matches(w) {
			continue
		}
		if repo == "" && w.ID == selectedWS {
			return &w, nil
		}
		if best == nil || w.UpdatedAt.After(best.UpdatedAt) {
			best = &w
		}
	}
	if best != nil {
		return best, nil
	}
	return nil, project
}

// OpenPromptLink opens a prompt link's draft: the session's composer for a session link, else a new-session draft in the matching project. It asks before replacing a draft that holds other text.
func (s *AppState) OpenPromptLink(l PromptLink) {
	if l.Hidden > 0 {
		s.Toasts.Show(uiWarning(locales.PromptLinkHiddenStripped(s.Scope, l.Hidden)))
	}
	if l.SessionID != "" {
		s.OpenSessionDeepLink(SessionDeepLink{ServerID: l.ServerID, SessionID: l.SessionID})
		// The draft belongs to the link's host, which OpenSessionDeepLink may still be connecting to.
		key := s.Chat.SessionDraftKey(l.SessionID)
		for _, h := range s.Hosts.GetUntracked() {
			if h.ID == l.ServerID {
				key = hostDraftKey(h.ID, "session:"+l.SessionID)
				break
			}
		}
		s.Chat.OfferDraft(key, ComposerDraftEntry{Text: l.Prompt}, "")
		return
	}
	go func() {
		cl := s.WaitClient(15 * time.Second)
		if cl == nil {
			s.Scope.Post(func() { s.NotifyError(locales.DaemonNotConnected(s.Scope)) })
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		projects, perr := cl.ListProjects(ctx)
		workspaces, werr := cl.ListWorkspaces(ctx, false)
		s.Scope.Post(func() {
			if perr != nil || werr != nil {
				s.NotifyError(errors.Join(perr, werr).Error())
				return
			}
			ws, project := pickPromptLinkWorkspace(l.Repo, s.SelectedWorkspaceID.GetUntracked(), projects, workspaces)
			switch {
			case ws != nil:
				s.applyPromptLink(l, *ws)
				return
			case project != nil:
				// The project has no open workspace: open one, and the draft follows once it arrives.
				s.OpenProjectPath(project.Path)
			case l.Repo != "":
				s.Shell.AddProjectRepo.Set(l.Repo)
				s.Shell.AddProjectTab.Set(AddProjectClone)
				s.Shell.AddProjectOpen.Set(true)
				s.NotifyInfo(locales.PromptLinkAddProject(s.Scope, l.Repo))
			default:
				s.NotifyError(locales.PromptLinkNoWorkspace(s.Scope))
				return
			}
			link := l
			s.Chat.pendingLink.Set(&link)
		})
	}()
}

// WatchPendingPromptLinks opens a prompt link that waits for its project as soon as a workspace of that project appears.
func (s *AppState) WatchPendingPromptLinks(cx *core.Scope) {
	cx.Effect(func() {
		l := s.Chat.pendingLink.Get()
		projects := s.Projects.Get()
		workspaces := s.Workspaces.Get()
		if l == nil {
			return
		}
		cx.Untrack(func() {
			if ws, _ := pickPromptLinkWorkspace(l.Repo, s.SelectedWorkspaceID.GetUntracked(), projects, workspaces); ws != nil {
				s.Chat.pendingLink.Set(nil)
				s.applyPromptLink(*l, *ws)
			}
		})
	})
}

// applyPromptLink opens ws on a new-session draft with the link's provider and model, falling back with a notice to what is configured, and offers the prompt as the draft.
func (s *AppState) applyPromptLink(l PromptLink, ws protocol.Workspace) {
	s.ActiveNav.Set(NavWorkspace)
	if s.SelectedWorkspaceID.GetUntracked() != ws.ID {
		s.SelectWorkspace(ws.ID)
	}
	s.ActivePane.Set(PaneChat)
	s.StartNewSessionDraft()
	if l.Provider != "" {
		p := s.ProviderByID(l.Provider)
		if p == nil || !p.Enabled || p.Status == protocol.ProviderStatusUnavailable {
			s.Toasts.Show(uiWarning(locales.PromptLinkProviderFallback(s.Scope, l.Provider, s.ComposerProvider.GetUntracked())))
		} else if p.Provider != s.ComposerProvider.GetUntracked() {
			s.SelectComposerProvider(p.Provider)
		}
	}
	if l.Model != "" {
		if model := s.findComposerModel(l.Model); model == "" {
			s.Toasts.Show(uiWarning(locales.PromptLinkModelFallback(s.Scope, l.Model)))
		} else if model != s.ComposerModel.GetUntracked() {
			s.SelectComposerModel(model)
		}
	}
	if l.Prompt != "" {
		s.Chat.OfferDraft(s.Chat.NewSessionDraftKey(ws.ID), ComposerDraftEntry{Text: l.Prompt}, "")
	}
}

// findComposerModel returns the ID of the composer provider's model with ID or label name, or "".
func (s *AppState) findComposerModel(name string) string {
	p := s.ComposerProviderEntry()
	if p == nil {
		return ""
	}
	for _, m := range p.Models {
		if strings.EqualFold(m.ID, name) || strings.EqualFold(m.Label, name) {
			return m.ID
		}
	}
	return ""
}

// ComposerPromptLink returns a new-session prompt link for the composer's text with the selected workspace's repository and the composer's provider and model, or "" for an empty composer.
func (s *AppState) ComposerPromptLink() string {
	text := strings.TrimSpace(s.ComposerDraft.GetUntracked())
	if text == "" {
		return ""
	}
	return BuildPromptLink(PromptLink{Prompt: text, Repo: s.workspaceRepo(s.SelectedWorkspaceID.GetUntracked()), Provider: s.ComposerProvider.GetUntracked(), Model: s.ComposerModel.GetUntracked()})
}

// MessagePromptLink returns a new-session prompt link for a prompt a session was sent, with the session's repository, provider and model.
func (s *AppState) MessagePromptLink(sessionID, text string) string {
	l := PromptLink{Prompt: strings.TrimSpace(text)}
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID == sessionID {
			l.Repo, l.Provider, l.Model = s.workspaceRepo(a.WorkspaceID), a.Provider, a.Model
			break
		}
	}
	return BuildPromptLink(l)
}

// workspaceRepo returns the origin repository (owner/name) of a workspace's project, or "".
func (s *AppState) workspaceRepo(wsID string) string {
	var ws *protocol.Workspace
	for _, w := range s.Workspaces.GetUntracked() {
		if w.ID == wsID {
			cp := w
			ws = &cp
			break
		}
	}
	if ws == nil {
		return ""
	}
	for _, p := range s.Projects.GetUntracked() {
		if (ws.ProjectID != "" && p.ID == ws.ProjectID) || sameDir(ws.Cwd, p.Path) {
			return projectRepo(p)
		}
	}
	return ""
}
