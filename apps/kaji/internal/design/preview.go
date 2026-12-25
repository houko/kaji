package design

import (
	"crypto/rand"
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

const (
	previewOuterPrefix = `<!doctype html><meta name="referrer" content="no-referrer"><style>body{margin:0}iframe{display:block;width:100%;height:100vh;border:0;background:#fff}</style><script>addEventListener("message",e=>{if(e.source===frames[0] && typeof e.data==="string" && e.data.length<=500)window.nsgo.postMessage(e.data)})</script><iframe sandbox="allow-scripts" srcdoc="`
	previewOuterSuffix = `"></iframe>`
)

// Pre-escaped static srcdoc prefixes avoid concatenating and re-escaping constant markup on every Preview call.
var (
	// Without a base of its own, a srcdoc frame resolves "#section" against the page around it and loads that page in place of the design. The base precedes the policy, which forbids any other.
	previewInteractiveEscapedPrefix = html.EscapeString(
		`<!doctype html><meta charset="utf-8"><base href="about:srcdoc"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'">` +
			// A link to another page would replace the prototype with a blank one.
			`<script>
addEventListener("click", e => {
  const link = e.composedPath().find(n => n instanceof Element && n.localName === "a" && n.hasAttribute("href"));
  if (link && !/^\s*(#|javascript:)/i.test(link.getAttribute("href"))) e.preventDefault();
}, true);
</script>`,
	)
	previewPickerEscapedPart1 = html.EscapeString(`<!doctype html><meta charset="utf-8"><base href="about:srcdoc"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'nonce-`)
	previewPickerEscapedPart2 = html.EscapeString(`'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'"><script nonce="`)
	previewPickerEscapedPart3 = html.EscapeString(`">
addEventListener("DOMContentLoaded", () => parent.postMessage("picker-ready", "*"));
document.addEventListener("mouseover", e => {
  if (e.target instanceof Element) {
    document.querySelector("[data-kaji-hover]")?.removeAttribute("data-kaji-hover");
    e.target.setAttribute("data-kaji-hover", "");
  }
});
document.addEventListener("click", e => {
  e.preventDefault();
  const el = e.target;
  if (!(el instanceof Element)) return;
  const path = [];
  for (let node = el; node && path.length < 5; node = node.parentElement) {
    path.unshift(node.localName + (node.id ? "#" + CSS.escape(node.id) : ":nth-child(" + (Array.prototype.indexOf.call(node.parentElement?.children || [], node) + 1) + ")"));
    if (node.id) break;
  }
  const text = el.getAttribute("aria-label") || el.getAttribute("alt") || el.textContent || "";
  parent.postMessage((path.join(" > ") + " • " + text.trim().slice(0,100)).slice(0,500), "*");
}, true);
</script><style>[data-kaji-hover]{outline:2px solid #6366f1!important;outline-offset:-2px;cursor:crosshair!important}</style>`)
)

// htmlExtraBytes maps each byte to the additional bytes html.EscapeString adds (0 for unescaped bytes).
var htmlExtraBytes = [256]uint8{
	'&':  4, // &amp;
	'\'': 4, // &#39;
	'"':  4, // &#34;
	'<':  3, // &lt;
	'>':  3, // &gt;
}

// escapedHTMLLen computes the exact byte length of html.EscapeString(s) so callers can size the output buffer in one allocation.
// All 5 escaped bytes (&, ', ", <, >) are strictly below 0x40, so 8-byte chunks with all bytes >= 0x40 skip table lookups entirely.
func escapedHTMLLen(s string) int {
	extra := 0
	i := 0
	n := len(s)
	for ; i+8 <= n; i += 8 {
		w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if ((w - 0x4040404040404040) & ^w & 0x8080808080808080) == 0 {
			continue
		}
		extra += int(htmlExtraBytes[s[i]]) +
			int(htmlExtraBytes[s[i+1]]) +
			int(htmlExtraBytes[s[i+2]]) +
			int(htmlExtraBytes[s[i+3]]) +
			int(htmlExtraBytes[s[i+4]]) +
			int(htmlExtraBytes[s[i+5]]) +
			int(htmlExtraBytes[s[i+6]]) +
			int(htmlExtraBytes[s[i+7]])
	}
	for ; i < n; i++ {
		extra += int(htmlExtraBytes[s[i]])
	}
	return n + extra
}

// Preview isolates a standalone export in an opaque frame. By default only our picker can execute. The user explicitly enables prototype scripts for the current file.
func Preview(source string, interactive bool) string {
	srcLen := escapedHTMLLen(source)
	var total int
	var nonce string
	if interactive {
		total = len(previewOuterPrefix) + len(previewInteractiveEscapedPrefix) + srcLen + len(previewOuterSuffix)
	} else {
		nonce = rand.Text() // Base32 A-Z2-7 needs no HTML escaping.
		total = len(previewOuterPrefix) + len(previewPickerEscapedPart1) + len(previewPickerEscapedPart2) + len(previewPickerEscapedPart3) + 2*len(nonce) + srcLen + len(previewOuterSuffix)
	}
	buf := make([]byte, total)
	pos := copy(buf, previewOuterPrefix)
	if interactive {
		pos += copy(buf[pos:], previewInteractiveEscapedPrefix)
	} else {
		pos += copy(buf[pos:], previewPickerEscapedPart1)
		pos += copy(buf[pos:], nonce)
		pos += copy(buf[pos:], previewPickerEscapedPart2)
		pos += copy(buf[pos:], nonce)
		pos += copy(buf[pos:], previewPickerEscapedPart3)
	}
	pos = copyEscapedHTML(buf, pos, source)
	pos += copy(buf[pos:], previewOuterSuffix)
	return unsafe.String(unsafe.SliceData(buf), pos)
}

// copyEscapedHTML writes html.EscapeString(s) directly into dst starting at pos and returns the new offset.
func copyEscapedHTML(dst []byte, pos int, s string) int {
	n := len(s)
	last := 0
	i := 0
	for i < n {
		for i+8 <= n {
			w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
				uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
			if ((w - 0x4040404040404040) & ^w & 0x8080808080808080) != 0 {
				break
			}
			i += 8
		}
		if i >= n {
			break
		}
		c := s[i]
		if htmlExtraBytes[c] == 0 {
			i++
			continue
		}
		if i > last {
			pos += copy(dst[pos:], s[last:i])
		}
		switch c {
		case '&':
			pos += copy(dst[pos:], "&amp;")
		case '\'':
			pos += copy(dst[pos:], "&#39;")
		case '<':
			pos += copy(dst[pos:], "&lt;")
		case '>':
			pos += copy(dst[pos:], "&gt;")
		case '"':
			pos += copy(dst[pos:], "&#34;")
		}
		i++
		last = i
	}
	if last < n {
		pos += copy(dst[pos:], s[last:])
	}
	return pos
}

// ElementHint is display-only until the user explicitly asks for a revision.
func ElementHint(msg string) string {
	if msg == "" {
		return ""
	}
	if !utf8.ValidString(msg) || utf8.RuneCountInString(msg) > 500 {
		return ""
	}
	// Fast path: already normalized (no leading/trailing space, no repeated or non-' ' whitespace).
	clean := msg[0] != ' ' && msg[len(msg)-1] != ' '
	if clean {
		prevSpace := false
		for i := 0; i < len(msg); i++ {
			c := msg[i]
			if c >= utf8.RuneSelf {
				r, size := utf8.DecodeRuneInString(msg[i:])
				if unicode.IsSpace(r) {
					clean = false
					break
				}
				prevSpace = false
				i += size - 1
				continue
			}
			if c == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
			} else if c < ' ' {
				clean = false
				break
			} else {
				prevSpace = false
			}
		}
		if clean {
			return msg
		}
	}
	var b strings.Builder
	b.Grow(len(msg))
	pendingSpace := false
	started := false
	for _, r := range msg {
		if unicode.IsSpace(r) {
			if started {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}
		b.WriteRune(r)
		started = true
	}
	return b.String()
}
