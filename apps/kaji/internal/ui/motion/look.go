package motion

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// FormLook draws the controls of a page's forms another way. The phone's settings pages provide one with Look; everything else draws them as it always did. A nil part keeps the control's own look.
type FormLook struct {
	Section    func(cx *core.Scope, s FormSection) core.Node
	Row        func(cx *core.Scope, r FormRow) core.Node
	Switch     func(cx *core.Scope, s Switch) core.Node
	Choice     func(cx *core.Scope, c Choice) core.Node
	IconButton func(cx *core.Scope, b IconButton) core.Node
	Action     func(cx *core.Scope, b Action) ui.Button
	Input      func(cx *core.Scope, in Input) ui.Input
}

// Look is the FormLook of the page a control is on.
var Look = core.NewKey[*FormLook]("kaji.formLook", nil)

// Remote says how things stand with where the values of a form are kept, for the forms of a host the app may not reach. Its controls are off while Off, and while Unknown a row shows a dash where its value or control stands.
type Remote struct{ Off, Unknown func() bool }

// RemoteForm is the Remote of the form a control is on, nil where the app keeps the values itself.
var RemoteForm = core.NewKey[*Remote]("kaji.remoteForm", nil)

// Disabled is when a control is off: when own says so, or its RemoteForm.
func Disabled(cx *core.Scope, own func() bool) func() bool {
	remote := RemoteForm.Use(cx)
	if remote == nil {
		return own
	}
	return func() bool { return remote.Off() || own != nil && own() }
}

// Choice is a Select without the type of its values, for a look that lists its options somewhere else.
type Choice struct {
	TestID string
	Label  func() string
	// Text is the chosen option's label, or the placeholder while none is chosen (tracked).
	Text, Placeholder func() string
	// Options are what can be chosen now (tracked).
	Options    func() []ChoiceOption
	Searchable bool
	// Multiple lets several be chosen, each of which Pick turns on and off.
	Multiple bool
	Disabled func() bool
	// Clear chooses none, and is nil where one has to be chosen.
	Clear func()
	// Unset reports that none is chosen (tracked).
	Unset func() bool
}

// ChoiceOption is one option of a Choice.
type ChoiceOption struct {
	TestID, Label, Group string
	Icon                 func() *core.SVG
	Leading              core.Node
	Chosen, Disabled     bool
	Pick                 func()
}

// choosable is a Select of any type.
type choosable interface{ choice() Choice }

// ChoiceOf is the choice node offers, when it is a Select.
func ChoiceOf(node core.Node) (Choice, bool) {
	if s, ok := node.(choosable); ok {
		return s.choice(), true
	}
	return Choice{}, false
}

func (s Select[T]) choice() Choice {
	options := s.OptionsFunc
	if options == nil {
		options = func() []ui.Option[T] { return s.Options }
	}
	text := func(fixed string, of func() string) string {
		if of != nil {
			return of()
		}
		return fixed
	}
	placeholder := func() string { return text(s.Placeholder, s.PlaceholderFunc) }
	chosen := func() (ui.Option[T], bool) {
		value := s.Value()
		for _, o := range options() {
			if o.Value == value {
				return o, true
			}
		}
		return ui.Option[T]{}, false
	}
	return Choice{TestID: s.TestID, Placeholder: placeholder, Searchable: s.Searchable, Disabled: s.Disabled, Clear: s.OnClear,
		Label: func() string {
			if label := text(s.Label, s.LabelFunc); label != "" {
				return label
			}
			return placeholder()
		},
		Text: func() string {
			if o, ok := chosen(); ok {
				return text(o.Label, o.LabelFunc)
			}
			return placeholder()
		},
		Unset: func() bool { _, ok := chosen(); return !ok },
		Options: func() []ChoiceOption {
			value, all := s.Value(), options()
			out := make([]ChoiceOption, len(all))
			for i, o := range all {
				// As ui.Select names them.
				if o.TestID == "" {
					o.TestID = s.TestID + "-" + strconv.Itoa(i)
				}
				out[i] = ChoiceOption{TestID: o.TestID, Label: text(o.Label, o.LabelFunc), Group: o.Group, Icon: o.Icon, Leading: o.Leading, Chosen: o.Value == value, Disabled: o.Disabled != nil && o.Disabled(), Pick: func() { s.OnChange(o.Value) }}
			}
			return out
		}}
}

// Divided is a section's child with under's node in place of each row it renders, whatever regions build the rows.
func Divided(node core.Node, under func(core.Node) core.Node) core.Node {
	switch n := node.(type) {
	case nil:
		return nil
	case core.Group:
		out := make(core.Group, len(n))
		for i, child := range n {
			out[i] = Divided(child, under)
		}
		return out
	case Reveal:
		show, _ := core.WrapRegion(core.Show(n), func(_ *core.Scope, built core.Node) core.Node { return Divided(built, under) })
		if region, ok := show.(core.Show); ok {
			return Reveal(region)
		}
	}
	if region, ok := core.WrapRegion(node, func(_ *core.Scope, built core.Node) core.Node { return Divided(built, under) }); ok {
		return region
	}
	return under(node)
}
