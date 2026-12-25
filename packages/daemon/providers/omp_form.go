//go:build !js

package providers

import (
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/net/html"
)

// The HTML <form> OMP 19.1+ sends with extension_ui_request method "form" (its `ask` tool), read the way OMP's own form parser reads it where the reply depends on it: which controls are fields, option values, defaults, array versus single choices and the free-text "Other" answer. OMP validates the reply against its parse and rejects unknown names or option values. Layout is reduced to plain prompt text, because Kaji shows each field as one question. Ported from Paseo providers/omp/html-form.ts and form-question.ts.

type ompFormOption struct {
	value    string
	label    string
	checked  bool
	disabled bool
}

type ompFormField struct {
	choice      bool
	name        string
	control     string // "radio" | "checkbox" | "select" for choices
	multi       bool
	other       bool
	prompt      string
	options     []ompFormOption
	required    bool
	value       string // text fields
	placeholder string
}

type ompHTMLForm struct {
	fields []*ompFormField
	notes  string
}

var (
	ompSkippedTags = setOf("button", "head", "iframe", "link", "meta", "noscript", "script", "style", "svg", "template", "title")
	ompBlockTags   = setOf("address", "article", "aside", "blockquote", "dd", "details", "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "h1", "h2", "h3", "h4", "h5", "h6", "header", "hr", "legend", "li", "main", "nav", "p", "section", "summary")
	ompControlTags = setOf("input", "select", "textarea")
	ompIgnoredIn   = setOf("button", "file", "hidden", "image", "reset", "submit")
	ompSpaces      = regexp.MustCompile(`\s+`)
	ompInlineSpace = regexp.MustCompile(`[^\S\n]+`)
	ompLineSpace   = regexp.MustCompile(` ?\n ?`)
	ompOtherLabel  = regexp.MustCompile(`(?i)^\s*other\b`)
	ompCellTag     = regexp.MustCompile(`^t[dh]$`)
)

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

func isElem(n *html.Node) bool { return n.Type == html.ElementNode }

func attrOf(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func findElem(n *html.Node, match func(*html.Node) bool) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !isElem(c) {
			continue
		}
		if match(c) {
			return c
		}
		if f := findElem(c, match); f != nil {
			return f
		}
	}
	return nil
}

func collectElems(n *html.Node, match func(*html.Node) bool, out []*html.Node) []*html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !isElem(c) {
			continue
		}
		if match(c) {
			out = append(out, c)
		}
		out = collectElems(c, match, out)
	}
	return out
}

func isControl(n *html.Node) bool { return ompControlTags[n.Data] }

// collapse renders source whitespace, newlines included, as one space; only <br> breaks a line.
func collapse(s string) string { return ompSpaces.ReplaceAllString(s, " ") }

func normalizeText(s string) string {
	s = ompInlineSpace.ReplaceAllString(s, " ")
	s = ompLineSpace.ReplaceAllString(s, "\n")
	return strings.TrimSpace(s)
}

func rawText(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		} else {
			b.WriteString(rawText(c))
		}
	}
	return b.String()
}

// visibleText is the text of n, skipping controls and, when skipLabels, nested labels.
func visibleText(n *html.Node, skipLabels bool) string {
	var parts []string
	var visit func(*html.Node)
	visit = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			parts = append(parts, collapse(cur.Data))
			return
		}
		if !isElem(cur) {
			return
		}
		tag := cur.Data
		if ompSkippedTags[tag] || ompControlTags[tag] || (skipLabels && tag == "label") {
			return
		}
		switch tag {
		case "br":
			parts = append(parts, "\n")
			return
		case "img":
			alt, _ := attrOf(cur, "alt")
			parts = append(parts, alt)
			return
		}
		if ompBlockTags[tag] {
			parts = append(parts, " ")
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		visit(c)
	}
	return normalizeText(strings.Join(parts, ""))
}

type ompFormReader struct {
	root     *html.Node
	fields   []*ompFormField
	groups   map[string]*ompFormField
	labelFor map[string]*html.Node
	context  []string
	inline   []string
}

func parseOMPForm(src string) (ompHTMLForm, error) {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return ompHTMLForm{}, err
	}
	root := findElem(doc, func(n *html.Node) bool { return n.Data == "form" })
	if root == nil {
		root = doc
	}
	r := &ompFormReader{root: root, groups: map[string]*ompFormField{}, labelFor: map[string]*html.Node{}}
	ids := map[string]bool{}
	for _, c := range collectElems(root, isControl, nil) {
		if id, ok := attrOf(c, "id"); ok && id != "" {
			ids[id] = true
		}
	}
	for _, l := range collectElems(root, func(n *html.Node) bool { return n.Data == "label" }, nil) {
		if target, ok := attrOf(l, "for"); ok && ids[target] && r.labelFor[target] == nil {
			r.labelFor[target] = l
		}
	}
	return r.read(), nil
}

func (r *ompFormReader) read() ompHTMLForm {
	r.walk(r.root, nil)
	r.flush()
	for _, f := range r.fields {
		if !f.choice || f.control == "select" || len(f.options) < 2 {
			continue
		}
		hasOther := false
		for _, o := range f.options {
			if ompOtherLabel.MatchString(o.label) {
				hasOther = true
			}
		}
		f.other = !hasOther
	}
	var named []*ompFormField
	seen := map[string]bool{}
	for _, f := range r.fields {
		if f.name == "" || seen[f.name] {
			continue
		}
		seen[f.name] = true
		named = append(named, f)
	}
	return ompHTMLForm{fields: named, notes: r.takeContext()}
}

// walk visits children; label is non-nil inside a <label> that wraps a control.
func (r *ompFormReader) walk(n *html.Node, label *string) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		r.visit(c, label)
	}
}

func (r *ompFormReader) visit(n *html.Node, label *string) {
	if n.Type == html.TextNode {
		if label == nil {
			r.inline = append(r.inline, collapse(n.Data))
		}
		return
	}
	if !isElem(n) {
		return
	}
	tag := n.Data
	if ompSkippedTags[tag] {
		return
	}
	if ompControlTags[tag] {
		r.control(n, label)
		return
	}
	if label != nil {
		if tag == "label" {
			r.label(n)
		} else {
			r.walk(n, label)
		}
		return
	}
	switch tag {
	case "br":
		r.inline = append(r.inline, "\n")
		return
	case "img":
		alt, _ := attrOf(n, "alt")
		r.inline = append(r.inline, alt)
		return
	case "label":
		r.label(n)
		return
	case "ul", "ol":
		r.list(n, tag == "ol")
		return
	case "pre":
		r.flush()
		r.context = append(r.context, "```\n"+strings.TrimRight(strings.TrimPrefix(rawText(n), "\n"), " \t\r\n")+"\n```")
		return
	case "table":
		r.table(n)
		return
	}
	if ompBlockTags[tag] {
		r.flush()
		r.walk(n, nil)
		r.flush()
		return
	}
	r.walk(n, nil)
}

func (r *ompFormReader) label(l *html.Node) {
	if target, ok := attrOf(l, "for"); ok && r.labelFor[target] == l {
		return
	}
	if findElem(l, isControl) == nil {
		r.walk(l, nil)
		return
	}
	r.flush()
	text := visibleText(l, true)
	r.walk(l, &text)
}

func (r *ompFormReader) list(n *html.Node, ordered bool) {
	r.flush()
	if findElem(n, isControl) != nil {
		r.walk(n, nil)
		r.flush()
		return
	}
	var lines []string
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !isElem(c) || c.Data != "li" {
			continue
		}
		t := visibleText(c, false)
		if t == "" {
			continue
		}
		marker := "-"
		if ordered {
			marker = fmt.Sprintf("%d.", len(lines)+1)
		}
		lines = append(lines, marker+" "+t)
	}
	if len(lines) > 0 {
		r.context = append(r.context, strings.Join(lines, "\n"))
	}
}

func (r *ompFormReader) table(n *html.Node) {
	r.flush()
	if findElem(n, isControl) != nil {
		// A table of controls is layout: each cell reads as its own block.
		for _, cell := range collectElems(n, func(e *html.Node) bool { return ompCellTag.MatchString(e.Data) }, nil) {
			r.walk(cell, nil)
			r.flush()
		}
		return
	}
	var rows []string
	for _, row := range collectElems(n, func(e *html.Node) bool { return e.Data == "tr" }, nil) {
		var cells []string
		for c := row.FirstChild; c != nil; c = c.NextSibling {
			if isElem(c) && ompCellTag.MatchString(c.Data) {
				cells = append(cells, visibleText(c, false))
			}
		}
		if line := strings.Join(cells, " | "); line != "" {
			rows = append(rows, line)
		}
	}
	if len(rows) > 0 {
		r.context = append(r.context, strings.Join(rows, "\n"))
	}
}

func (r *ompFormReader) control(c *html.Node, wrapping *string) {
	r.flush()
	label := ""
	if wrapping != nil && *wrapping != "" {
		label = *wrapping
	} else {
		label = r.detachedLabel(c)
	}
	name, _ := attrOf(c, "name")
	_, required := attrOf(c, "required")
	switch c.Data {
	case "select":
		_, multi := attrOf(c, "multiple")
		var options []ompFormOption
		for _, o := range collectElems(c, func(e *html.Node) bool { return e.Data == "option" }, nil) {
			text := strings.TrimSpace(ompSpaces.ReplaceAllString(rawText(o), " "))
			value, ok := attrOf(o, "value")
			if !ok {
				value = text
			}
			_, sel := attrOf(o, "selected")
			_, dis := attrOf(o, "disabled")
			options = append(options, ompFormOption{value: value, label: text, checked: sel, disabled: dis})
		}
		// A single select always has a selection: the first enabled option unless one is marked.
		if !multi {
			marked := false
			for _, o := range options {
				marked = marked || o.checked
			}
			if !marked {
				for i := range options {
					if !options[i].disabled {
						options[i].checked = true
						break
					}
				}
			}
		}
		r.fields = append(r.fields, &ompFormField{choice: true, name: name, control: "select", multi: multi, prompt: r.prompt(label), options: options, required: required})
		return
	case "textarea":
		ph, _ := attrOf(c, "placeholder")
		value := rawText(c)
		if strings.HasPrefix(value, "\r\n") {
			value = value[2:]
		} else {
			value = strings.TrimPrefix(value, "\n")
		}
		r.fields = append(r.fields, &ompFormField{name: name, prompt: r.prompt(label), value: value, placeholder: ph, required: required})
		return
	}
	typ, ok := attrOf(c, "type")
	if !ok {
		typ = "text"
	}
	typ = strings.ToLower(typ)
	if ompIgnoredIn[typ] {
		return
	}
	value, hasValue := attrOf(c, "value")
	if typ == "radio" || typ == "checkbox" {
		optLabel := label
		if optLabel == "" {
			optLabel = value
		}
		if optLabel == "" {
			optLabel = name
		}
		if !hasValue {
			value = "on"
		}
		_, checked := attrOf(c, "checked")
		_, disabled := attrOf(c, "disabled")
		opt := ompFormOption{value: value, label: optLabel, checked: checked, disabled: disabled}
		key := typ + "\x00" + name
		if g := r.groups[key]; g != nil {
			g.options = append(g.options, opt)
			g.required = g.required || required
			return
		}
		f := &ompFormField{choice: true, name: name, control: typ, multi: typ == "checkbox", prompt: r.prompt(""), options: []ompFormOption{opt}, required: required}
		r.groups[key] = f
		r.fields = append(r.fields, f)
		return
	}
	ph, _ := attrOf(c, "placeholder")
	r.fields = append(r.fields, &ompFormField{name: name, prompt: r.prompt(label), value: value, placeholder: ph, required: required})
}

// detachedLabel is the label of a control outside a wrapping <label>: <label for>, then aria-label, then title.
func (r *ompFormReader) detachedLabel(c *html.Node) string {
	if id, ok := attrOf(c, "id"); ok {
		if l := r.labelFor[id]; l != nil {
			return visibleText(l, true)
		}
	}
	if v, ok := attrOf(c, "aria-label"); ok {
		return normalizeText(v)
	}
	v, _ := attrOf(c, "title")
	return normalizeText(v)
}

func (r *ompFormReader) prompt(label string) string {
	parts := []string{}
	if ctx := r.takeContext(); ctx != "" {
		parts = append(parts, ctx)
	}
	if label != "" {
		parts = append(parts, label)
	}
	return strings.Join(parts, "\n\n")
}

func (r *ompFormReader) takeContext() string {
	t := strings.Join(r.context, "\n\n")
	r.context = nil
	return t
}

func (r *ompFormReader) flush() {
	t := normalizeText(strings.Join(r.inline, ""))
	r.inline = nil
	if t != "" {
		r.context = append(r.context, t)
	}
}

// ompFieldQuestion is one form field as a question, and how the answer becomes the field's value.
type ompFieldQuestion struct {
	name     string
	question protocol.SessionQuestionItem
	// value maps the answer (nil for none) to the form value: a string, a []string, or nil to omit the field.
	value func(answer *string) any
	// add puts typed text beside a given answer; it is nil for a field that takes its options only.
	add func(answer, text string) string
}

const ompDefaultTag = "Default"

func ompCardOption(label string, isDefault bool) protocol.SessionQuestionOption {
	if isDefault {
		return protocol.SessionQuestionOption{Label: label, Description: ompDefaultTag}
	}
	return protocol.SessionQuestionOption{Label: label}
}

type labeledOption struct {
	ompFormOption
	cardLabel string
}

// labelOptions makes answer labels unique; multi-select answers are joined with ", ", so those labels must not contain ", ".
func labelOptions(options []ompFormOption, multi bool) []labeledOption {
	used := map[string]bool{}
	out := make([]labeledOption, 0, len(options))
	for i, o := range options {
		label := o.label
		if label == "" {
			label = o.value
		}
		card := label
		if multi {
			card = strings.ReplaceAll(label, ", ", ",")
		}
		if used[card] {
			card = card + " (" + o.value + ")"
		}
		if used[card] {
			card = fmt.Sprintf("%s %d", card, i+1)
		}
		used[card] = true
		out = append(out, labeledOption{o, card})
	}
	return out
}

// splitMultiSelect reads a ", "-joined multi-select answer back into known labels, longest first, and a trailing free-text remainder.
func splitMultiSelect(answer string, labels []string) ([]string, string) {
	remaining := answer
	var selected []string
	sorted := append([]string(nil), labels...)
	sort.SliceStable(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	for remaining != "" {
		found := ""
		for _, l := range sorted {
			taken := false
			for _, s := range selected {
				taken = taken || s == l
			}
			if !taken && (remaining == l || strings.HasPrefix(remaining, l+", ")) {
				found = l
				break
			}
		}
		if found == "" {
			break
		}
		selected = append(selected, found)
		if remaining == found {
			remaining = ""
		} else {
			remaining = remaining[len(found)+2:]
		}
	}
	return selected, remaining
}

func ompChoiceQuestion(f *ompFormField) ompFieldQuestion {
	var enabled []ompFormOption
	for _, o := range f.options {
		if !o.disabled {
			enabled = append(enabled, o)
		}
	}
	// A lone checkbox is a yes/no question: checked gives its value, unchecked omits it.
	if f.control == "checkbox" && len(f.options) == 1 && len(enabled) == 1 {
		opt := enabled[0]
		prompt := strings.TrimSpace(strings.Join(nonEmptyStrings(f.prompt, opt.label), "\n\n"))
		if prompt == "" {
			prompt = f.name
		}
		return ompFieldQuestion{
			name:     f.name,
			question: protocol.SessionQuestionItem{Header: f.name, Question: prompt, Options: []protocol.SessionQuestionOption{ompCardOption("Yes", opt.checked), ompCardOption("No", false)}, OptionsOnly: true},
			value: func(a *string) any {
				checked := opt.checked
				if a != nil {
					checked = *a == "Yes"
				}
				if checked {
					return opt.value
				}
				return nil
			},
		}
	}
	// OMP reports an array for checkbox groups and multi-selects of two or more options.
	array := f.multi && len(f.options) > 1
	options := labelOptions(enabled, array)
	var defaults []string
	valueOf := map[string]string{}
	var labels []string
	for _, o := range options {
		if o.checked {
			defaults = append(defaults, o.value)
		}
		valueOf[o.cardLabel] = o.value
		labels = append(labels, o.cardLabel)
	}
	// An optional multi-select without Other gets an explicit None choice so zero selections can be answered.
	none := ""
	if array && !f.other && !f.required {
		none = "None"
		if _, taken := valueOf[none]; taken {
			none = "No selection"
		}
		labels = append(labels, none)
	}
	q := protocol.SessionQuestionItem{Header: f.name, Question: f.prompt, MultiSelect: array, OptionsOnly: !f.other}
	if q.Question == "" {
		q.Question = f.name
	}
	for _, o := range options {
		q.Options = append(q.Options, ompCardOption(o.cardLabel, o.checked))
	}
	if none != "" {
		q.Options = append(q.Options, protocol.SessionQuestionOption{Label: none})
	}
	first := func() any {
		if len(defaults) > 0 {
			return defaults[0]
		}
		return nil
	}
	var add func(answer, text string) string
	if f.other {
		sep := "\n"
		if array {
			sep = ", "
		}
		add = func(answer, text string) string { return answer + sep + text }
	}
	return ompFieldQuestion{
		name:     f.name,
		question: q,
		add:      add,
		value: func(a *string) any {
			typed := ""
			if a != nil {
				typed = strings.TrimSpace(*a)
			}
			if typed == "" {
				if array {
					return append([]string{}, defaults...)
				}
				return first()
			}
			if !array {
				if v, ok := valueOf[typed]; ok {
					return v
				}
				if f.other {
					return typed
				}
				return first()
			}
			selected, custom := splitMultiSelect(typed, labels)
			values := []string{}
			for _, l := range selected {
				if v, ok := valueOf[l]; ok {
					values = append(values, v)
				}
			}
			if f.other && custom != "" {
				dup := false
				for _, v := range values {
					dup = dup || v == custom
				}
				if !dup {
					values = append(values, custom)
				}
			}
			return values
		},
	}
}

func ompFieldQuestionFor(f *ompFormField) ompFieldQuestion {
	if f.choice {
		return ompChoiceQuestion(f)
	}
	q := protocol.SessionQuestionItem{Header: f.name, Question: f.prompt}
	if q.Question == "" {
		q.Question = f.name
	}
	// A prefilled value is a one-tap option beside the text input.
	if f.value != "" {
		q.Options = []protocol.SessionQuestionOption{ompCardOption(f.value, true)}
	}
	return ompFieldQuestion{name: f.name, question: q, value: func(a *string) any {
		if a != nil && *a != "" {
			return *a
		}
		return f.value
	}, add: func(answer, text string) string {
		if answer == f.value {
			return text
		}
		return answer + "\n" + text
	}}
}

func nonEmptyStrings(values ...string) []string {
	var out []string
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ompFormQuestion is an OMP form shown as one question per named control.
type ompFormQuestion struct {
	fields []ompFieldQuestion
}

func newOMPFormQuestion(src string) (ompFormQuestion, error) {
	form, err := parseOMPForm(src)
	if err != nil {
		return ompFormQuestion{}, err
	}
	var fields []ompFieldQuestion
	for _, f := range form.fields {
		fields = append(fields, ompFieldQuestionFor(f))
	}
	if len(fields) == 0 {
		// A form without answerable fields still needs a reply: Continue submits empty data.
		text := form.notes
		if text == "" {
			text = "Continue?"
		}
		fields = append(fields, ompFieldQuestion{
			question: protocol.SessionQuestionItem{Header: "Response", Question: text, Options: []protocol.SessionQuestionOption{{Label: "Continue"}}, OptionsOnly: true},
			value:    func(*string) any { return nil },
		})
	} else if form.notes != "" {
		last := &fields[len(fields)-1]
		last.question.Question += "\n\n" + form.notes
	}
	return ompFormQuestion{fields: fields}, nil
}

func (q ompFormQuestion) questions() []protocol.SessionQuestionItem {
	out := make([]protocol.SessionQuestionItem, 0, len(q.fields))
	for _, f := range q.fields {
		out = append(out, f.question)
	}
	return out
}

// data is the form data OMP validates against its own parse of the same HTML.
func (q ompFormQuestion) data(answers map[string]string) map[string]any {
	data := map[string]any{}
	answers = q.withNote(answers)
	for _, f := range q.fields {
		var a *string
		if v, ok := answers[f.question.Header]; ok {
			a = &v
		}
		if v := f.value(a); v != nil && f.name != "" {
			data[f.name] = v
		}
	}
	return data
}

// withNote is answers with their note as the answer to each field that takes typed text and has none, else beside the last answer that takes it.
func (q ompFormQuestion) withNote(answers map[string]string) map[string]string {
	note := questionNote(q.questions(), answers)
	if note == "" {
		return answers
	}
	answers = maps.Clone(answers)
	noted, last := false, -1
	for i, f := range q.fields {
		if f.add == nil {
			continue
		}
		last = i
		if strings.TrimSpace(answers[f.question.Header]) == "" {
			answers[f.question.Header], noted = note, true
		}
	}
	if last >= 0 && !noted {
		f := q.fields[last]
		answers[f.question.Header] = f.add(answers[f.question.Header], note)
	}
	return answers
}
