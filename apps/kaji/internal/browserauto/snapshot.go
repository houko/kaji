// Package browserauto holds the page-side scripts and pure helpers a Kaji browser host uses to run browser_* session commands in a web view: the ARIA snapshot with element refs, actionability waits, synthetic input, dialog and console capture, and full-page screenshot stitching. It is a port of Paseo's desktop browser-automation feature.
package browserauto

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

const (
	snapshotMarker         = "__KAJI_ARIA_SNAPSHOT__"
	runtimeGlobal          = "__KAJI_BROWSER_AUTOMATION__"
	truncationMarker       = `- text: "Snapshot truncated."`
	maxRenderedTextLength  = 80_000
	maxEvaluateResultBytes = 80_000
)

// SnapshotScript walks the page's DOM into an ARIA tree, records actionable elements under @eN refs in the page, and returns the tree with each ref's fingerprint.
//
// Adapted from Playwright's injected ARIA snapshot model through Paseo. Copyright (c) Microsoft Corporation. Licensed under the Apache License, Version 2.0.
const SnapshotScript = `(() => {
  const MARKER = '` + snapshotMarker + `';
  const MAX_NODES = 1500;
  const MAX_REFS = 500;
  const MAX_TEXT_LENGTH = 80000;
  const ACTIONABLE_ROLES = new Set(['button','checkbox','combobox','link','menuitem','option','radio','searchbox','slider','spinbutton','switch','tab','textbox','treeitem']);
  function normalizeText(value) {
    return String(value || '').replace(/[\u200b\u00ad]/g, '').replace(/[\r\n\s\t]+/g, ' ').trim();
  }
  function visibilityFor(element) {
    if (!(element instanceof Element)) return false;
    const style = window.getComputedStyle(element);
    if (style.display === 'none' || style.visibility === 'hidden' || Number(style.opacity) === 0) return false;
    const rect = element.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0 ? 'box' : 'boxless';
  }
  function explicitRole(element) {
    const role = element.getAttribute('role');
    if (!role || role === 'presentation' || role === 'none') return null;
    return role.split(/\s+/)[0].toLowerCase();
  }
  function implicitRole(element) {
    const tag = element.tagName.toLowerCase();
    if (/^h[1-6]$/.test(tag)) return 'heading';
    if (tag === 'a' && element.hasAttribute('href')) return 'link';
    if (tag === 'button') return 'button';
    if (tag === 'select') return 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (element instanceof HTMLElement && element.isContentEditable) return 'textbox';
    if (tag === 'summary') return 'button';
    if (tag === 'main') return 'main';
    if (tag === 'nav') return 'navigation';
    if (tag === 'header') return 'banner';
    if (tag === 'footer') return 'contentinfo';
    if (tag === 'section') return element.getAttribute('aria-label') ? 'region' : null;
    if (tag === 'ul' || tag === 'ol') return 'list';
    if (tag === 'li') return 'listitem';
    if (tag === 'table') return 'table';
    if (tag === 'tr') return 'row';
    if (tag === 'th') return 'columnheader';
    if (tag === 'td') return 'cell';
    if (tag === 'iframe') return 'iframe';
    if (tag === 'input') {
      const type = (element.getAttribute('type') || 'text').toLowerCase();
      if (type === 'checkbox') return 'checkbox';
      if (type === 'radio') return 'radio';
      if (type === 'button' || type === 'submit' || type === 'reset') return 'button';
      if (type === 'range') return 'slider';
      if (type === 'number') return 'spinbutton';
      if (type === 'search') return 'searchbox';
      if (type === 'hidden') return null;
      return 'textbox';
    }
    return null;
  }
  function roleFor(element) { return explicitRole(element) || implicitRole(element); }
  function labelText(element) {
    if (!(element instanceof HTMLElement)) return '';
    if (element.id) {
      const escapedId = window.CSS && typeof window.CSS.escape === 'function' ? window.CSS.escape(element.id) : String(element.id).replace(/"/g, '\\"');
      const label = document.querySelector('label[for="' + escapedId + '"]');
      if (label) return normalizeText(label.textContent);
    }
    const closestLabel = element.closest('label');
    return closestLabel ? normalizeText(closestLabel.textContent) : '';
  }
  function nameFor(element, role) {
    const tag = element.tagName.toLowerCase();
    const labelledBy = element.getAttribute('aria-labelledby');
    if (labelledBy) {
      const text = labelledBy.split(/\s+/).map((id) => (document.getElementById(id) || {}).textContent || '').join(' ');
      const normalized = normalizeText(text);
      if (normalized) return normalized;
    }
    const pieces = [
      element.getAttribute('aria-label'),
      labelText(element),
      element.getAttribute('alt'),
      element.getAttribute('title'),
      tag === 'input' || tag === 'textarea' ? element.getAttribute('placeholder') : null,
      tag === 'input' || tag === 'textarea' ? element.value : null,
      role === 'button' || role === 'link' || role === 'heading' || ACTIONABLE_ROLES.has(role) ? element.textContent : null
    ];
    return normalizeText(pieces.find((piece) => normalizeText(piece).length > 0) || '');
  }
  function fingerprintNameFor(element, role, name) {
    const tag = element.tagName.toLowerCase();
    if (tag !== 'input' && tag !== 'textarea') return name;
    const mutableValue = normalizeText(element.value);
    if (!mutableValue || name !== mutableValue) return name;
    return '';
  }
  function inheritedDisabled(element) {
    if (!(element instanceof Element)) return false;
    if (element.hasAttribute('disabled') || element.getAttribute('aria-disabled') === 'true') return true;
    if (element.closest('fieldset[disabled]')) return true;
    return element.closest('[aria-disabled="true"]') !== null;
  }
  function isActionable(element, role, visibility) {
    if (!role || !ACTIONABLE_ROLES.has(role)) return false;
    if (visibility !== 'box') return false;
    if (inheritedDisabled(element)) return false;
    return true;
  }
  function fingerprintFor(element, role, name) {
    return { role, name: fingerprintNameFor(element, role, name), tagName: element.tagName.toLowerCase(), type: element.getAttribute('type') || '', ariaLabel: element.getAttribute('aria-label') || '' };
  }
  function fingerprintMatches(element, fingerprint) {
    const role = roleFor(element) || 'generic';
    const name = nameFor(element, role);
    const current = fingerprintFor(element, role, name);
    return current.role === fingerprint.role && current.name === fingerprint.name && current.tagName === fingerprint.tagName && current.type === fingerprint.type && current.ariaLabel === fingerprint.ariaLabel;
  }
  function ensureRuntime() {
    const runtime = {
      refs: new Map(),
      resolve(ref, fingerprint) {
        const element = this.refs.get(ref);
        if (!element || !element.isConnected || !fingerprintMatches(element, fingerprint)) return { ok: false, reason: 'stale_ref' };
        return { ok: true, element };
      }
    };
    Object.defineProperty(window, '` + runtimeGlobal + `', { configurable: true, enumerable: false, value: runtime });
    return runtime;
  }
  function stateAttributes(element, role) {
    const attrs = [];
    if (role === 'heading') {
      const tag = element.tagName.toLowerCase();
      const level = /^h[1-6]$/.test(tag) ? Number(tag.slice(1)) : Number(element.getAttribute('aria-level') || 0);
      if (level) attrs.push('level=' + level);
    }
    if (element.matches && element.matches('input[type="checkbox"], input[type="radio"]')) attrs.push('checked=' + (element.checked ? 'true' : 'false'));
    if (element.getAttribute('aria-checked')) attrs.push('checked=' + element.getAttribute('aria-checked'));
    if (element.getAttribute('aria-expanded')) attrs.push('expanded=' + element.getAttribute('aria-expanded'));
    if (element.getAttribute('aria-pressed')) attrs.push('pressed=' + element.getAttribute('aria-pressed'));
    if (element.getAttribute('aria-selected')) attrs.push('selected=' + element.getAttribute('aria-selected'));
    return attrs;
  }
  let nodeCount = 0, refCount = 0, iframeCount = 0, maxDepth = 0, truncated = false, textBudget = MAX_TEXT_LENGTH;
  const runtime = ensureRuntime();
  const refsList = [];
  function countNode(depth) {
    if (nodeCount >= MAX_NODES) { truncated = true; return false; }
    nodeCount += 1;
    maxDepth = Math.max(maxDepth, depth);
    return true;
  }
  function cappedText(text) {
    if (text.length <= textBudget) { textBudget -= text.length; return text; }
    truncated = true;
    const capped = text.slice(0, Math.max(0, textBudget));
    textBudget = 0;
    return capped;
  }
  function visitNode(domNode, depth) {
    if (!countNode(depth)) return null;
    if (domNode.nodeType === Node.TEXT_NODE) {
      const text = cappedText(normalizeText(domNode.textContent));
      if (!text) return null;
      return { kind: 'text', text };
    }
    if (!(domNode instanceof Element)) return null;
    const visibility = visibilityFor(domNode);
    if (!visibility) return null;
    if (domNode.getAttribute('aria-hidden') === 'true') return null;
    const role = roleFor(domNode);
    const name = role ? nameFor(domNode, role) : '';
    const children = [];
    for (const child of Array.from(domNode.childNodes)) {
      const childSnapshot = visitNode(child, depth + 1);
      if (childSnapshot) children.push(childSnapshot);
      if (truncated) break;
    }
    if (domNode.tagName.toLowerCase() === 'iframe') iframeCount += 1;
    if (visibility === 'boxless') return children.length > 0 ? { kind: 'group', children } : null;
    if (!role && children.length === 0) return null;
    const node = role ? { kind: 'role', role: role || 'generic', name, attributes: stateAttributes(domNode, role), children: [] } : { kind: 'group', children: [] };
    node.children = children;
    const actionable = role ? isActionable(domNode, role, visibility) : false;
    if (actionable && refCount < MAX_REFS) {
      const ref = '@e' + (refCount + 1);
      refCount += 1;
      runtime.refs.set(ref, domNode);
      const fingerprint = fingerprintFor(domNode, role, name);
      node.ref = ref;
      node.fingerprint = fingerprint;
      refsList.push({ ref, fingerprint });
    } else if (actionable) {
      truncated = true;
    }
    return node;
  }
  const root = { kind: 'role', role: 'document', name: normalizeText(document.title), attributes: [], children: [] };
  for (const child of Array.from(document.body ? document.body.childNodes : document.documentElement.childNodes)) {
    const childSnapshot = visitNode(child, 1);
    if (childSnapshot) root.children.push(childSnapshot);
    if (truncated) break;
  }
  return {
    marker: MARKER,
    url: location.href,
    title: document.title,
    root,
    refs: refsList,
    truncated,
    stats: { nodeCount, refCount, textLength: 0, iframeCount, maxDepth }
  };
})()`

// Fingerprint identifies the element a ref pointed to, so a ref to a replaced element is reported stale instead of acting on the wrong one.
type Fingerprint struct {
	Role      string `json:"role"`
	Name      string `json:"name"`
	TagName   string `json:"tagName"`
	Type      string `json:"type"`
	AriaLabel string `json:"ariaLabel"`
}

type snapshotNode struct {
	Kind       string         `json:"kind"`
	Role       string         `json:"role,omitempty"`
	Name       string         `json:"name,omitempty"`
	Text       string         `json:"text,omitempty"`
	Attributes []string       `json:"attributes,omitempty"`
	Ref        string         `json:"ref,omitempty"`
	Children   []snapshotNode `json:"children,omitempty"`
}

type rawSnapshot struct {
	Marker string       `json:"marker"`
	URL    string       `json:"url"`
	Title  string       `json:"title"`
	Root   snapshotNode `json:"root"`
	Refs   []struct {
		Ref         string      `json:"ref"`
		Fingerprint Fingerprint `json:"fingerprint"`
	} `json:"refs"`
	Truncated bool `json:"truncated"`
	Stats     struct {
		NodeCount   int `json:"nodeCount"`
		IframeCount int `json:"iframeCount"`
		MaxDepth    int `json:"maxDepth"`
	} `json:"stats"`
}

// Snapshot is a rendered ARIA snapshot.
type Snapshot struct {
	URL         string
	Title       string
	Text        string
	Truncated   bool
	NodeCount   int
	RefCount    int
	IframeCount int
	MaxDepth    int
	Refs        map[string]Fingerprint
}

const (
	flatKindRole  uint8 = 0
	flatKindGroup uint8 = 1
	flatKindText  uint8 = 2
)

type flatNode struct {
	role       string
	name       string
	text       string
	ref        string
	attrStart  int32
	attrEnd    int32
	firstChild int32
	nextSib    int32
	kind       uint8
}

type flatRef struct {
	ref string
	fp  Fingerprint
}

type snapshotArena struct {
	nodes []flatNode
	attrs []string
	refs  []flatRef
}

var snapshotArenaPool = sync.Pool{
	New: func() any {
		return &snapshotArena{
			nodes: make([]flatNode, 0, 256),
			attrs: make([]string, 0, 128),
			refs:  make([]flatRef, 0, 64),
		}
	},
}

// ParseSnapshot reads SnapshotScript's result (the JSON the web view returned) and renders it as Paseo's aria-yaml text.
func ParseSnapshot(resultJSON string) (Snapshot, error) {
	if snap, ok, err := parseSnapshotFast(resultJSON); ok {
		return snap, err
	}
	return parseSnapshotSlow(resultJSON)
}

func parseSnapshotSlow(resultJSON string) (Snapshot, error) {
	var raw rawSnapshot
	if err := json.Unmarshal([]byte(resultJSON), &raw); err != nil {
		return Snapshot{}, fmt.Errorf("parse snapshot: %w", err)
	}
	if raw.Marker != snapshotMarker {
		return Snapshot{}, fmt.Errorf("parse snapshot: page returned no snapshot")
	}
	var b strings.Builder
	est := raw.Stats.NodeCount * 40
	if est > maxRenderedTextLength+1024 {
		est = maxRenderedTextLength + 1024
	}
	if est > 0 {
		b.Grow(est)
	}
	hasLine := false
	renderNodeTo(&b, &raw.Root, 0, &hasLine)
	text := "- document"
	if hasLine {
		text = b.String()
	}
	text, truncated := capRendered(text, raw.Truncated)
	refs := make(map[string]Fingerprint, len(raw.Refs))
	for _, r := range raw.Refs {
		refs[r.Ref] = r.Fingerprint
	}
	return Snapshot{
		URL:         raw.URL,
		Title:       raw.Title,
		Text:        text,
		Truncated:   truncated,
		NodeCount:   raw.Stats.NodeCount,
		RefCount:    len(refs),
		IframeCount: raw.Stats.IframeCount,
		MaxDepth:    raw.Stats.MaxDepth,
		Refs:        refs,
	}, nil
}

type snapshotParser struct {
	s     string
	pos   int
	arena *snapshotArena
}

func (p *snapshotParser) skipWS() {
	s := p.s
	i := p.pos
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			p.pos = i
			return
		}
	}
	p.pos = i
}

func (p *snapshotParser) consumeByte(ch byte) bool {
	s := p.s
	i := p.pos
	if i < len(s) {
		c := s[i]
		if c == ch {
			p.pos = i + 1
			return true
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			p.skipWS()
			if p.pos < len(s) && s[p.pos] == ch {
				p.pos++
				return true
			}
		}
	}
	return false
}

func (p *snapshotParser) parseString() (string, bool) {
	s := p.s
	i := p.pos
	if i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		p.skipWS()
		i = p.pos
	}
	if i >= len(s) || s[i] != '"' {
		return "", false
	}
	i++
	start := i
	rel := strings.IndexByte(s[start:], '"')
	if rel < 0 {
		return "", false
	}
	end := start + rel
	sub := s[start:end]
	// Fast validation of s[start:end] for unescaped control chars (< 0x20) or backslash ('\\') using 8-byte SWAR.
	hasSpecial := false
	k := 0
	for ; k+8 <= len(sub); k += 8 {
		w := uint64(sub[k]) | uint64(sub[k+1])<<8 | uint64(sub[k+2])<<16 | uint64(sub[k+3])<<24 |
			uint64(sub[k+4])<<32 | uint64(sub[k+5])<<40 | uint64(sub[k+6])<<48 | uint64(sub[k+7])<<56
		x := w ^ 0x5c5c5c5c5c5c5c5c
		if (((w - 0x2020202020202020) & ^w) | ((x - 0x0101010101010101) & ^x)) & 0x8080808080808080 != 0 {
			hasSpecial = true
			break
		}
	}
	if !hasSpecial {
		for ; k < len(sub); k++ {
			c := sub[k]
			if c == '\\' || c < 0x20 {
				hasSpecial = true
				break
			}
		}
	}
	if !hasSpecial {
		p.pos = end + 1
		return sub, true
	}
	// Slow path: string contains escape sequences or invalid control characters.
	j := start + k
	for j < len(s) {
		ch := s[j]
		if ch == '\\' {
			j += 2
			continue
		}
		if ch == '"' {
			var out string
			if err := json.Unmarshal([]byte(s[start-1:j+1]), &out); err != nil {
				return "", false
			}
			p.pos = j + 1
			return out, true
		}
		if ch < 0x20 {
			return "", false
		}
		j++
	}
	return "", false
}

func (p *snapshotParser) parseInt() (int, bool) {
	s := p.s
	i := p.pos
	if i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		p.skipWS()
		i = p.pos
	}
	if i >= len(s) {
		return 0, false
	}
	neg := false
	if s[i] == '-' {
		neg = true
		i++
		if i >= len(s) {
			return 0, false
		}
	}
	if s[i] < '0' || s[i] > '9' {
		return 0, false
	}
	if s[i] == '0' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
		return 0, false
	}
	val := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		val = val*10 + int(s[i]-'0')
		i++
	}
	if i < len(s) && (s[i] == '.' || s[i] == 'e' || s[i] == 'E') {
		return 0, false
	}
	p.pos = i
	if neg {
		return -val, true
	}
	return val, true
}

func (p *snapshotParser) parseBool() (bool, bool) {
	s := p.s
	i := p.pos
	if i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		p.skipWS()
		i = p.pos
	}
	if strings.HasPrefix(s[i:], "true") {
		p.pos = i + 4
		return true, true
	}
	if strings.HasPrefix(s[i:], "false") {
		p.pos = i + 5
		return false, true
	}
	return false, false
}

func (p *snapshotParser) tryNull() bool {
	s := p.s
	i := p.pos
	if i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		p.skipWS()
		i = p.pos
	}
	if i+4 <= len(s) && s[i] == 'n' && s[i:i+4] == "null" {
		p.pos = i + 4
		return true
	}
	return false
}

func (p *snapshotParser) skipValue(depth int) bool {
	if depth > 256 {
		return false
	}
	p.skipWS()
	if p.pos >= len(p.s) {
		return false
	}
	switch p.s[p.pos] {
	case '"':
		_, ok := p.parseString()
		return ok
	case '{':
		p.pos++
		if p.consumeByte('}') {
			return true
		}
		for {
			if _, ok := p.parseString(); !ok {
				return false
			}
			if !p.consumeByte(':') || !p.skipValue(depth+1) {
				return false
			}
			if p.consumeByte(',') {
				continue
			}
			return p.consumeByte('}')
		}
	case '[':
		p.pos++
		if p.consumeByte(']') {
			return true
		}
		for {
			if !p.skipValue(depth + 1) {
				return false
			}
			if p.consumeByte(',') {
				continue
			}
			return p.consumeByte(']')
		}
	case 't':
		if strings.HasPrefix(p.s[p.pos:], "true") {
			p.pos += 4
			return true
		}
		return false
	case 'f':
		if strings.HasPrefix(p.s[p.pos:], "false") {
			p.pos += 5
			return true
		}
		return false
	case 'n':
		if strings.HasPrefix(p.s[p.pos:], "null") {
			p.pos += 4
			return true
		}
		return false
	default:
		// Number
		s := p.s
		i := p.pos
		if s[i] == '-' {
			i++
			if i >= len(s) {
				return false
			}
		}
		if s[i] == '0' {
			i++
		} else if s[i] >= '1' && s[i] <= '9' {
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		} else {
			return false
		}
		if i < len(s) && s[i] == '.' {
			i++
			if i >= len(s) || s[i] < '0' || s[i] > '9' {
				return false
			}
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		}
		if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
			i++
			if i < len(s) && (s[i] == '+' || s[i] == '-') {
				i++
			}
			if i >= len(s) || s[i] < '0' || s[i] > '9' {
				return false
			}
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		}
		p.pos = i
		return true
	}
}

func (p *snapshotParser) parseNode(depth int) (int32, bool) {
	if depth > 256 {
		return -1, false
	}
	if !p.consumeByte('{') {
		return -1, false
	}
	idx := int32(len(p.arena.nodes))
	p.arena.nodes = append(p.arena.nodes, flatNode{firstChild: -1, nextSib: -1})
	if p.consumeByte('}') {
		return idx, true
	}
	for {
		key, ok := p.parseString()
		if !ok || !p.consumeByte(':') {
			return -1, false
		}
		switch key {
		case "kind":
			v, ok := p.parseString()
			if !ok {
				return -1, false
			}
			switch v {
			case "group":
				p.arena.nodes[idx].kind = flatKindGroup
			case "text":
				p.arena.nodes[idx].kind = flatKindText
			default:
				p.arena.nodes[idx].kind = flatKindRole
			}
		case "role":
			v, ok := p.parseString()
			if !ok {
				return -1, false
			}
			p.arena.nodes[idx].role = v
		case "name":
			v, ok := p.parseString()
			if !ok {
				return -1, false
			}
			p.arena.nodes[idx].name = v
		case "text":
			v, ok := p.parseString()
			if !ok {
				return -1, false
			}
			p.arena.nodes[idx].text = v
		case "ref":
			v, ok := p.parseString()
			if !ok {
				return -1, false
			}
			p.arena.nodes[idx].ref = v
		case "attributes":
			if !p.tryNull() {
				if !p.consumeByte('[') {
					return -1, false
				}
				start := int32(len(p.arena.attrs))
				if !p.consumeByte(']') {
					for {
						a, ok := p.parseString()
						if !ok {
							return -1, false
						}
						p.arena.attrs = append(p.arena.attrs, a)
						if p.consumeByte(',') {
							continue
						}
						if !p.consumeByte(']') {
							return -1, false
						}
						break
					}
				}
				p.arena.nodes[idx].attrStart = start
				p.arena.nodes[idx].attrEnd = int32(len(p.arena.attrs))
			}
		case "children":
			if !p.tryNull() {
				if !p.consumeByte('[') {
					return -1, false
				}
				if !p.consumeByte(']') {
					var first, last int32 = -1, -1
					for {
						childIdx, ok := p.parseNode(depth + 1)
						if !ok {
							return -1, false
						}
						if first < 0 {
							first = childIdx
						} else {
							p.arena.nodes[last].nextSib = childIdx
						}
						last = childIdx
						if p.consumeByte(',') {
							continue
						}
						if !p.consumeByte(']') {
							return -1, false
						}
						break
					}
					p.arena.nodes[idx].firstChild = first
				}
			}
		default:
			if !p.skipValue(depth + 1) {
				return -1, false
			}
		}
		if p.consumeByte(',') {
			continue
		}
		if !p.consumeByte('}') {
			return -1, false
		}
		return idx, true
	}
}

func (p *snapshotParser) parseFingerprint() (Fingerprint, bool) {
	var fp Fingerprint
	if p.tryNull() {
		return fp, true
	}
	if !p.consumeByte('{') {
		return fp, false
	}
	if p.consumeByte('}') {
		return fp, true
	}
	for {
		key, ok := p.parseString()
		if !ok || !p.consumeByte(':') {
			return fp, false
		}
		switch key {
		case "role":
			if v, ok := p.parseString(); ok {
				fp.Role = v
			} else {
				return fp, false
			}
		case "name":
			if v, ok := p.parseString(); ok {
				fp.Name = v
			} else {
				return fp, false
			}
		case "tagName":
			if v, ok := p.parseString(); ok {
				fp.TagName = v
			} else {
				return fp, false
			}
		case "type":
			if v, ok := p.parseString(); ok {
				fp.Type = v
			} else {
				return fp, false
			}
		case "ariaLabel":
			if v, ok := p.parseString(); ok {
				fp.AriaLabel = v
			} else {
				return fp, false
			}
		default:
			if !p.skipValue(2) {
				return fp, false
			}
		}
		if p.consumeByte(',') {
			continue
		}
		return fp, p.consumeByte('}')
	}
}

func (p *snapshotParser) parseRefs() bool {
	if p.tryNull() {
		return true
	}
	if !p.consumeByte('[') {
		return false
	}
	if p.consumeByte(']') {
		return true
	}
	for {
		if !p.consumeByte('{') {
			return false
		}
		var ref string
		var fp Fingerprint
		if !p.consumeByte('}') {
			for {
				key, ok := p.parseString()
				if !ok || !p.consumeByte(':') {
					return false
				}
				switch key {
				case "ref":
					v, ok := p.parseString()
					if !ok {
						return false
					}
					ref = v
				case "fingerprint":
					f, ok := p.parseFingerprint()
					if !ok {
						return false
					}
					fp = f
				default:
					if !p.skipValue(2) {
						return false
					}
				}
				if p.consumeByte(',') {
					continue
				}
				if !p.consumeByte('}') {
					return false
				}
				break
			}
		}
		p.arena.refs = append(p.arena.refs, flatRef{ref: ref, fp: fp})
		if p.consumeByte(',') {
			continue
		}
		return p.consumeByte(']')
	}
}

func renderFlatNodeTo(b *strings.Builder, a *snapshotArena, idx int32, depth int, hasLine *bool) {
	n := &a.nodes[idx]
	if n.kind == flatKindGroup {
		for c := n.firstChild; c >= 0; c = a.nodes[c].nextSib {
			renderFlatNodeTo(b, a, c, depth, hasLine)
		}
		return
	}
	if *hasLine {
		b.WriteByte('\n')
	}
	*hasLine = true
	writeIndent(b, depth)
	if n.kind == flatKindText {
		b.WriteString("- text: ")
		writeJSONString(b, n.text)
		return
	}
	role := n.role
	if role == "" {
		role = "generic"
	}
	b.WriteString("- ")
	b.WriteString(role)
	if n.name != "" {
		b.WriteByte(' ')
		writeJSONString(b, n.name)
	}
	hasAttrs := n.attrEnd > n.attrStart
	if hasAttrs || n.ref != "" {
		b.WriteString(" [")
		for i := n.attrStart; i < n.attrEnd; i++ {
			if i > n.attrStart {
				b.WriteByte(' ')
			}
			b.WriteString(a.attrs[i])
		}
		if n.ref != "" {
			if hasAttrs {
				b.WriteByte(' ')
			}
			b.WriteString("ref=")
			b.WriteString(n.ref)
		}
		b.WriteByte(']')
	}
	for c := n.firstChild; c >= 0; c = a.nodes[c].nextSib {
		renderFlatNodeTo(b, a, c, depth+1, hasLine)
	}
}

func parseSnapshotFast(resultJSON string) (Snapshot, bool, error) {
	arena := snapshotArenaPool.Get().(*snapshotArena)
	arena.nodes = arena.nodes[:0]
	arena.attrs = arena.attrs[:0]
	arena.refs = arena.refs[:0]
	defer func() {
		clear(arena.nodes)
		clear(arena.attrs)
		clear(arena.refs)
		if cap(arena.nodes) <= 4096 && cap(arena.attrs) <= 4096 && cap(arena.refs) <= 1024 {
			arena.nodes = arena.nodes[:0]
			arena.attrs = arena.attrs[:0]
			arena.refs = arena.refs[:0]
			snapshotArenaPool.Put(arena)
		}
	}()

	p := snapshotParser{s: resultJSON, arena: arena}
	if !p.consumeByte('{') {
		return Snapshot{}, false, nil
	}
	var (
		marker      string
		url         string
		title       string
		truncated   bool
		nodeCount   int
		iframeCount int
		maxDepth    int
		rootIdx     int32 = -1
	)
	if !p.consumeByte('}') {
		for {
			key, ok := p.parseString()
			if !ok || !p.consumeByte(':') {
				return Snapshot{}, false, nil
			}
			switch key {
			case "marker":
				v, ok := p.parseString()
				if !ok {
					return Snapshot{}, false, nil
				}
				marker = v
			case "url":
				v, ok := p.parseString()
				if !ok {
					return Snapshot{}, false, nil
				}
				url = v
			case "title":
				v, ok := p.parseString()
				if !ok {
					return Snapshot{}, false, nil
				}
				title = v
			case "truncated":
				v, ok := p.parseBool()
				if !ok {
					return Snapshot{}, false, nil
				}
				truncated = v
			case "root":
				if !p.tryNull() {
					idx, ok := p.parseNode(0)
					if !ok {
						return Snapshot{}, false, nil
					}
					rootIdx = idx
				}
			case "refs":
				arena.refs = arena.refs[:0]
				if !p.parseRefs() {
					return Snapshot{}, false, nil
				}
			case "stats":
				if !p.tryNull() {
					if !p.consumeByte('{') {
						return Snapshot{}, false, nil
					}
					if !p.consumeByte('}') {
						for {
							sk, ok := p.parseString()
							if !ok || !p.consumeByte(':') {
								return Snapshot{}, false, nil
							}
							switch sk {
							case "nodeCount":
								v, ok := p.parseInt()
								if !ok {
									return Snapshot{}, false, nil
								}
								nodeCount = v
							case "iframeCount":
								v, ok := p.parseInt()
								if !ok {
									return Snapshot{}, false, nil
								}
								iframeCount = v
							case "maxDepth":
								v, ok := p.parseInt()
								if !ok {
									return Snapshot{}, false, nil
								}
								maxDepth = v
							default:
								if !p.skipValue(2) {
									return Snapshot{}, false, nil
								}
							}
							if p.consumeByte(',') {
								continue
							}
							if !p.consumeByte('}') {
								return Snapshot{}, false, nil
							}
							break
						}
					}
				}
			default:
				if !p.skipValue(1) {
					return Snapshot{}, false, nil
				}
			}
			if p.consumeByte(',') {
				continue
			}
			if !p.consumeByte('}') {
				return Snapshot{}, false, nil
			}
			break
		}
	}
	p.skipWS()
	if p.pos != len(p.s) {
		return Snapshot{}, false, nil
	}
	if marker != snapshotMarker {
		return Snapshot{}, true, fmt.Errorf("parse snapshot: page returned no snapshot")
	}

	var b strings.Builder
	est := nodeCount * 38
	if est <= 0 {
		est = len(arena.nodes) * 38
	}
	if est > maxRenderedTextLength+1024 {
		est = maxRenderedTextLength + 1024
	}
	if est > 0 {
		b.Grow(est)
	}
	hasLine := false
	if rootIdx >= 0 {
		renderFlatNodeTo(&b, arena, rootIdx, 0, &hasLine)
	} else {
		var zeroNode snapshotNode
		renderNodeTo(&b, &zeroNode, 0, &hasLine)
	}
	text := "- document"
	if hasLine {
		text = b.String()
	}
	text, truncated = capRendered(text, truncated)
	refs := make(map[string]Fingerprint, len(arena.refs))
	for i := range arena.refs {
		refs[arena.refs[i].ref] = arena.refs[i].fp
	}
	return Snapshot{
		URL:         url,
		Title:       title,
		Text:        text,
		Truncated:   truncated,
		NodeCount:   nodeCount,
		RefCount:    len(refs),
		IframeCount: iframeCount,
		MaxDepth:    maxDepth,
		Refs:        refs,
	}, true, nil
}

const indentSpaces = "                                                                "

func writeIndent(b *strings.Builder, depth int) {
	n := depth * 2
	for n > len(indentSpaces) {
		b.WriteString(indentSpaces)
		n -= len(indentSpaces)
	}
	if n > 0 {
		b.WriteString(indentSpaces[:n])
	}
}

func renderNodeTo(b *strings.Builder, n *snapshotNode, depth int, hasLine *bool) {
	if n.Kind == "group" {
		for i := range n.Children {
			renderNodeTo(b, &n.Children[i], depth, hasLine)
		}
		return
	}
	if *hasLine {
		b.WriteByte('\n')
	}
	*hasLine = true
	writeIndent(b, depth)
	if n.Kind == "text" {
		b.WriteString("- text: ")
		writeJSONString(b, n.Text)
		return
	}
	role := n.Role
	if role == "" {
		role = "generic"
	}
	b.WriteString("- ")
	b.WriteString(role)
	if n.Name != "" {
		b.WriteByte(' ')
		writeJSONString(b, n.Name)
	}
	if len(n.Attributes) > 0 || n.Ref != "" {
		b.WriteString(" [")
		for i, a := range n.Attributes {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(a)
		}
		if n.Ref != "" {
			if len(n.Attributes) > 0 {
				b.WriteByte(' ')
			}
			b.WriteString("ref=")
			b.WriteString(n.Ref)
		}
		b.WriteByte(']')
	}
	for i := range n.Children {
		renderNodeTo(b, &n.Children[i], depth+1, hasLine)
	}
}

// jsonSafeChar marks ASCII bytes that require no escaping in encoding/json.Marshal.
var jsonSafeChar = func() [256]bool {
	var t [256]bool
	for c := 0x20; c < 0x7f; c++ {
		t[c] = true
	}
	t['"'] = false
	t['\\'] = false
	t['<'] = false
	t['>'] = false
	t['&'] = false
	return t
}()

// writeJSONString appends json.Marshal(s) directly to b without allocation for common ASCII strings.
func writeJSONString(b *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		if !jsonSafeChar[s[i]] {
			raw, _ := json.Marshal(s)
			b.Write(raw)
			return
		}
	}
	b.WriteByte('"')
	b.WriteString(s)
	b.WriteByte('"')
}

func capRendered(snapshot string, alreadyTruncated bool) (string, bool) {
	if len(snapshot) <= maxRenderedTextLength && !alreadyTruncated {
		return snapshot, false
	}
	if len(snapshot)+1+len(truncationMarker) <= maxRenderedTextLength {
		return snapshot + "\n" + truncationMarker, true
	}
	capped := snapshot[:maxRenderedTextLength-len(truncationMarker)-1]
	if i := strings.LastIndexByte(capped, '\n'); i >= 0 {
		capped = capped[:i]
	}
	return capped + "\n" + truncationMarker, true
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// RefStore keeps the refs of each tab's latest snapshot.
type RefStore struct {
	mu   sync.Mutex
	tabs map[string]map[string]Fingerprint
}

// Set replaces a tab's refs with those of a new snapshot.
func (s *RefStore) Set(browserID string, refs map[string]Fingerprint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tabs == nil {
		s.tabs = make(map[string]map[string]Fingerprint)
	}
	s.tabs[browserID] = refs
}

// Clear forgets a tab's refs, as when it closes or navigates.
func (s *RefStore) Clear(browserID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tabs, browserID)
}

// ResolveExpression returns a JavaScript expression evaluating to the ref's live element, or null when it is stale; ok is false when the ref is not from the tab's latest snapshot.
func (s *RefStore) ResolveExpression(browserID, ref string) (string, bool) {
	s.mu.Lock()
	fp, ok := s.tabs[browserID][ref]
	s.mu.Unlock()
	if !ok {
		return "", false
	}
	fpJSON, _ := json.Marshal(fp)
	return fmt.Sprintf("(() => { const rt = window.%s; if (!rt) return null; const r = rt.resolve(%s, %s); return r && r.ok ? r.element : null; })()", runtimeGlobal, jsonString(ref), fpJSON), true
}
