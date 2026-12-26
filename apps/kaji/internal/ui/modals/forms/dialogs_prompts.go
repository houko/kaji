package forms

import (
	"strings"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Saved prompt dialogs: the form sheet that collects a prompt's fields before it is inserted or run, the editor of the daemon's prompts, and the confirmation before one is deleted or reset.

// PromptFieldChoices are the choices of a select field, with an empty one unless the field is required.
func PromptFieldChoices(f protocol.PromptField) []ui.Option[string] {
	opts := make([]ui.Option[string], 0, len(f.Options)+1)
	if !f.Required {
		opts = append(opts, ui.Option[string]{Value: "", Label: "—"})
	}
	for _, o := range f.Options {
		opts = append(opts, ui.Option[string]{Value: o, Label: o})
	}
	return opts
}

// PromptEditorRow is one field of the prompt being edited, keyed so its inputs keep their focus while it changes.
type PromptEditorRow struct {
	Key   string
	Field protocol.PromptField
}

// SplitChoices reads the choices of a select field from the line they are typed in.
func SplitChoices(line string) []string {
	var opts []string
	for _, o := range strings.Split(line, ",") {
		if o = strings.TrimSpace(o); o != "" {
			opts = append(opts, o)
		}
	}
	return opts
}
