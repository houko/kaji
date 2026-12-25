package protocol

import (
	"reflect"
	"testing"
)

func TestParseChangeRequestURL(t *testing.T) {
	cases := []struct {
		in    string
		want  ChangeRequestRef
		label string
	}{
		{"https://GitHub.com/Acme/Widgets/pull/42/files?x=1#discussion_r1", ChangeRequestRef{URL: "https://github.com/acme/widgets/pull/42", Forge: "github", Host: "github.com", ProjectPath: "acme/widgets", Number: 42}, "acme/widgets #42"},
		{"https://ghe.example.com/a/b/pull/7", ChangeRequestRef{URL: "https://ghe.example.com/a/b/pull/7", Forge: "github", Host: "ghe.example.com", ProjectPath: "a/b", Number: 7}, "ghe.example.com/a/b #7"},
		{"https://gitlab.com/acme/platform/rocket/-/merge_requests/12/diffs", ChangeRequestRef{URL: "https://gitlab.com/acme/platform/rocket/-/merge_requests/12", Forge: "gitlab", Host: "gitlab.com", ProjectPath: "acme/platform/rocket", Number: 12}, "acme/platform/rocket !12"},
		{"https://git.example.org:8443/team/app/-/merge_requests/3", ChangeRequestRef{URL: "https://git.example.org:8443/team/app/-/merge_requests/3", Forge: "gitlab", Host: "git.example.org:8443", ProjectPath: "team/app", Number: 3}, "git.example.org:8443/team/app !3"},
		{"https://codeberg.org/forgejo/forgejo/pulls/5", ChangeRequestRef{URL: "https://codeberg.org/forgejo/forgejo/pulls/5", Forge: "codeberg", Host: "codeberg.org", ProjectPath: "forgejo/forgejo", Number: 5}, "forgejo/forgejo #5"},
		{"https://tea.example.net/o/r/pulls/9", ChangeRequestRef{URL: "https://tea.example.net/o/r/pulls/9", Forge: "gitea", Host: "tea.example.net", ProjectPath: "o/r", Number: 9}, "tea.example.net/o/r #9"},
	}
	for _, c := range cases {
		got, ok := ParseChangeRequestURL(c.in)
		if !ok || got != c.want {
			t.Fatalf("ParseChangeRequestURL(%q) = %+v, %v; want %+v", c.in, got, ok, c.want)
		}
		if got.Label() != c.label {
			t.Fatalf("label %q, want %q", got.Label(), c.label)
		}
		if again, ok := ParseChangeRequestURL(got.URL); !ok || again != got {
			t.Fatalf("canonical URL %q does not round-trip: %+v", got.URL, again)
		}
	}
	for _, bad := range []string{
		"", "not a url", "ftp://github.com/a/b/pull/1", "https://github.com/a/b/issues/1", "https://github.com/a/b/pull/0",
		"https://github.com/a/b/pull/01", "https://github.com/a/b/pulls/1", "https://gitlab.com/a/b/pull/1", "https://github.com/../b/pull/1",
		"https://gitlab.com/a/-/merge_requests/1", "https://user@github.com/a/b/pull/1",
	} {
		if ref, ok := ParseChangeRequestURL(bad); ok {
			t.Fatalf("ParseChangeRequestURL(%q) accepted: %+v", bad, ref)
		}
	}
}

func TestExtractChangeRequestRefs(t *testing.T) {
	text := "Opened [the PR](https://github.com/acme/widgets/pull/42). Received prompt: **see https://github.com/acme/widgets/pull/42**\n" +
		"MR: <https://gitlab.com/acme/rocket/-/merge_requests/7>, issue https://github.com/acme/widgets/issues/3 and `https://codeberg.org/o/r/pulls/2`."
	got := ExtractChangeRequestRefs(text)
	var urls []string
	for _, r := range got {
		urls = append(urls, r.URL)
	}
	want := []string{"https://github.com/acme/widgets/pull/42", "https://gitlab.com/acme/rocket/-/merge_requests/7", "https://codeberg.org/o/r/pulls/2"}
	if !reflect.DeepEqual(urls, want) {
		t.Fatalf("refs = %v, want %v", urls, want)
	}
	if ExtractChangeRequestRefs("no links here, just http and https words") != nil {
		t.Fatal("text without URLs must yield no refs")
	}
}

func TestChangeRequestStatusMergeState(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		st               ChangeRequestStatus
		conflict, behind bool
	}{
		{ChangeRequestStatus{}, false, false},
		{ChangeRequestStatus{Mergeable: &yes, MergeStateStatus: "CLEAN"}, false, false},
		{ChangeRequestStatus{Mergeable: &no, MergeStateStatus: "DIRTY"}, true, false},
		{ChangeRequestStatus{MergeStateStatus: "UNKNOWN"}, false, false},
		{ChangeRequestStatus{Mergeable: &yes, MergeStateStatus: "BEHIND"}, false, true},
		{ChangeRequestStatus{Mergeable: &yes, MergeStateStatus: "need_rebase"}, false, true},
	}
	for _, c := range cases {
		if c.st.HasConflict() != c.conflict || c.st.BehindBase() != c.behind {
			t.Fatalf("%+v: conflict=%v behind=%v", c.st, c.st.HasConflict(), c.st.BehindBase())
		}
	}
}

func TestSessionPRRefNeedsAttention(t *testing.T) {
	no := false
	open := func(mod func(*ChangeRequestStatus)) SessionPRRef {
		st := ChangeRequestStatus{State: "open", ChecksState: "passed"}
		mod(&st)
		return SessionPRRef{Status: &st}
	}
	if (SessionPRRef{}).NeedsAttention() || open(func(*ChangeRequestStatus) {}).NeedsAttention() {
		t.Fatal("a ref without status or a healthy open PR needs no attention")
	}
	for name, mod := range map[string]func(*ChangeRequestStatus){
		"failed checks": func(s *ChangeRequestStatus) { s.ChecksState = "failed" },
		"unresolved":    func(s *ChangeRequestStatus) { s.UnresolvedThreads = 2 },
		"conflict":      func(s *ChangeRequestStatus) { s.Mergeable = &no },
	} {
		if !open(mod).NeedsAttention() {
			t.Fatalf("%s must raise attention", name)
		}
	}
	merged := open(func(s *ChangeRequestStatus) { s.State = "merged"; s.ChecksState = "failed" })
	if merged.NeedsAttention() {
		t.Fatal("a merged PR needs no attention")
	}
}
