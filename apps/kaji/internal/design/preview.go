package design

import (
	"crypto/rand"
	"html"
	"strings"
	"unicode/utf8"
)

// Preview isolates a standalone export in an opaque frame. By default only our picker can execute. The user explicitly enables prototype scripts for the current file.
func Preview(source string, interactive bool) string {
	nonce := rand.Text()
	scripts := "'nonce-" + nonce + "'"
	tool := `<script nonce="` + nonce + `">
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
</script><style>[data-kaji-hover]{outline:2px solid #6366f1!important;outline-offset:-2px;cursor:crosshair!important}</style>`
	if interactive {
		scripts = "'unsafe-inline'"
		// A link to another page would replace the prototype with a blank one.
		tool = `<script>
addEventListener("click", e => {
  const link = e.composedPath().find(n => n instanceof Element && n.localName === "a" && n.hasAttribute("href"));
  if (link && !/^\s*(#|javascript:)/i.test(link.getAttribute("href"))) e.preventDefault();
}, true);
</script>`
	}
	// Without a base of its own, a srcdoc frame resolves "#section" against the page around it and loads that page in place of the design. The base precedes the policy, which forbids any other.
	content := `<!doctype html><meta charset="utf-8"><base href="about:srcdoc"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src ` + scripts + `; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'">` + tool + source
	return `<!doctype html><meta name="referrer" content="no-referrer"><style>body{margin:0}iframe{display:block;width:100%;height:100vh;border:0;background:#fff}</style><script>addEventListener("message",e=>{if(e.source===frames[0] && typeof e.data==="string" && e.data.length<=500)window.nsgo.postMessage(e.data)})</script><iframe sandbox="allow-scripts" srcdoc="` + html.EscapeString(content) + `"></iframe>`
}

// ElementHint is display-only until the user explicitly asks for a revision.
func ElementHint(msg string) string {
	if !utf8.ValidString(msg) || utf8.RuneCountInString(msg) > 500 {
		return ""
	}
	return strings.Join(strings.Fields(msg), " ")
}
