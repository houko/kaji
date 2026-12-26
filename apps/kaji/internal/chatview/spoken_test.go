package chatview

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSpokenLeavesOutWhatHasNoSound(t *testing.T) {
	text := "## Result ✅\n\nThe **tests** pass, see [the log](https://example.com/log) or https://example.com/x.\n\n- `make check` runs them\n- Nothing else\n\n```go\nfunc main() {}\n```\n\n![shot](a.png)\n\n| Port | Load |\n| --- | --- |\n| Oslo | 12 |\n\n→ ✨\n"
	got := strings.Join(Spoken(text), " ")
	want := "Result. The tests pass, see the log or . make check runs them. Nothing else. Port, Load. Oslo, 12."
	if got != want {
		t.Errorf("Spoken = %q, want %q", got, want)
	}
	if got := Spoken("```go\nfunc main() {}\n```"); got != nil {
		t.Errorf("code alone is spoken as %q", got)
	}
}

func TestSpokenComesInParts(t *testing.T) {
	long := strings.Repeat("The ferry leaves the pier at nine. ", 40)
	parts := Spoken("Hello there. " + long)
	if parts[0] != "Hello there." {
		t.Errorf("the voice begins with %q", parts[0])
	}
	for _, p := range parts[1:] {
		if n := utf8.RuneCountInString(p); n > spokenRunes+1 {
			t.Errorf("a part has %d runes", n)
		}
	}
	if got := Spoken("最初の文です。次の文です。"); !slices.Equal(got, []string{"最初の文です。", "次の文です。"}) {
		t.Errorf("Japanese comes as %q", got)
	}
	for _, p := range Spoken(strings.Repeat("word ", 700)) {
		if n := utf8.RuneCountInString(p); n > spokenLimit+1 {
			t.Errorf("a sentence without an end gives a part of %d runes", n)
		}
	}
}

func TestSpokenLanguage(t *testing.T) {
	for text, want := range map[string]string{
		"The tests pass": "", "测试都通过了，可以合并 PR": "zh", "テストは通りました": "ja", "테스트가 통과했습니다": "ko", "Тесты прошли": "ru", "12:30": "",
		"The name 東京 means eastern capital, as you know": "",
	} {
		if got := SpokenLanguage(text); got != want {
			t.Errorf("SpokenLanguage(%q) = %q, want %q", text, got, want)
		}
	}
}
