package githubauth

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/oauth2"
)

type memStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memStore) Get(k string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok, nil
}

func (s *memStore) Set(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

func (s *memStore) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, k)
	return nil
}

func newService(t *testing.T, gh *githubtest.Server, clientID string) (*Service, *memStore) {
	st := &memStore{m: map[string]string{}}
	s := New(Options{Store: st, ClientID: func() string { return clientID }, WebURL: gh.URL, APIURL: gh.APIURL()})
	t.Cleanup(func() { s.Cancel() })
	return s, st
}

// settled waits until no sign-in is pending.
func settled(t *testing.T, s *Service) protocol.GitHubStatus {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		st, err := s.Status()
		if err != nil {
			t.Fatal(err)
		}
		if st.Pending == nil {
			return st
		}
	}
	t.Fatal("the sign-in is still pending")
	return protocol.GitHubStatus{}
}

func signedIn(t *testing.T, gh *githubtest.Server) (*Service, *memStore) {
	t.Helper()
	s, st := newService(t, gh, githubtest.ClientID)
	gh.Approve()
	if _, err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, s); !got.Connected {
		t.Fatalf("not signed in: %+v", got)
	}
	return s, st
}

// slowStore runs during after it read a value.
type slowStore struct {
	*memStore
	during func()
}

func (s slowStore) Get(k string) (string, bool, error) {
	v, ok, err := s.memStore.Get(k)
	s.during()
	return v, ok, err
}

func TestStatusWhileTheSignInEnds(t *testing.T) {
	s, st := newService(t, githubtest.New(t), githubtest.ClientID)
	s.pending = &flow{cancel: func() {}}
	s.opts.Store = slowStore{st, func() {
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			s.mu.Lock()
			defer s.mu.Unlock()
			s.pending = nil
			if err := s.save(stored{Token: &oauth2.Token{AccessToken: githubtest.Token}, Login: githubtest.Login}); err != nil {
				t.Error(err)
			}
		}()
		select {
		case <-ended:
		case <-time.After(100 * time.Millisecond):
		}
	}}
	if got, err := s.Status(); err != nil || got.Pending == nil && !got.Connected {
		t.Fatalf("neither waiting nor signed in: %+v, %v", got, err)
	}
}

func TestSignIn(t *testing.T) {
	gh := githubtest.New(t)
	s, _ := newService(t, gh, githubtest.ClientID)
	if _, err := s.Token(t.Context()); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("token before the sign-in: %v", err)
	}
	// GitHub being away for a moment does not end the wait.
	gh.Answer("unavailable")
	code, err := s.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if code.UserCode != githubtest.UserCode || code.VerificationURL != gh.URL+"/login/device" || time.Until(code.ExpiresAt) < 10*time.Minute {
		t.Fatalf("code: %+v", code)
	}
	if st, _ := s.Status(); st.Pending == nil || st.Connected || !s.Pending() {
		t.Fatalf("while the code waits: %+v", st)
	}
	time.Sleep(1500 * time.Millisecond)
	gh.Approve()
	st := settled(t, s)
	if !st.Connected || st.Login != githubtest.Login || st.Error != "" || !strings.HasSuffix(st.AccessURL, "/settings/connections/applications/"+githubtest.ClientID) {
		t.Fatalf("after the sign-in: %+v", st)
	}
	if tok, err := s.Token(t.Context()); err != nil || tok != githubtest.Token {
		t.Fatalf("token %q, %v", tok, err)
	}
	if err := s.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Status(); st.Connected {
		t.Fatal("still signed in")
	}
}

func TestSignInThatDoesNotFinish(t *testing.T) {
	gh := githubtest.New(t)
	for code, want := range map[string]string{"access_denied": "refused on GitHub", "expired_token": "expired"} {
		s, _ := newService(t, gh, githubtest.ClientID)
		gh.Answer(code)
		if _, err := s.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		if st := settled(t, s); st.Connected || !strings.Contains(st.Error, want) {
			t.Errorf("%s: %+v", code, st)
		}
	}

	s, _ := newService(t, gh, "")
	if _, err := s.Start(t.Context()); !errors.Is(err, ErrNoClientID) {
		t.Errorf("without a client ID: %v", err)
	}
	s, _ = newService(t, gh, "wrong")
	if _, err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "device flow is enabled") {
		t.Errorf("with a wrong client ID: %v", err)
	}
}

func TestCancelledSignInStoresNothing(t *testing.T) {
	gh := githubtest.New(t)
	s, st := newService(t, gh, githubtest.ClientID)
	if _, err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := s.pending
	if !s.Cancel() || s.Cancel() {
		t.Fatal("cancel did not end exactly one sign-in")
	}
	gh.Approve()
	<-f.done
	if got, _ := s.Status(); got.Connected || got.Error != "" || len(st.m) != 0 {
		t.Fatalf("after cancelling: %+v", got)
	}
}

func TestRepos(t *testing.T) {
	gh := githubtest.New(t)
	for i := range 230 {
		gh.AddRepo(fmt.Sprintf("mona/repo-%03d", i), "")
	}
	gh.AddRepo("acme/Shop", "The web store")
	s, _ := signedIn(t, gh)
	all, err := s.Repos(t.Context(), protocol.GitHubRepoListRequest{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 231 || len(all.Repos) != 5 || all.Repos[0].FullName != "mona/repo-000" || !all.Repos[0].Private {
		t.Fatalf("all: %d of %d", len(all.Repos), all.Total)
	}
	found, err := s.Repos(t.Context(), protocol.GitHubRepoListRequest{Query: "STORE acme"})
	if err != nil || found.Total != 1 || found.Repos[0].FullName != "acme/Shop" {
		t.Fatalf("search: %+v, %v", found, err)
	}
	if n := gh.Listed(); n != 3 {
		t.Errorf("%d pages were asked for, want 3 once", n)
	}

	gh.Revoke()
	if _, err := s.Repos(t.Context(), protocol.GitHubRepoListRequest{Refresh: true}); err == nil || !strings.Contains(err.Error(), "sign in again") {
		t.Fatalf("with a revoked token: %v", err)
	}
	if st, _ := s.Status(); st.Connected || st.Error == "" {
		t.Fatalf("after the token was revoked: %+v", st)
	}
	if _, err := s.Repos(t.Context(), protocol.GitHubRepoListRequest{}); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("the list outlived the sign-in: %v", err)
	}
}

// A GitHub App's token expires. The fake has no refresh grant, so it refuses to renew one.
func TestExpiredTokenThatCannotBeRenewed(t *testing.T) {
	gh := githubtest.New(t)
	s, _ := newService(t, gh, githubtest.ClientID)
	if err := s.save(stored{Token: &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: time.Now().Add(-time.Hour)}, ClientID: githubtest.ClientID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Token(t.Context()); !errors.Is(err, errSignInAgain) {
		t.Fatalf("token: %v", err)
	}
	if st, _ := s.Status(); st.Connected {
		t.Fatal("still signed in")
	}
}
