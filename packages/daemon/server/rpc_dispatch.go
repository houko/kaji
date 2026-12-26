//go:build !js

package server

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Pre-encoded JSON payloads for common fixed-shape RPC replies.
// pooledSessionEncoder.writeValue writes json.RawMessage bytes directly without reflection or map allocations.
var (
	rawJSONOKTrue           = json.RawMessage(`{"ok":true}`)
	rawJSONOKFalse          = json.RawMessage(`{"ok":false}`)
	rawJSONDeletedTrue      = json.RawMessage(`{"deleted":true}`)
	rawJSONRemovedTrue      = json.RawMessage(`{"removed":true}`)
	rawJSONRemovedFalse     = json.RawMessage(`{"removed":false}`)
	rawJSONStoppedTrue      = json.RawMessage(`{"stopped":true}`)
	rawJSONCanceledTrue     = json.RawMessage(`{"canceled":true}`)
	rawJSONSavedTrue        = json.RawMessage(`{"saved":true}`)
	rawJSONClearedTrue      = json.RawMessage(`{"cleared":true}`)
	rawJSONClearedFalse     = json.RawMessage(`{"cleared":false}`)
	rawJSONClosedTrue       = json.RawMessage(`{"closed":true}`)
	rawJSONClosedFalse      = json.RawMessage(`{"closed":false}`)
	rawJSONUnsubscribedTrue = json.RawMessage(`{"unsubscribed":true}`)
	rawJSONResolvedTrue     = json.RawMessage(`{"resolved":true}`)
	rawJSONResolvedFalse    = json.RawMessage(`{"resolved":false}`)
	rawJSONAbortedTrue      = json.RawMessage(`{"aborted":true}`)
	rawJSONKilledTrue       = json.RawMessage(`{"killed":true}`)
	rawJSONMergedTrue       = json.RawMessage(`{"merged":true}`)
	rawJSONRenamedTrue      = json.RawMessage(`{"renamed":true}`)
	rawJSONEnabledTrue      = json.RawMessage(`{"enabled":true}`)
	rawJSONEnabledFalse     = json.RawMessage(`{"enabled":false}`)
)

func rawJSONBool(t, f json.RawMessage, v bool) json.RawMessage {
	if v {
		return t
	}
	return f
}

// sessionRouteHandler dispatches one SessionMessage to its leaf handler group.
type sessionRouteHandler func(d *Daemon, ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool

// sessionSubRoutes maps every sub-handler RPC message type directly to its leaf handler
// in O(1), avoiding the 20+ sequential switch cascade in handleSessionRPC.
var sessionSubRoutes = buildSessionSubRoutes()

func buildSessionSubRoutes() map[string]sessionRouteHandler {
	m := make(map[string]sessionRouteHandler, 260)
	add := func(fn sessionRouteHandler, types ...string) {
		for _, t := range types {
			m[t] = fn
		}
	}

	// Pre-switch handlers in server.go
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleAccessSessionRPC(c, sm)
	},
		protocol.MsgAccessPrincipalsListReq,
		protocol.MsgAccessPrincipalUpdateReq,
		protocol.MsgAccessPrincipalRevokeReq,
		protocol.MsgAccessInvitesListReq,
		protocol.MsgAccessInviteCreateReq,
		protocol.MsgAccessMCPClientCreateReq,
		protocol.MsgAccessInviteRevokeReq,
	)

	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTimelineSyncRPC(ctx, c, sm)
	},
		protocol.MsgTimelineSetSubscriptionReq,
		protocol.MsgSessionEventsSetSubscriptionReq,
		protocol.MsgUnsubscribeReq,
		protocol.MsgTimelineListPromptsReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleAttentionSessionRPC(c, sm)
	},
		protocol.MsgClientHeartbeat,
		protocol.MsgClearSessionAttentionReq,
		protocol.MsgWorkspaceClearAttentionReq,
		protocol.MsgWorkspaceSnoozeReq,
		protocol.MsgWorkspaceMarkUnreadReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceStatusRPC(c, sm)
	},
		protocol.MsgWorkspaceStatusSetReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMuteLabelsRPC(c, sm)
	},
		protocol.MsgWorkspaceMuteSetReq,
		protocol.MsgSessionMuteSetReq,
		protocol.MsgWorkspaceColorSetReq,
		protocol.MsgWorkspaceLabelsEditReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleScheduleWebhookRPC(c, sm)
	},
		protocol.MsgScheduleHooksReq,
		protocol.MsgScheduleHookSecretReq,
		protocol.MsgScheduleHookLogReq,
		protocol.MsgScheduleHookTestReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleArenaCheckRPC(c, sm)
	},
		protocol.MsgArenaCheckReq,
		protocol.MsgArenaStandingsReq,
	)

	// Lifecycle / Update gate / Cluster / Keep-awake
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleLifecycleSessionRPC(ctx, c, sm)
	},
		protocol.MsgRestartServerReq,
		protocol.MsgShutdownServerReq,
		protocol.MsgDiagnosticsReq,
		protocol.MsgDaemonLogsReq,
		protocol.MsgProxyTestReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleUpdateGateRPC(c, sm)
	},
		protocol.MsgDaemonBusyReq,
		protocol.MsgDaemonPrepareRestartReq,
		protocol.MsgDaemonPrepareRestartCancelReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleClusterRPC(c, sm)
	},
		protocol.MsgClusterStatusReq,
		protocol.MsgClusterActionReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleKeepAwakeRPC(c, sm)
	},
		protocol.MsgKeepAwakeGetReq,
		protocol.MsgKeepAwakeSetReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleStorageRPC(ctx, c, sm)
	},
		protocol.MsgStorageUsageReq,
		protocol.MsgStorageTidyReq,
	)

	// Worktree lifecycle & Workspace cleanup
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorktreeLifecycleRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceSetupRunReq,
		protocol.MsgWorkspaceSetupStatusReq,
		protocol.MsgWorkspaceRecoveryInspectReq,
		protocol.MsgWorkspaceArchiveInspectReq,
		protocol.MsgWorkspaceRecoveryRestoreReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceCleanupRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceCleanupPreviewReq,
		protocol.MsgWorkspaceCleanupRunReq,
		protocol.MsgWorkspaceCleanupReportReq,
		protocol.MsgWorkspaceCleanupDeleteBranchesReq,
		protocol.MsgWorkspaceSpaceScanReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleGCRPC(c, sm)
	},
		protocol.MsgGCRunReq,
	)

	// Extended session RPC direct cases
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleExtendedSessionRPC(ctx, c, sm)
	},
		protocol.MsgSessionSearchReq,
		protocol.MsgSessionFindByFileReq,
		protocol.MsgSessionFilesReq,
		protocol.MsgSessionQueueRemoveReq,
		protocol.MsgSessionQueueReorderReq,
		protocol.MsgSessionQueueSendNowReq,
		protocol.MsgSessionQuestionAnswerReq,
		protocol.MsgProfileListReq,
		protocol.MsgProfileSaveReq,
		protocol.MsgProfileDeleteReq,
		protocol.MsgSkillListReq,
		protocol.MsgProviderCheckUpdatesReq,
		protocol.MsgProviderInstallReq,
		protocol.MsgForgePRListReq,
		protocol.MsgForgePRChecksReq,
		protocol.MsgForgeRepoSearchReq,
		protocol.MsgGitCloneReq,
		protocol.MsgWorktreeListReq,
		protocol.MsgWorktreeCreateReq,
		protocol.MsgWorktreeRemoveReq,
		protocol.MsgUsageSnapshotReq,
		protocol.MsgUsageHistoryReq,
		protocol.MsgPluginSettingsGetReq,
		protocol.MsgPluginSettingsSetReq,
		protocol.MsgPluginInvokeReq,
		protocol.MsgWorkflowListReq,
		protocol.MsgWorkflowSaveReq,
		protocol.MsgWorkflowDeleteReq,
		protocol.MsgWorkflowRunReq,
		protocol.MsgWorkflowRunsReq,
		protocol.MsgWorkflowCancelReq,
		protocol.MsgWorkflowGateResolveReq,
		protocol.MsgTunnelStatusReq,
		protocol.MsgTunnelStartReq,
		protocol.MsgTunnelStopReq,
		protocol.MsgHubHostsReq,
		protocol.MsgHubAddHostReq,
		protocol.MsgHubRemoveReq,
		protocol.MsgHubProbeReq,
		protocol.MsgDirSyncReq,
		protocol.MsgDirSyncManifestReq,
		protocol.MsgDirSyncReadReq,
		protocol.MsgDirSyncApplyReq,
		protocol.MsgPushRegisterReq,
		protocol.MsgPushUnregisterReq,
		protocol.MsgPushListReq,
		protocol.MsgPushTestReq,
		protocol.MsgSpeechStatusReq,
		protocol.MsgSpeechTranscribeReq,
		protocol.MsgSpeechSynthesizeReq,
		protocol.MsgBrowserResultReq,
		protocol.MsgPluginExecCommandReq,
		protocol.MsgSessionSteerReq,
	)

	// Speech / Dictation
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSpeechStreamRPC(ctx, c, sm)
	},
		protocol.MsgDictationStartReq,
		protocol.MsgDictationChunk,
		protocol.MsgDictationFinishReq,
		protocol.MsgDictationCancel,
		protocol.MsgSpeechLocalModelsListReq,
		protocol.MsgSpeechLocalModelsDownloadReq,
		protocol.MsgSpeechLocalModelsDeleteReq,
		protocol.MsgVoiceSessionEnsureReq,
	)

	// Checkout ops
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleCheckoutOpsRPC(ctx, c, sm)
	},
		protocol.MsgCheckoutMergeToBaseReq,
		protocol.MsgCheckoutMergeFromBaseReq,
		protocol.MsgCheckoutRenameBranchReq,
		protocol.MsgCheckoutFetchUpstreamReq,
		protocol.MsgValidateBranchReq,
		protocol.MsgCheckoutCommitDiffReq,
		protocol.MsgCheckoutCommitFileDiffReq,
		protocol.MsgCheckoutDiffSubscribeReq,
		protocol.MsgCheckoutDiffUnsubscribeReq,
		protocol.MsgCheckoutSetAutoMergeReq,
		protocol.MsgCheckoutCheckDetailsReq,
		protocol.MsgPullRequestTimelineReq,
		protocol.MsgWorkspaceSetBaseBranchReq,
	)

	// Review notes
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleReviewNotesRPC(c, sm)
	},
		protocol.MsgReviewNoteListReq,
		protocol.MsgReviewNoteUpsertReq,
		protocol.MsgReviewNoteDeleteReq,
		protocol.MsgReviewNoteResolveReq,
		protocol.MsgReviewNoteMarkSentReq,
	)

	// Boards
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBoardsRPC(ctx, c, sm)
	},
		protocol.MsgBoardListReq,
		protocol.MsgBoardUpsertReq,
		protocol.MsgBoardDeleteReq,
		protocol.MsgBoardCardListReq,
		protocol.MsgBoardCardUpsertReq,
		protocol.MsgBoardCardDeleteReq,
		protocol.MsgBoardCardMoveReq,
		protocol.MsgBoardCardStartReq,
		protocol.MsgBoardCardSendBackReq,
		protocol.MsgBoardCardAcceptReq,
		protocol.MsgBoardAutoRunSetReq,
		protocol.MsgBoardProjectListReq,
		protocol.MsgBoardProjectSetReq,
		protocol.MsgBoardProjectSyncReq,
		protocol.MsgBoardProjectAddReq,
		protocol.MsgBoardIssuesSetReq,
		protocol.MsgBoardIssuesSyncReq,
		protocol.MsgBoardIssueOpenReq,
	)

	// Bots
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBotsRPC(ctx, c, sm)
	},
		protocol.MsgBotListReq,
		protocol.MsgBotGetReq,
		protocol.MsgBotCreateReq,
		protocol.MsgBotUpdateReq,
		protocol.MsgBotDeleteReq,
		protocol.MsgBotSetPrimaryReq,
		protocol.MsgBotTemplatesReq,
		protocol.MsgBotChatReq,
		protocol.MsgStudioPackageReq,
		protocol.MsgStudioOperationsReq,
		protocol.MsgStudioLimitsReq,
		protocol.MsgStudioProfileReq,
		protocol.MsgStudioReportsReq,
		protocol.MsgStudioStaffReq,
		protocol.MsgStudioEmployReq,
		protocol.MsgStudioControlReq,
		protocol.MsgStudioOrderReq,
		protocol.MsgBotWorkerSpawnReq,
		protocol.MsgBotMemoryGetReq,
		protocol.MsgBotSoulSetReq,
		protocol.MsgBotMemorySetReq,
		protocol.MsgBotMemoryTopicSetReq,
		protocol.MsgBotSkillSetReq,
		protocol.MsgBotMemoryUpkeepReq,
		protocol.MsgBotMemoryUndoReq,
		protocol.MsgBotItemListReq,
		protocol.MsgBotItemUpsertReq,
		protocol.MsgBotItemReplyReq,
		protocol.MsgBotItemReassignReq,
		protocol.MsgBotItemDeleteReq,
		protocol.MsgBotLookAroundReq,
		protocol.MsgBotSuggestionListReq,
		protocol.MsgBotSuggestionAcceptReq,
		protocol.MsgBotSuggestionDismissReq,
		protocol.MsgBotGroupListReq,
		protocol.MsgBotGroupUpsertReq,
		protocol.MsgBotGroupDeleteReq,
		protocol.MsgBotGroupMessagesReq,
		protocol.MsgBotGroupSendReq,
		protocol.MsgBotGroupStopReq,
		protocol.MsgBotGroupClearReq,
		protocol.MsgBotGroupContinueReq,
		protocol.MsgBotGroupMemoryGetReq,
		protocol.MsgBotGroupMemorySetReq,
		protocol.MsgBotGroupFileWriteReq,
		protocol.MsgBotGroupFileDeleteReq,
		protocol.MsgBotAccessListReq,
		protocol.MsgBotAccessAddReq,
		protocol.MsgBotAccessRemoveReq,
		protocol.MsgBotAccessOwnerOnlyReq,
		protocol.MsgBotConnectorListReq,
		protocol.MsgBotConnectorUpsertReq,
		protocol.MsgBotConnectorRotateKeyReq,
		protocol.MsgBotConnectorDeleteReq,
		protocol.MsgBotImportScanReq,
		protocol.MsgBotImportApplyReq,
	)

	// Prompts, Review, Ship, Files, Skills, Secrets
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePromptsRPC(ctx, c, sm)
	},
		protocol.MsgPromptListReq,
		protocol.MsgPromptUpsertReq,
		protocol.MsgPromptDeleteReq,
		protocol.MsgPromptRenderReq,
		protocol.MsgPromptRunReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleReviewRPC(ctx, c, sm)
	},
		protocol.MsgReviewRunReq,
		protocol.MsgReviewListReq,
		protocol.MsgReviewChecksReq,
		protocol.MsgReviewSendReq,
		protocol.MsgReviewAckReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleShipRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceShipReq,
		protocol.MsgWorkspaceRestackReq,
		protocol.MsgWorkspaceRestackResolveReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleFileObservationRPC(ctx, c, sm)
	},
		protocol.MsgFileVersionReq,
		protocol.MsgFileSaveReq,
		protocol.MsgFileSubscribeReq,
		protocol.MsgFileUnsubscribeReq,
		protocol.MsgFileEntryCreateReq,
		protocol.MsgFileEntryDuplicateReq,
		protocol.MsgFileSearchReq,
		protocol.MsgFileContentSearchReq,
		protocol.MsgDirectoryChangesReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSkillsSessionRPC(ctx, c, sm)
	},
		protocol.MsgAgentSkillsStatusReq,
		protocol.MsgAgentSkillsSaveReq,
		protocol.MsgAgentSkillsReconcileReq,
		protocol.MsgAgentSkillsUninstallReq,
		protocol.MsgRepositorySkillListReq,
		protocol.MsgRepositorySkillReviewReq,
		protocol.MsgRepositorySkillAddReq,
		protocol.MsgRepositorySkillRemoveReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSecretsRPC(c, sm)
	},
		protocol.MsgSecretListReq,
		protocol.MsgSecretSetReq,
		protocol.MsgSecretDeleteReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMcpServersRPC(ctx, c, sm)
	},
		protocol.MsgMcpServerListReq,
		protocol.MsgMcpServerSetReq,
		protocol.MsgMcpServerDeleteReq,
		protocol.MsgMcpServerTestReq,
		protocol.MsgMcpSignInStartReq,
		protocol.MsgMcpSignInFinishReq,
		protocol.MsgMcpSignOutReq,
		protocol.MsgMcpDirectorySearchReq,
	)

	// Orca & its nested sub-handlers directly routed in 1 hop
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleOrcaSessionRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceBoardStatusReq,
		protocol.MsgWorkspaceEnvGetReq,
		protocol.MsgWorkspaceEnvSetReq,
		protocol.MsgPortsListReq,
		protocol.MsgArenaLaunchReq,
		protocol.MsgArenaAdoptReq,
		protocol.MsgForgeIssueListReq,
		protocol.MsgLinearIssueListReq,
		protocol.MsgJiraIssueListReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleProviderCatalogRPC(ctx, c, sm)
	},
		protocol.MsgSessionPreferencesGetReq,
		protocol.MsgSessionPreferencesUpdateReq,
		protocol.MsgProviderVerifyReq,
		protocol.MsgProviderRefreshReq,
		protocol.MsgProviderDiagnosticReq,
		protocol.MsgProviderUpdateCheckReq,
		protocol.MsgProviderUpdateReq,
		protocol.MsgProviderCommandsReq,
		protocol.MsgACPCatalogListReq,
		protocol.MsgACPCatalogAddReq,
		protocol.MsgProviderAccountAddReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleAgentWorkerRPC(c, sm)
	},
		protocol.MsgAgentWorkerReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBackgroundWorkRPC(ctx, c, sm)
	},
		protocol.MsgBackgroundWorkListReq,
		protocol.MsgBackgroundWorkStopReq,
		protocol.MsgProviderSubagentsListReq,
		protocol.MsgProviderSubagentTimelineReq,
		protocol.MsgProviderSubagentsDismissReq,
		protocol.MsgSessionDetachReq,
		protocol.MsgArchiveFinishedSubagentsReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleChangeRequestSessionRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceTrustReq,
		protocol.MsgForgePRTimelineReq,
		protocol.MsgChangeRequestSubscribeReq,
		protocol.MsgChangeRequestUnsubReq,
		protocol.MsgChangeRequestWatchListReq,
		protocol.MsgWorktreeArchiveReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleLockSessionRPC(ctx, c, sm)
	},
		protocol.MsgSessionLockListReq,
		protocol.MsgSessionLockAcquireReq,
		protocol.MsgSessionLockReleaseReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleForgeSessionRPC(ctx, c, sm)
	},
		protocol.MsgForgeInfoReq,
		protocol.MsgForgeAccountsReq,
		protocol.MsgForgeSearchReq,
		protocol.MsgForgeItemReq,
		protocol.MsgForgeAutoMergeReq,
		protocol.MsgForgePRThreadReplyReq,
		protocol.MsgForgePRThreadResolveReq,
		protocol.MsgForgePRReviewSubmitReq,
		protocol.MsgSessionPRRefListReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleConnectedHostsRPC(ctx, c, sm)
	},
		protocol.MsgDaemonClientsListReq,
		protocol.MsgDaemonClientKickReq,
		protocol.MsgHubUpdateHostReq,
		protocol.MsgHubRouteOpenReq,
		protocol.MsgHubRouteFrame,
		protocol.MsgHubRouteCloseReq,
		protocol.MsgHubRouteCallReq,
		protocol.MsgHubFleetSyncReq,
		protocol.MsgNetTunnelTicketReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTunnelExposureRPC(ctx, c, sm)
	},
		protocol.MsgTunnelProvidersReq,
		protocol.MsgTunnelExposuresReq,
		protocol.MsgTunnelExposureOpenReq,
		protocol.MsgTunnelExposureCloseReq,
		protocol.MsgScriptTunnelOpenReq,
		protocol.MsgScriptTunnelCloseReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTerminalSessionRPC(ctx, c, sm)
	},
		protocol.MsgTerminalRenameReq,
		protocol.MsgTerminalInputReq,
		protocol.MsgTerminalFocusReq,
		protocol.MsgTerminalRunningReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePluginRuntimeRPC(ctx, c, sm)
	},
		protocol.MsgPluginLogsReq,
		protocol.MsgPluginReloadReq,
		protocol.MsgPluginSourceInstallReq,
		protocol.MsgPluginUpdatePreviewReq,
		protocol.MsgPluginUpdateApplyReq,
		protocol.MsgPluginRPCSubscribeReq,
		protocol.MsgPluginRPCUnsubscribeReq,
		protocol.MsgPluginGlobalSetReq,
		protocol.MsgSessionTimelineAppendReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceShellRPC(ctx, c, sm)
	},
		protocol.MsgProjectSuggestReq,
		protocol.MsgProjectCreateDirReq,
		protocol.MsgProjectIconReq,
	)

	// Remaining server.go fallback chain
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMetadataSessionRPC(ctx, c, sm)
	},
		protocol.MsgMetadataCommitMessageReq,
		protocol.MsgMetadataPullRequestReq,
		protocol.MsgMetadataImprovePromptReq,
		protocol.MsgMetadataTranslateReq,
		protocol.MsgMetadataSuggestRepliesReq,
		protocol.MsgCheckoutDiffRankReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTitleRPC(ctx, c, sm)
	},
		protocol.MsgSessionTitleRegenerateReq,
		protocol.MsgWorkspaceTitleRegenerateReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleRuleProposalRPC(c, sm)
	},
		protocol.MsgSessionRuleProposalResolveReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleStoredRulesRPC(c, sm)
	},
		protocol.MsgRuleListReq,
		protocol.MsgRuleSaveReq,
		protocol.MsgRuleDeleteReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionOpsRPC(ctx, c, sm)
	},
		protocol.MsgSessionReloadReq,
		protocol.MsgSessionUsageLimitSetReq,
		protocol.MsgSessionLimitsSetReq,
		protocol.MsgSessionCompactReq,
		protocol.MsgSessionAutoCompactSetReq,
		protocol.MsgSessionPermissionRuleRemoveReq,
		protocol.MsgSessionLaterAddReq,
		protocol.MsgSessionLaterChangeReq,
		protocol.MsgSessionSideChatCreateReq,
		protocol.MsgSessionGoalSetReq,
		protocol.MsgSessionGoalUpdateReq,
		protocol.MsgSessionGoalClearReq,
		protocol.MsgSessionProgressReportReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBrowserHostRPC(ctx, c, sm)
	},
		protocol.MsgBrowserHostRegisterReq,
		protocol.MsgBrowserAutomationResultReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleResourcesSessionRPC(ctx, c, sm)
	},
		protocol.MsgMachineStatusReq,
		protocol.MsgResourcesSnapshotReq,
		protocol.MsgResourcesEndReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePlacementRPC(ctx, c, sm)
	},
		protocol.MsgHostLoadReq,
		protocol.MsgPlacementStatusReq,
		protocol.MsgHostReserveReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSwarmRPC(c, sm)
	},
		protocol.MsgSwarmStatusReq,
		protocol.MsgSwarmEventsReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleCloudRPC(ctx, c, sm)
	},
		protocol.MsgCloudStatusReq,
		protocol.MsgCloudLoginReq,
		protocol.MsgCloudLogoutReq,
		protocol.MsgCloudQuoteReq,
		protocol.MsgCloudApproveReq,
		protocol.MsgCloudDestroyReq,
		protocol.MsgCloudActivityReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleControlRPC(ctx, c, sm)
	},
		protocol.MsgControlWatchReq,
		protocol.MsgControlStatusReq,
		protocol.MsgControlSessionsReq,
		protocol.MsgControlHostReq,
		protocol.MsgControlTaskRegisterReq,
		protocol.MsgControlDigestReq,
		protocol.MsgControlTestReq,
		protocol.MsgControlPagesReq,
		protocol.MsgControlLinkCreateReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTaskRPC(ctx, c, sm)
	},
		protocol.MsgTaskListReq,
		protocol.MsgTaskGetReq,
		protocol.MsgTaskAcceptReq,
		protocol.MsgTaskSyncReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleRemoteDesktopSessionRPC(c, sm)
	},
		protocol.MsgRemoteDesktopStatusReq,
		protocol.MsgRemoteDesktopPermissionsReq,
		protocol.MsgRemoteDesktopStartReq,
		protocol.MsgRemoteDesktopVideoReq,
		protocol.MsgRemoteDesktopStopReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionMoveRPC(ctx, c, sm)
	},
		protocol.MsgSessionMoveEstimateReq,
		protocol.MsgSessionMoveStartReq,
		protocol.MsgSessionMoveCancelReq,
		protocol.MsgSessionMoveListReq,
		protocol.MsgSessionImportPreflightReq,
		protocol.MsgSessionImportReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionReadRPC(ctx, c, sm)
	},
		protocol.MsgSessionReadReq,
		protocol.MsgSessionActivityReq,
		protocol.MsgSessionBriefReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMirrorRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceMirrorPackageReq,
		protocol.MsgWorkspaceMirrorUnsubscribeReq,
		protocol.MsgMirrorStartReq,
		protocol.MsgMirrorPauseReq,
		protocol.MsgMirrorStopReq,
		protocol.MsgMirrorListReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleKilnRPC(ctx, c, sm)
	},
		protocol.MsgKilnStatusReq,
		protocol.MsgKilnBuildReq,
		protocol.MsgKilnCancelReq,
		protocol.MsgKilnExportMovieReq,
		protocol.MsgKilnReadModelReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleGoogleWorkRPC(ctx, c, sm)
	},
		protocol.MsgGoogleWorkStatusReq,
		protocol.MsgGoogleWorkImportClientReq,
		protocol.MsgGoogleWorkConnectStartReq,
		protocol.MsgGoogleWorkConnectCancelReq,
		protocol.MsgGoogleWorkDisconnectReq,
		protocol.MsgGoogleWorkRecentReq,
		protocol.MsgGoogleWorkCreateReq,
		protocol.MsgGoogleWorkMailDraftReq,
		protocol.MsgGoogleWorkMailReviewReq,
		protocol.MsgGoogleWorkMailSendReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleProjectImportRPC(ctx, c, sm)
	},
		protocol.MsgGitHubStatusReq,
		protocol.MsgGitHubConnectStartReq,
		protocol.MsgGitHubConnectCancelReq,
		protocol.MsgGitHubDisconnectReq,
		protocol.MsgGitHubRepoListReq,
		protocol.MsgProjectImportReq,
		protocol.MsgProjectSyncReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleCanvasRPC(c, sm)
	},
		protocol.MsgCanvasWatchReq,
		protocol.MsgCanvasUnwatchReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleGitHostRPC(ctx, c, sm)
	},
		protocol.MsgGitHostRunReq,
		protocol.MsgGitHostReadReq,
		protocol.MsgGitHostCancelReq,
		protocol.MsgGitHostFileReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleDeployRPC(ctx, c, sm)
	},
		protocol.MsgDeployProjectReq,
		protocol.MsgDeployStatusReq,
		protocol.MsgDeployReleasesReq,
		protocol.MsgDeployPlanReq,
		protocol.MsgDeployApplyReq,
		protocol.MsgDeployLogsReq,
		protocol.MsgDeployReadReq,
		protocol.MsgDeployCancelReq,
		protocol.MsgDeployAppliesReq,
		protocol.MsgDeployFollowReq,
	)

	return m
}

// unmarshalEnvelopeFallback keeps json.Unmarshal off decodeInboundEnvelope's frame
// so fast-path envelopes never escape to the heap.
func unmarshalEnvelopeFallback(data []byte) (protocol.Envelope, error) {
	var env protocol.Envelope
	err := json.Unmarshal(data, &env)
	return env, err
}

// decodeInboundEnvelope decodes an inbound WebSocket text message in a single zero-reflection
// pass for the hot "session" and "ping" envelope types, falling back to encoding/json for
// handshake frames, escaped control strings, or unusual shapes.
func decodeInboundEnvelope(data []byte) (env protocol.Envelope, sm protocol.SessionMessage, hasSession bool, err error) {
	if env, sm, hasSession, ok := decodeInboundEnvelopeFast(data); ok {
		return env, sm, hasSession, nil
	}
	env, err = unmarshalEnvelopeFallback(data)
	if err != nil {
		return protocol.Envelope{}, protocol.SessionMessage{}, false, err
	}
	return env, protocol.SessionMessage{}, false, nil
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// scanPlainJSONString scans a JSON string starting at b[i]=='"' with no escape sequences or control bytes.
func scanPlainJSONString(b []byte, i int) (start, end, next int, ok bool) {
	if i >= len(b) || b[i] != '"' {
		return 0, 0, i, false
	}
	i++
	start = i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return start, i, i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return 0, 0, i, false
		}
		i++
	}
	return 0, 0, i, false
}

// validatePlainJSONValue validates a single JSON value starting at b[i] in one pass
// for common flat/nested JSON without escape sequences or non-ASCII bytes, returning
// (next, validated, fallback). When fallback=true the caller verifies with json.Valid.
func validatePlainJSONValue(b []byte, i int, depth int) (next int, ok bool, fallback bool) {
	if depth > 32 || i >= len(b) {
		return i, false, true
	}
	switch b[i] {
	case '"':
		i++
		for i < len(b) {
			c := b[i]
			if c == '"' {
				return i + 1, true, false
			}
			if c == '\\' || c < 0x20 || c >= 0x80 {
				return i, false, true
			}
			i++
		}
		return i, false, false
	case '{':
		i = skipJSONWS(b, i+1)
		if i < len(b) && b[i] == '}' {
			return i + 1, true, false
		}
		for {
			if i >= len(b) || b[i] != '"' {
				return i, false, false
			}
			var kOk, fb bool
			i, kOk, fb = validatePlainJSONValue(b, i, depth+1)
			if !kOk {
				return i, false, fb
			}
			i = skipJSONWS(b, i)
			if i >= len(b) || b[i] != ':' {
				return i, false, false
			}
			i = skipJSONWS(b, i+1)
			var vOk bool
			i, vOk, fb = validatePlainJSONValue(b, i, depth+1)
			if !vOk {
				return i, false, fb
			}
			i = skipJSONWS(b, i)
			if i >= len(b) {
				return i, false, false
			}
			if b[i] == ',' {
				i = skipJSONWS(b, i+1)
				continue
			}
			if b[i] == '}' {
				return i + 1, true, false
			}
			return i, false, false
		}
	case '[':
		i = skipJSONWS(b, i+1)
		if i < len(b) && b[i] == ']' {
			return i + 1, true, false
		}
		for {
			var vOk, fb bool
			i, vOk, fb = validatePlainJSONValue(b, i, depth+1)
			if !vOk {
				return i, false, fb
			}
			i = skipJSONWS(b, i)
			if i >= len(b) {
				return i, false, false
			}
			if b[i] == ',' {
				i = skipJSONWS(b, i+1)
				continue
			}
			if b[i] == ']' {
				return i + 1, true, false
			}
			return i, false, false
		}
	case 't':
		if i+4 <= len(b) && string(b[i:i+4]) == "true" {
			return i + 4, true, false
		}
		return i, false, false
	case 'f':
		if i+5 <= len(b) && string(b[i:i+5]) == "false" {
			return i + 5, true, false
		}
		return i, false, false
	case 'n':
		if i+4 <= len(b) && string(b[i:i+4]) == "null" {
			return i + 4, true, false
		}
		return i, false, false
	default:
		if b[i] == '-' {
			i++
			if i >= len(b) {
				return i, false, false
			}
		}
		if b[i] == '0' {
			i++
			if i < len(b) && b[i] >= '0' && b[i] <= '9' {
				return i, false, false
			}
		} else if b[i] >= '1' && b[i] <= '9' {
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				i++
			}
		} else {
			return i, false, false
		}
		if i < len(b) && b[i] == '.' {
			i++
			fracStart := i
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				i++
			}
			if i == fracStart {
				return i, false, false
			}
		}
		if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
			i++
			if i < len(b) && (b[i] == '+' || b[i] == '-') {
				i++
			}
			expStart := i
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				i++
			}
			if i == expStart {
				return i, false, false
			}
		}
		return i, true, false
	}
}

// scanJSONValueBounds finds the [start, end) slice of one JSON value starting at b[i].
// Plain ASCII JSON values are validated in a single pass; escaped/UTF-8/deeply nested values
// fall back to encoding/json.Valid for full RFC 8259 confirmation.
func scanJSONValueBounds(b []byte, i int) (start, end int, ok bool) {
	i = skipJSONWS(b, i)
	if i >= len(b) {
		return 0, 0, false
	}
	start = i
	if endPos, valid, fallback := validatePlainJSONValue(b, i, 0); valid {
		return start, endPos, true
	} else if !fallback {
		return 0, 0, false
	}
	switch b[i] {
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(b) {
			c := b[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					end = i + 1
					return start, end, json.Valid(b[start:end])
				}
			}
			i++
		}
		return 0, 0, false
	case '"':
		i++
		for i < len(b) {
			c := b[i]
			if c == '\\' {
				i += 2
				continue
			}
			if c == '"' {
				end = i + 1
				return start, end, json.Valid(b[start:end])
			}
			i++
		}
		return 0, 0, false
	default:
		for i < len(b) {
			switch b[i] {
			case ',', '}', ']', ' ', '\t', '\n', '\r':
				end = i
				return start, end, end > start && json.Valid(b[start:end])
			}
			i++
		}
		return start, i, i > start && json.Valid(b[start:i])
	}
}

func decodeInboundEnvelopeFast(b []byte) (env protocol.Envelope, sm protocol.SessionMessage, hasSession bool, ok bool) {
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return env, sm, false, false
	}
	i = skipJSONWS(b, i+1)
	if i >= len(b) || b[i] == '}' {
		return env, sm, false, false
	}
	sawType := false
	sawPayload := false
	for {
		ks, ke, next, sok := scanPlainJSONString(b, i)
		if !sok {
			return env, sm, false, false
		}
		key := b[ks:ke]
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return env, sm, false, false
		}
		i = skipJSONWS(b, i+1)

		switch string(key) {
		case "type":
			vs, ve, vnext, vok := scanPlainJSONString(b, i)
			if !vok {
				return env, sm, false, false
			}
			val := b[vs:ve]
			switch string(val) {
			case string(protocol.EnvelopeSession):
				env.Type = protocol.EnvelopeSession
			case string(protocol.EnvelopePing):
				env.Type = protocol.EnvelopePing
			default:
				return env, sm, false, false
			}
			sawType = true
			i = vnext
		case "timestamp":
			numStart := i
			if i < len(b) && b[i] == '-' {
				i++
			}
			digits := i
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				i++
			}
			if i == digits {
				return env, sm, false, false
			}
			ts, err := strconv.ParseInt(string(b[numStart:i]), 10, 64)
			if err != nil {
				return env, sm, false, false
			}
			env.Timestamp = ts
		case "payload":
			if sawPayload {
				return env, sm, false, false
			}
			var pnext int
			var pok bool
			sm, pnext, pok = decodeSessionPayloadFast(b, i)
			if !pok {
				return env, sm, false, false
			}
			sawPayload = true
			i = pnext
		default:
			return env, sm, false, false
		}

		i = skipJSONWS(b, i)
		if i >= len(b) {
			return env, sm, false, false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			i = skipJSONWS(b, i+1)
			if i != len(b) {
				return env, sm, false, false
			}
			break
		}
		return env, sm, false, false
	}

	if !sawType {
		return env, sm, false, false
	}
	if env.Type == protocol.EnvelopeSession {
		if !sawPayload {
			return env, sm, false, false
		}
		return env, sm, true, true
	}
	// Ping envelope must not carry a payload we misinterpreted.
	if sawPayload {
		return env, sm, false, false
	}
	return env, sm, false, true
}

func internSessionMsgType(b []byte) string {
	switch string(b) {
	case protocol.MsgClientHeartbeat:
		return protocol.MsgClientHeartbeat
	case protocol.MsgRemoteDesktopInput:
		return protocol.MsgRemoteDesktopInput
	case protocol.MsgHubRouteFrame:
		return protocol.MsgHubRouteFrame
	case protocol.MsgFetchTimelineReq:
		return protocol.MsgFetchTimelineReq
	case protocol.MsgTimelineSetSubscriptionReq:
		return protocol.MsgTimelineSetSubscriptionReq
	case protocol.MsgSessionEventsSetSubscriptionReq:
		return protocol.MsgSessionEventsSetSubscriptionReq
	case protocol.MsgUnsubscribeReq:
		return protocol.MsgUnsubscribeReq
	case protocol.MsgDirectoryChangesReq:
		return protocol.MsgDirectoryChangesReq
	case protocol.MsgFileReadReq:
		return protocol.MsgFileReadReq
	case protocol.MsgFileListReq:
		return protocol.MsgFileListReq
	case protocol.MsgCheckoutStatusReq:
		return protocol.MsgCheckoutStatusReq
	case protocol.MsgCheckoutDiffReq:
		return protocol.MsgCheckoutDiffReq
	case protocol.MsgTerminalInputReq:
		return protocol.MsgTerminalInputReq
	case protocol.MsgDaemonStatusReq:
		return protocol.MsgDaemonStatusReq
	default:
		return string(b)
	}
}

func decodeSessionPayloadFast(b []byte, i int) (sm protocol.SessionMessage, next int, ok bool) {
	if i >= len(b) || b[i] != '{' {
		return sm, i, false
	}
	i = skipJSONWS(b, i+1)
	if i >= len(b) {
		return sm, i, false
	}
	if b[i] == '}' {
		return sm, i + 1, true
	}
	for {
		ks, ke, knext, sok := scanPlainJSONString(b, i)
		if !sok {
			return sm, i, false
		}
		key := b[ks:ke]
		i = skipJSONWS(b, knext)
		if i >= len(b) || b[i] != ':' {
			return sm, i, false
		}
		i = skipJSONWS(b, i+1)

		switch string(key) {
		case "type":
			vs, ve, vnext, vok := scanPlainJSONString(b, i)
			if !vok {
				return sm, i, false
			}
			sm.Type = internSessionMsgType(b[vs:ve])
			i = vnext
		case "requestId":
			vs, ve, vnext, vok := scanPlainJSONString(b, i)
			if !vok {
				return sm, i, false
			}
			sm.RequestID = string(b[vs:ve])
			i = vnext
		case "subscriptionId":
			vs, ve, vnext, vok := scanPlainJSONString(b, i)
			if !vok {
				return sm, i, false
			}
			sm.SubscriptionID = string(b[vs:ve])
			i = vnext
		case "error":
			vs, ve, vnext, vok := scanPlainJSONString(b, i)
			if !vok {
				return sm, i, false
			}
			sm.Error = string(b[vs:ve])
			i = vnext
		case "code":
			vs, ve, vnext, vok := scanPlainJSONString(b, i)
			if !vok {
				return sm, i, false
			}
			sm.Code = string(b[vs:ve])
			i = vnext
		case "subscribe":
			if i+4 <= len(b) && string(b[i:i+4]) == "true" {
				sm.Subscribe = true
				i += 4
			} else if i+5 <= len(b) && string(b[i:i+5]) == "false" {
				sm.Subscribe = false
				i += 5
			} else {
				return sm, i, false
			}
		case "data":
			vs, ve, vok := scanJSONValueBounds(b, i)
			if !vok {
				return sm, i, false
			}
			sm.Data = json.RawMessage(b[vs:ve])
			i = ve
		default:
			return sm, i, false
		}

		i = skipJSONWS(b, i)
		if i >= len(b) {
			return sm, i, false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			return sm, i + 1, true
		}
		return sm, i, false
	}
}
