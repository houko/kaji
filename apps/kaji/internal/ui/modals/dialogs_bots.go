package modals

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type botTemplateText struct {
	name   string
	line   string
	detail string
}

var botTemplateZH = map[string]botTemplateText{
	"pr-review":               {"PR 代码审查", "自动审查待你审阅的 Pull Request，列出高风险改动与缺失测试。", "监控：待你审阅的 PR · 汇报：请求审查时发到机器人对话"},
	"bug-investigation":       {"Bug 复现排查", "在独立 worktree 中复现报告的问题并定位根因，先汇报再改代码。", "监控：你交办的 Bug 或指派的 Issue · 汇报：复现与根因就绪后"},
	"dependency-updates":      {"依赖安全升级", "检查过时和存在漏洞的依赖包，按紧急程度排序并提议升级。", "监控：选定仓库的依赖清单 · 汇报：每周一 9:00"},
	"security-check":          {"安全审计", "扫描已合并改动中的密钥泄漏、注入风险、权限缺失与不安全默认值。", "监控：已合并的 PR · 汇报：每周一 9:00 及 PR 合并时"},
	"docs-upkeep":             {"文档同步巡检", "对照近期已合并的 PR 检查文档漂移，标出过时段落。", "监控：已合并 PR 与文档目录 · 汇报：每周三 10:00"},
	"unreviewed-session-work": {"待审智能体成果", "汇总已完成但尚未审查或提交 PR 的智能体工作区。", "监控：所有已完成的智能体工作区 · 汇报：每天 17:00"},
	"workspace-cleanup":       {"工作区清理", "盘点已完成或闲置的 Git worktree，仅删除你确认勾选的项目。", "监控：已有工作区与 worktree · 汇报：每周五 16:00"},
	"ci-failures":             {"CI 失败归因", "区分偶发抖动与真实回归，持续追踪最不稳定的测试项。", "监控：失败的 CI 检查 · 汇报：检查失败时及每周五汇总"},
	"release-notes":           {"发布说明起草", "根据上个标签以来合并的 PR 自动归类起草面向用户的更新日志。", "监控：自上次发布标签以来合并的 PR · 汇报：请求起草发布说明时"},
	"release-readiness":       {"发布就绪检查", "追踪失败的 CI、待审阻断 PR 与未解决的高优缺陷。", "监控：发布分支 CI、阻断 PR 与里程碑 Issue · 汇报：发版前每日 9:00"},
	"deploy-watch":            {"部署变更监控", "在每次部署 Webhook 触发时汇总随本次发布的 PR 并标注异常。", "监控：部署 Webhook 事件 · 汇报：每次部署触发时"},
	"support":                 {"支持问答分诊", "跟踪 Slack 中尚未回复的用户问题并关联已有 Issue。", "监控：选定支持频道的提问 · 汇报：每日汇总及高优问题即时提醒"},
	"feedback":                {"用户反馈聚类", "将 Slack 中的用户反馈按主题聚类，附上人数统计与原话引用。", "监控：产品反馈频道 · 汇报：每周五汇总"},
	"bug-intake":              {"Bug 报告建单", "把 Slack 中的缺陷反馈整理成包含复现步骤的规范 Issue 草稿。", "监控：Slack 报障消息 · 汇报：收到新 Bug 报告时"},
	"github-issue-triage":     {"GitHub Issue 分诊", "为每个新开 Issue 提议标签、查重并列出缺失的复现信息。", "监控：新开启的 GitHub Issue · 汇报：Issue 创建时"},
	"daily-standup":           {"每日站会纪要", "汇总你和智能体昨天交付的工作、进行中任务与下一步计划。", "监控：近期合并记录与活跃工作区 · 汇报：每个工作日 9:00"},
	"backlog-cleanup":         {"待办积压清理", "每月梳理长期停滞、疑似重复或无人认领的工单。", "监控：开放中的 Issue 与积压列表 · 汇报：每月第一个周一"},
	"project-briefing":        {"项目周报简报", "每周五撰写项目进展、阻塞项与待决策清单。", "监控：项目内所有 PR、工作区与事项 · 汇报：每周五 15:00"},
	"spec-drafting":           {"一页技术方案起草", "把讨论串、Issue 或零散笔记整理成清晰的一页式设计规格。", "监控：你转发的讨论与笔记 · 汇报：草稿完成时"},
	"meeting-prep":            {"会前资料汇总", "在会议开始前提前整理相关 Issue、PR 与参考文档。", "监控：即将开始的日程事件 · 汇报：会前 15 分钟"},
	"replies-you-owe":         {"待回消息提醒", "找出 Slack 或 Linear 中 @ 你但尚未回复的提问。", "监控：Slack 与 Linear 中对你的提问 · 汇报：每日定时汇总"},
	"incident-notes":          {"故障时间线与复盘", "在故障频道持续维护 UTC 时间线，并在恢复后起草复盘报告。", "监控：故障应急频道更新 · 汇报：故障期间实时同步及恢复后汇总"},
	"on-call-handoff":         {"值班交接汇总", "每周五总结本周告警、故障处理与待跟进事项，便于交接。", "监控：本周告警与故障记录 · 汇报：每周五 16:00"},
	"email-digest":            {"重要邮件摘要", "筛选需要你回复的邮件并列出要点，绝不擅自代发邮件。", "监控：收件箱未回复邮件 · 汇报：每天两次定时摘要"},
}

var botTemplateJA = map[string]botTemplateText{
	"pr-review":               {"PR コードレビュー", "レビュー依頼された PR を確認し、リスクの高い変更と不足テストを一覧化します。", "監視：レビュー待ちの PR · 報告：レビュー依頼時にチャットへ通知"},
	"bug-investigation":       {"バグ再現・原因調査", "独立したワークツリーでバグを再現して原因を特定し、修正前に確認を求めます。", "監視：依頼されたバグ報告や担当 Issue · 報告：再現と原因特定後"},
	"dependency-updates":      {"依存パッケージ更新", "古いパッケージや脆弱性を検査し、優先度順にアップグレード案を提示します。", "監視：指定リポジトリの依存マニフェスト · 報告：毎週月曜 9:00"},
	"security-check":          {"セキュリティ監査", "マージ済み変更からシークレット漏洩・インジェクション・認証漏れを検査します。", "監視：マージ済み PR · 報告：毎週月曜 9:00 およびマージ時"},
	"docs-upkeep":             {"ドキュメント同期確認", "最近マージされた PR とドキュメントを比較し、古い記述を検出します。", "監視：マージ済み PR とドキュメント · 報告：毎週水曜 10:00"},
	"unreviewed-session-work": {"未レビュー成果チェック", "完了済みでレビューや PR がまだないエージェント作業を一覧化します。", "監視：完了したエージェントワークスペース · 報告：毎日 17:00"},
	"workspace-cleanup":       {"ワークスペース整理", "完了・放置されたワークツリーを一覧化し、選択したものだけ整理します。", "監視：既存ワークスペースとワークツリー · 報告：毎週金曜 16:00"},
	"ci-failures":             {"CI 失敗トリアージ", "不安定なテストと実際の回帰を切り分け、不安定テストを記録します。", "監視：失敗した CI チェック · 報告：失敗時および週次サマリー"},
	"release-notes":           {"リリースノート作成", "前回タグ以降にマージされた PR からユーザー向けリリースノートを下書きします。", "監視：前回タグ以降のマージ済み PR · 報告：依頼時"},
	"release-readiness":       {"リリース準備チェック", "失敗中の CI、レビュー待ち PR、ブロッカー Issue を追跡します。", "監視：リリースブランチの CI とブロッカー · 報告：毎日 9:00"},
	"deploy-watch":            {"デプロイ監視", "デプロイ Webhook ごとに含まれる PR を要約し、失敗を通知します。", "監視：デプロイ Webhook · 報告：デプロイ発生ごと"},
	"support":                 {"サポート質問トリアージ", "Slack の未回答質問を整理し、既存 Issue と紐付けます。", "監視：サポートチャンネル · 報告：日次サマリー"},
	"feedback":                {"フィードバック集計", "Slack の顧客フィードバックをテーマ別に集計し、件数と引用をまとめます。", "監視：フィードバックチャンネル · 報告：毎週金曜"},
	"bug-intake":              {"バグ報告起票", "Slack のバグ報告から再現手順付きの Issue 下書きを作成します。", "監視：Slack のバグ投稿 · 報告：投稿ごと"},
	"github-issue-triage":     {"GitHub Issue トリアージ", "新規 Issue ごとにラベル・重複候補・不足情報を提案します。", "監視：新規 GitHub Issue · 報告：作成時"},
	"daily-standup":           {"デイリースタンドアップ", "昨日あなたとエージェントが出荷した内容と次の予定を要約します。", "監視：直近のマージと作業中ワークスペース · 報告：平日 9:00"},
	"backlog-cleanup":         {"バックログ整理", "放置された Issue・重複候補・担当者未設定チケットを月次で整理します。", "監視：オープン中の Issue · 報告：毎月第 1 月曜"},
	"project-briefing":        {"プロジェクト週報", "変更点・ブロッカー・判断が必要な事項を毎週金曜にまとめます。", "監視：プロジェクト内の PR と作業項目 · 報告：毎週金曜 15:00"},
	"spec-drafting":           {"1 ページ仕様書作成", "スレッドやメモから簡潔な 1 ページの設計仕様書を下書きします。", "監視：共有されたスレッドやメモ · 報告：下書き完了時"},
	"meeting-prep":            {"会議事前ブリーフ", "会議前に関連 Issue・PR・ドキュメントをまとめて共有します。", "監視：予定されたカレンダーイベント · 報告：開始 15 分前"},
	"replies-you-owe":         {"未返信メンション確認", "Slack や Linear であなた宛ての未返信の質問を一覧化します。", "監視：Slack / Linear の質問 · 報告：毎日定時"},
	"incident-notes":          {"インシデント記録・振り返り", "障害チャンネルで UTC タイムラインを管理し、収束後にポストモーテムを下書きします。", "監視：インシデントチャンネル · 報告：発生中および収束後"},
	"on-call-handoff":         {"オンコール引き継ぎ", "1 週間のアラート・障害・残タスクを毎週金曜にまとめます。", "監視：週内のアラートと障害履歴 · 報告：毎週金曜 16:00"},
	"email-digest":            {"重要メール要約", "返信が必要なメールを整理します。自動で送信することはありません。", "監視：受信トレイの要返信メール · 報告：1 日 2 回"},
}

func localizedTemplateText(cx *core.Scope, tpl protocol.BotTemplate) (name, line, detail string) {
	lang := strings.ToLower(i18n.Language(cx))
	if strings.HasPrefix(lang, "zh") {
		if t, ok := botTemplateZH[tpl.ID]; ok {
			return t.name, t.line, t.detail
		}
	} else if strings.HasPrefix(lang, "ja") {
		if t, ok := botTemplateJA[tpl.ID]; ok {
			return t.name, t.line, t.detail
		}
	}
	return tpl.Name, tpl.Line, fmt.Sprintf("%s · %s", tpl.Watches, tpl.Reports)
}

func newBotDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	handleVal := core.NewSignal(cx, "")
	purposeVal := core.NewSignal(cx, "")
	providerVal := core.NewSignal(cx, "")
	permVal := core.NewSignal(cx, string(protocol.BotPermAsk))
	catFilter := core.NewSignal(cx, "all")
	importDir := core.NewSignal(cx, "")
	importReply := core.NewSignal(cx, "")

	cx.Effect(func() {
		if app.Bots.NewBotOpen.Get() {
			cx.Untrack(func() {
				cfg := app.DaemonConfig.GetUntracked()
				permVal.Set(string(cfg.Bots.EffectivePermissionMode()))
				defProv := strings.TrimSpace(cfg.DefaultProvider)
				all := app.Providers.GetUntracked()
				// A default this computer does not offer is no choice of the list.
				if !slices.ContainsFunc(all, func(p protocol.ProviderSnapshotEntry) bool { return p.Enabled && p.Provider == defProv }) {
					if i := slices.IndexFunc(all, func(p protocol.ProviderSnapshotEntry) bool {
						return p.Enabled && p.Status == protocol.ProviderStatusReady
					}); i >= 0 {
						defProv = all[i].Provider
					}
				}
				providerVal.Set(defProv)
			})
		}
	})

	filteredTemplates := core.NewMemoFunc(cx, func() []protocol.BotTemplate {
		cat := catFilter.Get()
		all := app.Bots.Templates.Get()
		if cat == "" || cat == "all" {
			return all
		}
		var out []protocol.BotTemplate
		for _, t := range all {
			if strings.EqualFold(t.Category, cat) {
				out = append(out, t)
			}
		}
		return out
	}, nil)

	tabBtn := func(id string, labelFn func() string) core.Node {
		active := func() bool { return app.Bots.NewBotTab.Get() == id }
		return motion.Button{
			TestID:    "new-bot-tab-" + id,
			LabelFunc: labelFn,
			OnPress:   func(core.PressEvent) { app.Bots.NewBotTab.Set(id) },
			Style:     core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: labelFn, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}},
			},
		}
	}

	catBtn := func(id string, labelFn func() string) core.Node {
		active := func() bool { return catFilter.Get() == id }
		return motion.Button{
			TestID:    "bot-template-cat-" + id,
			LabelFunc: labelFn,
			OnPress:   func(core.PressEvent) { catFilter.Set(id) },
			Style:     core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 12, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Accent(), BorderColor: colors.Accent(), Color: colors.OnAccent()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: labelFn, Style: core.Style{FontSize: 12}},
			},
		}
	}

	providers := func() []ui.Option[string] {
		var opts []ui.Option[string]
		for _, p := range app.Providers.Get() {
			if !p.Enabled {
				continue
			}
			lbl := p.Label
			if lbl == "" {
				lbl = p.Provider
			}
			opts = append(opts, ui.Option[string]{Value: p.Provider, Label: lbl})
		}
		return opts
	}
	permissions := func() []ui.Option[string] {
		return []ui.Option[string]{
			{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
			{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
			{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
			{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
		}
	}
	useTemplate := func(cur protocol.BotTemplate) {
		name, line, _ := localizedTemplateText(cx, cur)
		app.Bots.CreateBot(protocol.BotCreateRequest{
			TemplateID:     cur.ID,
			Name:           name,
			Purpose:        line,
			Provider:       strings.TrimSpace(providerVal.GetUntracked()),
			PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()),
		}, nil)
	}
	create := func() {
		name := strings.TrimSpace(nameVal.GetUntracked())
		if name == "" {
			return
		}
		app.Bots.CreateBot(protocol.BotCreateRequest{
			Name:           name,
			Handle:         strings.TrimSpace(handleVal.GetUntracked()),
			Purpose:        strings.TrimSpace(purposeVal.GetUntracked()),
			Provider:       strings.TrimSpace(providerVal.GetUntracked()),
			PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()),
		}, func(protocol.Bot) {
			nameVal.Set("")
			handleVal.Set("")
			purposeVal.Set("")
		})
	}
	scanImport := func() { app.Bots.ScanImport(importDir.GetUntracked(), importReply.GetUntracked()) }
	applyImport := func() {
		// Read the plan at press time: a re-scan replaces it while this preview stays mounted.
		plan := app.Bots.ImportPlan.GetUntracked()
		if plan == nil {
			return
		}
		app.Bots.ApplyImport(protocol.BotImportApplyRequest{
			SourceDir:   plan.SourceDir,
			PastedReply: importReply.GetUntracked(),
			Provider:    strings.TrimSpace(providerVal.GetUntracked()),
		})
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return newBotSheet(cx, app, newBotForm{
			name: nameVal, handle: handleVal, purpose: purposeVal, provider: providerVal, permission: permVal,
			category: catFilter, importDir: importDir, importReply: importReply,
			templates: filteredTemplates.Get, providers: providers, permissions: permissions,
			use: useTemplate, create: create, scan: scanImport, apply: applyImport,
		})
	}
	return motion.Dialog{
		TestID:    "new-bot-dialog",
		Open:      app.Bots.NewBotOpen.Get,
		TitleFunc: func() string { return locales.BotsNewBot(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(640, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.Bots.NewBotOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									tabBtn("templates", func() string { return locales.BotsModalTabTemplates(cx) }),
									tabBtn("scratch", func() string { return locales.BotsModalTabScratch(cx) }),
									tabBtn("import", func() string { return locales.BotsModalTabImport(cx) }),
								},
							},
							core.Show{
								When: func() bool { return len(app.Providers.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return motion.Select[string]{
										TestID:      "new-bot-provider",
										Value:       providerVal.Get,
										OnChange:    providerVal.Set,
										OptionsFunc: providers,
									}
								},
							},
						},
					},

					// Tab 1: 24 Built-in Templates
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "templates" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
										Children: []core.Node{
											catBtn("all", func() string { return locales.BotsTemplateCatAll(cx) }),
											catBtn("coding", func() string { return locales.BotsTemplateCatCoding(cx) }),
											catBtn("releases", func() string { return locales.BotsTemplateCatReleases(cx) }),
											catBtn("support", func() string { return locales.BotsTemplateCatSupport(cx) }),
											catBtn("planning", func() string { return locales.BotsTemplateCatPlanning(cx) }),
											catBtn("ops", func() string { return locales.BotsTemplateCatOps(cx) }),
										},
									},
									core.Scroll{
										Style: core.Style{MaxHeight: core.Pt(380), Width: core.Pct(100)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Gap: 8, Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Edges{Right: 4}},
												Children: []core.Node{
													core.Each(filteredTemplates.Get, func(t protocol.BotTemplate) string { return t.ID },
														func(cx *core.Scope, item func() protocol.BotTemplate, _ func() int) core.Node {
															tpl := item()
															return core.View{
																TestID: "bot-template-card-" + tpl.ID,
																Style: core.Style{
																	Width:        core.Pct(100),
																	MinWidth:     core.Pt(0),
																	Padding:      core.Edges{Top: 10, Right: 12, Bottom: 10, Left: 12},
																	CornerRadius: 10,
																	BorderWidth:  1,
																	Gap:          6,
																},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, JustifyContent: core.JustifySpaceBetween, Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
																				Children: []core.Node{
																					core.Text{
																						ContentFunc: func() string {
																							name, _, _ := localizedTemplateText(cx, item())
																							return name
																						},
																						Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold},
																						StyleFunc: theme.Colored(colors.Text),
																					},
																					core.Text{
																						ContentFunc: func() string {
																							_, line, _ := localizedTemplateText(cx, item())
																							return line
																						},
																						Style:     core.Style{FontSize: 12},
																						StyleFunc: theme.Colored(colors.Muted),
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					motion.Action{
																						TestID:   "bot-template-use-" + tpl.ID,
																						TextFunc: func() string { return locales.BotsTemplateUse(cx) },
																						Variant:  ui.ButtonPrimary,
																						Size:     ui.SizeSmall,
																						Busy:     app.Bots.Busy.Get,
																						OnPress:  func() { useTemplate(item()) },
																					},
																				},
																			},
																		},
																	},
																	core.Text{
																		ContentFunc: func() string {
																			_, _, detail := localizedTemplateText(cx, item())
																			return detail
																		},
																		Style:     core.Style{FontSize: 11.5},
																		StyleFunc: theme.Colored(colors.Faint),
																	},
																},
															}
														}),
												},
											},
										},
									},
								},
							}
						},
					},

					// Tab 2: Start from scratch
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "scratch" },
						Then: func(cx *core.Scope) core.Node {
							fieldLabel := func(fn func() string) core.Node {
								return core.Text{
									ContentFunc: fn,
									Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
									StyleFunc:   theme.Colored(colors.Muted),
								}
							}
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldName(cx) }),
											motion.Input{
												TestID:          "new-bot-name",
												Value:           nameVal.Get,
												OnChange:        nameVal.Set,
												PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
												LabelFunc:       func() string { return locales.BotsFieldName(cx) },
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldHandle(cx) }),
											motion.Input{
												TestID:          "new-bot-handle",
												Value:           handleVal.Get,
												OnChange:        handleVal.Set,
												PlaceholderFunc: func() string { return locales.BotsHandlePlaceholder(cx) },
												LabelFunc:       func() string { return locales.BotsFieldHandle(cx) },
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldPurpose(cx) }),
											motion.Input{
												TestID:          "new-bot-purpose",
												Value:           purposeVal.Get,
												OnChange:        purposeVal.Set,
												Multiline:       true,
												PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
												LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
												Style:           core.Style{MinHeight: core.Pt(70)},
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsPermissionMode(cx) }),
											motion.Select[string]{
												TestID:      "new-bot-permission",
												Value:       permVal.Get,
												OnChange:    permVal.Set,
												OptionsFunc: permissions,
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
										Children: []core.Node{
											motion.Action{
												TextFunc: func() string { return locales.ActionCancel(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.Bots.NewBotOpen.Set(false) },
											},
											motion.Action{
												TestID:   "new-bot-create-submit",
												TextFunc: func() string { return locales.BotsNewBot(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.Busy.Get,
												OnPress:  create,
											},
										},
									},
								},
							}
						},
					},

					// Tab 3: Safe Import from folder
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "import" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsFieldFolder(cx) },
												Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
												StyleFunc:   theme.Colored(colors.Muted),
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															motion.Input{
																TestID:          "bot-import-dir",
																Value:           importDir.Get,
																OnChange:        importDir.Set,
																PlaceholderFunc: func() string { return locales.BotsFieldFolder(cx) },
																LabelFunc:       func() string { return locales.BotsFieldFolder(cx) },
															},
														},
													},
													core.View{
														Style: core.Style{FlexShrink: core.NoShrink},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-import-scan-btn",
																TextFunc: func() string { return locales.BotsImportScan(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																OnPress:  scanImport,
															},
														},
													},
												},
											},
										},
									},
									motion.Input{
										TestID:          "bot-import-reply",
										Value:           importReply.Get,
										OnChange:        importReply.Set,
										Multiline:       true,
										PlaceholderFunc: func() string { return locales.BotsImportReplyPlaceholder(cx) },
										Style:           core.Style{MinHeight: core.Pt(64)},
									},
									core.Show{
										When: func() bool { return app.Bots.ImportPlan.Get() != nil },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "bot-import-preview",
												Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															p := app.Bots.ImportPlan.Get()
															if p == nil {
																return ""
															}
															return fmt.Sprintf("%s (@%s) · %s: %d · %s: %d (%s: %d, %s: %d)",
																p.SuggestedName, p.SuggestedHandle,
																locales.BotsImportComesOver(cx), len(p.ComesOver),
																locales.BotsImportStaysBehind(cx), len(p.StaysBehind),
																locales.BotsImportSkippedSecrets(cx), p.SkippedSecrets,
																locales.BotsImportRedactedLines(cx), p.RedactedLines)
														},
														Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
														StyleFunc: theme.Colored(colors.Text),
													},
													core.View{
														Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-import-apply-btn",
																TextFunc: func() string { return locales.BotsImportApply(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																OnPress:  applyImport,
															},
														},
													},
												},
											}
										},
									},
								},
							}
						},
					},
				},
			},
		},
	}
}

func newBotGroupDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	descVal := core.NewSignal(cx, "")
	routingVal := core.NewSignal(cx, string(protocol.BotGroupRoutingLead))
	leadVal := core.NewSignal(cx, "")
	selectedIDs := core.NewSignalFunc(cx, []string(nil), nil)

	toggleMember := func(botID string) {
		cur := append([]string(nil), selectedIDs.GetUntracked()...)
		if idx := slices.Index(cur, botID); idx >= 0 {
			cur = slices.Delete(cur, idx, idx+1)
			if leadVal.GetUntracked() == botID {
				leadVal.Set("")
			}
		} else {
			cur = append(cur, botID)
		}
		selectedIDs.Set(cur)
	}

	leadOptions := func() []ui.Option[string] {
		opts := []ui.Option[string]{{Value: "", Label: locales.BotsGroupLeadAuto(cx)}}
		sel := selectedIDs.Get()
		for _, b := range app.Bots.Bots.Get() {
			if slices.Contains(sel, b.ID) {
				opts = append(opts, ui.Option[string]{Value: b.ID, Label: fmt.Sprintf("%s (@%s)", b.Name, b.Handle)})
			}
		}
		return opts
	}

	routings := func() []ui.Option[string] {
		return []ui.Option[string]{
			{Value: string(protocol.BotGroupRoutingAuto), Label: locales.BotsGroupRoutingAuto(cx)},
			{Value: string(protocol.BotGroupRoutingLead), Label: locales.BotsGroupRoutingLead(cx)},
			{Value: string(protocol.BotGroupRoutingAll), Label: locales.BotsGroupRoutingAll(cx)},
			{Value: string(protocol.BotGroupRoutingMentionOnly), Label: locales.BotsGroupRoutingMentionOnly(cx)},
		}
	}
	// leads is whether one of the members can be named to answer first.
	leads := func() bool {
		return routingVal.Get() == string(protocol.BotGroupRoutingLead) && len(selectedIDs.Get()) > 0
	}
	create := func() {
		name := strings.TrimSpace(nameVal.GetUntracked())
		if name == "" {
			return
		}
		app.Bots.CreateGroup(protocol.BotGroup{
			Name:         name,
			Description:  strings.TrimSpace(descVal.GetUntracked()),
			MemberBotIDs: selectedIDs.GetUntracked(),
			RoutingMode:  protocol.BotGroupRoutingMode(routingVal.GetUntracked()),
			LeadBotID:    leadVal.GetUntracked(),
		})
		nameVal.Set("")
		descVal.Set("")
		routingVal.Set(string(protocol.BotGroupRoutingLead))
		leadVal.Set("")
		selectedIDs.Set(nil)
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return newBotGroupSheet(cx, app, newBotGroupForm{
			name: nameVal, purpose: descVal, routing: routingVal, lead: leadVal, members: selectedIDs.Get,
			toggle: toggleMember, routings: routings, leadOptions: leadOptions, leads: leads, create: create,
		})
	}
	return motion.Dialog{
		TestID:    "new-bot-group-dialog",
		Open:      app.Bots.NewBotGroupOpen.Get,
		TitleFunc: func() string { return locales.BotsGroupCreateTitle(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(520, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.Bots.NewBotGroupOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsFieldName(cx) },
								Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
								StyleFunc:   theme.Colored(colors.Muted),
							},
							motion.Input{
								TestID:          "new-bot-group-name",
								Value:           nameVal.Get,
								OnChange:        nameVal.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
								LabelFunc:       func() string { return locales.BotsFieldName(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsFieldPurpose(cx) },
								Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
								StyleFunc:   theme.Colored(colors.Muted),
							},
							motion.Input{
								TestID:          "new-bot-group-desc",
								Value:           descVal.Get,
								OnChange:        descVal.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
								LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(180)},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsGroupRoutingLabel(cx) },
										Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
										StyleFunc:   theme.Colored(colors.Muted),
									},
									motion.Select[string]{
										TestID:      "new-bot-group-routing",
										Value:       routingVal.Get,
										OptionsFunc: routings,
										OnChange:    routingVal.Set,
									},
								},
							},
							core.Show{
								When: leads,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(180)},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsGroupLeadLabel(cx) },
												Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
												StyleFunc:   theme.Colored(colors.Muted),
											},
											motion.Select[string]{
												TestID:      "new-bot-group-lead",
												Value:       leadVal.Get,
												OptionsFunc: leadOptions,
												OnChange:    leadVal.Set,
											},
										},
									}
								},
							},
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.BotsGroupMembers(cx) },
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Muted),
					},
					core.Show{
						When: func() bool { return len(app.Bots.Bots.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsNoBotsYet(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Scroll{
								Style: core.Style{MaxHeight: core.Pt(240), Width: core.Pct(100)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 5},
										Children: []core.Node{
											core.Each(app.Bots.Bots.Get, func(b protocol.Bot) string { return b.ID },
												func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
													b0 := item()
													checked := func() bool { return slices.Contains(selectedIDs.Get(), item().ID) }
													return motion.Button{
														TestID:    "bot-group-member-" + b0.Handle,
														LabelFunc: func() string { return item().Name },
														OnPress:   func(core.PressEvent) { toggleMember(item().ID) },
														Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(7, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
														StyleFunc: func() core.Style {
															if checked() {
																return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
															}
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																		Children: []core.Node{
																			core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium}},
																			core.Text{ContentFunc: func() string { return "@" + item().Handle }, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Faint)},
																		},
																	},
																	core.Show{
																		When: func() bool { return strings.TrimSpace(item().Purpose) != "" },
																		Then: func(cx *core.Scope) core.Node {
																			return core.Text{
																				ContentFunc: func() string { return item().Purpose },
																				MaxLines:    1,
																				Style:       core.Style{FontSize: 11.5},
																				StyleFunc:   theme.Colored(colors.Faint),
																			}
																		},
																	},
																},
															},
															core.Text{
																ContentFunc: func() string {
																	if checked() {
																		return "✓"
																	}
																	return ""
																},
																Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink},
															},
														},
													}
												}),
										},
									},
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.NewBotGroupOpen.Set(false) },
							},
							motion.Action{
								TestID:   "new-bot-group-submit",
								TextFunc: func() string { return locales.BotsNewGroup(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  create,
							},
						},
					},
				},
			},
		},
	}
}
