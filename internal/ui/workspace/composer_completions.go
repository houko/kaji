package workspace

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// Composer completions: each prefix offers one kind of thing, so files are never crowded out by commands. "@" offers files, then agents; "/" slash commands and saved prompts; "$" skills; "#" the forge's issues and pull requests.
const (
	triggerMention = '@'
	triggerCommand = '/'
	triggerSkill   = '$'
	triggerForge   = '#'
)

// How many rows of each kind a prefix offers; agents follow agentRefSuggestions.
const (
	completionFiles    = 12
	completionCommands = 10
	completionPrompts  = 8
	completionSkills   = 12
	completionForge    = 12
)

// completionKind is what a composer completion row stands for.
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

// completionSources is what the composer completes from. Prompts and Agents match the query themselves, as the state does for its other pickers; Forge is empty while the workspace has no forge.
type completionSources struct {
	Files    []protocol.FileEntry
	Agents   func(query string) []state.AgentRefCandidate
	Commands []protocol.SlashCommand
	Prompts  func(query string) []protocol.SavedPrompt
	Skills   []protocol.AgentSkill
	Forge    []protocol.ForgeItem
}

// completions lists the rows trigger offers for query, each kind up to its own cap.
func completions(trigger rune, query string, src completionSources) []completion {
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
	case triggerCommand:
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

// suggestion is the row a completion shows, and the text that replaces the trigger and query when it is chosen; a forge item inserts nothing and is attached instead.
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
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "skill:" + c.Skill.Name, Label: "$" + c.Skill.Name, Detail: c.Skill.Description, Insert: "Use skill `" + c.Skill.Name + "`: "}, Icon: lucide.Sparkles}
	case completionForgeItem:
		icon := lucide.CircleDot
		if c.Forge.Kind == protocol.ForgeItemChangeRequest {
			icon = lucide.GitPullRequest
		}
		return chat.Suggestion{SuggestItem: base.SuggestItem{ID: "forge:" + c.Forge.Kind + ":" + strconv.Itoa(c.Forge.Number), Label: state.ForgeItemLabel(c.Forge), Detail: c.Forge.URL}, Icon: icon}
	}
	return chat.Suggestion{}
}

// forgeCompletionItems is what "#" completes from: the forge's open issues and change requests, then the task drawer's issues of the same forge that are not among them.
func forgeCompletionItems(forge *protocol.ForgeInfo, items []protocol.ForgeItem, drawer []protocol.ForgeIssue) []protocol.ForgeItem {
	if forge == nil {
		return nil
	}
	out := append([]protocol.ForgeItem(nil), items...)
	seen := map[int]bool{}
	for _, it := range items {
		if it.Kind == protocol.ForgeItemIssue {
			seen[it.Number] = true
		}
	}
	for _, is := range drawer {
		if is.Number <= 0 || is.Provider != forge.ID || seen[is.Number] {
			continue
		}
		seen[is.Number] = true
		out = append(out, protocol.ForgeItem{Kind: protocol.ForgeItemIssue, Forge: forge.ID, Number: is.Number, Title: is.Title, Body: is.Body, URL: is.URL, State: is.State, Labels: is.Labels})
	}
	return out
}

// draftTrigger is the "/", "$" or "#" query the draft ends with: the trigger at a line's start or after a space, then text with neither a space nor the trigger again, as core.Suggest matches "@". At is the trigger's byte offset.
type draftTrigger struct {
	Trigger rune
	Query   string
	At      int
}

// trailingTrigger finds the draft's completion query. It reads the draft's end because chat.Composer reports no caret.
func trailingTrigger(draft string) (draftTrigger, bool) {
	start := strings.LastIndexAny(draft, " \t\n") + 1
	token := draft[start:]
	if token == "" {
		return draftTrigger{}, false
	}
	r, size := utf8.DecodeRuneInString(token)
	if r != triggerCommand && r != triggerSkill && r != triggerForge {
		return draftTrigger{}, false
	}
	query := token[size:]
	if strings.ContainsRune(query, r) {
		return draftTrigger{}, false
	}
	return draftTrigger{Trigger: r, Query: query, At: start}, true
}

// completionRowHeight is a "/", "$" or "#" row's height: a label over its detail.
const completionRowHeight core.Points = 44

// composerTriggerList offers the "/", "$" and "#" completions above the composer card anchor holds, while the composer has the focus. chat.Composer's Suggest opens only on "@" (core.SuggestOptions takes one Trigger, and Composer creates its Suggest with the default), so the other prefixes are followed here from the draft, with the keys base.SuggestList binds: Up and Down move, Return and Tab choose, Escape closes. Return still sends a draft that already is a listed command, so "/exit" and the like run as typed. It returns the list and whether it shows, for the composer's own arrow keys.
func composerTriggerList(cx *core.Scope, app *state.AppState, focused func() bool, anchor *core.Ref) (core.Node, func() bool) {
	colors := ui.ColorsOf(cx)
	dismissed := core.NewSignal(cx, -1)
	highlight := core.NewSignal(cx, 0)
	scroll := &core.Ref{}
	active := core.NewMemo(cx, func() draftTrigger {
		tr, ok := trailingTrigger(app.ComposerDraft.Get())
		if !ok || tr.Trigger == triggerForge && app.CurrentForge() == nil {
			return draftTrigger{At: -1}
		}
		return tr
	})
	rows := core.NewMemoFunc(cx, func() []completion {
		tr := active.Get()
		if tr.At < 0 || tr.At == dismissed.Get() || !focused() {
			return nil
		}
		src := completionSources{
			Commands: app.Commands.Get(),
			Prompts:  app.Prompts.Candidates,
			Skills:   app.Skills.Get(),
		}
		if tr.Trigger == triggerForge {
			src.Forge = forgeCompletionItems(app.CurrentForge(), app.ForgeComposer.Items.Get(), app.ForgeIssues.Get())
		}
		return completions(tr.Trigger, tr.Query, src)
	}, nil)
	shown := func() bool { return len(rows.Get()) > 0 }
	// A query that ends is no longer dismissed; "#" loads the forge's items as it starts, as the forge menu does as it opens.
	lastForge := -1
	cx.Effect(func() {
		tr := active.Get()
		cx.Untrack(func() {
			if tr.At != dismissed.Get() {
				dismissed.Set(-1)
			}
			if tr.Trigger == triggerForge && tr.At != lastForge {
				app.RefreshForgeItems()
			}
			lastForge = -1
			if tr.Trigger == triggerForge {
				lastForge = tr.At
			}
		})
	})
	cx.Effect(func() {
		rows.Get()
		cx.Untrack(func() { highlight.Set(0) })
	})
	choose := func(c completion) {
		tr := active.GetUntracked()
		if tr.At < 0 {
			return
		}
		draft := app.ComposerDraft.GetUntracked()
		if c.Kind == completionForgeItem {
			app.UpdateComposerDraft(draft[:tr.At])
			app.AttachForgeItem(c.Forge)
			return
		}
		app.UpdateComposerDraft(draft[:tr.At] + c.suggestion(cx).Insert)
	}
	move := func(by int) {
		n := len(rows.GetUntracked())
		if n == 0 {
			return
		}
		i := (highlight.GetUntracked() + by + n) % n
		highlight.Set(i)
		scroll.ScrollTo(core.Point{Y: max(0, core.Points(i-2)*completionRowHeight)}, false)
	}
	// A draft that already is a listed command is sent by Return rather than completed again.
	typedCommand := func() bool {
		tr := active.Get()
		if tr.Trigger != triggerCommand {
			return false
		}
		typed := strings.ToLower(tr.Query)
		for _, c := range rows.Get() {
			if c.Kind == completionCommand && strings.ToLower(strings.TrimPrefix(c.Command.Name, "/")) == typed {
				return true
			}
		}
		return false
	}
	label := func() string {
		switch active.Get().Trigger {
		case triggerSkill:
			return locales.ComposerSuggestSkills(cx)
		case triggerForge:
			return locales.ComposerSuggestForge(cx)
		}
		return locales.ComposerSuggestCommands(cx)
	}
	keys := core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
		cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { move(-1) })
		cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { move(1) })
		cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { dismissed.Set(active.GetUntracked().At) })
		pick := func() {
			if r := rows.GetUntracked(); highlight.GetUntracked() < len(r) {
				choose(r[highlight.GetUntracked()])
			}
		}
		cx.OnKeyWith("tab", core.KeyOptions{When: core.KeyAlways}, pick)
		return core.Show{When: func() bool { return !typedCommand() }, Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, pick)
			return nil
		}}
	}}
	list := core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
		return core.Overlay{
			Anchor: anchor, Placement: core.PlaceTop, Align: core.AlignStart, Offset: 6, Margin: 8,
			TestID: "composer-trigger-suggestions",
			Style:  core.Style{Width: core.Pt(340), MaxHeight: core.Pt(6 * completionRowHeight), Overflow: core.Hidden},
			StyleFunc: func() core.Style {
				return ui.FinOf(cx).Menu().Over(core.Style{Padding: core.All(4), CornerRadius: ui.RadiusControl + 2, BorderWidth: 1, Color: colors.Text()})
			},
			Children: []core.Node{core.Scroll{
				Ref:       scroll,
				Role:      core.RoleListbox,
				LabelFunc: label,
				Children: []core.Node{core.Each(rows.Get, func(c completion) string { return c.suggestion(cx).ID },
					func(cx *core.Scope, item func() completion, index func() int) core.Node {
						row := item().suggestion(cx)
						text := []core.Node{core.Text{Content: row.Label, MaxLines: 1, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Text)}}
						if row.Detail != "" {
							text = append(text, core.Text{Content: row.Detail, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
						}
						return base.Button{
							TestID:   "composer-trigger-" + row.ID,
							Label:    row.Label,
							NoFocus:  true,
							Selected: func() bool { return highlight.Get() == index() },
							// Chosen as the press goes down, before the composer loses the focus that keeps the list open, as base.SuggestList's rows are.
							OnPressDown: func(core.PressEvent) { choose(item()) },
							Style:       core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(completionRowHeight), Padding: core.Symmetric(0, 8), CornerRadius: ui.RadiusControl - 2},
							StyleFunc: func() core.Style {
								return core.Style{Hover: &core.Style{Background: colors.Hover()}, Selected: &core.Style{Background: colors.Hover()}}
							},
							Children: []core.Node{
								ui.IconOf(row.Icon, 15, colors.Muted),
								core.View{Style: core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: text},
							},
						}
					})},
			}},
		}
	}}
	return core.Group{keys, list}, shown
}
