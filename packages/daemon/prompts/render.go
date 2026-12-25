//go:build !js

// Package prompts is the daemon's saved prompt library (Alma prompt apps, Amp's editable built-in prompts): it resolves a prompt by name across the repository, the daemon and the built-in prompts, renders its Handlebars template with the prompt's fields and the workspace's git variables, and sends the result to a session.
package prompts

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/aymerick/raymond"
	"github.com/aymerick/raymond/ast"
	"github.com/aymerick/raymond/parser"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const maxCachedTemplates = 512

type tplOpKind uint8

const (
	opLiteral tplOpKind = iota
	opVar
	opJumpIfFalse
	opJumpIfTrue
	opJump
)

type tplOp struct {
	kind tplOpKind
	text string
	jump int
}

type fastTemplate struct {
	ops       []tplOp
	staticLen int
}

type cachedTpl struct {
	tpl  *raymond.Template
	fast *fastTemplate
}

var (
	tplCacheMu sync.RWMutex
	tplCache   = make(map[string]*cachedTpl, 32)
)

func isBuiltinHelperName(name string) bool {
	switch name {
	case "if", "unless", "with", "each", "log", "lookup", "equal", "this":
		return true
	}
	return false
}

func simplePathName(n ast.Node) (string, bool) {
	p, ok := n.(*ast.PathExpression)
	if !ok || p.Data || p.Scoped || p.Depth != 0 || len(p.Parts) != 1 {
		return "", false
	}
	name := p.Parts[0]
	if name == "this" {
		return "", false
	}
	return name, true
}

func compileFastProgram(prog *ast.Program, ft *fastTemplate) bool {
	if prog == nil {
		return true
	}
	for _, stmt := range prog.Body {
		switch n := stmt.(type) {
		case *ast.ContentStatement:
			if n.Value != "" {
				ft.ops = append(ft.ops, tplOp{kind: opLiteral, text: n.Value})
				ft.staticLen += len(n.Value)
			}
		case *ast.CommentStatement:
			// Comments emit nothing.
		case *ast.MustacheStatement:
			if n.Expression == nil || len(n.Expression.Params) != 0 || n.Expression.Hash != nil {
				return false
			}
			name, ok := simplePathName(n.Expression.Path)
			if !ok || isBuiltinHelperName(name) {
				return false
			}
			ft.ops = append(ft.ops, tplOp{kind: opVar, text: name})
		case *ast.BlockStatement:
			if n.Expression == nil || n.Expression.Hash != nil || len(n.Expression.Params) != 1 {
				return false
			}
			if (n.Program != nil && len(n.Program.BlockParams) != 0) || (n.Inverse != nil && len(n.Inverse.BlockParams) != 0) {
				return false
			}
			helper := n.Expression.HelperName()
			var kind tplOpKind
			switch helper {
			case "if":
				kind = opJumpIfFalse
			case "unless":
				kind = opJumpIfTrue
			default:
				return false
			}
			condName, ok := simplePathName(n.Expression.Params[0])
			if !ok {
				return false
			}
			branchIdx := len(ft.ops)
			ft.ops = append(ft.ops, tplOp{kind: kind, text: condName})
			if !compileFastProgram(n.Program, ft) {
				return false
			}
			if n.Inverse != nil && len(n.Inverse.Body) > 0 {
				jumpIdx := len(ft.ops)
				ft.ops = append(ft.ops, tplOp{kind: opJump})
				ft.ops[branchIdx].jump = len(ft.ops)
				if !compileFastProgram(n.Inverse, ft) {
					return false
				}
				ft.ops[jumpIdx].jump = len(ft.ops)
			} else {
				ft.ops[branchIdx].jump = len(ft.ops)
			}
		default:
			return false
		}
	}
	return true
}

func compileFastTemplate(body string) *fastTemplate {
	prog, err := parser.Parse(body)
	if err != nil {
		return nil
	}
	ft := &fastTemplate{ops: make([]tplOp, 0, len(prog.Body)*2)}
	if !compileFastProgram(prog, ft) {
		return nil
	}
	return ft
}

func cachedTemplate(body string) (*cachedTpl, error) {
	tplCacheMu.RLock()
	ct, ok := tplCache[body]
	tplCacheMu.RUnlock()
	if ok {
		return ct, nil
	}
	parsed, err := raymond.Parse(body)
	if err != nil {
		return nil, err
	}
	// raymond's stock log helper writes its argument to the process log; a template must not reach the daemon's log, so here it renders nothing.
	parsed.RegisterHelper("log", func(string) string { return "" })
	entry := &cachedTpl{
		tpl:  parsed,
		fast: compileFastTemplate(body),
	}
	tplCacheMu.Lock()
	if existing, ok := tplCache[body]; ok {
		tplCacheMu.Unlock()
		return existing, nil
	}
	if len(tplCache) >= maxCachedTemplates {
		clear(tplCache)
	}
	tplCache[body] = entry
	tplCacheMu.Unlock()
	return entry, nil
}

type resolvedFieldVal struct {
	name   string
	str    string
	b      bool
	isBool bool
}

func lookupFastVal(name string, fields []resolvedFieldVal, vars map[string]string) (str string, b bool, isBool bool) {
	// Reverse scan matches map overwrite semantics (last field with a given name wins).
	for i := len(fields) - 1; i >= 0; i-- {
		if fields[i].name == name {
			return fields[i].str, fields[i].b, fields[i].isBool
		}
	}
	return vars[name], false, false
}

func execFastTemplate(ft *fastTemplate, fields []resolvedFieldVal, vars map[string]string) string {
	// Estimate output size using static literals + resolved variable lengths along taken branches.
	extra := 0
	for i := range fields {
		if fields[i].isBool {
			extra += 5
		} else {
			extra += len(fields[i].str)
		}
	}
	for _, v := range vars {
		extra += len(v)
	}
	var sb strings.Builder
	sb.Grow(ft.staticLen + extra)
	ops := ft.ops
	for pc := 0; pc < len(ops); {
		op := &ops[pc]
		switch op.kind {
		case opLiteral:
			sb.WriteString(op.text)
			pc++
		case opVar:
			str, b, isBool := lookupFastVal(op.text, fields, vars)
			if isBool {
				if b {
					sb.WriteString("true")
				} else {
					sb.WriteString("false")
				}
			} else if str != "" {
				sb.WriteString(str)
			}
			pc++
		case opJumpIfFalse:
			str, b, isBool := lookupFastVal(op.text, fields, vars)
			truthy := len(str) > 0
			if isBool {
				truthy = b
			}
			if !truthy {
				pc = op.jump
			} else {
				pc++
			}
		case opJumpIfTrue:
			str, b, isBool := lookupFastVal(op.text, fields, vars)
			truthy := len(str) > 0
			if isBool {
				truthy = b
			}
			if truthy {
				pc = op.jump
			} else {
				pc++
			}
		case opJump:
			pc = op.jump
		}
	}
	return sb.String()
}

// Render fills p's body with the field values (a field without one takes its default) and the built-in variables vars. Templates are data: they get raymond's stock block helpers ({{#if}}, {{#unless}}, {{#each}}, {{#with}}) and nothing that reaches the file system, the log or the network. Values are inserted as written, without HTML escaping. A required field left empty fails with a *protocol.MissingPromptFieldsError, and a rendered text over protocol.PromptBodyMaxChars fails too.
func Render(p protocol.SavedPrompt, values map[string]string, vars map[string]string) (string, error) {
	hasTemplate := strings.Contains(p.Body, "{{")
	var ct *cachedTpl
	var ctErr error
	useFast := false
	if hasTemplate {
		ct, ctErr = cachedTemplate(p.Body)
		useFast = ctErr == nil && ct.fast != nil
	}

	var ctx map[string]any
	var stackFields [16]resolvedFieldVal
	var fastFields []resolvedFieldVal
	if hasTemplate {
		if useFast {
			if len(p.Fields) <= len(stackFields) {
				fastFields = stackFields[:0]
			} else {
				fastFields = make([]resolvedFieldVal, 0, len(p.Fields))
			}
		} else {
			ctx = make(map[string]any, len(vars)+len(p.Fields))
			for k, v := range vars {
				ctx[k] = raymond.SafeString(v)
			}
		}
	}
	var missing []string
	for _, f := range p.Fields {
		v, ok := values[f.Name]
		if !ok {
			v = f.Default
		}
		v = strings.TrimSpace(v)
		switch f.EffectiveType() {
		case protocol.PromptFieldBool:
			b := false
			if v != "" {
				parsed, err := strconv.ParseBool(v)
				if err != nil {
					return "", fmt.Errorf("field %s: %q is not true or false", f.Name, v)
				}
				b = parsed
			}
			if hasTemplate {
				if useFast {
					fastFields = append(fastFields, resolvedFieldVal{name: f.Name, b: b, isBool: true})
				} else {
					ctx[f.Name] = b
				}
			}
			continue
		case protocol.PromptFieldNumber:
			if v != "" {
				if _, err := strconv.ParseFloat(v, 64); err != nil {
					return "", fmt.Errorf("field %s: %q is not a number", f.Name, v)
				}
			}
		case protocol.PromptFieldSelect:
			if v != "" && !slices.Contains(f.Options, v) {
				return "", fmt.Errorf("field %s: %q is not one of %s", f.Name, v, strings.Join(f.Options, ", "))
			}
		}
		if v == "" && f.Required {
			missing = append(missing, f.Name)
		}
		if hasTemplate {
			if useFast {
				fastFields = append(fastFields, resolvedFieldVal{name: f.Name, str: v})
			} else {
				ctx[f.Name] = raymond.SafeString(v)
			}
		}
	}
	if len(missing) > 0 {
		return "", &protocol.MissingPromptFieldsError{Fields: missing}
	}
	var out string
	if !hasTemplate {
		out = strings.TrimSpace(p.Body)
	} else if useFast {
		out = strings.TrimSpace(execFastTemplate(ct.fast, fastFields, vars))
	} else {
		if ctErr != nil {
			return "", fmt.Errorf("prompt %s: %w", p.Name, ctErr)
		}
		rendered, err := ct.tpl.Exec(ctx)
		if err != nil {
			return "", fmt.Errorf("prompt %s: %w", p.Name, err)
		}
		out = strings.TrimSpace(rendered)
	}
	if len(out) > protocol.PromptBodyMaxChars {
		if n := utf8.RuneCountInString(out); n > protocol.PromptBodyMaxChars {
			return "", fmt.Errorf("prompt %s renders %d characters, more than %d", p.Name, n, protocol.PromptBodyMaxChars)
		}
	}
	return out, nil
}

// TemplateUses reports whether body mentions the variable name, so variables that need git or the forge are only read for templates that use them.
func TemplateUses(body, name string) bool { return strings.Contains(body, name) }
