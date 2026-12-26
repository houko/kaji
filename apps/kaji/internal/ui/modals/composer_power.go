package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// replaceDraftDialog asks before a stashed prompt or a prompt link replaces a composer's draft.
func replaceDraftDialog(cx *core.Scope, app *state.AppState) core.Node {
	pending := app.Chat.PendingReplacement
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.ReplaceDraftSheet(cx, app)
	}
	return motion.AlertDialog{
		TestID:          "replace-draft-dialog",
		Open:            func() bool { return pending.Get() != nil },
		TitleFunc:       func() string { return locales.ComposerReplaceDraftTitle(cx) },
		DescriptionFunc: func() string { return locales.ComposerReplaceDraftDescription(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				pending.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { pending.Set(nil) },
			},
			{
				TestID:   "replace-draft-confirm",
				TextFunc: func() string { return locales.ComposerReplaceDraft(cx) },
				OnPress:  app.Chat.ConfirmReplacement,
			},
		},
	}
}

// composerItems are the command center's composer commands while a workspace is open: stash the prompt, copy a prompt link for it, improve it, restore a stashed prompt, and run a saved prompt.
func composerItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	return appendComposerItems(cx, app, nil)
}

func appendComposerItems(cx *core.Scope, app *state.AppState, out []base.CommandItem) []base.CommandItem {
	if app.ActiveNav.Get() != state.NavWorkspace || app.SelectedWorkspaceID.Get() == "" {
		return out
	}
	group := locales.ShortcutGroupComposer(cx)
	draft := strings.TrimSpace(app.ComposerDraft.Get())
	if draft != "" || len(app.PendingAttachments.Get()) > 0 {
		out = append(out, base.CommandItem{ID: "composer:stash", Label: locales.ComposerStash(cx), Group: group, Icon: lucide.Archive()})
	}
	if draft != "" {
		out = append(out, base.CommandItem{ID: "composer:copy-prompt-link", Label: locales.ComposerCopyPromptLink(cx), Group: group, Icon: lucide.Link()})
	}
	if app.Improver.Offered() {
		out = append(out, base.CommandItem{ID: "composer:improve", Label: locales.ImprovePrompt(cx), Group: group, Icon: lucide.WandSparkles()})
	}
	for _, e := range app.Chat.StashEntries() {
		label := state.PromptStashSnippet(e)
		if label == "" {
			label = locales.ComposerStashAttachments(cx, len(e.Attachments))
		}
		out = append(out, base.CommandItem{ID: "stash:" + e.ID, Label: label, Description: locales.ComposerStashList(cx), Keywords: []string{e.Text}, Group: group, Icon: lucide.ArchiveRestore()})
	}
	// Saved prompts run in the session on screen, or start a session from a new-session draft.
	prompts := locales.SavedPromptsSection(cx)
	for _, sp := range app.Prompts.List.Get() {
		out = append(out, base.CommandItem{ID: "prompt:" + sp.Name, Label: sp.DisplayTitle(), Description: "/" + sp.Name + " · " + state.SavedPromptScopeLabel(cx, sp), Keywords: []string{sp.Name, sp.Description}, Group: prompts, Icon: lucide.ScrollText()})
	}
	return out
}

// composerCommandItems are the palette's rows that Send's More… opens on: the composer's commands and keys, and the saved prompts.
func composerCommandItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	composer, prompts := locales.ShortcutGroupComposer(cx), locales.SavedPromptsSection(cx)
	out := composerItems(cx, app)
	for i := range out {
		if id, ok := commandShortcuts[out[i].ID]; ok {
			out[i].Shortcut = app.Shell.ShortcutCombo(id)
		}
	}
	kbIcon := lucide.Keyboard()
	for i, a := range state.ShortcutActions {
		if coveredCommandShortcuts[a.ID] || (a.Scope.Focused() && !focusedOffers(app, a)) {
			continue
		}
		group := shortcuts.GroupLabel(cx, a.Group)
		if group != composer && group != prompts {
			continue
		}
		key := ""
		if !a.Scope.Focused() {
			key = app.Shell.ShortcutCombo(a.ID)
		}
		out = append(out, base.CommandItem{
			ID:       shortcutItemIDs[i],
			Disabled: a.Live != nil && !a.Live(app),
			Label:    shortcuts.Label(cx, a.ID),
			Group:    group,
			Icon:     kbIcon,
			Shortcut: key,
		})
	}
	return out
}
