package design

import (
	"crypto/rand"
	"encoding/binary"
	"html"
	"math/bits"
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

const (
	htmlSwarLow7 = 0x7f7f7f7f7f7f7f7f
	htmlSwarQuot = 0x2222222222222222 // '"'
	htmlSwarAmp  = 0x2626262626262626 // '&'
	htmlSwarApos = 0x2727272727272727 // '\''
	htmlSwarLt   = 0x3c3c3c3c3c3c3c3c // '<'
	htmlSwarGt   = 0x3e3e3e3e3e3e3e3e // '>'
)

func htmlEqMask(w, pattern uint64) uint64 {
	x := w ^ pattern
	return ^(((x & htmlSwarLow7) + htmlSwarLow7) | x | htmlSwarLow7)
}

// htmlEscapeMask returns a borrow-free byte-lane mask with bit 7 set in every lane matching '"', '&', '\”, '<', or '>'.
func htmlEscapeMask(w uint64) uint64 {
	return htmlEqMask(w, htmlSwarQuot) |
		htmlEqMask(w, htmlSwarAmp) |
		htmlEqMask(w, htmlSwarApos) |
		htmlEqMask(w, htmlSwarLt) |
		htmlEqMask(w, htmlSwarGt)
}

// escapedHTMLLen computes the exact byte length of html.EscapeString(s) so callers can size the output buffer in one allocation.
// Exact 5-byte SWAR skips spaces, digits, punctuation, and text at 8 bytes per step without false-positive table lookups.
func escapedHTMLLen(s string) int {
	b := unsafe.Slice(unsafe.StringData(s), len(s))
	extra := 0
	i := 0
	n := len(b)
	for ; i+8 <= n; i += 8 {
		m := htmlEscapeMask(binary.LittleEndian.Uint64(b[i : i+8]))
		for m != 0 {
			extra += int(htmlExtraBytes[b[i+(bits.TrailingZeros64(m)>>3)]])
			m &= m - 1
		}
	}
	for ; i < n; i++ {
		extra += int(htmlExtraBytes[b[i]])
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
	b := unsafe.Slice(unsafe.StringData(s), len(s))
	n := len(b)
	last := 0
	i := 0
	for i+8 <= n {
		m := htmlEscapeMask(binary.LittleEndian.Uint64(b[i : i+8]))
		if m == 0 {
			i += 8
			continue
		}
		for m != 0 {
			hit := i + (bits.TrailingZeros64(m) >> 3)
			m &= m - 1
			if hit > last {
				pos += copy(dst[pos:], b[last:hit])
			}
			switch b[hit] {
			case '&':
				dst[pos], dst[pos+1], dst[pos+2], dst[pos+3], dst[pos+4] = '&', 'a', 'm', 'p', ';'
				pos += 5
			case '\'':
				dst[pos], dst[pos+1], dst[pos+2], dst[pos+3], dst[pos+4] = '&', '#', '3', '9', ';'
				pos += 5
			case '<':
				dst[pos], dst[pos+1], dst[pos+2], dst[pos+3] = '&', 'l', 't', ';'
				pos += 4
			case '>':
				dst[pos], dst[pos+1], dst[pos+2], dst[pos+3] = '&', 'g', 't', ';'
				pos += 4
			case '"':
				dst[pos], dst[pos+1], dst[pos+2], dst[pos+3], dst[pos+4] = '&', '#', '3', '4', ';'
				pos += 5
			}
			last = hit + 1
		}
		i += 8
	}
	for ; i < n; i++ {
		c := b[i]
		if htmlExtraBytes[c] == 0 {
			continue
		}
		if i > last {
			pos += copy(dst[pos:], b[last:i])
		}
		switch c {
		case '&':
			dst[pos], dst[pos+1], dst[pos+2], dst[pos+3], dst[pos+4] = '&', 'a', 'm', 'p', ';'
			pos += 5
		case '\'':
			dst[pos], dst[pos+1], dst[pos+2], dst[pos+3], dst[pos+4] = '&', '#', '3', '9', ';'
			pos += 5
		case '<':
			dst[pos], dst[pos+1], dst[pos+2], dst[pos+3] = '&', 'l', 't', ';'
			pos += 4
		case '>':
			dst[pos], dst[pos+1], dst[pos+2], dst[pos+3] = '&', 'g', 't', ';'
			pos += 4
		case '"':
			dst[pos], dst[pos+1], dst[pos+2], dst[pos+3], dst[pos+4] = '&', '#', '3', '4', ';'
			pos += 5
		}
		last = i + 1
	}
	if last < n {
		pos += copy(dst[pos:], b[last:])
	}
	return pos
}

// ElementHint is display-only until the user explicitly asks for a revision.
func ElementHint(msg string) string {
	if msg == "" {
		return ""
	}
	// Single-pass UTF-8 validity, rune-count bound (<= 500), and already-normalized check.
	clean := msg[0] != ' ' && msg[len(msg)-1] != ' '
	prevSpace := false
	runes := 0
	asciiOnly := true
	for i := 0; i < len(msg); {
		c := msg[i]
		if c < utf8.RuneSelf {
			runes++
			if runes > 500 {
				return ""
			}
			if clean {
				if c == ' ' {
					if prevSpace {
						clean = false
					} else {
						prevSpace = true
					}
				} else if c < ' ' {
					clean = false
				} else {
					prevSpace = false
				}
			}
			i++
			continue
		}
		asciiOnly = false
		r, size := utf8.DecodeRuneInString(msg[i:])
		if r == utf8.RuneError && size == 1 {
			return ""
		}
		runes++
		if runes > 500 {
			return ""
		}
		if clean {
			if unicode.IsSpace(r) {
				clean = false
			} else {
				prevSpace = false
			}
		}
		i += size
	}
	if clean {
		return msg
	}
	var stackBuf [512]byte
	var out []byte
	if len(msg) <= len(stackBuf) {
		out = stackBuf[:0]
	} else {
		out = make([]byte, 0, len(msg))
	}
	pendingSpace := false
	started := false
	if asciiOnly {
		for i := 0; i < len(msg); i++ {
			c := msg[i]
			if c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r' {
				if started {
					pendingSpace = true
				}
				continue
			}
			if pendingSpace {
				out = append(out, ' ')
				pendingSpace = false
			}
			out = append(out, c)
			started = true
		}
	} else {
		for _, r := range msg {
			if unicode.IsSpace(r) {
				if started {
					pendingSpace = true
				}
				continue
			}
			if pendingSpace {
				out = append(out, ' ')
				pendingSpace = false
			}
			out = utf8.AppendRune(out, r)
			started = true
		}
	}
	return string(out)
}
