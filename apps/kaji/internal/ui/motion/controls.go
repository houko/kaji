package motion

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Feedback affects paint only. The pointer target, caret and focus ring keep their actual geometry.
var Feedback = core.Transition{
	Duration: feedbackDuration, Easing: core.EaseOut,
	Properties: core.TransitionBackground | core.TransitionBorder | core.TransitionOpacity | core.TransitionShadow,
}

// Outline animates the length of the chat marker inside its fixed hit area.
var Outline = core.Transition{
	Duration: feedbackDuration, Easing: core.EaseOut,
	Properties: core.TransitionLayout | core.TransitionBackground,
}

// Button adds feedback to custom rows, tabs and cards while preserving base.Button's accessibility and gesture handling.
type Button base.Button

func (b Button) Render(cx *core.Scope) core.Node {
	if b.Expanded != nil {
		expanded := core.NewMemo(cx, b.Expanded)
		Reflow(cx, func() { expanded.Get() })
		b.Expanded = expanded.Get
	}
	b.Style.Transition = Feedback
	b.StyleFunc = hover(cx, b.Style, b.StyleFunc)
	if b.Style.Active == nil && b.Style.Pressed == nil {
		b.Style.Active = &core.Style{Opacity: core.Alpha(0.78)}
	}
	return base.Button(b)
}

// MenuFace is a non-pressable trigger face. The menu keeps ownership of focus and activation.
type MenuFace core.View

func (v MenuFace) Render(cx *core.Scope) core.Node {
	v.Style.Transition = Feedback
	v.StyleFunc = hover(cx, v.Style, v.StyleFunc)
	return core.View(v)
}

func hover(cx *core.Scope, style core.Style, own func() core.Style) func() core.Style {
	if style.Hover != nil || style.Background != 0 {
		return own
	}
	colors := ui.ColorsOf(cx)
	return func() core.Style {
		var s core.Style
		if own != nil {
			s = own()
		}
		if s.Hover == nil && s.Background == 0 {
			s.Hover = &core.Style{Background: colors.Hover()}
		}
		return s
	}
}

// IconButton keeps NSGo's own press animation for circular controls. Ghost buttons use a plain base.Button.
type IconButton ui.IconButton

func (b IconButton) Render(cx *core.Scope) core.Node {
	return withFeedback(ui.IconButton(b).Render(cx))
}

// FormRow keeps native form controls intact and transitions the highlight of actionable rows.
type FormRow ui.FormRow

func (r FormRow) Render(cx *core.Scope) core.Node {
	if r.Icon != nil && r.Leading == nil && r.Variant != ui.FormRowDanger {
		size := r.TileSize
		if size <= 0 {
			size = 24
		}
		r.LeadingWidth = size
		r.Leading = Crest(r.Icon, size, r.Checked)
	}
	return withFeedback(ui.FormRow(r).Render(cx))
}

// FormDivider preserves NSGo's title inset for the standard 24 pt icon tile on actionable rows. FormSection recognizes only its own concrete row type.
func FormDivider(node core.Node) (core.Points, bool) {
	r, ok := node.(FormRow)
	if !ok || r.Icon == nil && r.Leading == nil {
		return 0, false
	}
	return 12 + 24 + 10, true
}

func withFeedback(node core.Node) core.Node {
	if button, ok := node.(base.Button); ok {
		button.Style.Transition = Feedback
		return button
	}
	return node
}

// Input eases the field rim on hover, focus and blur without animating the text.
type Input ui.Input

func (in Input) Render(cx *core.Scope) core.Node {
	in.Style.Transition = Feedback
	return ui.Input(in)
}

// Action keeps the standard busy, focus, label and keyboard semantics. Menu
// triggers still use the toolkit's concrete button type for focus ownership.
type Action ui.Button

func (b Action) Render(cx *core.Scope) core.Node {
	if b.Style.CornerRadius == 0 {
		b.Style.CornerRadius = 18
	}
	if b.Variant == ui.ButtonPrimary {
		b.TextStyle.FontWeight = core.FontWeightSemibold
	}
	b.Style.Transition = Feedback
	return ui.Button(b)
}

// Switch uses the platform animation and reduced-motion preference with an
// enamel slider. Retain the larger hit target on both mouse and touch.
type Switch ui.Switch

func (s Switch) Render(cx *core.Scope) core.Node {
	look := ui.NewSwitchLook(cx, s.Checked, s.Size)
	colors := ui.ColorsOf(cx)
	return base.Switch{Ref: s.Ref, LabelledBy: s.LabelledBy, Invalid: s.Invalid, Disabled: s.Disabled, Checked: s.Checked, OnChange: s.OnChange, Label: s.Label, LabelFunc: s.LabelFunc, TestID: s.TestID,
		Style: core.Style{Padding: core.All(8), Margin: core.All(-8)},
		TrackStyleFunc: func() core.Style {
			track := look.Track()
			track.CornerRadius = 6
			return track
		},
		ThumbStyleFunc: func() core.Style {
			knob := look.Thumb()
			knob.CornerRadius = 4
			knob.BorderWidth = 1
			knob.BorderColor = colors.Border()
			if s.Checked() {
				knob.Background = colors.OnAccent()
			} else {
				knob.Background = colors.Muted()
			}
			return knob
		},
	}
}
