package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/protocol"
)

// How many rows of each kind the composer's "@" list offers, each kind up to its own cap so that no kind crowds out another; agents follow agentRefSuggestions.
const (
	completionFiles    = 12
	completionCommands = 10
	completionPrompts  = 8
	completionSkills   = 12
)

// completionKind is what a composer completion row stands for, in the order the list shows them.
type completionKind uint8

const (
	completionFile completionKind = iota
	completionAgent
	completionCommand
	completionPrompt
	completionSkill
)

// completion is one composer completion row; the field of its Kind holds it.
type completion struct {
	Kind    completionKind
	File    protocol.FileEntry
	Agent   state.AgentRefCandidate
	Command protocol.SlashCommand
	Prompt  protocol.SavedPrompt
	Skill   protocol.AgentSkill
}

// completionSources is what the composer completes from. Prompts and Agents match the query themselves, as the state does for its other pickers.
type completionSources struct {
	Files    []protocol.FileEntry
	Agents   func(query string) []state.AgentRefCandidate
	Commands []protocol.SlashCommand
	Prompts  func(query string) []protocol.SavedPrompt
	Skills   []protocol.AgentSkill
}

// completions lists the rows the composer offers for the query typed after "@": the workspace's files first, then agents, each kind up to its own cap. Slash commands, saved prompts and skills follow them because chat.Composer suggests on "@" only (it builds its core.Suggest with the default SuggestOptions, whose single Trigger is "@"), so "/" and "$" cannot have lists of their own yet.
func completions(query string, src completionSources) []completion {
	q := strings.ToLower(query)
	var out []completion
	n := 0
	for _, f := range src.Files {
		if n == completionFiles {
			break
		}
		if q == "" || strings.Contains(strings.ToLower(f.Path), q) {
			out = append(out, completion{Kind: completionFile, File: f})
			n++
		}
	}
	if src.Agents != nil {
		for i, a := range src.Agents(query) {
			if i == agentRefSuggestions {
				break
			}
			out = append(out, completion{Kind: completionAgent, Agent: a})
		}
	}
	// A provider can list a command the daemon lists too; the first one stands.
	seen := map[string]bool{}
	for _, cmd := range src.Commands {
		if len(seen) == completionCommands {
			break
		}
		name := strings.TrimPrefix(cmd.Name, "/")
		if seen[name] || q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		seen[name] = true
		out = append(out, completion{Kind: completionCommand, Command: cmd})
	}
	if src.Prompts != nil {
		for i, sp := range src.Prompts(query) {
			if i == completionPrompts {
				break
			}
			out = append(out, completion{Kind: completionPrompt, Prompt: sp})
		}
	}
	n = 0
	for _, sk := range src.Skills {
		if n == completionSkills {
			break
		}
		if q == "" || strings.Contains(strings.ToLower(sk.Name), q) {
			out = append(out, completion{Kind: completionSkill, Skill: sk})
			n++
		}
	}
	return out
}

// slashCommandText is a command as the composer sends it: the daemon lists its own commands without the slash, providers with it.
func slashCommandText(name string) string { return "/" + strings.TrimPrefix(name, "/") }

// suggestion is the row a completion shows, and the text that replaces the "@" and the query when it is chosen.
func (c completion) suggestion(cx *core.Scope) chat.Suggestion {
	switch c.Kind {
	case completionFile:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: c.File.Path, Label: c.File.Name, Detail: c.File.Path, Insert: "@" + c.File.Path + " "}, Icon: lucide.FileText}
	case completionAgent:
		return agentRefSuggestion(cx, c.Agent)
	case completionCommand:
		name := slashCommandText(c.Command.Name)
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "cmd:" + name, Label: name, Detail: c.Command.Description, Insert: name + " "}, Icon: lucide.Terminal}
	case completionPrompt:
		// Saved prompts, picked by a token the composer swaps for the rendered prompt or its field form (see state.PromptsState).
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "prompt:" + c.Prompt.Name, Label: "/" + c.Prompt.Name, Detail: savedPromptDetail(cx, c.Prompt), Insert: state.PromptMention(c.Prompt.Name) + " "}, Icon: lucide.ScrollText}
	case completionSkill:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "skill:" + c.Skill.Name, Label: "@" + c.Skill.Name, Detail: c.Skill.Description, Insert: "Use skill `" + c.Skill.Name + "`: "}, Icon: lucide.Sparkles}
	}
	return chat.Suggestion{}
}
