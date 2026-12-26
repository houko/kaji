package phone

import "github.com/nsgo-dev/nsgo/core"

// WholeDraft takes the text of a message field together with the word the keyboard is still composing, which the draft may lack and which a draft emptied too early leaves in the field.
type WholeDraft struct {
	composing bool
	take      func()
}

// Composition is the field's OnCompositionChange.
func (d *WholeDraft) Composition(c core.Composition) {
	d.composing = c.Composing
	if take := d.take; take != nil && !c.Composing {
		d.take = nil
		take()
	}
}

// Take runs take once the draft is whole: at once, or when field has committed what it composes.
func (d *WholeDraft) Take(field *core.Ref, take func()) {
	if !d.composing {
		take()
		return
	}
	d.take = take
	field.CommitComposition()
}
