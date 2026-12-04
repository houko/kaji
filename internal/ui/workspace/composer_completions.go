package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// How many rows of each kind a composer list offers, each kind up to its own cap so that no kind crowds out another; agents follow agentRefSuggestions.
const (
	completionFiles    = 12
	completionCommands = 10
	completionPrompts  = 8
	completionSkills   = 12
	completionForge    = 12
)

// completionKind is what a composer completion row stands for, in the order a list shows them.
type completionKind uint8

const (
	completionFile completionKind = iota
	completionAgent
	completionCommand
	completionPrompt
	completionSkill
	completionForgeItem
)

// completion is one composer completion row; the field of its Kind holds it.
type completion struct {
	Kind    completionKind
	File    protocol.FileEntry
	Agent   state.AgentRefCandidate
	Command protocol.SlashCommand
	Prompt  protocol.SavedPrompt
	Skill   protocol.AgentSkill
	Forge   protocol.ForgeItem
}

// completionSources is what the composer completes from. Prompts and Agents match the query themselves, as the state does for its other pickers.
type completionSources struct {
	Files    []protocol.FileEntry
	Agents   func(query string) []state.AgentRefCandidate
	Commands []protocol.SlashCommand
	Prompts  func(query string) []protocol.SavedPrompt
	Skills   []protocol.AgentSkill
	Forge    []protocol.ForgeItem
}

// Each trigger lists one family of rows: "@" files and agents, "/" slash commands and saved prompts, "$" skills, "#" the forge's issues and change requests.
const (
	triggerMention = "@"
	triggerSlash   = "/"
	triggerSkill   = "$"
	triggerForge   = "#"
)

// completions lists the rows the trigger offers for the query typed after it.
func completions(trigger, query string, src completionSources) []completion {
	q := strings.ToLower(query)
	var out []completion
	switch trigger {
	case triggerMention:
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
	case triggerSlash:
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
	case triggerSkill:
		for _, sk := range src.Skills {
			if len(out) == completionSkills {
				break
			}
			if q == "" || strings.Contains(strings.ToLower(sk.Name), q) {
				out = append(out, completion{Kind: completionSkill, Skill: sk})
			}
		}
	case triggerForge:
		// "#12" finds issue or change request 12 and the items whose number starts with it, words find titles.
		for _, it := range src.Forge {
			if len(out) == completionForge {
				break
			}
			if q == "" || strings.HasPrefix(strconv.Itoa(it.Number), q) || strings.Contains(strings.ToLower(it.Title), q) {
				out = append(out, completion{Kind: completionForgeItem, Forge: it})
			}
		}
	}
	return out
}

// slashCommandText is a command as the composer sends it: the daemon lists its own commands without the slash, providers with it.
func slashCommandText(name string) string { return "/" + strings.TrimPrefix(name, "/") }

// suggestion is the row a completion shows, and the text that replaces the trigger and the query when it is chosen; a forge row inserts nothing, as choosing it attaches the item (see composerTriggers).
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
		// Saved prompts, picked by a token that marks where the prompt goes while the daemon renders it, or while its field form is open (see state.PromptsState).
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "prompt:" + c.Prompt.Name, Label: "/" + c.Prompt.Name, Detail: savedPromptDetail(cx, c.Prompt), Insert: state.PromptMention(c.Prompt.Name) + " "}, Icon: lucide.ScrollText}
	case completionSkill:
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "skill:" + c.Skill.Name, Label: "$" + c.Skill.Name, Detail: c.Skill.Description, Insert: "Use skill `" + c.Skill.Name + "`: "}, Icon: lucide.Sparkles}
	case completionForgeItem:
		icon := lucide.CircleDot
		if c.Forge.Kind == protocol.ForgeItemChangeRequest {
			icon = lucide.GitPullRequest
		}
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "forge:" + c.Forge.Kind + ":" + strconv.Itoa(c.Forge.Number), Label: state.ForgeItemLabel(c.Forge), Detail: c.Forge.State}, Icon: icon}
	}
	return chat.Suggestion{}
}

// composerTriggers is the composer's "@" list and its lists after "/", "$" and "#". "#" lists nothing without a forge for the workspace's checkout, and choosing one of its rows attaches the item to the prompt instead of inserting text.
func composerTriggers(cx *core.Scope, app *state.AppState) (func(query string) []chat.Suggestion, []chat.Trigger) {
	// forgeShown is what "#" last listed, so that an accepted row's index finds its item.
	var forgeShown []protocol.ForgeItem
	rows := func(trigger string) func(query string) []chat.Suggestion {
		return func(query string) []chat.Suggestion {
			src := completionSources{
				Files:    app.WorkspaceFiles.GetUntracked(),
				Agents:   app.AgentRefCandidates,
				Commands: app.Commands.GetUntracked(),
				Prompts:  app.Prompts.Candidates,
				Skills:   app.Skills.GetUntracked(),
			}
			if trigger == triggerForge {
				forgeShown = nil
				if app.CurrentForge() == nil {
					return nil
				}
				src.Forge = app.ForgeComposer.Items.Get()
			}
			var out []chat.Suggestion
			for _, c := range completions(trigger, query, src) {
				if c.Kind == completionForgeItem {
					forgeShown = append(forgeShown, c.Forge)
				}
				out = append(out, c.suggestion(cx))
			}
			return out
		}
	}
	return rows(triggerMention), []chat.Trigger{
		{Text: triggerSlash, Label: locales.ComposerSuggestCommands(cx), Suggest: rows(triggerSlash)},
		{Text: triggerSkill, Label: locales.ComposerSuggestSkills(cx), Suggest: rows(triggerSkill)},
		{Text: triggerForge, Label: locales.ComposerSuggestForge(cx), Suggest: rows(triggerForge), OnAccept: func(_ chat.Suggestion, i int) string {
			if i < len(forgeShown) {
				app.AttachForgeItem(forgeShown[i])
			}
			return ""
		}},
	}
}
