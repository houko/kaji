package workspace

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A message longer than this is cut on a phone until it is opened: it would fill more than half of the screen.
const (
	longMessageRunes = 480
	longMessageLines = 12
	longMessageRoom  = 230
)

// studioBrief reports whether the daemon wrote the prompt text for an order of the company, and not the user: such prompts start with their kind, as in "[Studio review]" (packages/daemon/bots).
func studioBrief(text string) bool { return strings.HasPrefix(text, "[Studio ") }

func longMessage(text string) bool {
	if len(text) > longMessageRunes*utf8.UTFMax {
		return true
	}
	runes := 0
	lines := 0
	for i := 0; i < len(text); {
		b := text[i]
		if b < utf8.RuneSelf {
			if b == '\n' {
				lines++
				if lines >= longMessageLines {
					return true
				}
			}
			i++
		} else {
			_, sz := utf8.DecodeRuneInString(text[i:])
			i += sz
		}
		runes++
		if runes > longMessageRunes {
			return true
		}
	}
	return false
}

// readableReply is an answer the daemon asked for as JSON in words: why and what is proposed, or the fields as code when it has others.
func readableReply(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") || !json.Valid([]byte(trimmed)) {
		return text
	}
	var plan protocol.StudioStrategy
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if dec.Decode(&plan) == nil && plan.Reason != "" {
		parts := []string{plan.Reason}
		if plan.Brief != "" {
			parts = append(parts, "**"+plan.Brief+"**")
		}
		if plan.Criteria != "" {
			parts = append(parts, plan.Criteria)
		}
		return strings.Join(parts, "\n\n")
	}
	var out bytes.Buffer
	if json.Indent(&out, []byte(trimmed), "", "  ") != nil {
		return text
	}
	return "```json\n" + out.String() + "\n```"
}

// phoneMessageCopyText keeps the phone copy action aligned with the text shown in the transcript. Assistant strategy JSON is rendered as a readable proposal, while user prompts and other timeline items remain verbatim.
func phoneMessageCopyText(item protocol.TimelineItem) string {
	if item.Type == protocol.TimelineAssistantMessage {
		return readableReply(item.Text)
	}
	return item.Text
}

// briefLine stands for a prompt the daemon wrote: one line, which shows the prompt under it.
func (t *phoneThread) briefLine(cx *core.Scope, row func() protocol.TimelineRow) core.Node {
	open := core.NewSignal(cx, false)
	return core.View{Children: []core.Node{
		threadLine{TestID: "thread-brief", Icon: lucide.ScrollText, Tint: t.colors.Muted, Text: func() string { return locales.PhThreadBrief(cx) }, OnPress: func() { open.Update(func(on bool) bool { return !on }) }},
		core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
			return phone.Label(func() string { return row().Item.Text }, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Left: 27, Bottom: 8}}), t.colors.Muted, 0)
		}},
	}}
}

// clipped cuts a long message of the user's after some lines, with a press that shows the rest.
func clipped(cx *core.Scope, text func() string, body core.Node) core.Node {
	colors := phone.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	cut := func() bool { return !open.Get() && longMessage(text()) }
	return core.Group{
		core.View{StyleFunc: func() core.Style {
			if cut() {
				return core.Style{MaxHeight: core.Pt(longMessageRoom), Overflow: core.Hidden}
			}
			return core.Style{}
		}, Children: []core.Node{body}},
		core.Show{When: cut, Then: func(cx *core.Scope) core.Node {
			say := func() string { return locales.PhThreadShowAll(cx) }
			return base.Button{TestID: "message-more", LabelFunc: say, OnPress: func(core.PressEvent) { open.Set(true) }, Style: core.Style{MinHeight: core.Pt(phone.Target), JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style { return core.Style{Active: &core.Style{Opacity: core.Alpha(.6)}} },
				Children: []core.Node{phone.Label(say, phone.TypeButton, colors.OnMine, 1)}}
		}},
	}
}
