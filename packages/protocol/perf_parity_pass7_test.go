package protocol

import (
	"path"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/bmatcuk/doublestar/v4"
)

func TestBotHandleAndMentionParity(t *testing.T) {
	refClean := regexp.MustCompile(`[^a-z0-9-]+`)
	refDash := regexp.MustCompile(`-{2,}`)
	refMention := regexp.MustCompile(`(?:^|[^a-zA-Z0-9._%+-])@([a-zA-Z0-9][a-zA-Z0-9_-]{0,31})`)
	refBroadcast := regexp.MustCompile(`(?:^|[^a-zA-Z0-9._%+-])@(?:all|everyone|所有人|全员|全員)(?:$|[^a-zA-Z0-9_-])`)

	refNormalize := func(raw string) string {
		s := strings.ToLower(strings.TrimSpace(raw))
		s = strings.TrimPrefix(s, "@")
		s = strings.ReplaceAll(s, "_", "-")
		s = refClean.ReplaceAllString(s, "-")
		s = refDash.ReplaceAllString(s, "-")
		s = strings.Trim(s, "-")
		if len(s) > 32 {
			s = strings.TrimRight(s[:32], "-")
		}
		return s
	}
	refExtract := func(text string) []string {
		matches := refMention.FindAllStringSubmatch(text, -1)
		if len(matches) == 0 {
			return nil
		}
		seen := make(map[string]bool, len(matches))
		out := make([]string, 0, len(matches))
		for _, m := range matches {
			h := refNormalize(m[1])
			if h == "" || seen[h] {
				continue
			}
			seen[h] = true
			out = append(out, h)
		}
		return out
	}

	handles := []string{
		"", " ", "@", "@@@", "---", "___",
		"scout", "Scout", "  @Release_Bot 2.0! ", "a__b--c", "foo/bar:baz",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbb",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa_bbbb",
		"日本語bot1", "123-abc", "already-clean-handle",
	}
	for _, h := range handles {
		if got, want := NormalizeBotHandle(h), refNormalize(h); got != want {
			t.Errorf("NormalizeBotHandle(%q) = %q, want %q", h, got, want)
		}
	}

	texts := []string{
		"",
		"no mentions here",
		"email@example.com should be skipped",
		"a.b+c@all.com and x-y@everyone",
		"@all",
		"hey @ALL!",
		"hey @Everyone, look",
		"@all_bots is not broadcast",
		"@everyone1 is not broadcast",
		"请@所有人 看一下",
		"请@全员 看一下",
		"請@全員 確認",
		"a@所有人 should not match",
		"@所有人_x should not match",
		"@所有人！",
		"Hey @Scout and @bug_hunter, ask @scout to check (@ops-bot) and @123_abc-def.",
		"请@scout 帮我看下，你好，@ops-bot！",
		"@@double @-dash @_under @a12345678901234567890123456789012345",
	}
	for _, text := range texts {
		if got, want := ExtractBotMentions(text), refExtract(text); !reflect.DeepEqual(got, want) {
			t.Errorf("ExtractBotMentions(%q) = %v, want %v", text, got, want)
		}
		if got, want := HasBroadcastMention(text), refBroadcast.MatchString(strings.ToLower(text)); got != want {
			t.Errorf("HasBroadcastMention(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestSearchPathMatchAndCleanParity(t *testing.T) {
	refClean := func(p string) string {
		p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
		if p == "" {
			return ""
		}
		trailing := strings.HasSuffix(p, "/") && len(p) > 1
		p = path.Clean(p)
		if p == "." {
			return ""
		}
		if trailing {
			p += "/"
		}
		return p
	}
	refMatch := func(pattern, p string) bool {
		pattern = refClean(pattern)
		p = refClean(p)
		if pattern == "" || p == "" {
			return false
		}
		if pattern == p || strings.HasPrefix(p, strings.TrimSuffix(pattern, "/")+"/") {
			return true
		}
		if ok, err := doublestar.Match(pattern, p); err == nil && ok {
			return true
		}
		if !strings.Contains(pattern, "/") {
			base := path.Base(p)
			if pattern == base {
				return true
			}
			if ok, err := doublestar.Match(pattern, base); err == nil && ok {
				return true
			}
		}
		return false
	}

	paths := []string{
		"", " ", ".", "./", "/", "//", "a/b/c.go", "./a/b/c.go", "a\\b\\c.go",
		"a//b/c.go", "a/./b/../c.go", "src/", "/abs/path/file.go", "file.go",
		"dir/sub/", " .hidden/file.go ", "a/b.", "a/.b", "a/..b",
	}
	for _, p := range paths {
		if got, want := CleanSearchPath(p), refClean(p); got != want {
			t.Errorf("CleanSearchPath(%q) = %q, want %q", p, got, want)
		}
	}

	patterns := []string{
		"", "**", "*", "*.go", "c.go", "a/b", "a/b/", "a", "a/b/c.go", "./a/b/c.go",
		"a/**/*.go", "a/*.go", "a/[bc]/*.go", "{a,d}/b/c.go", "src", "src/", "/abs",
		"file.go", "nonexistent", "dir/sub/", "a\\b\\c.go",
	}
	for _, pat := range patterns {
		for _, p := range paths {
			if got, want := MatchSearchPath(pat, p), refMatch(pat, p); got != want {
				t.Errorf("MatchSearchPath(%q, %q) = %v, want %v", pat, p, got, want)
			}
		}
	}
}

func TestMcpSecretAndNameParity(t *testing.T) {
	refName := regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	names := []string{
		"", "a", "kaji", "KAJI", "Kaji", "my_server-01",
		strings.Repeat("a", 64), strings.Repeat("a", 65),
		"bad.name", "bad name", "bad/name", "日本語",
	}
	for _, name := range names {
		want := refName.MatchString(name) && !strings.EqualFold(name, "kaji")
		if got := ValidMcpServerName(name); got != want {
			t.Errorf("ValidMcpServerName(%q) = %v, want %v", name, got, want)
		}
	}
}
