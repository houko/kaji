package chatview

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/sentences"
	"github.com/nsgo-dev/nsgo/base/textview"
)

const (
	// spokenRunes is how much is spoken at once after the first sentence, which goes alone so that the voice begins soon.
	spokenRunes = 300
	// spokenLimit is the longest text a voice gets at once. A sentence that is longer is cut between two words.
	spokenLimit = 1000
)

// webAddress is a URL written as text, which nobody wants to hear.
var webAddress = regexp.MustCompile(`https?://\S*[^\s.,;:!?)\]。，、）]`)

// Spoken is what a voice says of Markdown, in parts to say one after another. Code blocks, diagrams, formulas, pictures, addresses and symbols without a sound are left out.
func Spoken(markdown string) []string {
	var lines []string
	add := func(line string) {
		line = strings.Join(strings.Fields(strings.Map(audible, webAddress.ReplaceAllString(line, " "))), " ")
		if strings.IndexFunc(line, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) >= 0 {
			lines = append(lines, line)
		}
	}
	var blocks func([]textview.Block)
	blocks = func(list []textview.Block) {
		for _, b := range list {
			switch b := b.(type) {
			case textview.Paragraph:
				add(spokenText(b.Content))
			case textview.Heading:
				add(spokenText(b.Content))
			case textview.Blockquote:
				blocks(b.Children)
			case textview.List:
				for _, item := range b.Items {
					blocks(item.Children)
				}
			case textview.Details:
				add(spokenText(b.Summary))
				blocks(b.Children)
			case textview.Custom:
				add(spokenText(b.Content))
				blocks(b.Children)
			case textview.Table:
				for _, row := range append([][]textview.TableCell{b.Head}, b.Rows...) {
					var cells []string
					for _, cell := range row {
						if s := strings.TrimSpace(spokenText(cell.Content)); s != "" {
							cells = append(cells, s)
						}
					}
					add(strings.Join(cells, ", "))
				}
			}
		}
	}
	blocks(textview.Parse(markdown).Blocks)

	var parts []string
	var part strings.Builder
	runes := 0
	flush := func() {
		if runes > 0 {
			parts = append(parts, part.String())
			part.Reset()
			runes = 0
		}
	}
	say := func(sentence string) {
		n := utf8.RuneCountInString(sentence)
		if len(parts) == 0 || runes+n > spokenRunes {
			flush()
		}
		if runes > 0 {
			part.WriteByte(' ')
		}
		part.WriteString(sentence)
		runes += n
		if len(parts) == 0 {
			flush()
		}
	}
	for _, line := range lines {
		for it := sentences.FromString(ended(line)); it.Next(); {
			for _, piece := range cut(strings.TrimSpace(it.Value()), spokenLimit) {
				say(piece)
			}
		}
	}
	flush()
	return parts
}

// spokenText is the text of a line as it is said.
func spokenText(content []textview.Inline) string {
	var b strings.Builder
	var write func([]textview.Inline)
	write = func(list []textview.Inline) {
		for _, in := range list {
			switch in := in.(type) {
			case textview.Text:
				b.WriteString(in.Text)
			case textview.Code:
				b.WriteString(in.Code)
			case textview.Keyboard:
				b.WriteString(in.Text)
			case textview.Break:
				b.WriteByte(' ')
			case textview.Link:
				write(in.Content)
			case textview.Strong:
				write(in.Content)
			case textview.Emphasis:
				write(in.Content)
			case textview.Underline:
				write(in.Content)
			case textview.Mark:
				write(in.Content)
			case textview.Span:
				write(in.Content)
			case textview.Strikethrough:
				write(in.Content)
			case textview.Superscript:
				write(in.Content)
			case textview.Subscript:
				write(in.Content)
			case textview.Small:
				write(in.Content)
			case textview.Custom:
				write(in.Content)
			}
		}
	}
	write(content)
	return b.String()
}

// audible drops the runes a voice would name or stumble over: emoji, arrows, box drawing and other symbols. Signs that are read as words stay.
func audible(r rune) rune {
	switch {
	case strings.ContainsRune("+=<>%&@#$€£¥°§", r):
		return r
	case unicode.Is(unicode.So, r), unicode.Is(unicode.Sm, r), unicode.Is(unicode.Sk, r):
		return ' '
	case r == '\u200d', unicode.Is(unicode.Me, r), unicode.Is(unicode.Variation_Selector, r):
		// What joins and shapes emoji.
		return -1
	}
	return r
}

// ended gives a line that ends without a mark, such as a title or an item, a full stop, so that the voice pauses after it.
func ended(line string) string {
	last, _ := utf8.DecodeLastRuneInString(line)
	if unicode.IsLetter(last) || unicode.IsNumber(last) || unicode.Is(unicode.Pe, last) {
		if language := SpokenLanguage(line); language == "ja" || language == "zh" {
			return line + "。"
		}
		return line + "."
	}
	return line
}

// cut divides text into pieces of at most limit runes, between two words where there is a space.
func cut(text string, limit int) []string {
	var out []string
	for utf8.RuneCountInString(text) > limit {
		end := 0
		for range limit {
			_, size := utf8.DecodeRuneInString(text[end:])
			end += size
		}
		if space := strings.LastIndexByte(text[:end], ' '); space > end/2 {
			end = space
		}
		out = append(out, strings.TrimSpace(text[:end]))
		text = strings.TrimSpace(text[end:])
	}
	if text != "" {
		out = append(out, text)
	}
	return out
}

// SpokenLanguage is the language to speak text in, as its script tells, or empty where it can be one of many.
func SpokenLanguage(text string) string {
	var kana, han, hangul, cyrillic, all int
	for _, r := range text {
		if !unicode.IsLetter(r) {
			continue
		}
		all++
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			kana++
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		}
	}
	// A text of these scripts often holds names and code in Latin letters.
	switch least := all / 5; {
	case all == 0:
		return ""
	case kana > 0 && kana+han > least:
		return "ja"
	case han > least:
		return "zh"
	case hangul > least:
		return "ko"
	case cyrillic > all/2:
		return "ru"
	}
	return ""
}
