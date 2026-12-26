package frontmatter

import (
	"slices"
	"strings"
	"testing"
)

func TestFieldsBlockScalars(t *testing.T) {
	doc := "---\nname: review\ndescription: >-\n  Review the diff\n  line by line.\nnotes: |\n  first\n  second\n---\n# Body\n"
	fields, body, err := Fields([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if fields["description"] != "Review the diff line by line." {
		t.Fatalf("folded block scalar = %q", fields["description"])
	}
	if fields["notes"] != "first\nsecond" {
		t.Fatalf("literal block scalar = %q", fields["notes"])
	}
	if string(body) != "# Body\n" {
		t.Fatalf("body = %q", body)
	}
}

func TestFieldsQuoteEscapes(t *testing.T) {
	fields, _, err := Fields([]byte("---\ndescription: 'it''s done'\nhint: \"say \\\"hi\\\"\"\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	if fields["description"] != "it's done" || fields["hint"] != `say "hi"` {
		t.Fatalf("fields = %#v", fields)
	}
}

func TestFieldsIgnoresNestedKeys(t *testing.T) {
	doc := "---\nmetadata:\n  description: nested\n  name: inner\nname: outer\n---\n"
	fields, _, err := Fields([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if fields["name"] != "outer" {
		t.Fatalf("name = %q", fields["name"])
	}
	if _, ok := fields["description"]; ok {
		t.Fatalf("nested description leaked to the top level: %#v", fields)
	}
}

func TestFieldsUnquotedFlowValue(t *testing.T) {
	doc := "---\ndescription: Fix an issue: triage then patch\nargument-hint: [pr-number] [priority]\nallowed-tools: [Bash, Read]\n---\nBody\n"
	fields, _, err := Fields([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if fields["description"] != "Fix an issue: triage then patch" || fields["argument-hint"] != "[pr-number] [priority]" {
		t.Fatalf("fields = %#v", fields)
	}
	if fields["allowed-tools"] != "[Bash, Read]" {
		t.Fatalf("sequence = %q", fields["allowed-tools"])
	}
}

func TestSplitWithoutFrontMatter(t *testing.T) {
	for _, doc := range []string{"# Title\nbody\n", "---\nname: unclosed\n", ""} {
		front, body, ok := Split([]byte(doc))
		if ok || front != nil || string(body) != doc {
			t.Fatalf("%q: front=%q body=%q ok=%v", doc, front, body, ok)
		}
	}
	front, body, ok := Split([]byte("\uFEFF---\r\nname: x\r\n---\r\nbody"))
	if !ok || strings.TrimSpace(string(front)) != "name: x" || string(body) != "body" {
		t.Fatalf("CRLF front=%q body=%q ok=%v", front, body, ok)
	}
}

func TestLeadSkipsHeadingsAndClips(t *testing.T) {
	if got := Lead([]byte("\n# Title\n\nFirst line.\nSecond.")); got != "First line." {
		t.Fatalf("lead = %q", got)
	}
	long := strings.Repeat("é", 130)
	if got := Lead([]byte(long)); got != strings.Repeat("é", 120)+"…" {
		t.Fatalf("clip = %q", got)
	}
}

func TestOrderedKeepsTheOrder(t *testing.T) {
	fields, ok := Ordered([]byte("zebra: 1\nargument-hint: [pr-number] [priority]\ntools: [Bash, Read]\napple: |\n  two\n  lines\n"))
	want := []Field{{"zebra", "1"}, {"argument-hint", "[pr-number] [priority]"}, {"tools", "[Bash, Read]"}, {"apple", "two\nlines"}}
	if !ok || !slices.Equal(fields, want) {
		t.Errorf("Ordered = %q, %v, want %q", fields, ok, want)
	}
	if _, ok := Ordered([]byte("- a\n- b\n")); ok {
		t.Error("a list was read as front matter")
	}
}
