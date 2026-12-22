package changelog

import "testing"

func TestParseReleasesAndSections(t *testing.T) {
	doc := "# Changelog\n\nIntro\n\n## [v1.2.0](https://example.com) - 2026-11-30\n\n- Big thing\n\n### Added\n\n- A\n\n```md\n## not a release\n```\n\n### Fixed\n- B\n\n## 1.1.0 (2026-10-01)\n\n### Added\n- C\n"
	got := Parse(doc)
	if len(got) != 2 {
		t.Fatalf("want 2 releases, got %d: %+v", len(got), got)
	}
	r := got[0]
	if r.Version != "1.2.0" || r.Date != "2026-11-30" || r.Highlights != "- Big thing" {
		t.Fatalf("release heading parsed wrong: %+v", r)
	}
	if len(r.Sections) != 2 || r.Sections[0].Title != "Added" || r.Sections[1].Body != "- B" {
		t.Fatalf("sections wrong: %+v", r.Sections)
	}
	if want := "- A\n\n```md\n## not a release\n```"; r.Sections[0].Body != want {
		t.Fatalf("fenced heading must stay text: %q", r.Sections[0].Body)
	}
	if got[1].Version != "1.1.0" || got[1].Date != "2026-10-01" {
		t.Fatalf("second release wrong: %+v", got[1])
	}
}

func TestEmbeddedChangelogHasALatestRelease(t *testing.T) {
	if Latest() == "" {
		t.Fatal("embedded changelog has no release")
	}
}

func TestNewerThan(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.1.0", "", true},
		{"0.2.0", "0.1.9", true},
		{"0.10.0", "0.9.0", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "0.2.0", false},
		{"0.1.0.1", "0.1.0", true},
		{"0.1.0.10", "0.1.0.9", true},
		{"0.1.1.0", "0.1.0.9", true},
		{"1.0", "1.0.0", false},
	}
	for _, c := range cases {
		if got := NewerThan(c.a, c.b); got != c.want {
			t.Errorf("NewerThan(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
