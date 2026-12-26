// Package githubauth signs the daemon in to GitHub with OAuth's device flow, keeps the token and lists the repositories it reaches.
package githubauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/oauth2"
	"golang.org/x/sync/errgroup"
)

const (
	// WebURL is GitHub's own address, below which OAuth and git answer.
	WebURL = "https://github.com"

	secretKey = "github_oauth"
	// reposFresh is how long a list of repositories answers searches, so typing one does not ask GitHub for each letter.
	reposFresh   = time.Minute
	repoPageSize = 100
	// maxRepoPages bounds the list at 5000 repositories, the last pushed first.
	maxRepoPages = 50
	httpTimeout  = 30 * time.Second
	defaultLimit = 100
)

// DefaultClientID is the OAuth app a release of Kaji signs in with, set by the linker. A build without one needs protocol.ProjectsConfig.GitHubClientID.
var DefaultClientID = ""

var (
	ErrNotConnected = errors.New("the daemon is not signed in to GitHub: sign in with kaji project github login, or in the Add project dialog")
	ErrNoClientID   = errors.New("this build of Kaji has no GitHub OAuth app: create one at https://github.com/settings/developers with device flow enabled, and pass its client ID once with kaji project github login --client-id")
	errSignInAgain  = errors.New("GitHub no longer accepts the daemon's sign-in, so it was removed: sign in again")
)

// Store keeps the token where neither a client nor a session can read it.
type Store interface {
	Get(key string) (string, bool, error)
	Set(key, value string) error
	Delete(key string) error
}

type Options struct {
	Store Store
	// ClientID is the configured OAuth app, "" for DefaultClientID.
	ClientID func() string
	Log      *slog.Logger
	// WebURL and APIURL replace GitHub (tests).
	WebURL string
	APIURL string
}

// Service is the daemon's one GitHub sign-in.
type Service struct {
	opts Options

	mu      sync.Mutex
	pending *flow
	lastErr string
	repos   []protocol.ForgeRepoSummary
	reposAt time.Time

	// tokenMu makes readers of an expired token wait for the one that renews it: GitHub accepts a refresh token once.
	tokenMu sync.Mutex
	listMu  sync.Mutex
}

type flow struct {
	code   protocol.GitHubDeviceCode
	cancel context.CancelFunc
	done   chan struct{}
}

type stored struct {
	Token    *oauth2.Token `json:"token"`
	Login    string        `json:"login"`
	ClientID string        `json:"clientId"`
}

func New(o Options) *Service {
	if o.WebURL == "" {
		o.WebURL = WebURL
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	o.WebURL = strings.TrimSuffix(o.WebURL, "/")
	return &Service{opts: o}
}

// WebURL is the address that the token is for.
func (s *Service) WebURL() string { return s.opts.WebURL }

func (s *Service) clientID() string {
	if s.opts.ClientID != nil {
		if id := strings.TrimSpace(s.opts.ClientID()); id != "" {
			return id
		}
	}
	return DefaultClientID
}

func (s *Service) oauth(clientID string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: clientID,
		// GitHub has no narrower scope for private repositories.
		Scopes: []string{"repo"},
		Endpoint: oauth2.Endpoint{
			DeviceAuthURL: s.opts.WebURL + "/login/device/code",
			TokenURL:      s.opts.WebURL + "/login/oauth/access_token",
			AuthStyle:     oauth2.AuthStyleInParams,
		},
	}
}

// httpContext bounds the requests of the oauth2 package, which has no limit of its own.
func httpContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: httpTimeout})
}

func (s *Service) api(token string) (*github.Client, error) {
	opts := []github.ClientOptionsFunc{github.WithTimeout(httpTimeout), github.WithAuthToken(token)}
	if s.opts.APIURL != "" {
		opts = append(opts, github.WithURLs(&s.opts.APIURL, nil))
	}
	return github.NewClient(opts...)
}

func (s *Service) load() (*stored, error) {
	raw, ok, err := s.opts.Store.Get(secretKey)
	if err != nil || !ok || raw == "" {
		return nil, err
	}
	var v stored
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, fmt.Errorf("the stored GitHub sign-in cannot be read: %w", err)
	}
	if v.Token == nil || v.Token.AccessToken == "" {
		return nil, nil
	}
	return &v, nil
}

func (s *Service) save(v stored) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.opts.Store.Set(secretKey, string(b))
}

func (s *Service) Status() (protocol.GitHubStatus, error) {
	// Read under the lock that a sign-in ends under: with the token read before it, one that ends in between would look cancelled.
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.load()
	if err != nil {
		return protocol.GitHubStatus{}, err
	}
	st := protocol.GitHubStatus{ClientID: s.clientID(), Error: s.lastErr}
	if v != nil {
		st.Connected, st.Login = true, v.Login
		st.AccessURL = s.opts.WebURL + "/settings/connections/applications/" + url.PathEscape(v.ClientID)
	}
	if s.pending != nil {
		code := s.pending.code
		st.Pending = &code
	}
	return st, nil
}

// Start asks GitHub for a code and waits in the background until the user entered it. It replaces a sign-in that still waits; the account signed in so far stays until the new one is there.
func (s *Service) Start(ctx context.Context) (protocol.GitHubDeviceCode, error) {
	id := s.clientID()
	if id == "" {
		return protocol.GitHubDeviceCode{}, ErrNoClientID
	}
	s.Cancel()
	conf := s.oauth(id)
	da, err := conf.DeviceAuth(httpContext(ctx))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && (re.ErrorCode != "" || re.Response != nil && re.Response.StatusCode == http.StatusNotFound) {
			return protocol.GitHubDeviceCode{}, badClientID(id)
		}
		return protocol.GitHubDeviceCode{}, fmt.Errorf("GitHub did not start a sign-in: %w", err)
	}
	// GitHub reports its errors with status 200, which the library reads as an empty answer.
	if da.DeviceCode == "" || da.UserCode == "" {
		return protocol.GitHubDeviceCode{}, badClientID(id)
	}
	if da.Expiry.IsZero() {
		da.Expiry = time.Now().Add(15 * time.Minute)
	}
	fctx, cancel := context.WithDeadline(httpContext(context.WithoutCancel(ctx)), da.Expiry)
	f := &flow{
		code:   protocol.GitHubDeviceCode{UserCode: da.UserCode, VerificationURL: da.VerificationURI, ExpiresAt: da.Expiry.UTC()},
		cancel: cancel,
		done:   make(chan struct{}),
	}
	s.mu.Lock()
	prev := s.pending
	s.pending, s.lastErr = f, ""
	s.mu.Unlock()
	if prev != nil {
		prev.cancel()
	}
	go s.finish(fctx, f, conf, da)
	return f.code, nil
}

func badClientID(id string) error {
	return fmt.Errorf("GitHub refused the client ID %s: check it, and that device flow is enabled for the OAuth app", id)
}

func (s *Service) finish(ctx context.Context, f *flow, conf *oauth2.Config, da *oauth2.DeviceAuthResponse) {
	defer close(f.done)
	defer f.cancel()
	v, err := s.await(ctx, conf, da)
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	// Cancelled or replaced: its outcome is nobody's any more.
	if s.pending != f {
		return
	}
	s.pending = nil
	if err == nil {
		err = s.save(v)
	}
	if err != nil {
		s.lastErr = err.Error()
		s.opts.Log.Warn("the GitHub sign-in did not finish", "err", err)
		return
	}
	s.repos, s.reposAt = nil, time.Time{}
}

func (s *Service) await(ctx context.Context, conf *oauth2.Config, da *oauth2.DeviceAuthResponse) (stored, error) {
	for {
		tok, err := conf.DeviceAccessToken(ctx, da)
		if err == nil {
			api, err := s.api(tok.AccessToken)
			if err != nil {
				return stored{}, err
			}
			user, _, err := api.Users.Get(ctx, "")
			if err != nil {
				return stored{}, fmt.Errorf("GitHub did not say who signed in: %w", err)
			}
			return stored{Token: tok, Login: user.GetLogin(), ClientID: conf.ClientID}, nil
		}
		var re *oauth2.RetrieveError
		refused := errors.As(err, &re) && re.Response != nil && re.Response.StatusCode < 500
		switch {
		case ctx.Err() != nil || refused && re.ErrorCode == "expired_token":
			return stored{}, errors.New("the code expired before it was entered on GitHub")
		case refused && re.ErrorCode == "access_denied":
			return stored{}, errors.New("access was refused on GitHub")
		case refused:
			return stored{}, fmt.Errorf("GitHub refused the sign-in: %w", err)
		}
		// A connection that fails for a moment does not end the wait: DeviceAccessToken sleeps before it asks again.
		s.opts.Log.Info("asking GitHub about a sign-in failed, trying again", "err", err)
	}
}

// Cancel ends a sign-in that waits for the user and reports whether there was one.
func (s *Service) Cancel() bool {
	s.mu.Lock()
	f := s.pending
	s.pending = nil
	s.mu.Unlock()
	if f == nil {
		return false
	}
	f.cancel()
	return true
}

// Pending reports whether a sign-in waits for the user.
func (s *Service) Pending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending != nil
}

// Disconnect deletes the token. GitHub takes an app's access back only on the user's settings page or with the app's secret, which Kaji does not have.
func (s *Service) Disconnect() error {
	s.Cancel()
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	return s.forget("")
}

// forget deletes the token; the caller holds tokenMu.
func (s *Service) forget(why string) error {
	if err := s.opts.Store.Delete(secretKey); err != nil {
		return err
	}
	s.mu.Lock()
	s.repos, s.reposAt, s.lastErr = nil, time.Time{}, why
	s.mu.Unlock()
	return nil
}

// Token is an access token that has not expired, or ErrNotConnected.
func (s *Service) Token(ctx context.Context) (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	v, err := s.load()
	if err != nil {
		return "", err
	}
	if v == nil {
		return "", ErrNotConnected
	}
	// The token of an OAuth app does not expire. That of a GitHub App does, and is renewed here.
	tok, err := s.oauth(v.ClientID).TokenSource(httpContext(ctx), v.Token).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode != "" || v.Token.RefreshToken == "" {
			if err := s.forget(errSignInAgain.Error()); err != nil {
				return "", err
			}
			return "", errSignInAgain
		}
		return "", fmt.Errorf("renewing the GitHub sign-in failed: %w", err)
	}
	if tok.AccessToken != v.Token.AccessToken {
		v.Token = tok
		if err := s.save(*v); err != nil {
			return "", err
		}
	}
	return tok.AccessToken, nil
}

// refused handles an API error: a token GitHub does not accept any more is deleted, unless another one took its place.
func (s *Service) refused(token string, err error) error {
	var re *github.ErrorResponse
	if !errors.As(err, &re) || re.Response == nil || re.Response.StatusCode != http.StatusUnauthorized {
		return err
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	if v, lerr := s.load(); lerr == nil && v != nil && v.Token.AccessToken == token {
		if err := s.forget(errSignInAgain.Error()); err != nil {
			return err
		}
	}
	return errSignInAgain
}

// Repos lists the repositories the user can reach that match the request.
func (s *Service) Repos(ctx context.Context, req protocol.GitHubRepoListRequest) (protocol.GitHubRepoListResponse, error) {
	all, err := s.allRepos(ctx, req.Refresh)
	if err != nil {
		return protocol.GitHubRepoListResponse{}, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	words := strings.Fields(strings.ToLower(req.Query))
	resp := protocol.GitHubRepoListResponse{Repos: []protocol.ForgeRepoSummary{}}
	for _, r := range all {
		if !matches(r, words) {
			continue
		}
		resp.Total++
		if len(resp.Repos) < limit {
			resp.Repos = append(resp.Repos, r)
		}
	}
	return resp, nil
}

func matches(r protocol.ForgeRepoSummary, words []string) bool {
	text := strings.ToLower(r.FullName + "\n" + r.Description)
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// allRepos fetches the whole list, because GitHub's search does not cover what a user can reach only through a team or an invitation.
func (s *Service) allRepos(ctx context.Context, refresh bool) ([]protocol.ForgeRepoSummary, error) {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	token, err := s.Token(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	repos, at := s.repos, s.reposAt
	s.mu.Unlock()
	if !refresh && !at.IsZero() && time.Since(at) < reposFresh {
		return repos, nil
	}
	api, err := s.api(token)
	if err != nil {
		return nil, err
	}
	page := func(ctx context.Context, n int) ([]protocol.ForgeRepoSummary, int, error) {
		list, resp, err := api.Repositories.ListByAuthenticatedUser(ctx, &github.RepositoryListByAuthenticatedUserOptions{
			Sort: "pushed", ListOptions: github.ListOptions{Page: n, PerPage: repoPageSize},
		})
		if err != nil {
			return nil, 0, err
		}
		out := make([]protocol.ForgeRepoSummary, 0, len(list))
		for _, r := range list {
			out = append(out, summary(r))
		}
		return out, resp.LastPage, nil
	}
	first, last, err := page(ctx, 1)
	if err != nil {
		return nil, s.refused(token, err)
	}
	pages := make([][]protocol.ForgeRepoSummary, max(1, min(last, maxRepoPages)))
	pages[0] = first
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(6)
	for i := 1; i < len(pages); i++ {
		g.Go(func() error {
			var err error
			pages[i], _, err = page(gctx, i+1)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, s.refused(token, err)
	}
	seen := make(map[string]bool)
	repos = nil
	for _, p := range pages {
		for _, r := range p {
			// A push between two requests moves a repository onto a page that was read already.
			if !seen[r.FullName] {
				seen[r.FullName] = true
				repos = append(repos, r)
			}
		}
	}
	// A sign-in that ended or changed meanwhile must not leave its list behind.
	if now, err := s.Token(ctx); err != nil || now != token {
		return nil, errors.New("the GitHub sign-in changed while its repositories were listed: try again")
	}
	s.mu.Lock()
	s.repos, s.reposAt = repos, time.Now()
	s.mu.Unlock()
	return repos, nil
}

func summary(r *github.Repository) protocol.ForgeRepoSummary {
	var pushed string
	if t := r.GetPushedAt(); !t.IsZero() {
		pushed = t.UTC().Format(time.RFC3339)
	}
	return protocol.ForgeRepoSummary{
		FullName: r.GetFullName(), Description: r.GetDescription(), HTMLURL: r.GetHTMLURL(), CloneURL: r.GetCloneURL(),
		Private: r.GetPrivate(), DefaultBranch: r.GetDefaultBranch(), Stars: r.GetStargazersCount(), UpdatedAt: pushed,
	}
}
