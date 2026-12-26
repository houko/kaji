package screens

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func LocalizedConnectorHint(cx *core.Scope, c protocol.BotConnector, handle string) string {
	if c.Kind.ChatService() {
		if c.AccountLabel == "" {
			return locales.BotsChatConnecting(cx, ConnectorName(c.Kind))
		}
		return locales.BotsChatHint(cx, c.AccountLabel, ConnectorName(c.Kind))
	}
	lang := strings.ToLower(i18n.Language(cx))
	target := strings.TrimSpace(c.ChannelOrRepo)
	h := "@" + strings.TrimPrefix(strings.TrimSpace(handle), "@")
	if strings.HasPrefix(lang, "zh") {
		switch c.Kind {
		case protocol.BotConnectorSlack:
			if target != "" {
				return fmt.Sprintf("在 %s 提及 %s 或直接私信 %s", target, h, h)
			}
			return fmt.Sprintf("在已连接频道提及 %s 或直接私信 %s", h, h)
		case protocol.BotConnectorGitHub:
			if target != "" {
				return fmt.Sprintf("在 %s 的 Issue / PR 中提及 @kaji %s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("在 Issue 或 Pull Request 中提及 @kaji %s", strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorLinear:
			if target != "" {
				return fmt.Sprintf("在团队 %s 的议题中提及 @Kaji 或打标签 bot:%s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("在议题中提及 @Kaji %s 或打标签 bot:%s", strings.TrimPrefix(h, "@"), strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorGoogle:
			return "已连接 Google（默认仅起草，经你确认后再外发）"
		case protocol.BotConnectorWebhook:
			return "使用 X-Kaji-Signature-256 签名向 Webhook URL 发送 JSON"
		case protocol.BotConnectorMCP:
			if target != "" {
				return fmt.Sprintf("已挂载 MCP 服务器 %s", target)
			}
			return "已为该机器人挂载 MCP 工具"
		}
	} else if strings.HasPrefix(lang, "ja") {
		switch c.Kind {
		case protocol.BotConnectorSlack:
			if target != "" {
				return fmt.Sprintf("%s で %s をメンション、または %s に DM", target, h, h)
			}
			return fmt.Sprintf("接続チャンネルで %s をメンション、または DM", h)
		case protocol.BotConnectorGitHub:
			if target != "" {
				return fmt.Sprintf("%s の Issue / PR で @kaji %s をメンション", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("Issue や Pull Request で @kaji %s をメンション", strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorLinear:
			if target != "" {
				return fmt.Sprintf("チーム %s の Issue で @Kaji をメンション、またはラベル bot:%s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("Issue で @Kaji %s をメンション、またはラベル bot:%s", strings.TrimPrefix(h, "@"), strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorGoogle:
			return "Google 連携済み（下書き作成のみ・送信前に確認）"
		case protocol.BotConnectorWebhook:
			return "X-Kaji-Signature-256 署名付きで Webhook URL に JSON を POST"
		case protocol.BotConnectorMCP:
			if target != "" {
				return fmt.Sprintf("MCP サーバー %s を接続中", target)
			}
			return "MCP ツールをこのボットに接続済み"
		}
	}
	if strings.TrimSpace(c.HowToAsk) != "" {
		return c.HowToAsk
	}
	return protocol.FormatBotHowToAsk(c.Kind, handle, target)
}

func StripBotInternalContext(text string) string {
	s := strings.TrimSpace(text)
	// Bots created before the system prompt moved out of the first turn sent it in the message, ending with the owner's request under "## Request".
	if strings.HasPrefix(s, "[Kaji Bot Context:") {
		if idx := strings.LastIndex(s, "\n## Request\n"); idx >= 0 {
			s = strings.TrimSpace(s[idx+len("\n## Request\n"):])
		}
	}
	// The daemon puts these blocks before the owner's words, either one or both.
	for range 2 {
		for _, tag := range [][2]string{{"[Primary Bot Live Directory]", "[/Primary Bot Live Directory]"}, {"[Kaji work records:", "\n[/Kaji work records]"}} {
			if !strings.HasPrefix(s, tag[0]) {
				continue
			}
			if idx := strings.Index(s, tag[1]); idx >= 0 {
				s = strings.TrimSpace(s[idx+len(tag[1]):])
			}
		}
	}
	return s
}

func BotSessionStatusLabel(cx *core.Scope, st protocol.SessionStatus) string {
	switch st {
	case protocol.SessionStatusInitializing:
		return locales.SessionStatusInitializing(cx)
	case protocol.SessionStatusRunning:
		return locales.SessionStatusRunning(cx)
	case protocol.SessionStatusIdle:
		return locales.SessionStatusIdle(cx)
	case protocol.SessionStatusError:
		return locales.SessionStatusError(cx)
	case protocol.SessionStatusClosed:
		return locales.SessionStatusClosed(cx)
	default:
		return string(st)
	}
}

func BotDeleteDialog(cx *core.Scope, app *state.AppState, confirmDeleteID *core.Signal[string]) core.Node {
	return motion.AlertDialog{
		TestID: "bot-delete-dialog",
		Open:   func() bool { return confirmDeleteID.Get() != "" },
		TitleFunc: func() string {
			name := ""
			for _, b := range app.Bots.Bots.Get() {
				if b.ID == confirmDeleteID.Get() {
					name = b.Name
				}
			}
			return locales.BotsDeleteTitle(cx, name)
		},
		DescriptionFunc: func() string { return locales.BotsDeleteBotDetail(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				confirmDeleteID.Set("")
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirmDeleteID.Set("") }},
			{
				TestID:   "bot-delete-confirm",
				TextFunc: func() string { return locales.ActionDelete(cx) },
				Role:     core.AlertDestructive,
				OnPress: func() {
					id := confirmDeleteID.GetUntracked()
					confirmDeleteID.Set("")
					app.Bots.DeleteBot(id, false)
				},
			},
		},
	}
}

// BotMessagesShown is how much of a bot's conversation its page shows.
const BotMessagesShown = 30

func LastOf[T any](list []T, n int) []T { return list[max(0, len(list)-n):] }

// BotRows is the whole conversation, of which botMessages is the end (tracked).
func BotRows(app *state.AppState, b protocol.Bot) []protocol.TimelineRow {
	if b.HomeSessionID == "" {
		return nil
	}
	var msgs []protocol.TimelineRow
	for _, r := range app.TimelineSignal(b.HomeSessionID).Get() {
		if r.Retired {
			continue
		}
		switch r.Item.Type {
		case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineError, protocol.TimelineTurnInterrupted:
			if strings.TrimSpace(r.Item.Text) != "" {
				msgs = append(msgs, r)
			}
		case protocol.TimelineToolCall:
			if strings.TrimSpace(r.Item.ToolName) != "" {
				msgs = append(msgs, r)
			}
		}
	}
	return msgs
}

// BotMemoryDrafts are the edits of the open bot's soul and memory.
func BotMemoryDrafts(cx *core.Scope, app *state.AppState) (soulDraft, memDraft *core.Signal[string]) {
	soulDraft, memDraft = core.NewSignal(cx, ""), core.NewSignal(cx, "")
	// A snapshot replaces a draft only while it holds what was last loaded for the same bot, so one that lands after the user started typing (a slow first load, or a reload after an upkeep or a save of the other draft) does not throw the edit away.
	var loadedBot, loadedSoul, loadedMem string
	follow := func(draft *core.Signal[string], loaded *string, next string, sameBot bool) {
		if cur := draft.GetUntracked(); !sameBot || cur == *loaded || cur == next {
			draft.Set(next)
			*loaded = next
		}
	}
	cx.Effect(func() {
		if snap := app.Bots.Memory.Get(); snap != nil {
			cx.Untrack(func() {
				sameBot := snap.BotID == loadedBot
				loadedBot = snap.BotID
				follow(soulDraft, &loadedSoul, snap.Soul, sameBot)
				follow(memDraft, &loadedMem, snap.Memory, sameBot)
			})
		}
	})
	return soulDraft, memDraft
}

// BotProfileSection is the open bot's settings: its name and purpose, session and model, permissions, Look Around and memory upkeep.
func BotProfileSection(cx *core.Scope, app *state.AppState) core.Node {
	nameDraft := core.NewSignal(cx, "")
	purposeDraft := core.NewSignal(cx, "")

	// Reset the drafts only when another bot is selected: tracking the whole bot list would wipe an unsaved edit whenever any bot changes (a pause, a Look Around run, a needs-you count).
	cx.Effect(func() {
		app.Bots.SelectedBotID.Get()
		cx.Untrack(func() {
			if b := app.Bots.SelectedBot(); b != nil {
				nameDraft.Set(b.Name)
				purposeDraft.Set(b.Purpose)
			}
		})
	})

	saveProfile := func() {
		b := app.Bots.SelectedBot()
		name := strings.TrimSpace(nameDraft.GetUntracked())
		if b == nil || name == "" {
			return
		}
		purpose := strings.TrimSpace(purposeDraft.GetUntracked())
		app.Bots.UpdateBot(protocol.BotUpdateRequest{
			BotID:   b.ID,
			Name:    &name,
			Purpose: &purpose,
		})
	}

	return motion.FormSection{
		TitleFunc: func() string { return locales.BotsProfileTitle(cx) },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 14)},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-edit-name",
								Value:           nameDraft.Get,
								OnChange:        nameDraft.Set,
								OnSubmit:        func(string) { saveProfile() },
								PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
								LabelFunc:       func() string { return locales.BotsFieldName(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 2, MinWidth: core.Pt(200)},
						Children: []core.Node{
							motion.Input{
								TestID:          "bot-edit-purpose",
								Value:           purposeDraft.Get,
								OnChange:        purposeDraft.Set,
								OnSubmit:        func(string) { saveProfile() },
								PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
								LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
							},
						},
					},
					motion.Action{
						TestID:   "bot-edit-profile-save",
						TextFunc: func() string { return locales.ActionSave(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  saveProfile,
					},
				},
			},
			motion.FormRow{
				TitleFunc:  func() string { return locales.BotsPrimarySwitchLabel(cx) },
				DetailFunc: func() string { return locales.BotsPrimarySwitchDetail(cx) },
				Control: motion.Switch{
					TestID: "bot-primary-switch",
					Checked: func() bool {
						b := app.Bots.SelectedBot()
						return b != nil && b.IsPrimary
					},
					OnChange: func(on bool) {
						b := app.Bots.SelectedBot()
						if b == nil {
							return
						}
						if on {
							app.Bots.SetPrimaryBot(b.ID)
						} else if b.IsPrimary {
							app.Bots.SetPrimaryBot("")
						}
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.ComposerProvider(cx) },
				Control: motion.Select[string]{
					TestID: "bot-provider-select",
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil {
							return b.Provider
						}
						return ""
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil && v != "" && v != b.Provider {
							empty := ""
							app.Bots.UpdateBot(protocol.BotUpdateRequest{
								BotID:    b.ID,
								Provider: &v,
								Model:    &empty,
							})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						var opts []ui.Option[string]
						seen := map[string]bool{}
						for _, p := range app.Providers.Get() {
							if !p.Enabled {
								continue
							}
							lbl := p.Label
							if lbl == "" {
								lbl = p.Provider
							}
							opts = append(opts, ui.Option[string]{Value: p.Provider, Label: lbl})
							seen[p.Provider] = true
						}
						if b := app.Bots.SelectedBot(); b != nil && b.Provider != "" && !seen[b.Provider] {
							opts = append(opts, ui.Option[string]{Value: b.Provider, Label: b.Provider})
						}
						return opts
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.ComposerModel(cx) },
				Control: motion.Select[string]{
					TestID: "bot-model-select",
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil {
							return b.Model
						}
						return ""
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil && v != b.Model {
							app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Model: &v})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						opts := []ui.Option[string]{{Value: "", Label: locales.SavedPromptFieldDefault(cx)}}
						b := app.Bots.SelectedBot()
						if b == nil {
							return opts
						}
						seen := map[string]bool{"": true}
						if p := app.ProviderByID(b.Provider); p != nil {
							for _, m := range p.Models {
								if seen[m.ID] {
									continue
								}
								lbl := m.Label
								if lbl == "" {
									lbl = m.ID
								}
								opts = append(opts, ui.Option[string]{Value: m.ID, Label: lbl})
								seen[m.ID] = true
							}
						}
						if b.Model != "" && !seen[b.Model] {
							opts = append(opts, ui.Option[string]{Value: b.Model, Label: b.Model})
						}
						return opts
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsPermissionMode(cx) },
				Control: motion.Select[string]{
					TestID: "bot-permission-select",
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil {
							return string(b.PermissionMode)
						}
						return string(protocol.BotPermAsk)
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil {
							pm := protocol.BotPermissionMode(v)
							app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, PermissionMode: &pm})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
							{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
							{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
							{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
						}
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsLookAroundInterval(cx) },
				Control: motion.Select[string]{
					TestID: "bot-lookaround-select",
					Value: func() string {
						b := app.Bots.SelectedBot()
						if b == nil || !b.LookAroundEnabled || b.LookAroundHours <= 0 {
							return "0"
						}
						return strconv.Itoa(b.LookAroundHours)
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil {
							hrs, _ := strconv.Atoi(v)
							enabled := hrs > 0
							app.Bots.UpdateBot(protocol.BotUpdateRequest{
								BotID:             b.ID,
								LookAroundEnabled: &enabled,
								LookAroundHours:   &hrs,
							})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: "0", Label: locales.BotsUpkeepOff(cx)},
							{Value: "2", Label: "2h"},
							{Value: "4", Label: "4h"},
							{Value: "8", Label: "8h"},
							{Value: "12", Label: "12h"},
						}
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.BotsMemoryUpkeepLabel(cx) },
				Control: motion.Select[string]{
					TestID: "bot-upkeep-select",
					Value: func() string {
						if b := app.Bots.SelectedBot(); b != nil && b.MemoryUpkeep != "" {
							return string(b.MemoryUpkeep)
						}
						return string(protocol.BotMemoryUpkeepDaily)
					},
					OnChange: func(v string) {
						if b := app.Bots.SelectedBot(); b != nil {
							freq := protocol.BotMemoryUpkeepFrequency(v)
							app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, MemoryUpkeep: &freq})
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: string(protocol.BotMemoryUpkeepDaily), Label: locales.BotsUpkeepDaily(cx)},
							{Value: string(protocol.BotMemoryUpkeepWeekly), Label: locales.BotsUpkeepWeekly(cx)},
							{Value: string(protocol.BotMemoryUpkeepOff), Label: locales.BotsUpkeepOff(cx)},
						}
					},
				},
			},
		},
	}
}
