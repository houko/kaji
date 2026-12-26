package browserauto

import (
	"encoding/json"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const consoleGlobal = "__KAJI_BROWSER_RUNTIME__"

// ConsoleMessage is the type of the message a page sends the app when its console, its color scheme or whether text is selected in it changed: page tells one load of a page from the next, errors is how many errors it has had, dark whether it draws in the dark scheme, and selected whether text is selected. The text itself stays in the page until the user asks for it.
const ConsoleMessage = "kaji-console"

// RuntimeScript runs before each page's own scripts. It keeps the last console messages and page errors for browser_logs and the console, tells the app about new ones a few times a second at most, and while an automation command runs it answers JavaScript dialogs as Paseo's host does (alerts accepted; confirm and prompt dismissed) and records them for the command's result. Outside commands the page's dialogs behave as usual.
const RuntimeScript = `(() => {
  if (window.` + consoleGlobal + `) return;
  const logs = [];
  const dialogs = [];
  let active = 0;
  let seq = 0, errors = 0, waiting = false, selected = false;
  const page = Date.now().toString(36) + Math.random().toString(36).slice(2);
  const later = window.setTimeout.bind(window);
  const styleOf = window.getComputedStyle.bind(window);
  const prefersDark = window.matchMedia('(prefers-color-scheme: dark)');
  // The scheme the browser uses for the page: the root's color-scheme, else that of a meta tag.
  const dark = () => {
    let scheme = styleOf(document.documentElement).colorScheme || 'normal';
    if (scheme === 'normal') {
      const meta = document.querySelector('meta[name="color-scheme" i][content]');
      scheme = meta ? meta.content.toLowerCase() : '';
    }
    const names = scheme.split(/\s+/);
    return names.includes('dark') && (prefersDark.matches || !names.includes('light'));
  };
  // A frame has a console of its own that nobody reads.
  const notify = () => {
    if (waiting || window.top !== window) return;
    waiting = true;
    later(() => {
      waiting = false;
      if (window.nsgo && window.nsgo.postMessage) window.nsgo.postMessage(JSON.stringify({ type: '` + ConsoleMessage + `', page, errors, dark: dark(), selected }));
    }, 300);
  };
  const describe = (v) => {
    if (typeof v === 'string') return v;
    if (v instanceof Error) return v.stack || (v.name + ': ' + v.message);
    try { const s = JSON.stringify(v); return s === undefined ? String(v) : s; } catch (e) { return String(v); }
  };
  const push = (level, message, source, line) => {
    const entry = { id: ++seq, level, message: String(message).slice(0, 4000), timestamp: Date.now() };
    if (source) entry.source = String(source).slice(0, 2000);
    if (line) entry.line = Number(line);
    logs.push(entry);
    if (logs.length > 200) logs.shift();
    if (level === 'error') errors++;
    notify();
  };
  for (const level of ['log', 'info', 'warn', 'error', 'debug']) {
    const original = console[level];
    if (typeof original !== 'function') continue;
    console[level] = function (...args) {
      try { push(level, args.map(describe).join(' ')); } catch (e) {}
      return original.apply(this, args);
    };
  }
  window.addEventListener('error', (e) => push('error', e.message || 'Script error', e.filename, e.lineno));
  window.addEventListener('unhandledrejection', (e) => push('error', 'Unhandled promise rejection: ' + describe(e.reason)));
  const originalAlert = window.alert, originalConfirm = window.confirm, originalPrompt = window.prompt;
  const record = (type, message, action, defaultValue) => {
    const d = { type, message: String(message === undefined ? '' : message), action, timestamp: Date.now() };
    if (defaultValue !== undefined) d.defaultValue = String(defaultValue);
    if (dialogs.length < 20) dialogs.push(d);
  };
  window.alert = function (message) { if (active > 0) { record('alert', message, 'accepted'); return; } return originalAlert.apply(window, arguments); };
  window.confirm = function (message) { if (active > 0) { record('confirm', message, 'dismissed'); return false; } return originalConfirm.apply(window, arguments); };
  window.prompt = function (message, defaultValue) { if (active > 0) { record('prompt', message, 'dismissed', defaultValue); return null; } return originalPrompt.apply(window, arguments); };
  Object.defineProperty(window, '` + consoleGlobal + `', {
    configurable: false,
    enumerable: false,
    value: {
      logs,
      begin() { active += 1; return true; },
      end() { active = Math.max(0, active - 1); return dialogs.splice(0); }
    }
  });
  document.addEventListener('selectionchange', () => {
    const s = document.getSelection();
    const now = !!s && !s.isCollapsed;
    if (now === selected) return;
    selected = now;
    notify();
  });
  // The styles of the page are there once it has loaded.
  for (const event of ['DOMContentLoaded', 'load']) window.addEventListener(event, notify);
  prefersDark.addEventListener('change', notify);
  notify();
})()`

// SelectionScript returns the text that is selected in the page, no more than the app takes of it.
var SelectionScript = fmt.Sprintf(`(() => { const s = document.getSelection(); return s ? s.toString().slice(0, %d) : ''; })()`, 4*protocol.ResponseQuoteMaxChars)

// BeginCommandScript marks the start of an automation command so the page's dialogs are answered and recorded.
const BeginCommandScript = `(() => { const rt = window.` + consoleGlobal + `; return rt ? rt.begin() : false; })()`

// EndCommandScript ends the command and returns the dialogs it handled.
const EndCommandScript = `(() => { const rt = window.` + consoleGlobal + `; return rt ? rt.end() : []; })()`

// ParseDialogs reads EndCommandScript's result.
func ParseDialogs(resultJSON string) []protocol.BrowserDialogEvent {
	var out []protocol.BrowserDialogEvent
	if json.Unmarshal([]byte(resultJSON), &out) != nil {
		return nil
	}
	return out
}

// Actionability is an actionability wait result.
type Actionability struct {
	OK     bool    `json:"ok"`
	Reason string  `json:"reason"`
	Detail string  `json:"detail"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
}

// ActionabilityScript waits up to timeoutMs for the element to be visible, enabled (and editable when asked), scrolled into view, stable for two layout samples and the hit target at its center, then returns that point in viewport CSS pixels. It is Paseo's actionability check.
func ActionabilityScript(resolveExpr string, editable bool, timeoutMs int) string {
	return fmt.Sprintf(`(async () => {
  const deadline = performance.now() + %d;
  const requiresEditable = %t;
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const nearlyEqual = (a, b) => Math.abs(a - b) < 0.25;
  const sameRect = (a, b) => nearlyEqual(a.x, b.x) && nearlyEqual(a.y, b.y) && nearlyEqual(a.width, b.width) && nearlyEqual(a.height, b.height);
  const centerPoint = (rect) => ({
    x: Math.min(Math.max(rect.left + rect.width / 2, 0), Math.max(window.innerWidth - 1, 0)),
    y: Math.min(Math.max(rect.top + rect.height / 2, 0), Math.max(window.innerHeight - 1, 0)),
  });
  const isDisabled = (el) => {
    if (el.closest && el.closest('[aria-disabled="true"]')) return true;
    if ('disabled' in el && el.disabled) return true;
    return Boolean(el.closest && el.closest('fieldset[disabled]'));
  };
  const isEditable = (el) => {
    if (el.isContentEditable) return true;
    const tag = el.tagName && el.tagName.toLowerCase();
    if (tag === 'textarea' || tag === 'select') return !el.readOnly && !isDisabled(el);
    if (tag !== 'input') return false;
    const type = (el.getAttribute('type') || 'text').toLowerCase();
    if (['button', 'checkbox', 'color', 'file', 'hidden', 'image', 'radio', 'range', 'reset', 'submit'].includes(type)) return false;
    return !el.readOnly && !isDisabled(el);
  };
  const isVisible = (el, rect) => {
    const style = getComputedStyle(el);
    return rect.width > 0 && rect.height > 0 && style.visibility !== 'hidden' && style.display !== 'none' && Number(style.opacity || '1') !== 0;
  };
  const receivesEvents = (el, p) => {
    const hit = document.elementFromPoint(p.x, p.y);
    return Boolean(hit && (hit === el || el.contains(hit)));
  };
  let detail = 'not actionable';
  while (performance.now() <= deadline) {
    const el = %s;
    if (!el || !el.isConnected) return { ok: false, reason: 'stale_ref', detail: 'ref no longer resolves' };
    const rect = el.getBoundingClientRect();
    if (!isVisible(el, rect)) { detail = 'not visible'; await sleep(25); continue; }
    if (isDisabled(el)) { detail = 'disabled'; await sleep(25); continue; }
    if (requiresEditable && !isEditable(el)) { detail = 'not editable'; await sleep(25); continue; }
    if (el.scrollIntoView) el.scrollIntoView({ block: 'center', inline: 'center' });
    await sleep(16);
    const first = el.getBoundingClientRect();
    await sleep(16);
    const second = el.getBoundingClientRect();
    if (!sameRect(first, second)) { detail = 'moving'; continue; }
    const p = centerPoint(second);
    if (!receivesEvents(el, p)) { detail = 'covered'; await sleep(25); continue; }
    return { ok: true, x: p.x, y: p.y };
  }
  return { ok: false, reason: 'timeout', detail };
})()`, timeoutMs, editable, resolveExpr)
}

// RefResult is the result of a ref action script.
type RefResult struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

func refScript(resolveExpr, body string) string {
	return `(() => {
  const element = ` + resolveExpr + `;
  if (!element || !element.isConnected) return { ok: false, reason: 'stale_ref' };
` + body + `
})()`
}

// FillScript sets an input-like element's value the way frameworks observe it, as Paseo's fill.
func FillScript(resolveExpr, value string) string {
	return refScript(resolveExpr, `  element.scrollIntoView({ block: 'center', inline: 'center' });
  element.focus();
  const nextValue = `+jsonString(value)+`;
  if ('value' in element) {
    const view = element.ownerDocument.defaultView;
    let prototype = null;
    if (element.tagName === 'INPUT') prototype = view.HTMLInputElement.prototype;
    else if (element.tagName === 'TEXTAREA') prototype = view.HTMLTextAreaElement.prototype;
    // Bypass instance setters so framework value trackers observe the input event as a change.
    if (prototype) Object.getOwnPropertyDescriptor(prototype, 'value').set.call(element, nextValue);
    else element.value = nextValue;
    element.dispatchEvent(new Event('input', { bubbles: true }));
    element.dispatchEvent(new Event('change', { bubbles: true }));
    return { ok: true };
  }
  element.textContent = nextValue;
  element.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: nextValue }));
  return { ok: true };`)
}

// SelectScript chooses the option whose value, or failing that whose label, is value.
func SelectScript(resolveExpr, value string) string {
	return refScript(resolveExpr, `  const nextValue = `+jsonString(value)+`;
  if (element.tagName !== 'SELECT') return { ok: false, reason: 'unsupported', detail: 'element is not a select' };
  element.scrollIntoView({ block: 'center', inline: 'center' });
  element.focus();
  const options = Array.from(element.options);
  const option = options.find((o) => o.value === nextValue) || options.find((o) => (o.label || o.textContent || '').trim() === nextValue);
  if (!option) return { ok: false, reason: 'unsupported', detail: 'no option with value or label ' + JSON.stringify(nextValue) };
  element.value = option.value;
  element.dispatchEvent(new Event('input', { bubbles: true }));
  element.dispatchEvent(new Event('change', { bubbles: true }));
  return { ok: true, detail: option.value };`)
}

// FocusScript focuses the element so trusted typing reaches it.
func FocusScript(resolveExpr string) string {
	return refScript(resolveExpr, `  if (element.scrollIntoView) element.scrollIntoView({ block: 'center', inline: 'center' });
  if (typeof element.focus === 'function') element.focus();
  const active = document.activeElement;
  if (active !== element && !(active && element.contains(active))) return { ok: false, reason: 'unsupported', detail: 'element cannot take focus' };
  return { ok: true };`)
}

// InsertTextScript types text into the focused element with script events, for hosts that cannot send trusted input.
func InsertTextScript(text string) string {
	return `(() => {
  const el = document.activeElement;
  if (!el || el === document.body) return { ok: false, reason: 'unsupported', detail: 'no element has focus' };
  const text = ` + jsonString(text) + `;
  if (document.execCommand && document.execCommand('insertText', false, text)) return { ok: true };
  if ('value' in el) {
    const start = el.selectionStart ?? el.value.length, end = el.selectionEnd ?? el.value.length;
    el.value = el.value.slice(0, start) + text + el.value.slice(end);
    el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: text }));
    return { ok: true };
  }
  return { ok: false, reason: 'unsupported', detail: 'focused element does not accept text' };
})()`
}

// KeyScript dispatches a key press with script events to the focused element, for hosts that cannot send trusted input.
func KeyScript(key string) string {
	return `(() => {
  const el = document.activeElement || document.body;
  const key = ` + jsonString(key) + `;
  const init = { key, bubbles: true, cancelable: true, composed: true };
  const down = el.dispatchEvent(new KeyboardEvent('keydown', init));
  el.dispatchEvent(new KeyboardEvent('keyup', init));
  if (down && key === 'Enter' && el.form && el.tagName === 'INPUT') el.form.requestSubmit ? el.form.requestSubmit() : el.form.submit();
  return { ok: true };
})()`
}

func modifierInit(mods []string) string {
	has := func(m string) bool {
		for _, x := range mods {
			if x == m {
				return true
			}
		}
		return false
	}
	return fmt.Sprintf("altKey: %t, ctrlKey: %t, metaKey: %t, shiftKey: %t", has("Alt"), has("Control"), has("Meta"), has("Shift"))
}

// SyntheticClickScript clicks at (x, y) with pointer and mouse events for the button, click count and modifiers a trusted primary click cannot express.
func SyntheticClickScript(resolveExpr string, x, y float64, button string, double bool, modifiers []string) string {
	btn, buttons := 0, 1
	switch button {
	case "middle":
		btn, buttons = 1, 4
	case "right":
		btn, buttons = 2, 2
	}
	return refScript(resolveExpr, fmt.Sprintf(`  const x = %g, y = %g;
  const target = document.elementFromPoint(x, y) || element;
  const base = { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, screenX: x, screenY: y, button: %d, %s };
  const clickOnce = (detail) => {
    target.dispatchEvent(new PointerEvent('pointerdown', { ...base, buttons: %d, detail, pointerType: 'mouse', isPrimary: true }));
    target.dispatchEvent(new MouseEvent('mousedown', { ...base, buttons: %d, detail }));
    if (detail === 1 && typeof element.focus === 'function') element.focus();
    target.dispatchEvent(new PointerEvent('pointerup', { ...base, buttons: 0, detail, pointerType: 'mouse', isPrimary: true }));
    target.dispatchEvent(new MouseEvent('mouseup', { ...base, buttons: 0, detail }));
    if (base.button === 0) target.dispatchEvent(new MouseEvent('click', { ...base, buttons: 0, detail }));
    else if (base.button === 1) target.dispatchEvent(new PointerEvent('auxclick', { ...base, buttons: 0, detail, pointerType: 'mouse' }));
  };
  clickOnce(1);
  if (base.button === 2) target.dispatchEvent(new MouseEvent('contextmenu', { ...base, buttons: 0, detail: 1 }));
  if (%t) {
    clickOnce(2);
    target.dispatchEvent(new MouseEvent('dblclick', { ...base, buttons: 0, detail: 2 }));
  }
  return { ok: true };`, x, y, btn, modifierInit(modifiers), buttons, buttons, double))
}

// HoverScript moves a synthetic pointer onto the element.
func HoverScript(resolveExpr string, x, y float64) string {
	return refScript(resolveExpr, fmt.Sprintf(`  const x = %g, y = %g;
  const target = document.elementFromPoint(x, y) || element;
  const base = { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y };
  target.dispatchEvent(new PointerEvent('pointerover', { ...base, pointerType: 'mouse', isPrimary: true }));
  target.dispatchEvent(new PointerEvent('pointerenter', { ...base, bubbles: false, pointerType: 'mouse', isPrimary: true }));
  target.dispatchEvent(new MouseEvent('mouseover', base));
  target.dispatchEvent(new MouseEvent('mouseenter', { ...base, bubbles: false }));
  target.dispatchEvent(new PointerEvent('pointermove', { ...base, pointerType: 'mouse', isPrimary: true }));
  target.dispatchEvent(new MouseEvent('mousemove', base));
  return { ok: true };`, x, y))
}

// DragScript drags the source element onto the target with pointer, mouse and HTML drag-and-drop events.
func DragScript(sourceExpr, targetExpr string, sx, sy, tx, ty float64) string {
	return fmt.Sprintf(`(() => {
  const source = %s, target = %s;
  if (!source || !source.isConnected || !target || !target.isConnected) return { ok: false, reason: 'stale_ref' };
  const sx = %g, sy = %g, tx = %g, ty = %g;
  const at = (x, y, fallback) => document.elementFromPoint(x, y) || fallback;
  const mouse = (type, el, x, y, buttons) => el.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, button: 0, buttons }));
  const pointer = (type, el, x, y, buttons) => el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, button: 0, buttons, pointerType: 'mouse', isPrimary: true }));
  const dt = new DataTransfer();
  const drag = (type, el, x, y) => el.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, dataTransfer: dt }));
  const from = at(sx, sy, source);
  pointer('pointerdown', from, sx, sy, 1); mouse('mousedown', from, sx, sy, 1);
  const midX = (sx + tx) / 2, midY = (sy + ty) / 2;
  pointer('pointermove', from, midX, midY, 1); mouse('mousemove', from, midX, midY, 1);
  const started = drag('dragstart', source, sx, sy);
  const to = at(tx, ty, target);
  pointer('pointermove', to, tx, ty, 1); mouse('mousemove', to, tx, ty, 1);
  if (started) {
    drag('dragenter', to, tx, ty);
    drag('dragover', to, tx, ty);
    drag('drop', to, tx, ty);
    drag('dragend', source, tx, ty);
  }
  pointer('pointerup', to, tx, ty, 0); mouse('mouseup', to, tx, ty, 0);
  return { ok: true };
})()`, sourceExpr, targetExpr, sx, sy, tx, ty)
}

// ScrollScript scrolls the scrollable area under the element, or the page without one, and reports the element's center.
func ScrollScript(resolveExpr string, dx, dy float64) string {
	if resolveExpr == "" {
		return fmt.Sprintf(`(() => { const s = document.scrollingElement || document.documentElement; s.scrollBy(%g, %g); return { ok: true }; })()`, dx, dy)
	}
	return refScript(resolveExpr, fmt.Sprintf(`  const canScroll = (el) => {
    const style = getComputedStyle(el);
    const y = /(auto|scroll|overlay)/.test(style.overflowY) && el.scrollHeight > el.clientHeight;
    const x = /(auto|scroll|overlay)/.test(style.overflowX) && el.scrollWidth > el.clientWidth;
    return x || y;
  };
  let area = element;
  while (area && area !== document.body && area !== document.documentElement && !canScroll(area)) area = area.parentElement;
  if (!area || area === document.body || area === document.documentElement) area = document.scrollingElement || document.documentElement;
  const rect = element.getBoundingClientRect();
  const x = rect.left + rect.width / 2, y = rect.top + rect.height / 2;
  element.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, composed: true, view: window, clientX: x, clientY: y, deltaX: %g, deltaY: %g }));
  area.scrollBy(%g, %g);
  return { ok: true, detail: JSON.stringify({ x, y }) };`, dx, dy, dx, dy))
}

// UploadScript sets files on a file input with a DataTransfer, which WebKit and Chromium both accept from script.
func UploadScript(resolveExpr string, files []protocol.BrowserUploadFile) string {
	type jsFile struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Data string `json:"data"`
	}
	list := make([]jsFile, 0, len(files))
	for _, f := range files {
		list = append(list, jsFile{Name: f.Name, Type: f.MimeType, Data: f.DataBase64})
	}
	payload, _ := json.Marshal(list)
	return refScript(resolveExpr, `  if (!(element instanceof HTMLInputElement) || element.type !== 'file') return { ok: false, reason: 'unsupported', detail: 'element is not a file input' };
  const files = `+string(payload)+`;
  if (files.length > 1 && !element.multiple) return { ok: false, reason: 'unsupported', detail: 'the file input accepts one file' };
  const dt = new DataTransfer();
  for (const f of files) {
    const bin = atob(f.data);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    dt.items.add(new File([bytes], f.name, { type: f.type || 'application/octet-stream' }));
  }
  element.files = dt.files;
  element.dispatchEvent(new Event('input', { bubbles: true }));
  element.dispatchEvent(new Event('change', { bubbles: true }));
  return { ok: true };`)
}

// EvaluateResult is the result of EvaluateScript.
type EvaluateResult struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	JSON   string `json:"json"`
}

// EvaluateScript calls the session's function in the page, with the ref's element when given, and returns its awaited result as JSON. A non-function expression is returned as its value.
func EvaluateScript(function, resolveExpr string) string {
	elementExpr := "undefined"
	if resolveExpr != "" {
		elementExpr = resolveExpr
	}
	return `(async () => {
  const __kajiHasRef = ` + fmt.Sprintf("%t", resolveExpr != "") + `;
  const __kajiElement = ` + elementExpr + `;
  if (__kajiHasRef && (!__kajiElement || !__kajiElement.isConnected)) return { ok: false, reason: 'stale_ref' };
  const __kajiFn = (
` + function + `
  );
  const __kajiValue = typeof __kajiFn === 'function' ? await (__kajiHasRef ? __kajiFn(__kajiElement) : __kajiFn()) : await __kajiFn;
  let json;
  try { json = JSON.stringify(__kajiValue === undefined ? null : __kajiValue); } catch (e) { json = JSON.stringify(String(__kajiValue)); }
  if (json === undefined) json = JSON.stringify(String(__kajiValue));
  return { ok: true, json };
})()`
}

// BoundEvaluateJSON caps an evaluate result at Paseo's 80000-character bound.
func BoundEvaluateJSON(s string) (string, bool) {
	if len(s) <= maxEvaluateResultBytes {
		return s, false
	}
	cut := maxEvaluateResultBytes - 1000
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// ConsoleScript returns the console entries the runtime kept, the last ones when the page has added more to them.
const ConsoleScript = `(window.` + consoleGlobal + ` ? window.` + consoleGlobal + `.logs.slice(-200) : [])`

// LogsScript returns the last console entries the runtime kept and the page's resource timing entries.
func LogsScript(maxEntries int) string {
	return fmt.Sprintf(`(() => {
  const rt = window.%s;
  const consoleEntries = rt ? rt.logs.slice(-%d) : [];
  const network = performance.getEntriesByType('resource').concat(performance.getEntriesByType('navigation')).slice(-%d).map((e) => ({
    url: e.name,
    method: e.initiatorType === 'navigation' ? 'GET' : undefined,
    type: e.initiatorType || (e.entryType === 'navigation' ? 'navigation' : undefined),
    status: typeof e.responseStatus === 'number' && e.responseStatus > 0 ? e.responseStatus : undefined,
    startTime: e.startTime,
    duration: e.duration,
    transferSize: typeof e.transferSize === 'number' ? e.transferSize : undefined,
  }));
  return { console: consoleEntries, network };
})()`, consoleGlobal, maxEntries, maxEntries)
}

// PageTextScript returns the page's visible text and URL for browser_wait.
const PageTextScript = `({ url: location.href, text: document.body ? (document.body.innerText || '') : '' })`

// PageMetricsScript returns the scroll geometry full-page screenshots need.
const PageMetricsScript = `({ scrollX: window.scrollX, scrollY: window.scrollY, innerWidth: window.innerWidth, innerHeight: window.innerHeight, scrollHeight: Math.max(document.documentElement.scrollHeight, document.body ? document.body.scrollHeight : 0) })`

// ScrollToScript scrolls the page to (x, y) at once.
func ScrollToScript(x, y float64) string {
	return fmt.Sprintf(`(() => { window.scrollTo({ left: %g, top: %g, behavior: 'instant' }); return window.scrollY; })()`, x, y)
}

// PageMetrics is PageMetricsScript's result.
type PageMetrics struct {
	ScrollX      float64 `json:"scrollX"`
	ScrollY      float64 `json:"scrollY"`
	InnerWidth   float64 `json:"innerWidth"`
	InnerHeight  float64 `json:"innerHeight"`
	ScrollHeight float64 `json:"scrollHeight"`
}

// StaleRefMessage is the error sessions see for a stale or unknown ref.
func StaleRefMessage(ref string) string {
	return fmt.Sprintf("Browser element ref %s is stale or not from the latest snapshot of this tab. Call browser_snapshot and use a ref from it.", ref)
}
