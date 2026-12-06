package gitremote

import (
	"path/filepath"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in          string
		want        Remote
		owner, repo string
		ok          bool
	}{
		{"https://github.com/acme/rocket.git", Remote{Scheme: "https", Host: "github.com", Path: "acme/rocket"}, "acme", "rocket", true},
		{"https://user@GitHub.com/acme/rocket/", Remote{Scheme: "https", User: "user", Host: "github.com", Path: "acme/rocket"}, "acme", "rocket", true},
		{"http://localhost:3000/team/app", Remote{Scheme: "http", Host: "localhost", Port: "3000", Path: "team/app"}, "team", "app", true},
		{"ssh://git@codeberg.org:2222/acme/rocket.git", Remote{Scheme: "ssh", User: "git", Host: "codeberg.org", Port: "2222", Path: "acme/rocket"}, "acme", "rocket", true},
		{"git+ssh://git@example.com/acme/rocket", Remote{Scheme: "git+ssh", User: "git", Host: "example.com", Path: "acme/rocket"}, "acme", "rocket", true},
		{"git://git.kernel.org/pub/scm/git/git.git", Remote{Scheme: "git", Host: "git.kernel.org", Path: "pub/scm/git/git"}, "pub/scm/git", "git", true},
		{"git@github.com:acme/rocket.git", Remote{Scheme: "ssh", User: "git", Host: "github.com", Path: "acme/rocket", SCP: true}, "acme", "rocket", true},
		{"gitea.corp:team/app.git", Remote{Scheme: "ssh", Host: "gitea.corp", Path: "team/app", SCP: true}, "team", "app", true},
		{"git@gitlab.com:group/sub/proj.git", Remote{Scheme: "ssh", User: "git", Host: "gitlab.com", Path: "group/sub/proj", SCP: true}, "group/sub", "proj", true},
		{"https://gitlab.example.com/group/sub/deeper/proj", Remote{Scheme: "https", Host: "gitlab.example.com", Path: "group/sub/deeper/proj"}, "group/sub/deeper", "proj", true},
		{"https://Git.Example.COM./team/app/", Remote{Scheme: "https", Host: "git.example.com", Path: "team/app"}, "team", "app", true},
		{"https://github.com/onlyowner", Remote{Scheme: "https", Host: "github.com", Path: "onlyowner"}, "", "onlyowner", true},
		{"/srv/git/origin.git", Remote{Scheme: "file", Path: filepath.FromSlash("/srv/git/origin")}, "", "origin", true},
		{"file:///srv/git/origin.git/", Remote{Scheme: "file", Path: filepath.FromSlash("/srv/git/origin")}, "", "origin", true},
		{"", Remote{}, "", "", false},
		{"https:///acme/rocket", Remote{}, "", "", false},
		{"svn://example.com/acme/rocket", Remote{}, "", "", false},
	}
	for _, c := range cases {
		got, ok := Parse(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v, %v", c.in, got, ok, c.want, c.ok)
			continue
		}
		if ok && (got.Owner() != c.owner || got.Repo() != c.repo) {
			t.Errorf("Parse(%q) owner/repo = %q/%q, want %q/%q", c.in, got.Owner(), got.Repo(), c.owner, c.repo)
		}
	}
	if r, ok := Parse("C:/src/repo"); !ok || !r.Local() || r.Host != "" {
		t.Errorf("a drive path must not parse as an scp host: %+v, %v", r, ok)
	}
}

func TestSame(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"git@github.com:org/repo.git", "https://github.com/org/repo", true},
		{"ssh://git@GitHub.com/org/repo.git", "git@github.com:org/repo", true},
		{"https://github.com/org/repo/", "https://user@github.com/org/repo.git", true},
		{"github.com:org/repo", "https://github.com/org/repo", true},
		{"ssh://git@host:22/org/repo", "git@host:org/repo", true},
		{"https://host:443/org/repo", "https://host/org/repo", true},
		{"ssh://git@host:2222/org/repo", "https://host/org/repo", true},
		{"http://localhost:3000/org/repo", "http://localhost:3001/org/repo", false},
		{"ssh://git@host:2222/org/repo", "ssh://git@host:2200/org/repo", false},
		{"https://github.com/org/repo", "https://github.com/org/other", false},
		{"https://gitlab.com/group/sub/proj", "https://gitlab.com/group/proj", false},
		{"/srv/git/origin.git", "/srv/git/origin", true},
		{"file:///srv/git/origin.git", "/srv/git/origin", true},
		{"/srv/git/origin", "https://srv/git/origin", false},
		{"", "", false},
	} {
		if got := Same(tc.a, tc.b); got != tc.want {
			t.Errorf("Same(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestIsURL(t *testing.T) {
	for in, want := range map[string]bool{
		"https://gitlab.com/group/repo.git": true,
		"git://example.com/repo":            true,
		"ssh://git@example.com/repo":        true,
		"file:///srv/plugins/repo":          true,
		"git@github.com:acme/repo.git":      true,
		"alice@host.corp:team/repo":         true,
		"github:acme/repo":                  false,
		"git:acme/repo":                     false,
		"npm:kaji-plugin":                   false,
		"/opt/plugins/demo":                 false,
		"plugins/demo":                      false,
		"svn://example.com/repo":            false,
	} {
		if got := IsURL(in); got != want {
			t.Errorf("IsURL(%q) = %v, want %v", in, got, want)
		}
	}
}
