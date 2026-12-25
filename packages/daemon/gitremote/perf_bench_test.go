package gitremote

import "testing"

func BenchmarkGitRemote_Parse_HTTPS(b *testing.B) {
	const raw = "https://github.com/acme/rocket.git"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r, ok := Parse(raw)
		if !ok || r.Host == "" {
			b.Fatal("parse failed")
		}
	}
}

func BenchmarkGitRemote_Parse_SCP(b *testing.B) {
	const raw = "git@github.com:acme/rocket.git"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r, ok := Parse(raw)
		if !ok || !r.SCP {
			b.Fatal("parse failed")
		}
	}
}

func BenchmarkGitRemote_Parse_SSHPort(b *testing.B) {
	const raw = "ssh://git@codeberg.org:2222/acme/rocket.git"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r, ok := Parse(raw)
		if !ok || r.Port != "2222" {
			b.Fatal("parse failed")
		}
	}
}

func BenchmarkGitRemote_IsURL(b *testing.B) {
	inputs := []string{
		"https://gitlab.com/group/repo.git",
		"git@github.com:acme/repo.git",
		"github:acme/repo",
		"/opt/plugins/demo",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, in := range inputs {
			_ = IsURL(in)
		}
	}
}

func BenchmarkGitRemote_Same(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !Same("git@github.com:org/repo.git", "https://github.com/org/repo") {
			b.Fatal("expected same")
		}
	}
}

func TestParseAndIsURLFastPathEdgeCases(t *testing.T) {
	cases := []struct {
		raw   string
		ok    bool
		isURL bool
		want  Remote
	}{
		{"HTTPS://GitHub.COM./acme/rocket.git", true, true, Remote{Scheme: "https", Host: "github.com", Path: "acme/rocket"}},
		{"ssh://git@[2001:db8::1]:2222/acme/repo.git", true, true, Remote{Scheme: "ssh", User: "git", Host: "2001:db8::1", Port: "2222", Path: "acme/repo"}},
		{"https://user:pass@github.com/acme/repo.git", true, true, Remote{Scheme: "https", User: "user", Host: "github.com", Path: "acme/repo"}},
		{"https://github.com:/acme/repo.git", true, true, Remote{Scheme: "https", Host: "github.com", Path: "acme/repo"}},
		{"git:acme/repo", false, false, Remote{}},
		{"http:acme/repo", false, false, Remote{}},
		{"ftp://files.example.com/pub/repo.git", true, true, Remote{Scheme: "ftp", Host: "files.example.com", Path: "pub/repo"}},
		{"rsync://mirror.example.com/repo.git", true, true, Remote{Scheme: "rsync", Host: "mirror.example.com", Path: "repo"}},
		{"svn://example.com/repo.git", false, false, Remote{}},
		{"git@github.com:acme/repo.git?ref=main", true, true, Remote{Scheme: "ssh", User: "git", Host: "github.com", Path: "acme/repo", SCP: true}},
		{"https://github.com/acme/my%20repo.git", true, true, Remote{Scheme: "https", Host: "github.com", Path: "acme/my repo"}},
	}
	for _, tc := range cases {
		got, ok := Parse(tc.raw)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("Parse(%q) = %+v, %v; want %+v, %v", tc.raw, got, ok, tc.want, tc.ok)
		}
		if gotURL := IsURL(tc.raw); gotURL != tc.isURL {
			t.Errorf("IsURL(%q) = %v, want %v", tc.raw, gotURL, tc.isURL)
		}
	}
}
