package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

func settingsIntegrations(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return ui.FormSection{
		TitleFunc: func() string { return locales.IntegrationsTaskTitle(cx) },
		Children: []core.Node{
			settingItem(cx, app, "integrations.github-issues", core.View{Style: core.Style{Padding: core.All(14), Gap: 8}, Children: []core.Node{
				ui.Textf(func() string { return "GitHub Issues" }, 14, ui.Semibold, colors.Text),
				ui.Textf(func() string { return locales.IntegrationsGithubDetail(cx) }, 12.5, ui.Regular, colors.Muted),
			}}),
			settingItem(cx, app, "integrations.linear", core.View{Style: core.Style{Padding: core.All(14), Gap: 8}, Children: []core.Node{
				ui.Textf(func() string { return "Linear" }, 14, ui.Semibold, colors.Text),
				ui.Textf(func() string { return locales.IntegrationsLinearDetail(cx) }, 12.5, ui.Regular, colors.Muted),
				ui.Button{TestID: "settings-linear-refresh", TextFunc: func() string { return locales.IntegrationsLinearRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.RefreshLinearIssues},
			}}),
			settingItem(cx, app, "integrations.jira", core.View{Style: core.Style{Padding: core.All(14), Gap: 8}, Children: []core.Node{
				ui.Textf(func() string { return "Jira" }, 14, ui.Semibold, colors.Text),
				ui.Textf(func() string { return locales.IntegrationsJiraDetail(cx) }, 12.5, ui.Regular, colors.Muted),
				ui.Button{TestID: "settings-jira-refresh", TextFunc: func() string { return locales.IntegrationsJiraRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.RefreshJiraIssues},
			}}),
		},
	}
}

// settingsProfilesAndSkills renders the Agent Profiles list with a create/edit form over every profile field, and the discovered SKILL.md browser.
func settingsProfilesAndSkills(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	editingID := core.NewSignal(cx, "")
	nameIn := core.NewSignal(cx, "")
	descIn := core.NewSignal(cx, "")
	provIn := core.NewSignal(cx, "demo")
	modelIn := core.NewSignal(cx, "")
	modeIn := core.NewSignal(cx, "default")
	thinkIn := core.NewSignal(cx, "")
	sysPromptIn := core.NewSignal(cx, "")
	skillsIn := core.NewSignalFunc(cx, []string(nil), nil)
	mcpIn := core.NewSignal(cx, "")
	optionsIn := core.NewSignalFunc(cx, map[string]any(nil), nil)
	formErr := core.NewSignal(cx, "")

	resetForm := func() {
		editingID.Set("")
		nameIn.Set("")
		descIn.Set("")
		provIn.Set("demo")
		modelIn.Set("")
		modeIn.Set("default")
		thinkIn.Set("")
		sysPromptIn.Set("")
		skillsIn.Set(nil)
		mcpIn.Set("")
		optionsIn.Set(nil)
		formErr.Set("")
	}
	editProfile := func(p protocol.AgentProfile) {
		editingID.Set(p.ID)
		nameIn.Set(p.Name)
		descIn.Set(p.Description)
		provIn.Set(p.Provider)
		modelIn.Set(p.Model)
		modeIn.Set(p.Mode)
		thinkIn.Set(p.ThinkingOption)
		sysPromptIn.Set(p.SystemPrompt)
		skillsIn.Set(append([]string(nil), p.Skills...))
		mcpIn.Set("")
		if len(p.McpServers) > 0 {
			if b, err := json.MarshalIndent(p.McpServers, "", "  "); err == nil {
				mcpIn.Set(string(b))
			}
		}
		optionsIn.Set(p.ProviderOptions)
		formErr.Set("")
	}
	formProvider := func() *protocol.ProviderSnapshotEntry { return app.ProviderByID(provIn.Get()) }
	formModel := func() *protocol.AgentModelDefinition {
		p := formProvider()
		if p == nil {
			return nil
		}
		for _, m := range p.Models {
			if m.ID == modelIn.Get() {
				m := m
				return &m
			}
		}
		return nil
	}

	saveProfile := func() {
		n := strings.TrimSpace(nameIn.GetUntracked())
		if n == "" {
			formErr.Set(locales.ProfilesNameRequired(cx))
			return
		}
		var mcp map[string]protocol.McpServerConfig
		if raw := strings.TrimSpace(mcpIn.GetUntracked()); raw != "" {
			if err := json.Unmarshal([]byte(raw), &mcp); err != nil {
				formErr.Set(locales.ProfilesMcpInvalid(cx) + ": " + err.Error())
				return
			}
		}
		p := protocol.AgentProfile{
			ID:              editingID.GetUntracked(),
			Name:            n,
			Description:     strings.TrimSpace(descIn.GetUntracked()),
			Provider:        provIn.GetUntracked(),
			Model:           modelIn.GetUntracked(),
			Mode:            modeIn.GetUntracked(),
			ThinkingOption:  thinkIn.GetUntracked(),
			SystemPrompt:    strings.TrimSpace(sysPromptIn.GetUntracked()),
			Skills:          skillsIn.GetUntracked(),
			McpServers:      mcp,
			ProviderOptions: optionsIn.GetUntracked(),
		}
		app.SaveAgentProfile(p, func(err error) {
			if err != nil {
				formErr.Set(err.Error())
				return
			}
			resetForm()
			app.NotifyInfo(n)
		})
	}

	field := func(title func() string, control core.Node) core.Node {
		return ui.FormRow{
			TitleFunc: title,
			Control: core.View{
				Style:    core.Style{Width: core.Pt(260)},
				Children: []core.Node{control},
			},
		}
	}

	return core.Group{
		ui.FormSection{
			TitleFunc: func() string { return locales.ProfilesTitle(cx) },
			Children: []core.Node{
				core.Each(func() []protocol.AgentProfile { return app.Profiles.Get() }, func(p protocol.AgentProfile) string { return p.ID },
					func(cx *core.Scope, item func() protocol.AgentProfile, _ func() int) core.Node {
						return ui.FormRow{
							TitleFunc: func() string { return item().Name },
							DetailFunc: func() string {
								p := item()
								parts := []string{p.Provider}
								for _, v := range []string{p.Model, p.Mode, p.ThinkingOption, p.Description} {
									if v != "" {
										parts = append(parts, v)
									}
								}
								return strings.Join(parts, " · ")
							},
							Control: core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									ui.Button{
										TextFunc: func() string { return locales.ProfilesApply(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.ApplyProfile(item()) },
									},
									ui.IconButton{
										TestID:    "profile-edit-" + item().ID,
										Icon:      lucide.Pencil,
										Size:      26,
										LabelFunc: func() string { return locales.ProfilesEdit(cx) },
										OnPress:   func() { editProfile(item()) },
									},
									core.Show{
										When: func() bool { return !item().Builtin },
										Then: func(cx *core.Scope) core.Node {
											return ui.IconButton{
												Icon:      lucide.Trash,
												Size:      26,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													id := item().ID
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
														defer cancel()
														_ = cl.DeleteProfile(ctx, id)
														app.RefreshTunnelsAndHub()
													}()
												},
											}
										},
									},
								},
							},
						}
					}),
			},
		},
		ui.FormSection{
			TestID: "profile-editor",
			TitleFunc: func() string {
				if editingID.Get() != "" {
					return locales.ProfilesEditTitle(cx)
				}
				return locales.ProfilesNewTitle(cx)
			},
			Children: []core.Node{
				field(func() string { return locales.ProjectsName(cx) }, ui.Input{
					TestID: "profile-name-input",
					Value:  nameIn.Get,
					OnChange: func(v string) {
						nameIn.Set(v)
						formErr.Set("")
					},
					PlaceholderFunc: func() string { return locales.ProfilesNamePlaceholder(cx) },
					LabelFunc:       func() string { return locales.ProjectsName(cx) },
				}),
				field(func() string { return locales.ProfilesDescription(cx) }, ui.Input{
					TestID:    "profile-description-input",
					Value:     descIn.Get,
					OnChange:  descIn.Set,
					LabelFunc: func() string { return locales.ProfilesDescription(cx) },
				}),
				field(func() string { return locales.SettingsProviders(cx) }, ui.Select[string]{
					TestID: "profile-provider-select",
					Style:  core.Style{Width: core.Pt(260)},
					Value:  provIn.Get,
					OnChange: func(id string) {
						provIn.Set(id)
						modelIn.Set("")
						thinkIn.Set("")
						optionsIn.Set(nil)
						if p := app.ProviderByID(id); p != nil && p.DefaultModeID != "" {
							modeIn.Set(p.DefaultModeID)
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						var out []ui.Option[string]
						for _, p := range app.Providers.Get() {
							if !p.Enabled {
								continue
							}
							label := p.Label
							if label == "" {
								label = p.Provider
							}
							out = append(out, ui.Option[string]{Value: p.Provider, Label: label, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
						}
						return out
					},
					LabelFunc: func() string { return locales.SettingsProviders(cx) },
				}),
				field(func() string { return locales.ProfilesModel(cx) }, ui.Select[string]{
					TestID:      "profile-model-select",
					Style:       core.Style{Width: core.Pt(260)},
					Value:       modelIn.Get,
					Placeholder: locales.ComposerModelDefault(cx),
					OnClear:     func() { modelIn.Set(""); thinkIn.Set("") },
					OnChange: func(id string) {
						modelIn.Set(id)
						thinkIn.Set("")
					},
					Searchable: true,
					OptionsFunc: func() []ui.Option[string] {
						p := formProvider()
						if p == nil {
							return nil
						}
						out := make([]ui.Option[string], 0, len(p.Models))
						for _, m := range p.Models {
							out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
						}
						return out
					},
					LabelFunc: func() string { return locales.ProfilesModel(cx) },
				}),
				core.Show{
					When: func() bool { p := formProvider(); return p != nil && len(p.Modes) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return field(func() string { return locales.ProfilesMode(cx) }, ui.Select[string]{
							TestID:   "profile-mode-select",
							Style:    core.Style{Width: core.Pt(260)},
							Value:    modeIn.Get,
							OnChange: modeIn.Set,
							OptionsFunc: func() []ui.Option[string] {
								p := formProvider()
								if p == nil {
									return nil
								}
								out := make([]ui.Option[string], 0, len(p.Modes))
								for _, m := range p.Modes {
									out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
								}
								return out
							},
							LabelFunc: func() string { return locales.ProfilesMode(cx) },
						})
					},
				},
				core.Show{
					When: func() bool { m := formModel(); return m != nil && len(m.ThinkingOptions) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return field(func() string { return locales.ProfilesThinking(cx) }, ui.Select[string]{
							TestID:      "profile-thinking-select",
							Style:       core.Style{Width: core.Pt(260)},
							Value:       thinkIn.Get,
							Placeholder: locales.ComposerModelDefault(cx),
							OnClear:     func() { thinkIn.Set("") },
							OnChange:    thinkIn.Set,
							OptionsFunc: func() []ui.Option[string] {
								m := formModel()
								if m == nil {
									return nil
								}
								out := make([]ui.Option[string], 0, len(m.ThinkingOptions))
								for _, o := range m.ThinkingOptions {
									out = append(out, ui.Option[string]{Value: o.ID, Label: o.Label})
								}
								return out
							},
							LabelFunc: func() string { return locales.ProfilesThinking(cx) },
						})
					},
				},
				core.Each(func() []protocol.AgentOptionControl {
					p := formProvider()
					if p == nil {
						return nil
					}
					return state.ControlsForModel(*p, modelIn.Get())
				}, func(c protocol.AgentOptionControl) string { return c.Type + ":" + c.Key },
					func(cx *core.Scope, item func() protocol.AgentOptionControl, _ func() int) core.Node {
						c := item()
						setOption := func(v any) {
							next := make(map[string]any)
							for k, val := range optionsIn.GetUntracked() {
								next[k] = val
							}
							if v == nil {
								delete(next, c.Key)
							} else {
								next[c.Key] = v
							}
							if len(next) == 0 {
								next = nil
							}
							optionsIn.Set(next)
						}
						if c.Type == "select" {
							choices := make([]ui.Option[string], 0, len(c.Choices))
							for _, ch := range c.Choices {
								choices = append(choices, ui.Option[string]{Value: ch.Value, Label: ch.Label})
							}
							return field(func() string { return item().Label }, ui.Select[string]{
								TestID:  "profile-option-" + c.Key,
								Style:   core.Style{Width: core.Pt(260)},
								Options: choices,
								Value: func() string {
									if v, ok := optionsIn.Get()[c.Key].(string); ok {
										return v
									}
									d, _ := c.DefaultValue.(string)
									return d
								},
								OnChange: func(v string) { setOption(v) },
								Label:    c.Label,
							})
						}
						return ui.FormRow{
							TitleFunc:  func() string { return item().Label },
							DetailFunc: func() string { return item().Description },
							Control: ui.Switch{
								TestID:   "profile-option-" + c.Key,
								Label:    c.Label,
								Checked:  func() bool { v, _ := optionsIn.Get()[c.Key].(bool); return v },
								OnChange: func(on bool) { setOption(on) },
							},
						}
					}),
				field(func() string { return locales.SchedulesPrompt(cx) }, ui.Input{
					TestID:          "profile-prompt-input",
					Multiline:       true,
					Value:           sysPromptIn.Get,
					OnChange:        sysPromptIn.Set,
					PlaceholderFunc: func() string { return locales.ProfilesPromptPlaceholder(cx) },
					LabelFunc:       func() string { return locales.SchedulesPrompt(cx) },
				}),
				core.Show{
					When: func() bool { return len(app.Skills.Get()) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return ui.FormRow{
							TitleFunc: func() string { return locales.SkillsTitle(cx) },
							Below: core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10, Padding: core.Edges{Top: 6}},
								Children: []core.Node{
									core.Each(app.Skills.Get, func(sk protocol.AgentSkill) string { return sk.ID },
										func(cx *core.Scope, sk func() protocol.AgentSkill, _ func() int) core.Node {
											has := func() bool {
												for _, n := range skillsIn.Get() {
													if n == sk().Name {
														return true
													}
												}
												return false
											}
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
												Children: []core.Node{
													ui.Checkbox{
														TestID:    "profile-skill-" + sk().Name,
														LabelFunc: func() string { return sk().Name },
														Checked:   has,
														OnChange: func(on bool) {
															var next []string
															for _, n := range skillsIn.GetUntracked() {
																if n != sk().Name {
																	next = append(next, n)
																}
															}
															if on {
																next = append(next, sk().Name)
															}
															skillsIn.Set(next)
														},
													},
													ui.Textf(func() string { return sk().Name }, 12, ui.Regular, colors.Text),
												},
											}
										}),
								},
							},
						}
					},
				},
				field(func() string { return locales.ProfilesMcpServers(cx) }, ui.Input{
					TestID:      "profile-mcp-input",
					Multiline:   true,
					Value:       mcpIn.Get,
					OnChange:    mcpIn.Set,
					Placeholder: `{"docs": {"type": "http", "url": "https://example.com/mcp"}}`,
					LabelFunc:   func() string { return locales.ProfilesMcpServers(cx) },
				}),
				core.Show{
					When: func() bool { return formErr.Get() != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID:   "profile-form-error",
							Style:    core.Style{Padding: core.Symmetric(0, 14)},
							Children: []core.Node{ui.Textf(formErr.Get, 12, ui.Regular, colors.Danger)},
						}
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6, Padding: core.All(12)},
					Children: []core.Node{
						core.Show{
							When: func() bool { return editingID.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return ui.Button{TestID: "profile-cancel-edit", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: resetForm}
							},
						},
						ui.Button{TestID: "profile-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: saveProfile},
					},
				},
			},
		},
		settingsBundledSkills(cx, app),
		ui.FormSection{
			TitleFunc: func() string { return locales.SkillsTitle(cx) },
			Children: []core.Node{
				core.Show{
					When: func() bool { return len(app.Skills.Get()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Padding: core.All(14)},
							Children: []core.Node{ui.Textf(func() string { return locales.SkillsEmpty(cx) }, 12.5, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(app.Skills.Get, func(sk protocol.AgentSkill) string { return sk.ID },
							func(cx *core.Scope, item func() protocol.AgentSkill, _ func() int) core.Node {
								sk := item()
								return ui.FormRow{
									Title:   sk.Name,
									Detail:  sk.Description,
									Control: ui.Badge{Text: sk.Source},
								}
							})
					},
				},
			},
		},
	}
}

// settingsVoiceAndSpeech configures STT/TTS endpoints, Voice Mode, Server Whisper STT, and tests TTS playback.
func settingsVoiceAndSpeech(cx *core.Scope, app *state.AppState) core.Node {
	sttEndpoint := core.NewSignal(cx, app.DaemonConfig.GetUntracked().Speech.STTEndpoint)
	ttsEndpoint := core.NewSignal(cx, app.DaemonConfig.GetUntracked().Speech.TTSEndpoint)
	voiceName := core.NewSignal(cx, app.DaemonConfig.GetUntracked().Speech.Voice)
	language := core.NewSignal(cx, app.DaemonConfig.GetUntracked().Speech.Language)
	assistantProvider := core.NewSignal(cx, "")
	if vm := app.DaemonConfig.GetUntracked().Speech.VoiceMode; vm != nil && vm.LLM != nil {
		assistantProvider.Set(vm.LLM.Provider)
	}
	app.RefreshLocalSpeechModels()

	saveSpeechCfg := func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		cfg := app.DaemonConfig.GetUntracked()
		cfg.Speech.Enabled = true
		cfg.Speech.STTEndpoint = strings.TrimSpace(sttEndpoint.GetUntracked())
		cfg.Speech.TTSEndpoint = strings.TrimSpace(ttsEndpoint.GetUntracked())
		cfg.Speech.Voice = strings.TrimSpace(voiceName.GetUntracked())
		cfg.Speech.Language = strings.TrimSpace(language.GetUntracked())
		if p := strings.TrimSpace(assistantProvider.GetUntracked()); p != "" || cfg.Speech.VoiceMode != nil {
			vm := protocol.SpeechFeatureConfig{}
			if cfg.Speech.VoiceMode != nil {
				vm = *cfg.Speech.VoiceMode
			}
			llm := protocol.VoiceLLMConfig{}
			if vm.LLM != nil {
				llm = *vm.LLM
			}
			llm.Provider = p
			vm.LLM = &llm
			cfg.Speech.VoiceMode = &vm
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			saved, err := cl.SetDaemonConfig(ctx, cfg)
			if err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				app.DaemonConfig.Set(saved)
				app.NotifyInfo(locales.VoiceSettingsSaved(cx))
			})
			app.RefreshTunnelsAndHub()
		}()
	}

	return core.Group{
		ui.FormSection{
			TitleFunc: func() string { return locales.VoiceTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "voice.mode", ui.FormRow{
					TitleFunc:  func() string { return locales.VoiceModeToggle(cx) },
					DetailFunc: func() string { return locales.VoiceSubtitle(cx) },
					Control: ui.Switch{
						TestID:   "settings-voice-mode-switch",
						Checked:  app.VoiceModeEnabled.Get,
						OnChange: app.VoiceModeEnabled.Set,
					},
				}),
				settingItem(cx, app, "voice.server-stt", ui.FormRow{
					TitleFunc: func() string { return locales.VoiceServerSTTToggle(cx) },
					Control: ui.Switch{
						TestID:   "settings-server-stt-switch",
						Checked:  app.UseServerSTT.Get,
						OnChange: app.UseServerSTT.Set,
					},
				}),
				settingItem(cx, app, "voice.assistant", ui.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantToggle(cx) },
					Control: ui.Switch{
						TestID:   "settings-voice-agent-switch",
						Checked:  app.Speech.UseAgent.Get,
						OnChange: app.Speech.UseAgent.Set,
					},
				}),
				ui.FormRow{
					Title: "STT",
					Value: func() string { return speechSiteSummary(app.SpeechStatus.Get()) },
				},
				ui.FormRow{
					Title: "TTS",
					Value: func() string { return app.SpeechStatus.Get().TTSProvider },
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.VoiceTestTTS(cx) },
					Control: core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							ui.Button{
								TextFunc: func() string { return locales.VoiceTestTTS(cx) },
								Icon:     lucide.Volume2,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.SpeakText("Kaji voice engine is ready.") },
							},
							ui.Button{
								TextFunc: func() string { return locales.VoiceStopAudio(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  app.StopAudioPlayback,
							},
						},
					},
				},
			},
		},
		ui.FormSection{
			Title: "OpenAI / Whisper",
			Children: []core.Node{
				settingItem(cx, app, "voice.stt-endpoint", ui.FormRow{
					TitleFunc: func() string { return locales.VoiceSTTEndpoint(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: sttEndpoint.Get, OnChange: sttEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/transcriptions", LabelFunc: func() string { return locales.VoiceSTTEndpoint(cx) }}},
					},
				}),
				settingItem(cx, app, "voice.tts-endpoint", ui.FormRow{
					TitleFunc: func() string { return locales.VoiceTTSEndpoint(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: ttsEndpoint.Get, OnChange: ttsEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/speech", LabelFunc: func() string { return locales.VoiceTTSEndpoint(cx) }}},
					},
				}),
				settingItem(cx, app, "voice.name", ui.FormRow{
					TitleFunc: func() string { return locales.SettingsVoice(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: voiceName.Get, OnChange: voiceName.Set, Placeholder: "alloy / nova / shimmer", Label: locales.SettingsVoice(cx)}},
					},
				}),
				settingItem(cx, app, "voice.language", ui.FormRow{
					TitleFunc: func() string { return locales.VoiceLanguage(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{TestID: "settings-voice-language", Value: language.Get, OnChange: language.Set, Placeholder: "en / ja / zh", Label: locales.VoiceLanguage(cx)}},
					},
				}),
				settingItem(cx, app, "voice.assistant-provider", ui.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantProvider(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{TestID: "settings-voice-agent-provider", Value: assistantProvider.Get, OnChange: assistantProvider.Set, Placeholder: app.DaemonConfig.GetUntracked().DefaultProvider, Label: locales.VoiceAssistantProvider(cx)}},
					},
				}),
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						ui.Button{TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: saveSpeechCfg},
					},
				},
			},
		},
		localSpeechModelsSection(cx, app),
	}
}

// speechSiteSummary describes the dictation STT engine: provider, model, and language.
func speechSiteSummary(st protocol.SpeechStatus) string {
	if st.Dictation == nil {
		return st.STTProvider
	}
	parts := []string{st.Dictation.STTProvider}
	if st.Dictation.STTModel != "" && st.Dictation.STTModel != st.Dictation.STTProvider {
		parts = append(parts, st.Dictation.STTModel)
	}
	if st.Dictation.Language != "" {
		parts = append(parts, st.Dictation.Language)
	}
	return strings.Join(parts, " · ")
}

// localSpeechModelsSection lists downloadable whisper.cpp models for the whisper-cli provider with download progress and delete.
func localSpeechModelsSection(cx *core.Scope, app *state.AppState) core.Node {
	return ui.FormSection{
		TitleFunc: func() string { return locales.VoiceLocalModels(cx) },
		Children: []core.Node{
			core.Each(app.Speech.LocalModels.Get, func(m protocol.LocalSpeechModel) string { return m.ID },
				func(cx *core.Scope, item func() protocol.LocalSpeechModel, _ func() int) core.Node {
					return ui.FormRow{
						TestID:    "local-model-row-" + item().ID,
						TitleFunc: func() string { return item().Label },
						DetailFunc: func() string {
							m := item()
							size := locales.VoiceModelSize(cx, strconv.FormatInt(m.DownloadSizeBytes/1_000_000, 10))
							if m.Status == "failed" && m.Error != "" {
								return size + " · " + m.Error
							}
							return size
						},
						Control: core.View{
							Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
							Children: []core.Node{
								core.Show{
									When: func() bool { return item().Status == "installed" },
									Then: func(cx *core.Scope) core.Node {
										return core.Group{
											ui.Badge{TextFunc: func() string {
												if item().InUse {
													return locales.VoiceModelInUse(cx)
												}
												return locales.VoiceModelInstalled(cx)
											}},
											ui.Button{
												TestID:   "local-model-delete-" + item().ID,
												TextFunc: func() string { return locales.VoiceModelDelete(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.DeleteLocalSpeechModel(item().ID) },
											},
										}
									},
									Else: func(cx *core.Scope) core.Node {
										return core.Show{
											When: func() bool { return item().Status == "downloading" },
											Then: func(cx *core.Scope) core.Node {
												return ui.Badge{TextFunc: func() string {
													m := item()
													pct := 0
													if m.TotalBytes > 0 {
														pct = int(m.ReceivedBytes * 100 / m.TotalBytes)
													}
													return locales.VoiceModelDownloading(cx, strconv.Itoa(pct))
												}}
											},
											Else: func(cx *core.Scope) core.Node {
												return ui.Button{
													TestID: "local-model-download-" + item().ID,
													TextFunc: func() string {
														if item().Status == "failed" {
															return locales.VoiceModelRetry(cx)
														}
														return locales.VoiceModelDownload(cx)
													},
													Icon:    lucide.Download,
													Variant: ui.ButtonOutline,
													Size:    ui.SizeSmall,
													OnPress: func() { app.DownloadLocalSpeechModel(item().ID) },
												}
											},
										}
									},
								},
							},
						},
					}
				}),
		},
	}
}

// settingsTunnelsAndHub manages Cloudflare Tunnel, Tailscale Funnel, Hub Connected Hosts, Directory Sync, and Push Devices.
func settingsTunnelsAndHub(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	hostName := core.NewSignal(cx, "")
	hostURL := core.NewSignal(cx, "")
	syncSrc := core.NewSignal(cx, "")
	syncDst := core.NewSignal(cx, "")
	pushToken := core.NewSignal(cx, "")
	pushEndpoint := core.NewSignal(cx, "")

	addHubHost := func() {
		cl := app.Client()
		u := strings.TrimSpace(hostURL.GetUntracked())
		n := strings.TrimSpace(hostName.GetUntracked())
		if cl == nil || u == "" {
			return
		}
		if n == "" {
			n = u
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if _, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: n, URL: u}); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				hostName.Set("")
				hostURL.Set("")
				app.NotifyInfo(n)
			})
			app.RefreshTunnelsAndHub()
		}()
	}

	probeHubHosts := func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hosts, err := cl.ProbeHubHosts(ctx)
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				app.HubHosts.Set(hosts)
			})
		}()
	}

	return core.Group{
		ui.FormSection{
			TitleFunc: func() string { return locales.TunnelsTitle(cx) },
			Children: []core.Node{
				core.Each(app.Tunnels.Get, func(t protocol.TunnelStatus) string { return t.Provider },
					func(cx *core.Scope, item func() protocol.TunnelStatus, _ func() int) core.Node {
						row := ui.FormRow{
							TitleFunc: func() string { return item().Provider },
							DetailFunc: func() string {
								t := item()
								if t.Running && t.PublicURL != "" {
									return t.PublicURL
								}
								if t.Running {
									return t.LocalAddr
								}
								if !t.Installed {
									return locales.SettingsProviderUnavailable(cx)
								}
								return locales.TunnelsSubtitle(cx)
							},
							Control: core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									core.Show{
										When: func() bool { return item().Running },
										Then: func(cx *core.Scope) core.Node {
											return ui.Button{
												TextFunc: func() string { return locales.TunnelsStop(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													prov := item().Provider
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
														defer cancel()
														_ = cl.StopTunnel(ctx, prov)
														app.RefreshTunnelsAndHub()
													}()
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return ui.Button{
												TextFunc: func() string { return locales.TunnelsStart(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												Disabled: func() bool { return !item().Installed },
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													prov := item().Provider
													go func() {
														ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
														defer cancel()
														st, err := cl.StartTunnel(ctx, prov, "")
														app.Scope.Post(func() {
															if err != nil {
																app.NotifyError(err.Error())
																return
															}
															app.NotifyInfo(st.PublicURL)
														})
														app.RefreshTunnelsAndHub()
													}()
												},
											}
										},
									},
								},
							},
						}
						// The built-in providers are settings of SettingsIndex; a plugin's provider has no row there.
						if e, ok := state.SettingByID("tunnels." + item().Provider); ok {
							return settingItem(cx, app, e.ID, row)
						}
						return row
					}),
			},
		},

		// Hub Connected Hosts CRUD + Probe
		ui.FormSection{
			TitleFunc: func() string { return locales.HubTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hub.add-host", ui.FormRow{
					TitleFunc: func() string { return locales.HubHostName(cx) },
					Control: core.View{
						Style: core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{
							TestID:          "hub-host-name-input",
							Value:           hostName.Get,
							OnChange:        hostName.Set,
							PlaceholderFunc: func() string { return locales.HubHostName(cx) },
							LabelFunc:       func() string { return locales.HubHostName(cx) },
						}},
					},
				}),
				ui.FormRow{
					TitleFunc: func() string { return locales.HubHostURL(cx) },
					Control: core.View{
						Style: core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{
							TestID:          "hub-host-url-input",
							Value:           hostURL.Get,
							OnChange:        hostURL.Set,
							PlaceholderFunc: func() string { return locales.HubHostURL(cx) },
							LabelFunc:       func() string { return locales.HubHostURL(cx) },
						}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						ui.Button{
							TestID:   "hub-probe-btn",
							TextFunc: func() string { return locales.HubProbeAll(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress:  probeHubHosts,
						},
						ui.Button{
							TestID:   "hub-add-host-btn",
							TextFunc: func() string { return locales.HubAddHost(cx) },
							Icon:     lucide.Plus,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  addHubHost,
						},
					},
				},
				core.Show{
					When: func() bool { return len(app.HubHosts.Get()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Padding: core.All(12)},
							Children: []core.Node{ui.Textf(func() string { return locales.HubHostsEmpty(cx) }, 12, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(app.HubHosts.Get, func(h protocol.ConnectedHost) string { return h.ID },
							func(cx *core.Scope, item func() protocol.ConnectedHost, _ func() int) core.Node {
								return core.View{
									TestID: "hub-host-row-" + item().Name,
									Children: []core.Node{
										ui.FormRow{
											TitleFunc: func() string { return item().Name },
											DetailFunc: func() string {
												h := item()
												if h.LatencyMs > 0 {
													return fmt.Sprintf("%s · %dms", h.URL, h.LatencyMs)
												}
												return h.URL
											},
											Control: core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													ui.Badge{TextFunc: func() string { return item().Status }},
													ui.IconButton{
														Icon:      lucide.Trash,
														Size:      24,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															cl := app.Client()
															if cl == nil {
																return
															}
															id := item().ID
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
																defer cancel()
																_ = cl.RemoveHubHost(ctx, id)
																app.RefreshTunnelsAndHub()
															}()
														},
													},
												},
											},
										},
									},
								}
							})
					},
				},
				// Directory Sync controls
				settingItem(cx, app, "hub.directory-sync", ui.FormRow{
					TitleFunc: func() string { return locales.DirSyncSource(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: syncSrc.Get, OnChange: syncSrc.Set, Placeholder: "/path/to/source", LabelFunc: func() string { return locales.DirSyncSource(cx) }}},
					},
				}),
				ui.FormRow{
					TitleFunc: func() string { return locales.DirSyncTarget(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: syncDst.Get, OnChange: syncDst.Set, Placeholder: "/path/to/target", LabelFunc: func() string { return locales.DirSyncTarget(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						ui.Button{
							TextFunc: func() string { return locales.DirSyncRun(cx) },
							Icon:     lucide.RefreshCw,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress: func() {
								cl := app.Client()
								src := strings.TrimSpace(syncSrc.GetUntracked())
								dst := strings.TrimSpace(syncDst.GetUntracked())
								if cl == nil || src == "" || dst == "" {
									return
								}
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
									defer cancel()
									res, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: src, TargetDir: dst})
									app.Scope.Post(func() {
										if err != nil {
											app.NotifyError(err.Error())
											return
										}
										app.NotifyInfo(fmt.Sprintf("%d copied, %d updated", len(res.Copied), len(res.Updated)))
									})
								}()
							},
						},
					},
				},
			},
		},

		// Push Notifications & Registered Devices list
		ui.FormSection{
			TitleFunc: func() string { return locales.PushTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "push.register-device", ui.FormRow{
					TitleFunc: func() string { return locales.PushTokenLabel(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: pushToken.Get, OnChange: pushToken.Set, Placeholder: "ExponentPushToken[...]", LabelFunc: func() string { return locales.PushTokenLabel(cx) }}},
					},
				}),
				ui.FormRow{
					TitleFunc: func() string { return locales.PushWebhookURLLabel(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: pushEndpoint.Get, OnChange: pushEndpoint.Set, Placeholder: "https://hooks.example.com/notify", LabelFunc: func() string { return locales.PushWebhookURLLabel(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
					Children: []core.Node{
						ui.Button{
							TextFunc: func() string { return locales.ActionSave(cx) },
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress: func() {
								cl := app.Client()
								tok := strings.TrimSpace(pushToken.GetUntracked())
								if cl == nil || tok == "" {
									return
								}
								ep := strings.TrimSpace(pushEndpoint.GetUntracked())
								prefs := app.NotificationPreferences()
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
									defer cancel()
									if _, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: tok, EndpointURL: ep, Preferences: &prefs}); err != nil {
										app.Scope.Post(func() { app.NotifyError(err.Error()) })
										return
									}
									app.Scope.Post(func() {
										pushToken.Set("")
										pushEndpoint.Set("")
										app.NotifyInfo(locales.PushDeviceRegistered(cx))
									})
									app.RefreshTunnelsAndHub()
								}()
							},
						},
						ui.Button{
							TextFunc: func() string { return locales.PushSendTest(cx) },
							Icon:     lucide.Bell,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress: func() {
								cl := app.Client()
								if cl == nil {
									return
								}
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									sent, err := cl.TestPushNotification(ctx, "Kaji Test", "Push notifications are active.")
									app.Scope.Post(func() {
										if err != nil {
											app.NotifyError(err.Error())
											return
										}
										app.NotifyInfo(fmt.Sprintf("%d", sent))
									})
								}()
							},
						},
					},
				},
				core.Show{
					When: func() bool { return len(app.PushDevices.Get()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:    core.Style{Padding: core.All(12)},
							Children: []core.Node{ui.Textf(func() string { return locales.PushDevicesEmpty(cx) }, 12, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(app.PushDevices.Get, func(d protocol.PushDevice) string { return d.Token },
							func(cx *core.Scope, item func() protocol.PushDevice, _ func() int) core.Node {
								return ui.FormRow{
									TitleFunc:  func() string { return item().Token },
									DetailFunc: func() string { return item().EndpointURL },
									Control: ui.IconButton{
										Icon:      lucide.Trash,
										Size:      24,
										LabelFunc: func() string { return locales.ActionDelete(cx) },
										OnPress: func() {
											cl := app.Client()
											if cl == nil {
												return
											}
											tok := item().Token
											go func() {
												ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
												defer cancel()
												_ = cl.UnregisterPushDevice(ctx, tok)
												app.RefreshTunnelsAndHub()
											}()
										},
									},
								}
							})
					},
				},
			},
		},
	}
}
