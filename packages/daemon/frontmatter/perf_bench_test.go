package frontmatter

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var (
	benchSimpleDoc  = []byte("---\nname: kaji-review\ndescription: Review workspace diffs for correctness, performance bottlenecks, and missing tests.\nlicense: MIT\nversion: 1.2.0\n---\n# Kaji Review\n\n" + strings.Repeat("Review every changed file carefully and note concrete findings.\n", 120))
	benchInvalidDoc = []byte("---\nname: triage\ndescription: Fix an issue: triage then patch\nargument-hint: [pr-number] [priority]\nallowed-tools: [Bash, Read, Edit]\n---\n# Triage\n\nInspect the issue.\n")
	benchNoFrontDoc = []byte("# Heading\n\n" + strings.Repeat("Markdown paragraph content without any front matter.\n", 150))
	benchLeadBody   = []byte("\n\n# Main Title\n## Subtitle\n\nFirst real paragraph summarizing the skill and its purpose.\n" + strings.Repeat("More body text describing detailed instructions and examples.\n", 250))
)

func BenchmarkSplit_WithFrontMatter(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		front, body, ok := Split(benchSimpleDoc)
		if !ok || len(front) == 0 || len(body) == 0 {
			b.Fatal("unexpected split")
		}
	}
}

func BenchmarkSplit_NoFrontMatter(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, body, ok := Split(benchNoFrontDoc)
		if ok || len(body) == 0 {
			b.Fatal("unexpected split")
		}
	}
}

func BenchmarkFields_Simple(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		fields, _, err := Fields(benchSimpleDoc)
		if err != nil || fields["name"] != "kaji-review" {
			b.Fatalf("Fields failed: %v %v", fields, err)
		}
	}
}

func BenchmarkFields_InvalidYAML(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		fields, _, err := Fields(benchInvalidDoc)
		if err != nil || fields["argument-hint"] != "[pr-number] [priority]" {
			b.Fatalf("Fields failed: %v %v", fields, err)
		}
	}
}

func BenchmarkLead_LargeBody(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		got := Lead(benchLeadBody)
		if got == "" {
			b.Fatal("empty lead")
		}
	}
}

func BenchmarkClip_Short(b *testing.B) {
	s := "Review workspace diffs for correctness, performance bottlenecks, and missing tests."
	b.ReportAllocs()
	for b.Loop() {
		if got := Clip(s); got != s {
			b.Fatal("unexpected clip")
		}
	}
}

func BenchmarkClip_LongUTF8(b *testing.B) {
	s := strings.Repeat("性能分析", 40)
	b.ReportAllocs()
	for b.Loop() {
		if got := Clip(s); len(got) == 0 {
			b.Fatal("empty clip")
		}
	}
}

func TestFieldsFastPathEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want map[string]string
	}{
		{
			name: "null_and_tilde",
			doc:  "---\na: null\nb: ~\nc: hello\n---\n",
			want: map[string]string{"a": "", "b": "", "c": "hello"},
		},
		{
			name: "inline_comment",
			doc:  "---\nname: foo # trailing comment\n---\n",
			want: map[string]string{"name": "foo"},
		},
		{
			name: "simple_crlf",
			doc:  "---\r\nname: review\r\ndescription: Check all diffs\r\n---\r\nbody",
			want: map[string]string{"name": "review", "description": "Check all diffs"},
		},
		{
			name: "hash_without_space_in_value",
			doc:  "---\nticket: PR#1234\n---\n",
			want: map[string]string{"ticket": "PR#1234"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := Fields([]byte(tc.doc))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Fatalf("key %q = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func refFieldsYAML(content []byte) (map[string]string, []byte, error) {
	front, body, ok := Split(content)
	if !ok {
		return map[string]string{}, body, nil
	}
	var nodes map[string]yaml.Node
	if err := yaml.Unmarshal(front, &nodes); err != nil {
		if retryErr := yaml.Unmarshal(quoteInvalidValues(front), &nodes); retryErr != nil {
			return map[string]string{}, body, err
		}
	}
	out := make(map[string]string, len(nodes))
	for key, node := range nodes {
		out[key] = nodeText(&node)
	}
	return out, body, nil
}

func TestFieldsFastPathReferenceParity(t *testing.T) {
	docs := []struct {
		name string
		doc  string
	}{
		{"invalid_cmd", string(benchInvalidDoc)},
		{"empty_and_nulls", "---\na:\nb: ~\nc: NULL\nd: value\n---\nbody"},
		{"flow_seq_canonical", "---\ntools: [Bash, Read, Edit]\n---\n"},
		{"flow_seq_unspaced", "---\ntools: [Bash,  Read ,Edit]\nempty: []\n---\n"},
		{"flow_seq_yaml_keywords", "---\nflags: [yes, no, true, false, null, on, off]\n---\n"},
		{"flow_seq_quoted_item", "---\ntools: [\"Bash\", 'Read']\n---\n"},
		{"bracket_invalid_trailing", "---\nhint: [pr-number] [priority]\n---\n"},
		{"bracket_with_comment", "---\ntools: [Bash, Read] # comment\n---\n"},
		{"colon_in_desc", "---\ndescription: Step 1: check logs: fix bug\n---\n"},
		{"nested_block", "---\nmeta:\n  inner: 1\nname: outer\n---\n"},
		{"duplicate_keys", "---\nname: a\nname: b\n---\n"},
		{"unclosed_bracket", "---\nhint: [unclosed\n---\n"},
		{"trailing_colon", "---\nkey: value:\n---\n"},
	}
	for _, tc := range docs {
		t.Run(tc.name, func(t *testing.T) {
			got, gotBody, gotErr := Fields([]byte(tc.doc))
			want, wantBody, wantErr := refFieldsYAML([]byte(tc.doc))
			if (gotErr != nil) != (wantErr != nil) {
				t.Fatalf("err mismatch: got=%v want=%v", gotErr, wantErr)
			}
			if string(gotBody) != string(wantBody) {
				t.Fatalf("body mismatch: got=%q want=%q", gotBody, wantBody)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("fields mismatch:\ngot =%#v\nwant=%#v", got, want)
			}
		})
	}
}
