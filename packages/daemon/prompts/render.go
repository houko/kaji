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
	"github.com/yldm-ai/kaji/packages/protocol"
)

const maxCachedTemplates = 512

var (
	tplCacheMu sync.RWMutex
	tplCache   = make(map[string]*raymond.Template, 32)
)

func cachedTemplate(body string) (*raymond.Template, error) {
	tplCacheMu.RLock()
	tpl, ok := tplCache[body]
	tplCacheMu.RUnlock()
	if ok {
		return tpl, nil
	}
	parsed, err := raymond.Parse(body)
	if err != nil {
		return nil, err
	}
	// raymond's stock log helper writes its argument to the process log; a template must not reach the daemon's log, so here it renders nothing.
	parsed.RegisterHelper("log", func(string) string { return "" })
	tplCacheMu.Lock()
	if existing, ok := tplCache[body]; ok {
		tplCacheMu.Unlock()
		return existing, nil
	}
	if len(tplCache) >= maxCachedTemplates {
		clear(tplCache)
	}
	tplCache[body] = parsed
	tplCacheMu.Unlock()
	return parsed, nil
}

// Render fills p's body with the field values (a field without one takes its default) and the built-in variables vars. Templates are data: they get raymond's stock block helpers ({{#if}}, {{#unless}}, {{#each}}, {{#with}}) and nothing that reaches the file system, the log or the network. Values are inserted as written, without HTML escaping. A required field left empty fails with a *protocol.MissingPromptFieldsError, and a rendered text over protocol.PromptBodyMaxChars fails too.
func Render(p protocol.SavedPrompt, values map[string]string, vars map[string]string) (string, error) {
	hasTemplate := strings.Contains(p.Body, "{{")
	var ctx map[string]any
	if hasTemplate {
		ctx = make(map[string]any, len(vars)+len(p.Fields))
		for k, v := range vars {
			ctx[k] = raymond.SafeString(v)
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
				ctx[f.Name] = b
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
			ctx[f.Name] = raymond.SafeString(v)
		}
	}
	if len(missing) > 0 {
		return "", &protocol.MissingPromptFieldsError{Fields: missing}
	}
	var out string
	if !hasTemplate {
		out = strings.TrimSpace(p.Body)
	} else {
		tpl, err := cachedTemplate(p.Body)
		if err != nil {
			return "", fmt.Errorf("prompt %s: %w", p.Name, err)
		}
		rendered, err := tpl.Exec(ctx)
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
