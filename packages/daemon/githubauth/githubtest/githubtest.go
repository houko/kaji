// Package githubtest is a GitHub for tests: the device flow, the API calls Kaji makes, and private repositories that git clones over HTTP.
package githubtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	ClientID = "Iv1.kajitest"
	UserCode = "KAJI-1234"
	Login    = "mona"
	// Token is what a sign-in ends with. Tests look for it where it must not be.
	Token = "gho_kajitestsecrettoken"
)

type Repo struct {
	FullName    string `json:"full_name"`
	Description string `json:"description"`
	Private     bool   `json:"private"`
	CloneURL    string `json:"clone_url"`
	PushedAt    string `json:"pushed_at,omitempty"`
}

type Server struct {
	*httptest.Server
	root string

	mu       sync.Mutex
	outcome  string // error code of the next answers, "" grants the token
	repos    []Repo
	revoked  bool
	listed   int
	gitAuths []string
	pulls    pulls
}

// New starts a GitHub on which nobody entered the code yet.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{root: t.TempDir(), outcome: "authorization_pending"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/device/code", s.deviceCode)
	mux.HandleFunc("POST /login/oauth/access_token", s.accessToken)
	mux.HandleFunc("GET /api/user", s.authorized(func(w http.ResponseWriter, _ *http.Request) { reply(w, map[string]any{"login": Login}) }))
	mux.HandleFunc("GET /api/user/repos", s.authorized(s.listRepos))
	s.handlePulls(mux)
	mux.HandleFunc("/", s.git)
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func (s *Server) APIURL() string { return s.URL + "/api/" }

// Approve enters the code.
func (s *Server) Approve() { s.Answer("") }

// Answer has the device flow end with an OAuth error, or with the token for "".
func (s *Server) Answer(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outcome = code
}

// Revoke makes the token worthless.
func (s *Server) Revoke() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoked = true
}

// Listed is how often a page of repositories was asked for.
func (s *Server) Listed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listed
}

// GitLogins are the user names git signed in with.
func (s *Server) GitLogins() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.gitAuths...)
}

// AddRepo lists a private repository without content.
func (s *Server) AddRepo(fullName, description string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repos = append(s.repos, Repo{FullName: fullName, Description: description, Private: true, CloneURL: s.URL + "/" + fullName + ".git", PushedAt: "2026-12-24T10:00:00Z"})
}

// AddGitRepo lists a private repository with one commit on main and returns its folder, which is bare.
func (s *Server) AddGitRepo(t testing.TB, fullName, description string) string {
	t.Helper()
	s.AddRepo(fullName, description)
	dir := filepath.Join(s.root, filepath.FromSlash(fullName)+".git")
	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("# "+fullName+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--bare", "-b", "main", dir},
		{"-C", dir, "config", "http.receivepack", "true"},
		{"init", "--quiet", "-b", "main", seed},
		{"-C", seed, "add", "."},
		{"-C", seed, "-c", "user.name=Mona", "-c", "user.email=mona@example.com", "commit", "--quiet", "-m", "initial"},
		{"-C", seed, "push", "--quiet", dir, "main"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	return dir
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// GitHub reports OAuth errors with status 200.
func (s *Server) deviceCode(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("client_id") != ClientID || r.FormValue("scope") != "repo" {
		reply(w, map[string]any{"error": "device_flow_disabled"})
		return
	}
	reply(w, map[string]any{"device_code": "device-1", "user_code": UserCode, "verification_uri": s.URL + "/login/device", "expires_in": 900, "interval": 1})
}

func (s *Server) accessToken(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	outcome := s.outcome
	s.mu.Unlock()
	switch {
	case r.FormValue("client_id") != ClientID || r.FormValue("device_code") != "device-1":
		reply(w, map[string]any{"error": "incorrect_device_code"})
	case outcome == "unavailable":
		http.Error(w, "unicorn", http.StatusBadGateway)
	case outcome != "":
		reply(w, map[string]any{"error": outcome})
	default:
		reply(w, map[string]any{"access_token": Token, "token_type": "bearer", "scope": "repo"})
	}
}

func (s *Server) authorized(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		revoked := s.revoked
		s.mu.Unlock()
		if revoked || r.Header.Get("Authorization") != "Bearer "+Token {
			w.WriteHeader(http.StatusUnauthorized)
			reply(w, map[string]any{"message": "Bad credentials"})
			return
		}
		next(w, r)
	}
}

func (s *Server) listRepos(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listed++
	page, _ := strconv.Atoi(r.FormValue("page"))
	size, _ := strconv.Atoi(r.FormValue("per_page"))
	page, size = max(page, 1), max(size, 1)
	last := max(1, (len(s.repos)+size-1)/size)
	if page < last {
		w.Header().Set("Link", fmt.Sprintf(`<%sapi/user/repos?page=%d>; rel="next", <%sapi/user/repos?page=%d>; rel="last"`, s.URL+"/", page+1, s.URL+"/", last))
	}
	from := min((page-1)*size, len(s.repos))
	reply(w, append([]Repo{}, s.repos[from:min(from+size, len(s.repos))]...))
}

// git serves the repositories to whoever brings the token, and says of them what GitHub says to others.
func (s *Server) git(w http.ResponseWriter, r *http.Request) {
	user, password, ok := r.BasicAuth()
	s.mu.Lock()
	if ok {
		s.gitAuths = append(s.gitAuths, user)
	}
	revoked := s.revoked
	s.mu.Unlock()
	if !ok || password != Token || revoked {
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
		http.Error(w, "Repository not found.", http.StatusUnauthorized)
		return
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var stderr bytes.Buffer
	(&cgi.Handler{
		Path: bin, Args: []string{"http-backend"}, Dir: s.root, Stderr: &stderr,
		Env: []string{"GIT_PROJECT_ROOT=" + s.root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + user},
	}).ServeHTTP(w, r)
}
