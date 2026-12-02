//go:build !js

package workflows

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// evalContext resolves the paths a workflow expression can read, following Paseo's expression namespaces (packages/workflows/src/internal/expression.ts): inputs, values, event, subject, steps, gate, and execution, plus bare variable names for Kaji's legacy {{var}} templates.
type evalContext struct {
	vars      map[string]string
	values    map[string]string
	outputs   map[string]string
	exitCodes map[string]int
	stepOut   map[string]map[string]any
	outcomes  map[string]string
	attempts  map[string]int
	gate      map[string]string
	runID     string
	subject   string
}

func (c *evalContext) resolve(path string) any {
	parts := strings.Split(path, ".")
	switch parts[0] {
	case "inputs":
		if len(parts) == 2 {
			if v, ok := c.vars[parts[1]]; ok {
				return v
			}
		}
		return nil
	case "values":
		if len(parts) == 2 {
			if v, ok := c.values[parts[1]]; ok {
				return v
			}
		}
		return nil
	case "event":
		if v, ok := c.vars[path]; ok {
			return v
		}
		return nil
	case "subject":
		if len(parts) == 2 && parts[1] == "key" {
			return c.subject
		}
		return nil
	case "execution":
		if len(parts) == 2 && parts[1] == "id" {
			return c.runID
		}
		return nil
	case "gate":
		if len(parts) == 2 {
			if v, ok := c.gate[parts[1]]; ok {
				return v
			}
		}
		return nil
	case "steps":
		if len(parts) < 3 {
			return nil
		}
		id := parts[1]
		switch parts[2] {
		case "output":
			if v, ok := c.outputs[id]; ok {
				return v
			}
			return nil
		case "exitCode":
			if _, ok := c.outputs[id]; !ok {
				return nil
			}
			return float64(c.exitCodes[id])
		case "outcome":
			if v, ok := c.outcomes[id]; ok {
				return v
			}
			return nil
		case "attempts":
			return float64(c.attempts[id])
		case "outputs":
			var cur any = c.stepOut[id]
			if cur == nil {
				return nil
			}
			for _, seg := range parts[3:] {
				switch node := cur.(type) {
				case map[string]any:
					cur = node[seg]
				case []any:
					i, err := strconv.Atoi(seg)
					if err != nil || i < 0 || i >= len(node) {
						return nil
					}
					cur = node[i]
				default:
					return nil
				}
			}
			return cur
		}
		return nil
	}
	if v, ok := c.vars[path]; ok {
		return v
	}
	return nil
}

var templateRe = regexp.MustCompile(`\$?\{\{\s*([^{}]+?)\s*\}\}`)

// renderTemplate replaces every ${{ expr }} or {{ expr }} with the expression's value. Unknown paths render as an empty string.
func renderTemplate(s string, c *evalContext) string {
	return templateRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := templateRe.FindStringSubmatch(m)
		if v, ok := c.vars[strings.TrimSpace(sub[1])]; ok {
			return v
		}
		v, err := evalExpr(sub[1], c)
		if err != nil {
			return ""
		}
		return stringify(v)
	})
}

// evalCondition evaluates a `when` guard. A guard written as a template is unwrapped first, and a guard whose template renders to plain text uses Kaji's legacy `a == b` comparison.
func evalCondition(expr string, c *evalContext) (bool, error) {
	e := strings.TrimSpace(expr)
	if m := templateRe.FindStringSubmatchIndex(e); m != nil && m[0] == 0 && m[1] == len(e) {
		v, err := evalExpr(e[m[2]:m[3]], c)
		if err != nil {
			return false, err
		}
		return truthy(v), nil
	}
	if templateRe.MatchString(e) {
		return evalSimpleCondition(renderTemplate(e, c)), nil
	}
	v, err := evalExpr(e, c)
	if err != nil {
		return false, err
	}
	return truthy(v), nil
}

func stringify(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0
	case int:
		return t != 0
	case map[string]any, []any:
		return true
	default:
		return true
	}
}

// equalValues compares numerically when both sides read as numbers and by their string form otherwise, so `${{ steps.a.exitCode }} == 0` and `inputs.mode == 'fast'` both work.
func equalValues(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if af, aok := asNumber(a); aok {
		if bf, bok := asNumber(b); bok {
			return af == bf
		}
	}
	if ab, aok := a.(bool); aok {
		if bb, bok := b.(bool); bok {
			return ab == bb
		}
	}
	return stringify(a) == stringify(b)
}

func asNumber(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f, err == nil
	}
	return 0, false
}

// --- Parser: a small recursive-descent evaluator for ==, !=, &&, ||, ??, !, parentheses, literals, and paths. ---

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokPath
	tokString
	tokNumber
	tokOp
	tokLParen
	tokRParen
)

type token struct {
	kind tokenKind
	text string
}

func tokenize(src string) ([]token, error) {
	var toks []token
	rs := []rune(src)
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case unicode.IsSpace(r):
			i++
		case r == '(':
			toks = append(toks, token{tokLParen, "("})
			i++
		case r == ')':
			toks = append(toks, token{tokRParen, ")"})
			i++
		case r == '\'' || r == '"':
			j := i + 1
			var b strings.Builder
			for j < len(rs) && rs[j] != r {
				if rs[j] == '\\' && j+1 < len(rs) {
					j++
				}
				b.WriteRune(rs[j])
				j++
			}
			if j >= len(rs) {
				return nil, fmt.Errorf("unterminated string in %q", src)
			}
			toks = append(toks, token{tokString, b.String()})
			i = j + 1
		case strings.HasPrefix(string(rs[i:]), "=="), strings.HasPrefix(string(rs[i:]), "!="),
			strings.HasPrefix(string(rs[i:]), "&&"), strings.HasPrefix(string(rs[i:]), "||"),
			strings.HasPrefix(string(rs[i:]), "??"):
			toks = append(toks, token{tokOp, string(rs[i : i+2])})
			i += 2
		case r == '!':
			toks = append(toks, token{tokOp, "!"})
			i++
		case unicode.IsDigit(r) || (r == '-' && i+1 < len(rs) && unicode.IsDigit(rs[i+1])):
			j := i + 1
			for j < len(rs) && (unicode.IsDigit(rs[j]) || rs[j] == '.') {
				j++
			}
			toks = append(toks, token{tokNumber, string(rs[i:j])})
			i = j
		case unicode.IsLetter(r) || r == '_':
			j := i + 1
			for j < len(rs) && (unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j]) || rs[j] == '_' || rs[j] == '-' || rs[j] == '.') {
				j++
			}
			toks = append(toks, token{tokPath, string(rs[i:j])})
			i = j
		default:
			return nil, fmt.Errorf("unexpected %q in %q", r, src)
		}
	}
	return append(toks, token{kind: tokEOF}), nil
}

type parser struct {
	toks []token
	pos  int
	ctx  *evalContext
}

func evalExpr(src string, c *evalContext) (any, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks, ctx: c}
	v, err := p.coalesce()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("unexpected %q in %q", p.peek().text, src)
	}
	return v, nil
}

func (p *parser) peek() token { return p.toks[p.pos] }
func (p *parser) next() token {
	t := p.toks[p.pos]
	if t.kind != tokEOF {
		p.pos++
	}
	return t
}
func (p *parser) isOp(op string) bool { t := p.peek(); return t.kind == tokOp && t.text == op }

func (p *parser) coalesce() (any, error) {
	left, err := p.or()
	if err != nil {
		return nil, err
	}
	for p.isOp("??") {
		p.next()
		right, err := p.or()
		if err != nil {
			return nil, err
		}
		if left == nil {
			left = right
		}
	}
	return left, nil
}

func (p *parser) or() (any, error) {
	left, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.isOp("||") {
		p.next()
		right, err := p.and()
		if err != nil {
			return nil, err
		}
		if !truthy(left) {
			left = right
		}
	}
	return left, nil
}

func (p *parser) and() (any, error) {
	left, err := p.equality()
	if err != nil {
		return nil, err
	}
	for p.isOp("&&") {
		p.next()
		right, err := p.equality()
		if err != nil {
			return nil, err
		}
		if truthy(left) {
			left = right
		}
	}
	return left, nil
}

func (p *parser) equality() (any, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for p.isOp("==") || p.isOp("!=") {
		op := p.next().text
		right, err := p.unary()
		if err != nil {
			return nil, err
		}
		eq := equalValues(left, right)
		if op == "!=" {
			eq = !eq
		}
		left = eq
	}
	return left, nil
}

func (p *parser) unary() (any, error) {
	if p.isOp("!") {
		p.next()
		v, err := p.unary()
		if err != nil {
			return nil, err
		}
		return !truthy(v), nil
	}
	return p.primary()
}

func (p *parser) primary() (any, error) {
	t := p.next()
	switch t.kind {
	case tokString:
		return t.text, nil
	case tokNumber:
		f, err := strconv.ParseFloat(t.text, 64)
		if err != nil {
			return nil, fmt.Errorf("bad number %q", t.text)
		}
		return f, nil
	case tokPath:
		switch t.text {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		}
		return p.ctx.resolve(t.text), nil
	case tokLParen:
		v, err := p.coalesce()
		if err != nil {
			return nil, err
		}
		if p.next().kind != tokRParen {
			return nil, fmt.Errorf("missing )")
		}
		return v, nil
	}
	return nil, fmt.Errorf("unexpected %q", t.text)
}
