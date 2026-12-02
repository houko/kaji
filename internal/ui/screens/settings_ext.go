package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

func settingsIntegrations(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return ui.FormSection{
		TitleFunc: func() string { return "Task integrations" },
		Children: []core.Node{
			core.View{Style: core.Style{Padding: core.All(14), Gap: 8}, Children: []core.Node{
				ui.Textf(func() string { return "GitHub Issues" }, 14, ui.Semibold, colors.Text),
				ui.Textf(func() string { return "Loaded from the active repository through gh CLI." }, 12.5, ui.Regular, colors.Muted),
			}},
			core.View{Style: core.Style{Padding: core.All(14), Gap: 8}, Children: []core.Node{
				ui.Textf(func() string { return "Linear" }, 14, ui.Semibold, colors.Text),
				ui.Textf(func() string {
					return "Set LINEAR_API_TOKEN on the Kaji daemon host to show Linear tasks beside GitHub Issues."
				}, 12.5, ui.Regular, colors.Muted),
				ui.Button{TestID: "settings-linear-refresh", Text: "Refresh Linear tasks", Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.RefreshLinearIssues},
			}},
			core.View{Style: core.Style{Padding: core.All(14), Gap: 8}, Children: []core.Node{
				ui.Textf(func() string { return "Jira" }, 14, ui.Semibold, colors.Text),
				ui.Textf(func() string {
					return "Set JIRA_BASE_URL, JIRA_USER, and JIRA_API_TOKEN on the daemon host to show Jira tasks."
				}, 12.5, ui.Regular, colors.Muted),
				ui.Button{TestID: "settings-jira-refresh", Text: "Refresh Jira tasks", Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.RefreshJiraIssues},
			}},
		},
	}
}

// settingsProfilesAndSkills renders Agent Profiles CRUD and discovered SKILL.md browser.
func settingsProfilesAndSkills(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameIn := core.NewSignal(cx, "")
	provIn := core.NewSignal(cx, "demo")
	modeIn := core.NewSignal(cx, "default")
	sysPromptIn := core.NewSignal(cx, "")

	saveProfile := func() {
		cl := app.Client()
		n := strings.TrimSpace(nameIn.GetUntracked())
		if cl == nil || n == "" {
			return
		}
		p := protocol.AgentProfile{
			Name:         n,
			Provider:     provIn.GetUntracked(),
			Mode:         modeIn.GetUntracked(),
			SystemPrompt: strings.TrimSpace(sysPromptIn.GetUntracked()),
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if _, err := cl.SaveProfile(ctx, p); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				nameIn.Set("")
				sysPromptIn.Set("")
				app.NotifyInfo(n)
			})
			app.RefreshTunnelsAndHub()
		}()
	}

	return core.Group{
		ui.FormSection{
			TitleFunc: func() string { return locales.ProfilesTitle(cx) },
			Children: []core.Node{
				core.Each(app.Profiles.Get, func(p protocol.AgentProfile) string { return p.ID },
					func(cx *core.Scope, item func() protocol.AgentProfile, _ func() int) core.Node {
						p := item()
						return ui.FormRow{
							Title:  p.Name,
							Detail: fmt.Sprintf("%s · %s · %s", p.Provider, p.Mode, p.Description),
							Control: core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									ui.Button{
										TextFunc: func() string { return locales.ProfilesApply(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.ApplyProfile(item()) },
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
			TitleFunc: func() string { return locales.ProfilesNewTitle(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc: func() string { return locales.ProjectsName(cx) },
					Control: core.View{
						Style: core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{
							Value:           nameIn.Get,
							OnChange:        nameIn.Set,
							PlaceholderFunc: func() string { return locales.ProfilesNamePlaceholder(cx) },
							LabelFunc:       func() string { return locales.ProjectsName(cx) },
						}},
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.SettingsProviders(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: provIn.Get, OnChange: provIn.Set, Placeholder: "claude / codex / opencode / demo", Label: locales.SettingsProviders(cx)}},
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.SchedulesPrompt(cx) },
					Control: core.View{
						Style: core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{
							Value:           sysPromptIn.Get,
							OnChange:        sysPromptIn.Set,
							PlaceholderFunc: func() string { return locales.ProfilesPromptPlaceholder(cx) },
							LabelFunc:       func() string { return locales.SchedulesPrompt(cx) },
						}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						ui.Button{TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: saveProfile},
					},
				},
			},
		},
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
			if saved, err := cl.SetDaemonConfig(ctx, cfg); err == nil {
				app.Scope.Post(func() {
					app.DaemonConfig.Set(saved)
					app.NotifyInfo(locales.ActionSave(cx))
				})
				app.RefreshTunnelsAndHub()
			}
		}()
	}

	return core.Group{
		ui.FormSection{
			TitleFunc: func() string { return locales.VoiceTitle(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc:  func() string { return locales.VoiceModeToggle(cx) },
					DetailFunc: func() string { return locales.VoiceSubtitle(cx) },
					Control: ui.Switch{
						TestID:   "settings-voice-mode-switch",
						Checked:  app.VoiceModeEnabled.Get,
						OnChange: app.VoiceModeEnabled.Set,
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.VoiceServerSTTToggle(cx) },
					Control: ui.Switch{
						TestID:   "settings-server-stt-switch",
						Checked:  app.UseServerSTT.Get,
						OnChange: app.UseServerSTT.Set,
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantToggle(cx) },
					Control: ui.Switch{
						TestID:   "settings-voice-agent-switch",
						Checked:  app.Speech.UseAgent.Get,
						OnChange: app.Speech.UseAgent.Set,
					},
				},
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
				ui.FormRow{
					Title: "STT Endpoint",
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: sttEndpoint.Get, OnChange: sttEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/transcriptions", Label: "STT Endpoint"}},
					},
				},
				ui.FormRow{
					Title: "TTS Endpoint",
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: ttsEndpoint.Get, OnChange: ttsEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/speech", Label: "TTS Endpoint"}},
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.SettingsVoice(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: voiceName.Get, OnChange: voiceName.Set, Placeholder: "alloy / nova / shimmer", Label: locales.SettingsVoice(cx)}},
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.VoiceLanguage(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{TestID: "settings-voice-language", Value: language.Get, OnChange: language.Set, Placeholder: "en / ja / zh", Label: locales.VoiceLanguage(cx)}},
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantProvider(cx) },
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{TestID: "settings-voice-agent-provider", Value: assistantProvider.Get, OnChange: assistantProvider.Set, Placeholder: app.DaemonConfig.GetUntracked().DefaultProvider, Label: locales.VoiceAssistantProvider(cx)}},
					},
				},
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
						return ui.FormRow{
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
					}),
			},
		},

		// Hub Connected Hosts CRUD + Probe
		ui.FormSection{
			TitleFunc: func() string { return locales.HubTitle(cx) },
			Children: []core.Node{
				ui.FormRow{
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
				},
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
				ui.FormRow{
					Title: "Source",
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: syncSrc.Get, OnChange: syncSrc.Set, Placeholder: "/path/to/source", Label: "Source"}},
					},
				},
				ui.FormRow{
					Title: "Target",
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: syncDst.Get, OnChange: syncDst.Set, Placeholder: "/path/to/target", Label: "Target"}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						ui.Button{
							Text:    "Sync",
							Icon:    lucide.RefreshCw,
							Variant: ui.ButtonSecondary,
							Size:    ui.SizeSmall,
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
				ui.FormRow{
					Title: "Token",
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: pushToken.Get, OnChange: pushToken.Set, Placeholder: "ExponentPushToken[...]", Label: "Token"}},
					},
				},
				ui.FormRow{
					Title: "Webhook URL",
					Control: core.View{
						Style:    core.Style{Width: core.Pt(240)},
						Children: []core.Node{ui.Input{Value: pushEndpoint.Get, OnChange: pushEndpoint.Set, Placeholder: "https://hooks.example.com/notify", Label: "Webhook URL"}},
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
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
									defer cancel()
									if _, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: tok, EndpointURL: ep}); err != nil {
										app.Scope.Post(func() { app.NotifyError(err.Error()) })
										return
									}
									app.Scope.Post(func() {
										pushToken.Set("")
										pushEndpoint.Set("")
										app.NotifyInfo(locales.ActionSave(cx))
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
