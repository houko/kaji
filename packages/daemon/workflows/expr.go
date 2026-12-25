//go:build !js

package workflows

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// evalContext resolves the paths a workflow expression can read, following Paseo's expression namespaces (packages/workflows/src/internal/expression.ts): inputs, values, event, subject, steps, gate, and execution, plus bare variable names for Kaji's legacy {{var}} templates.
type evalContext struct {
	vars        map[string]string
	values      map[string]string
	outputs     map[string]string
	exitCodes   map[string]int
	stepOut     map[string]map[string]any
	outcomes    map[string]string
	attempts    map[string]int
	runSteps    []protocol.WorkflowStepRun
	stepIdx     map[string]int
	lastStepID  string
	lastStepIdx int
	hasLastStep bool
	stepLookups int
	gate        map[string]string
	runID       string
	subject     string
}

func (c *evalContext) finishedStep(id string) (*protocol.WorkflowStepRun, bool) {
	n := len(c.runSteps)
	if n == 0 {
		return nil, false
	}
	if c.hasLastStep && c.lastStepID == id {
		if c.lastStepIdx >= 0 {
			return &c.runSteps[c.lastStepIdx], true
		}
		return nil, false
	}
	if c.stepIdx != nil {
		idx, ok := c.stepIdx[id]
		if !ok {
			c.lastStepID, c.lastStepIdx, c.hasLastStep = id, -1, true
			return nil, false
		}
		c.lastStepID, c.lastStepIdx, c.hasLastStep = id, idx, true
		return &c.runSteps[idx], true
	}
	c.stepLookups++
	// For small step lists or the first two distinct lookups, scan backwards so recent steps resolve in O(1) with zero map allocations.
	if n <= 16 || c.stepLookups <= 2 {
		for i := n - 1; i >= 0; i-- {
			if c.runSteps[i].FinishedAt != nil && c.runSteps[i].StepID == id {
				c.lastStepID, c.lastStepIdx, c.hasLastStep = id, i, true
				return &c.runSteps[i], true
			}
		}
		c.lastStepID, c.lastStepIdx, c.hasLastStep = id, -1, true
		return nil, false
	}
	c.stepIdx = make(map[string]int, n)
	for i := range c.runSteps {
		if c.runSteps[i].FinishedAt != nil {
			c.stepIdx[c.runSteps[i].StepID] = i
		}
	}
	idx, ok := c.stepIdx[id]
	if !ok {
		c.lastStepID, c.lastStepIdx, c.hasLastStep = id, -1, true
		return nil, false
	}
	c.lastStepID, c.lastStepIdx, c.hasLastStep = id, idx, true
	return &c.runSteps[idx], true
}

func (c *evalContext) resolve(path string) any {
	return compilePath(path).evalV(c).toAny()
}

var templateRe = regexp.MustCompile(`\$?\{\{\s*([^{}]+?)\s*\}\}`)

const maxCompiledCacheEntries = 4096

type templatePart struct {
	literal    string
	isExpr     bool
	isPath     bool
	skipRawVar bool
	rawKey     string
	path       pathNode
	node       exprNode
	parseErr   error
}

type compiledTemplate struct {
	parts  []templatePart
	estLen int
}

var (
	tplCacheMu    sync.RWMutex
	templateCache = make(map[string]*compiledTemplate)
)

func getCompiledTemplate(s string) *compiledTemplate {
	tplCacheMu.RLock()
	ct, ok := templateCache[s]
	tplCacheMu.RUnlock()
	if ok {
		return ct
	}
	locs := templateRe.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		ct = &compiledTemplate{}
	} else {
		parts := make([]templatePart, 0, len(locs)*2+1)
		last := 0
		estLen := 0
		for _, loc := range locs {
			if loc[0] > last {
				lit := s[last:loc[0]]
				parts = append(parts, templatePart{literal: lit})
				estLen += len(lit)
			}
			inner := s[loc[2]:loc[3]]
			rawKey := strings.TrimSpace(inner)
			node, err := getCompiledExpr(inner)
			tp := templatePart{
				isExpr:   true,
				rawKey:   rawKey,
				node:     node,
				parseErr: err,
			}
			if pn, ok := node.(pathNode); ok && err == nil {
				tp.isPath = true
				tp.path = pn
				if pn.ns == nsBare || pn.ns == nsEvent {
					tp.skipRawVar = true
				}
			}
			parts = append(parts, tp)
			estLen += 8
			last = loc[1]
		}
		if last < len(s) {
			lit := s[last:]
			parts = append(parts, templatePart{literal: lit})
			estLen += len(lit)
		}
		ct = &compiledTemplate{parts: parts, estLen: estLen}
	}
	tplCacheMu.Lock()
	if len(templateCache) >= maxCompiledCacheEntries {
		clear(templateCache)
	}
	templateCache[s] = ct
	tplCacheMu.Unlock()
	return ct
}

// renderTemplate replaces every ${{ expr }} or {{ expr }} with the expression's value. Unknown paths render as an empty string.
func renderTemplate(s string, c *evalContext) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	ct := getCompiledTemplate(s)
	if len(ct.parts) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(ct.estLen)
	for i := range ct.parts {
		p := &ct.parts[i]
		if !p.isExpr {
			b.WriteString(p.literal)
			continue
		}
		if !p.skipRawVar && len(c.vars) > 0 {
			if v, ok := c.vars[p.rawKey]; ok {
				b.WriteString(v)
				continue
			}
		}
		if p.parseErr != nil {
			continue
		}
		if p.isPath {
			writeEvalVal(&b, p.path.evalV(c))
		} else {
			writeEvalVal(&b, p.node.evalV(c))
		}
	}
	return b.String()
}

type condKind int

const (
	condDirectExpr condKind = iota
	condMixedTemplate
)

type compiledCondition struct {
	kind condKind
	node exprNode
	err  error
}

var (
	condCacheMu sync.RWMutex
	condCache   = make(map[string]compiledCondition)
)

func getCompiledCondition(e string) compiledCondition {
	condCacheMu.RLock()
	cc, ok := condCache[e]
	condCacheMu.RUnlock()
	if ok {
		return cc
	}
	if strings.Contains(e, "{{") {
		if m := templateRe.FindStringSubmatchIndex(e); m != nil && m[0] == 0 && m[1] == len(e) {
			node, err := getCompiledExpr(e[m[2]:m[3]])
			cc = compiledCondition{kind: condDirectExpr, node: node, err: err}
		} else if templateRe.MatchString(e) {
			cc = compiledCondition{kind: condMixedTemplate}
		} else {
			node, err := getCompiledExpr(e)
			cc = compiledCondition{kind: condDirectExpr, node: node, err: err}
		}
	} else {
		node, err := getCompiledExpr(e)
		cc = compiledCondition{kind: condDirectExpr, node: node, err: err}
	}
	if cc.err == nil {
		condCacheMu.Lock()
		if len(condCache) >= maxCompiledCacheEntries {
			clear(condCache)
		}
		condCache[e] = cc
		condCacheMu.Unlock()
	}
	return cc
}

// evalCondition evaluates a `when` guard. A guard written as a template is unwrapped first, and a guard whose template renders to plain text uses Kaji's legacy `a == b` comparison.
func evalCondition(expr string, c *evalContext) (bool, error) {
	e := strings.TrimSpace(expr)
	cc := getCompiledCondition(e)
	if cc.err != nil {
		return false, cc.err
	}
	if cc.kind == condMixedTemplate {
		return evalSimpleCondition(renderTemplate(e, c)), nil
	}
	return cc.node.evalV(c).truthy(), nil
}

type valKind uint8

const (
	valNil valKind = iota
	valBool
	valNum
	valStr
	valAny
)

// evalVal holds an expression evaluation result on the stack without interface boxing.
type evalVal struct {
	kind valKind
	b    bool
	num  float64
	str  string
	raw  any
}

func makeEvalVal(v any) evalVal {
	switch t := v.(type) {
	case nil:
		return evalVal{}
	case bool:
		return evalVal{kind: valBool, b: t}
	case float64:
		return evalVal{kind: valNum, num: t}
	case int:
		return evalVal{kind: valNum, num: float64(t)}
	case string:
		return evalVal{kind: valStr, str: t}
	default:
		return evalVal{kind: valAny, raw: v}
	}
}

func (v evalVal) toAny() any {
	switch v.kind {
	case valNil:
		return nil
	case valBool:
		return v.b
	case valNum:
		return v.num
	case valStr:
		return v.str
	default:
		return v.raw
	}
}

func (v evalVal) truthy() bool {
	switch v.kind {
	case valNil:
		return false
	case valBool:
		return v.b
	case valNum:
		return v.num != 0
	case valStr:
		return v.str != ""
	default:
		return truthy(v.raw)
	}
}

func (v evalVal) asNumber() (float64, bool) {
	switch v.kind {
	case valNum:
		return v.num, true
	case valStr:
		return parseStringNumber(v.str)
	case valAny:
		return asNumber(v.raw)
	}
	return 0, false
}

func parseStringNumber(t string) (float64, bool) {
	if t == "" {
		return 0, false
	}
	s := strings.TrimSpace(t)
	if s == "" {
		return 0, false
	}
	c := s[0]
	if (c < '0' || c > '9') && c != '-' && c != '+' && c != '.' {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

func equalEvalVals(a, b evalVal) bool {
	if a.kind == valNil || b.kind == valNil {
		return a.kind == valNil && b.kind == valNil
	}
	if a.kind == valStr && b.kind == valStr {
		if af, aok := parseStringNumber(a.str); aok {
			if bf, bok := parseStringNumber(b.str); bok {
				return af == bf
			}
		}
		return a.str == b.str
	}
	if a.kind == valNum && b.kind == valNum {
		return a.num == b.num
	}
	if a.kind == valBool && b.kind == valBool {
		return a.b == b.b
	}
	if af, aok := a.asNumber(); aok {
		if bf, bok := b.asNumber(); bok {
			return af == bf
		}
	}
	return equalValues(a.toAny(), b.toAny())
}

func writeEvalVal(b *strings.Builder, v evalVal) {
	switch v.kind {
	case valNil:
	case valStr:
		b.WriteString(v.str)
	case valBool:
		if v.b {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case valNum:
		var buf [32]byte
		b.Write(strconv.AppendFloat(buf[:0], v.num, 'f', -1, 64))
	default:
		writeStringified(b, v.raw)
	}
}

func writeStringified(b *strings.Builder, v any) {
	switch t := v.(type) {
	case nil:
	case string:
		b.WriteString(t)
	case bool:
		if t {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case float64:
		var buf [32]byte
		b.Write(strconv.AppendFloat(buf[:0], t, 'f', -1, 64))
	case int:
		var buf [24]byte
		b.Write(strconv.AppendInt(buf[:0], int64(t), 10))
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			b.WriteString(fmt.Sprint(t))
		} else {
			b.Write(raw)
		}
	}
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
	if as, aok := a.(string); aok {
		if bs, bok := b.(string); bok {
			return as == bs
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
		if t == "" {
			return 0, false
		}
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		// Fast reject non-numeric strings (e.g. "prod", "approve", "ok") before calling strconv.ParseFloat.
		c := s[0]
		if (c < '0' || c > '9') && c != '-' && c != '+' && c != '.' {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

// --- Compiled AST for ==, !=, &&, ||, ??, !, parentheses, literals, and paths. ---

type exprNode interface {
	evalV(c *evalContext) evalVal
}

type litNode struct{ val evalVal }

func (n litNode) evalV(*evalContext) evalVal { return n.val }

type pathNS uint8

const (
	nsBare pathNS = iota
	nsInputs
	nsValues
	nsEvent
	nsSubjectKey
	nsExecutionID
	nsGate
	nsStepsOutput
	nsStepsExitCode
	nsStepsOutcome
	nsStepsAttempts
	nsStepsOutputs
	nsNull
)

type outputSeg struct {
	key    string
	idx    int
	hasIdx bool
}

type pathNode struct {
	ns     pathNS
	key    string
	stepID string
	segs   []outputSeg
}

func compilePath(path string) pathNode {
	dot := strings.IndexByte(path, '.')
	if dot < 0 {
		return pathNode{ns: nsBare, key: path}
	}
	root := path[:dot]
	rest := path[dot+1:]
	switch root {
	case "inputs":
		if strings.IndexByte(rest, '.') < 0 {
			return pathNode{ns: nsInputs, key: rest}
		}
		return pathNode{ns: nsNull}
	case "values":
		if strings.IndexByte(rest, '.') < 0 {
			return pathNode{ns: nsValues, key: rest}
		}
		return pathNode{ns: nsNull}
	case "event":
		return pathNode{ns: nsEvent, key: path}
	case "subject":
		if rest == "key" {
			return pathNode{ns: nsSubjectKey}
		}
		return pathNode{ns: nsNull}
	case "execution":
		if rest == "id" {
			return pathNode{ns: nsExecutionID}
		}
		return pathNode{ns: nsNull}
	case "gate":
		if strings.IndexByte(rest, '.') < 0 {
			return pathNode{ns: nsGate, key: rest}
		}
		return pathNode{ns: nsNull}
	case "steps":
		dot2 := strings.IndexByte(rest, '.')
		if dot2 < 0 {
			return pathNode{ns: nsNull}
		}
		stepID := rest[:dot2]
		tail := rest[dot2+1:]
		dot3 := strings.IndexByte(tail, '.')
		field := tail
		var extra string
		if dot3 >= 0 {
			field = tail[:dot3]
			extra = tail[dot3+1:]
		}
		switch field {
		case "output":
			return pathNode{ns: nsStepsOutput, stepID: stepID}
		case "exitCode":
			return pathNode{ns: nsStepsExitCode, stepID: stepID}
		case "outcome":
			return pathNode{ns: nsStepsOutcome, stepID: stepID}
		case "attempts":
			return pathNode{ns: nsStepsAttempts, stepID: stepID}
		case "outputs":
			var segs []outputSeg
			if dot3 >= 0 {
				rawSegs := strings.Split(extra, ".")
				segs = make([]outputSeg, len(rawSegs))
				for i, s := range rawSegs {
					idx, err := strconv.Atoi(s)
					segs[i] = outputSeg{key: s, idx: idx, hasIdx: err == nil && idx >= 0}
				}
			}
			return pathNode{ns: nsStepsOutputs, stepID: stepID, segs: segs}
		default:
			return pathNode{ns: nsNull}
		}
	default:
		return pathNode{ns: nsBare, key: path}
	}
}

func (n pathNode) evalV(c *evalContext) evalVal {
	switch n.ns {
	case nsInputs:
		if v, ok := c.vars[n.key]; ok {
			return evalVal{kind: valStr, str: v}
		}
		return evalVal{}
	case nsValues:
		if v, ok := c.values[n.key]; ok {
			return evalVal{kind: valStr, str: v}
		}
		return evalVal{}
	case nsEvent:
		if v, ok := c.vars[n.key]; ok {
			return evalVal{kind: valStr, str: v}
		}
		return evalVal{}
	case nsSubjectKey:
		return evalVal{kind: valStr, str: c.subject}
	case nsExecutionID:
		return evalVal{kind: valStr, str: c.runID}
	case nsGate:
		if v, ok := c.gate[n.key]; ok {
			return evalVal{kind: valStr, str: v}
		}
		return evalVal{}
	case nsStepsOutput:
		if len(c.runSteps) > 0 {
			if st, ok := c.finishedStep(n.stepID); ok {
				return evalVal{kind: valStr, str: st.Output}
			}
			return evalVal{}
		}
		if v, ok := c.outputs[n.stepID]; ok {
			return evalVal{kind: valStr, str: v}
		}
		return evalVal{}
	case nsStepsExitCode:
		if len(c.runSteps) > 0 {
			if st, ok := c.finishedStep(n.stepID); ok {
				return evalVal{kind: valNum, num: float64(st.ExitCode)}
			}
			return evalVal{}
		}
		if _, ok := c.outputs[n.stepID]; !ok {
			return evalVal{}
		}
		return evalVal{kind: valNum, num: float64(c.exitCodes[n.stepID])}
	case nsStepsOutcome:
		if len(c.runSteps) > 0 {
			if st, ok := c.finishedStep(n.stepID); ok && st.Outcome != "" {
				return evalVal{kind: valStr, str: st.Outcome}
			}
			return evalVal{}
		}
		if v, ok := c.outcomes[n.stepID]; ok {
			return evalVal{kind: valStr, str: v}
		}
		return evalVal{}
	case nsStepsAttempts:
		return evalVal{kind: valNum, num: float64(c.attempts[n.stepID])}
	case nsStepsOutputs:
		var root map[string]any
		if len(c.runSteps) > 0 {
			if st, ok := c.finishedStep(n.stepID); ok {
				root = st.Outputs
			}
		} else {
			root = c.stepOut[n.stepID]
		}
		if root == nil {
			return evalVal{}
		}
		var cur any = root
		for _, seg := range n.segs {
			switch node := cur.(type) {
			case map[string]any:
				cur = node[seg.key]
			case []any:
				if !seg.hasIdx || seg.idx >= len(node) {
					return evalVal{}
				}
				cur = node[seg.idx]
			default:
				return evalVal{}
			}
		}
		return makeEvalVal(cur)
	case nsBare:
		if v, ok := c.vars[n.key]; ok {
			return evalVal{kind: valStr, str: v}
		}
		return evalVal{}
	default:
		return evalVal{}
	}
}

type notNode struct{ x exprNode }

func (n notNode) evalV(c *evalContext) evalVal {
	return evalVal{kind: valBool, b: !n.x.evalV(c).truthy()}
}

type eqNode struct {
	left, right exprNode
	negate      bool
}

func (n eqNode) evalV(c *evalContext) evalVal {
	eq := equalEvalVals(n.left.evalV(c), n.right.evalV(c))
	if n.negate {
		eq = !eq
	}
	return evalVal{kind: valBool, b: eq}
}

// eqStrLitNode specializes comparison against a known non-numeric string literal,
// avoiding parseStringNumber and dynamic right-hand evaluation on every check.
type eqStrLitNode struct {
	left   exprNode
	lit    string
	negate bool
}

func (n eqStrLitNode) evalV(c *evalContext) evalVal {
	lv := n.left.evalV(c)
	var eq bool
	switch lv.kind {
	case valStr:
		eq = lv.str == n.lit
	case valNil:
		eq = false
	default:
		eq = equalEvalVals(lv, evalVal{kind: valStr, str: n.lit})
	}
	if n.negate {
		eq = !eq
	}
	return evalVal{kind: valBool, b: eq}
}

// eqNumLitNode specializes comparison against a numeric literal (e.g., exitCode == 0).
type eqNumLitNode struct {
	left   exprNode
	num    float64
	negate bool
}

func (n eqNumLitNode) evalV(c *evalContext) evalVal {
	lv := n.left.evalV(c)
	var eq bool
	switch lv.kind {
	case valNum:
		eq = lv.num == n.num
	case valNil:
		eq = false
	default:
		eq = equalEvalVals(lv, evalVal{kind: valNum, num: n.num})
	}
	if n.negate {
		eq = !eq
	}
	return evalVal{kind: valBool, b: eq}
}

type coalesceLitNode struct {
	left exprNode
	lit  evalVal
}

func (n coalesceLitNode) evalV(c *evalContext) evalVal {
	l := n.left.evalV(c)
	if l.kind == valNil {
		return n.lit
	}
	return l
}

type andNode struct{ left, right exprNode }

func (n andNode) evalV(c *evalContext) evalVal {
	l := n.left.evalV(c)
	if l.truthy() {
		return n.right.evalV(c)
	}
	return l
}

type orNode struct{ left, right exprNode }

func (n orNode) evalV(c *evalContext) evalVal {
	l := n.left.evalV(c)
	if !l.truthy() {
		return n.right.evalV(c)
	}
	return l
}

type coalesceNode struct{ left, right exprNode }

func (n coalesceNode) evalV(c *evalContext) evalVal {
	l := n.left.evalV(c)
	if l.kind == valNil {
		return n.right.evalV(c)
	}
	return l
}

// --- Parser: recursive-descent compiler for ==, !=, &&, ||, ??, !, parentheses, literals, and paths. ---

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
	toks := make([]token, 0, 8)
	n := len(src)
	for i := 0; i < n; {
		b := src[i]
		if b < utf8.RuneSelf {
			switch {
			case b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v':
				i++
			case b == '(':
				toks = append(toks, token{tokLParen, "("})
				i++
			case b == ')':
				toks = append(toks, token{tokRParen, ")"})
				i++
			case b == '\'' || b == '"':
				quote := b
				j := i + 1
				hasEscape := false
				for j < n && src[j] != quote {
					if src[j] == '\\' && j+1 < n {
						hasEscape = true
						j += 2
						continue
					}
					j++
				}
				if j >= n {
					return nil, fmt.Errorf("unterminated string in %q", src)
				}
				if !hasEscape {
					toks = append(toks, token{tokString, src[i+1 : j]})
				} else {
					var sb strings.Builder
					sb.Grow(j - i - 1)
					for k := i + 1; k < j; k++ {
						if src[k] == '\\' && k+1 < j {
							k++
						}
						sb.WriteByte(src[k])
					}
					toks = append(toks, token{tokString, sb.String()})
				}
				i = j + 1
			case i+1 < n && ((b == '=' && src[i+1] == '=') ||
				(b == '!' && src[i+1] == '=') ||
				(b == '&' && src[i+1] == '&') ||
				(b == '|' && src[i+1] == '|') ||
				(b == '?' && src[i+1] == '?')):
				toks = append(toks, token{tokOp, src[i : i+2]})
				i += 2
			case b == '!':
				toks = append(toks, token{tokOp, "!"})
				i++
			case (b >= '0' && b <= '9') || (b == '-' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9'):
				j := i + 1
				for j < n && ((src[j] >= '0' && src[j] <= '9') || src[j] == '.') {
					j++
				}
				toks = append(toks, token{tokNumber, src[i:j]})
				i = j
			case (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_':
				j := i + 1
				for j < n {
					c := src[j]
					if c < utf8.RuneSelf {
						if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
							j++
							continue
						}
						break
					}
					r, w := utf8.DecodeRuneInString(src[j:])
					if unicode.IsLetter(r) || unicode.IsDigit(r) {
						j += w
						continue
					}
					break
				}
				toks = append(toks, token{tokPath, src[i:j]})
				i = j
			default:
				return nil, fmt.Errorf("unexpected %q in %q", rune(b), src)
			}
			continue
		}
		r, w := utf8.DecodeRuneInString(src[i:])
		switch {
		case unicode.IsSpace(r):
			i += w
		case unicode.IsDigit(r):
			j := i + w
			for j < n {
				nr, nw := utf8.DecodeRuneInString(src[j:])
				if unicode.IsDigit(nr) || nr == '.' {
					j += nw
				} else {
					break
				}
			}
			toks = append(toks, token{tokNumber, src[i:j]})
			i = j
		case unicode.IsLetter(r):
			j := i + w
			for j < n {
				nr, nw := utf8.DecodeRuneInString(src[j:])
				if unicode.IsLetter(nr) || unicode.IsDigit(nr) || nr == '_' || nr == '-' || nr == '.' {
					j += nw
				} else {
					break
				}
			}
			toks = append(toks, token{tokPath, src[i:j]})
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
}

var (
	exprCacheMu sync.RWMutex
	exprCache   = make(map[string]exprNode)
)

func getCompiledExpr(src string) (exprNode, error) {
	exprCacheMu.RLock()
	if node, ok := exprCache[src]; ok {
		exprCacheMu.RUnlock()
		return node, nil
	}
	exprCacheMu.RUnlock()

	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	node, err := p.coalesce()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("unexpected %q in %q", p.peek().text, src)
	}
	exprCacheMu.Lock()
	if len(exprCache) >= maxCompiledCacheEntries {
		clear(exprCache)
	}
	exprCache[src] = node
	exprCacheMu.Unlock()
	return node, nil
}

func evalExpr(src string, c *evalContext) (any, error) {
	node, err := getCompiledExpr(src)
	if err != nil {
		return nil, err
	}
	return node.evalV(c).toAny(), nil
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

func (p *parser) coalesce() (exprNode, error) {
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
		if lit, ok := right.(litNode); ok {
			left = coalesceLitNode{left: left, lit: lit.val}
		} else {
			left = coalesceNode{left: left, right: right}
		}
	}
	return left, nil
}

func (p *parser) or() (exprNode, error) {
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
		left = orNode{left: left, right: right}
	}
	return left, nil
}

func (p *parser) and() (exprNode, error) {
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
		left = andNode{left: left, right: right}
	}
	return left, nil
}

func (p *parser) equality() (exprNode, error) {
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
		neg := op == "!="
		if lit, ok := right.(litNode); ok {
			if lit.val.kind == valStr {
				if _, isNum := parseStringNumber(lit.val.str); !isNum {
					left = eqStrLitNode{left: left, lit: lit.val.str, negate: neg}
					continue
				}
			} else if lit.val.kind == valNum {
				left = eqNumLitNode{left: left, num: lit.val.num, negate: neg}
				continue
			}
		}
		left = eqNode{left: left, right: right, negate: neg}
	}
	return left, nil
}

func (p *parser) unary() (exprNode, error) {
	if p.isOp("!") {
		p.next()
		v, err := p.unary()
		if err != nil {
			return nil, err
		}
		return notNode{x: v}, nil
	}
	return p.primary()
}

func (p *parser) primary() (exprNode, error) {
	t := p.next()
	switch t.kind {
	case tokString:
		return litNode{val: evalVal{kind: valStr, str: t.text}}, nil
	case tokNumber:
		f, err := strconv.ParseFloat(t.text, 64)
		if err != nil {
			return nil, fmt.Errorf("bad number %q", t.text)
		}
		return litNode{val: evalVal{kind: valNum, num: f}}, nil
	case tokPath:
		switch t.text {
		case "true":
			return litNode{val: evalVal{kind: valBool, b: true}}, nil
		case "false":
			return litNode{val: evalVal{kind: valBool, b: false}}, nil
		case "null":
			return litNode{val: evalVal{}}, nil
		}
		return compilePath(t.text), nil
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
