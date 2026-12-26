//go:build !js

package server

import (
	"math/bits"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Operation classification, ported from Paseo's authorization/operation-permissions.ts. A requirement lists alternative permissions: holding any one of them allows the operation. A nil requirement needs no permission. Operations missing from the tables require every permission, so a new RPC stays owner-only until it is classified here.

type permissionRequirement []protocol.DaemonPermission

var (
	reqNone            permissionRequirement = nil
	reqDaemonRead                            = permissionRequirement{protocol.PermDaemonRead}
	reqDaemonManage                          = permissionRequirement{protocol.PermDaemonManage}
	reqTunnelManage                          = permissionRequirement{protocol.PermTunnelManage}
	reqTunnelRead                            = permissionRequirement{protocol.PermDaemonRead, protocol.PermTunnelManage}
	reqAccessManage                          = permissionRequirement{protocol.PermAccessManage}
	reqWorkspaceRead                         = permissionRequirement{protocol.PermWorkspaceRead}
	reqWorkspaceWrite                        = permissionRequirement{protocol.PermWorkspaceWrite}
	reqWorkspaceManage                       = permissionRequirement{protocol.PermWorkspaceManage}
	reqAutomation                            = permissionRequirement{protocol.PermAutomationManage}
	reqReadOrHub                             = permissionRequirement{protocol.PermWorkspaceRead, protocol.PermHubExecute}
	reqWriteOrHub                            = permissionRequirement{protocol.PermWorkspaceWrite, protocol.PermHubExecute}
	reqDaemonReadOrHub                       = permissionRequirement{protocol.PermDaemonRead, protocol.PermHubExecute}
	// Secret operations admit either scope's permission here; handleSecretsRPC then requires the request's own scope's (daemon.* for daemon secrets, workspace.* for project and workspace secrets). Shared MCP servers do the same.
	reqSecretRead   = permissionRequirement{protocol.PermWorkspaceRead, protocol.PermDaemonRead}
	reqSecretManage = permissionRequirement{protocol.PermWorkspaceManage, protocol.PermDaemonManage}
)

var inboundPermissions = map[string]permissionRequirement{
	// Sessions
	protocol.MsgSessionSearchReq:               reqWorkspaceRead,
	protocol.MsgSessionFindByFileReq:           reqWorkspaceRead,
	protocol.MsgSessionFilesReq:                reqWorkspaceRead,
	protocol.MsgSessionQueueRemoveReq:          reqWriteOrHub,
	protocol.MsgSessionQueueReorderReq:         reqWorkspaceWrite,
	protocol.MsgSessionQueueSendNowReq:         reqWriteOrHub,
	protocol.MsgSessionQuestionAnswerReq:       reqWorkspaceWrite,
	protocol.MsgSessionSteerReq:                reqWorkspaceWrite,
	protocol.MsgFetchSessionsReq:               reqReadOrHub,
	protocol.MsgFetchSessionReq:                reqReadOrHub,
	protocol.MsgCreateSessionReq:               reqWriteOrHub,
	protocol.MsgSendSessionMsgReq:              reqWriteOrHub,
	protocol.MsgCreationSubscribeReq:           reqReadOrHub,
	protocol.MsgAbortSessionReq:                reqWorkspaceWrite,
	protocol.MsgUpdateSessionReq:               reqWorkspaceWrite,
	protocol.MsgSessionReloadReq:               reqWorkspaceWrite,
	protocol.MsgSessionUsageLimitSetReq:        reqWriteOrHub,
	protocol.MsgSessionLimitsSetReq:            reqWriteOrHub,
	protocol.MsgSessionCompactReq:              reqWriteOrHub,
	protocol.MsgSessionAutoCompactSetReq:       reqWriteOrHub,
	protocol.MsgSessionPermissionRuleRemoveReq: reqWriteOrHub,
	protocol.MsgSessionLaterAddReq:             reqWriteOrHub,
	protocol.MsgSessionLaterChangeReq:          reqWriteOrHub,
	protocol.MsgSessionSideChatCreateReq:       reqWriteOrHub,
	protocol.MsgSessionGoalSetReq:              reqWriteOrHub,
	protocol.MsgSessionGoalUpdateReq:           reqWriteOrHub,
	protocol.MsgSessionGoalClearReq:            reqWriteOrHub,
	protocol.MsgSessionProgressReportReq:       reqWriteOrHub,
	protocol.MsgSessionMuteSetReq:              reqWriteOrHub,
	protocol.MsgArchiveSessionReq:              reqWriteOrHub,
	protocol.MsgDeleteSessionReq:               reqWorkspaceWrite,
	protocol.MsgRewindSessionReq:               reqWorkspaceWrite,
	protocol.MsgRewindPreviewReq:               reqWorkspaceRead,
	protocol.MsgForkSessionReq:                 reqWorkspaceWrite,
	protocol.MsgWaitForFinishReq:               reqReadOrHub,
	protocol.MsgFetchTimelineReq:               reqReadOrHub,
	protocol.MsgTimelineSetSubscriptionReq:     reqReadOrHub,
	protocol.MsgTimelineListPromptsReq:         reqReadOrHub,
	protocol.MsgPermissionRespReq:              reqWorkspaceWrite,
	protocol.MsgFetchProviderSessionsReq:       reqWorkspaceRead,
	protocol.MsgImportProviderSessionReq:       reqWorkspaceWrite,
	protocol.MsgArenaLaunchReq:                 reqWorkspaceManage,
	protocol.MsgArenaAdoptReq:                  reqWorkspaceManage,
	protocol.MsgArenaCheckReq:                  reqWorkspaceWrite,
	protocol.MsgArenaStandingsReq:              reqWorkspaceRead,
	protocol.MsgClearSessionAttentionReq:       reqWorkspaceWrite,
	// Moving a session creates a workspace and session on the destination and leaves the source read-only, so starting or canceling one needs workspace.manage, like creating a workspace. The destination's preflight reads its projects; its import creates a worktree, maybe a cloned project, and a session.
	protocol.MsgSessionMoveEstimateReq:    reqWorkspaceRead,
	protocol.MsgSessionMoveStartReq:       reqWorkspaceManage,
	protocol.MsgSessionMoveCancelReq:      reqWorkspaceManage,
	protocol.MsgSessionMoveListReq:        reqWorkspaceRead,
	protocol.MsgSessionImportPreflightReq: reqWorkspaceRead,
	protocol.MsgSessionImportReq:          reqWorkspaceManage,
	// Reading another session's conversation runs a model over it but changes nothing; a reference to another host also needs an owner session (handleSessionReadRPC).
	protocol.MsgSessionReadReq:     reqWorkspaceRead,
	protocol.MsgSessionActivityReq: reqWorkspaceRead,
	protocol.MsgSessionBriefReq:    reqWorkspaceRead,
	// Mirroring a connected host's workspace rewrites a local checkout, so starting, pausing (resuming applies again) and stopping (which may restore a branch) need workspace.manage. The source serves its packages and change subscriptions to readers.
	protocol.MsgMirrorStartReq:                reqWorkspaceManage,
	protocol.MsgMirrorPauseReq:                reqWorkspaceManage,
	protocol.MsgMirrorStopReq:                 reqWorkspaceManage,
	protocol.MsgMirrorListReq:                 reqWorkspaceRead,
	protocol.MsgWorkspaceMirrorPackageReq:     reqWorkspaceRead,
	protocol.MsgWorkspaceMirrorUnsubscribeReq: reqWorkspaceRead,

	// Background work and provider subagents
	protocol.MsgBackgroundWorkListReq:       reqReadOrHub,
	protocol.MsgAgentWorkerReq:              reqWorkspaceRead,
	protocol.MsgBackgroundWorkStopReq:       reqWorkspaceWrite,
	protocol.MsgProviderSubagentsListReq:    reqReadOrHub,
	protocol.MsgProviderSubagentTimelineReq: reqReadOrHub,
	protocol.MsgProviderSubagentsDismissReq: reqWorkspaceWrite,
	protocol.MsgSessionDetachReq:            reqWorkspaceWrite,
	// Swarms show titles and errors of sessions, so whoever lists sessions reads them.
	protocol.MsgSwarmStatusReq:              reqReadOrHub,
	protocol.MsgSwarmEventsReq:              reqReadOrHub,
	protocol.MsgArchiveFinishedSubagentsReq: reqWriteOrHub,

	// Profiles, skills, providers
	protocol.MsgProfileListReq:              reqDaemonRead,
	protocol.MsgProfileSaveReq:              reqDaemonManage,
	protocol.MsgProfileDeleteReq:            reqDaemonManage,
	protocol.MsgSkillListReq:                reqDaemonRead,
	protocol.MsgAgentSkillsStatusReq:        reqDaemonRead,
	protocol.MsgAgentSkillsSaveReq:          reqDaemonManage,
	protocol.MsgAgentSkillsReconcileReq:     reqDaemonManage,
	protocol.MsgAgentSkillsUninstallReq:     reqDaemonManage,
	protocol.MsgRepositorySkillListReq:      reqDaemonRead,
	protocol.MsgRepositorySkillReviewReq:    reqDaemonManage,
	protocol.MsgRepositorySkillAddReq:       reqDaemonManage,
	protocol.MsgRepositorySkillRemoveReq:    reqDaemonManage,
	protocol.MsgProviderCheckUpdatesReq:     reqDaemonRead,
	protocol.MsgProviderInstallReq:          reqDaemonManage,
	protocol.MsgProviderVerifyReq:           reqDaemonManage,
	protocol.MsgSessionPreferencesGetReq:    reqDaemonRead,
	protocol.MsgSessionPreferencesUpdateReq: reqDaemonManage,
	protocol.MsgProvidersListReq:            reqDaemonReadOrHub,
	protocol.MsgProviderRefreshReq:          reqDaemonRead,
	protocol.MsgProviderDiagnosticReq:       reqDaemonRead,
	protocol.MsgProviderUpdateCheckReq:      reqDaemonRead,
	protocol.MsgProviderUpdateReq:           reqDaemonManage,
	protocol.MsgProviderCommandsReq:         reqDaemonRead,
	protocol.MsgACPCatalogListReq:           reqDaemonRead,
	protocol.MsgACPCatalogAddReq:            reqDaemonManage,
	protocol.MsgProviderAccountAddReq:       reqDaemonManage,
	protocol.MsgListCommandsReq:             reqDaemonRead,
	protocol.MsgUsageSnapshotReq:            reqDaemonRead,
	protocol.MsgUsageHistoryReq:             reqDaemonRead,

	// Forge, git, worktrees, checkout
	protocol.MsgForgePRListReq:            reqWorkspaceRead,
	protocol.MsgForgePRChecksReq:          reqWorkspaceRead,
	protocol.MsgForgeRepoSearchReq:        reqWorkspaceRead,
	protocol.MsgForgeIssueListReq:         reqWorkspaceRead,
	protocol.MsgForgeInfoReq:              reqWorkspaceRead,
	protocol.MsgForgeAccountsReq:          reqWorkspaceRead,
	protocol.MsgForgeSearchReq:            reqWorkspaceRead,
	protocol.MsgForgeItemReq:              reqWorkspaceRead,
	protocol.MsgForgeAutoMergeReq:         reqWorkspaceWrite,
	protocol.MsgForgePRThreadReplyReq:     reqWorkspaceWrite,
	protocol.MsgForgePRThreadResolveReq:   reqWorkspaceWrite,
	protocol.MsgForgePRReviewSubmitReq:    reqWorkspaceWrite,
	protocol.MsgSessionPRRefListReq:       reqWorkspaceRead,
	protocol.MsgLinearIssueListReq:        reqWorkspaceRead,
	protocol.MsgJiraIssueListReq:          reqWorkspaceRead,
	protocol.MsgGitCloneReq:               reqWorkspaceManage,
	protocol.MsgWorktreeListReq:           reqWorkspaceRead,
	protocol.MsgWorktreeCreateReq:         reqWorkspaceManage,
	protocol.MsgWorktreeRemoveReq:         reqWorkspaceManage,
	protocol.MsgWorktreeArchiveReq:        reqWorkspaceManage,
	protocol.MsgWorkspaceTrustReq:         reqWorkspaceManage,
	protocol.MsgForgePRTimelineReq:        reqWorkspaceRead,
	protocol.MsgChangeRequestSubscribeReq: reqWorkspaceWrite,
	protocol.MsgChangeRequestUnsubReq:     reqWorkspaceWrite,
	protocol.MsgChangeRequestWatchListReq: reqWorkspaceRead,
	protocol.MsgSessionLockListReq:        reqWorkspaceRead,
	protocol.MsgSessionLockAcquireReq:     reqWorkspaceWrite,
	protocol.MsgSessionLockReleaseReq:     reqWorkspaceWrite,
	protocol.MsgCheckoutStatusReq:         reqWorkspaceRead,
	protocol.MsgCheckoutDiffReq:           reqWorkspaceRead,
	protocol.MsgCheckoutDiffRankReq:       reqWorkspaceRead, // reads paths and stats; the metadata model it may ask runs read-only
	protocol.MsgCheckoutCommitsReq:        reqWorkspaceRead,
	protocol.MsgCheckoutBranchesReq:       reqWorkspaceRead,
	protocol.MsgFolderRepositoriesReq:     reqWorkspaceRead,
	protocol.MsgCheckoutSwitchReq:         reqWorkspaceWrite,
	protocol.MsgCheckoutStageReq:          reqWorkspaceWrite,
	protocol.MsgCheckoutUnstageReq:        reqWorkspaceWrite,
	protocol.MsgCheckoutDiscardReq:        reqWorkspaceWrite,
	protocol.MsgCheckoutCommitReq:         reqWorkspaceWrite,
	protocol.MsgCheckoutPushReq:           reqWorkspaceWrite,
	protocol.MsgCheckoutPullReq:           reqWorkspaceWrite,
	protocol.MsgCheckoutFetchUpstreamReq:  reqWorkspaceWrite,
	protocol.MsgCheckoutStashReq:          reqWorkspaceWrite,
	protocol.MsgCheckoutPRCreateReq:       reqWorkspaceWrite,
	protocol.MsgCheckoutPRMergeReq:        reqWorkspaceWrite,
	// Drafting commit and PR text runs a provider model over the checkout, so it needs the same permission as committing and opening the PR.
	protocol.MsgMetadataCommitMessageReq: reqWorkspaceWrite,
	protocol.MsgMetadataPullRequestReq:   reqWorkspaceWrite,
	// Improving a prompt costs what a short message to a session does.
	protocol.MsgMetadataImprovePromptReq: reqWorkspaceWrite,
	// A translation runs the metadata model too, and costs what a short message to the session does.
	protocol.MsgMetadataTranslateReq: reqWorkspaceWrite,
	// So do suggested replies.
	protocol.MsgMetadataSuggestRepliesReq: reqWorkspaceWrite,
	// Regenerating a title runs the metadata model over the first prompt and renames the session (as update_session does) or the workspace (as workspace rename does, so it needs the same workspace.manage).
	protocol.MsgSessionTitleRegenerateReq:   reqWorkspaceWrite,
	protocol.MsgWorkspaceTitleRegenerateReq: reqWorkspaceManage,

	protocol.MsgSessionRuleProposalResolveReq: reqWorkspaceWrite,
	// Rules steer later sessions of everybody: those of a project need workspace.manage, and authorizeRule asks for daemon.manage for those of the whole host.
	protocol.MsgRuleListReq:   reqWorkspaceRead,
	protocol.MsgRuleSaveReq:   reqWorkspaceManage,
	protocol.MsgRuleDeleteReq: reqWorkspaceManage,

	protocol.MsgCheckoutMergeToBaseReq:     reqWorkspaceWrite,
	protocol.MsgCheckoutMergeFromBaseReq:   reqWorkspaceWrite,
	protocol.MsgCheckoutRenameBranchReq:    reqWorkspaceWrite,
	protocol.MsgCheckoutSetAutoMergeReq:    reqWorkspaceWrite,
	protocol.MsgValidateBranchReq:          reqWorkspaceRead,
	protocol.MsgCheckoutCommitDiffReq:      reqWorkspaceRead,
	protocol.MsgCheckoutCommitFileDiffReq:  reqWorkspaceRead,
	protocol.MsgCheckoutDiffSubscribeReq:   reqWorkspaceRead,
	protocol.MsgCheckoutDiffUnsubscribeReq: reqWorkspaceRead,
	protocol.MsgCheckoutCheckDetailsReq:    reqWorkspaceRead,
	protocol.MsgPullRequestTimelineReq:     reqWorkspaceRead,
	protocol.MsgWorkspaceSetBaseBranchReq:  reqWorkspaceManage,
	// Diff review notes are part of reviewing the workspace's changes: reading them needs workspace.read, writing, resolving and marking them sent workspace.write.
	protocol.MsgReviewNoteListReq:     reqWorkspaceRead,
	protocol.MsgReviewNoteUpsertReq:   reqWorkspaceWrite,
	protocol.MsgReviewNoteDeleteReq:   reqWorkspaceWrite,
	protocol.MsgReviewNoteResolveReq:  reqWorkspaceWrite,
	protocol.MsgReviewNoteMarkSentReq: reqWorkspaceWrite,
	// Kanban boards plan work on workspaces: reading boards and cards needs workspace.read, editing and moving them, sending a card back and accepting it workspace.write. Starting a card creates a workspace and session, so it needs workspace.manage like workspace.create; auto-run starts cards unattended, so turning it on needs automation.manage.
	protocol.MsgBoardListReq:         reqWorkspaceRead,
	protocol.MsgBoardCardListReq:     reqWorkspaceRead,
	protocol.MsgBoardUpsertReq:       reqWorkspaceWrite,
	protocol.MsgBoardDeleteReq:       reqWorkspaceWrite,
	protocol.MsgBoardCardUpsertReq:   reqWorkspaceWrite,
	protocol.MsgBoardCardDeleteReq:   reqWorkspaceWrite,
	protocol.MsgBoardCardMoveReq:     reqWorkspaceWrite,
	protocol.MsgBoardCardSendBackReq: reqWorkspaceWrite,
	protocol.MsgBoardCardAcceptReq:   reqWorkspaceWrite,
	protocol.MsgBoardCardStartReq:    reqWorkspaceManage,
	protocol.MsgBoardAutoRunSetReq:   reqAutomation,
	protocol.MsgBoardProjectListReq:  reqWorkspaceRead,
	protocol.MsgBoardProjectSetReq:   reqWorkspaceWrite,
	protocol.MsgBoardProjectSyncReq:  reqWorkspaceWrite,
	protocol.MsgBoardProjectAddReq:   reqWorkspaceWrite,
	protocol.MsgBoardIssuesSetReq:    reqWorkspaceWrite,
	protocol.MsgBoardIssuesSyncReq:   reqWorkspaceWrite,
	protocol.MsgBoardIssueOpenReq:    reqWorkspaceWrite,
	// Review session runs: starting one, sending its findings and dismissing it (which archives the reviewer) act on sessions.
	protocol.MsgReviewRunReq:    reqWriteOrHub,
	protocol.MsgReviewListReq:   reqWorkspaceRead,
	protocol.MsgReviewChecksReq: reqWorkspaceRead,
	protocol.MsgReviewSendReq:   reqWriteOrHub,
	protocol.MsgReviewAckReq:    reqWriteOrHub,
	// Saved prompts: listing and rendering need workspace.read and running one workspace.write, as sending a message does. The daemon library is host-wide and its copies shadow the built-in prompts the owner's Ship and Review actions run, so editing it needs daemon.manage.
	protocol.MsgPromptListReq:   reqWorkspaceRead,
	protocol.MsgPromptRenderReq: reqWorkspaceRead,
	protocol.MsgPromptRunReq:    reqWriteOrHub,
	protocol.MsgPromptUpsertReq: reqDaemonManage,
	protocol.MsgPromptDeleteReq: reqDaemonManage,
	// Ship and Restack send a prompt to the workspace's session, as a message does, and settling a restack resets the workspace's own branch to the head it had before, so all three need workspace.write.
	protocol.MsgWorkspaceShipReq:           reqWorkspaceWrite,
	protocol.MsgWorkspaceRestackReq:        reqWorkspaceWrite,
	protocol.MsgWorkspaceRestackResolveReq: reqWorkspaceWrite,

	// Plugins
	protocol.MsgPluginSettingsGetReq:     reqDaemonManage,
	protocol.MsgPluginSettingsSetReq:     reqDaemonManage,
	protocol.MsgPluginInvokeReq:          reqDaemonManage,
	protocol.MsgPluginExecCommandReq:     reqDaemonManage,
	protocol.MsgPluginListReq:            reqDaemonManage,
	protocol.MsgPluginInstallReq:         reqDaemonManage,
	protocol.MsgPluginToggleReq:          reqDaemonManage,
	protocol.MsgPluginRemoveReq:          reqDaemonManage,
	protocol.MsgPluginLogsReq:            reqDaemonManage,
	protocol.MsgPluginReloadReq:          reqDaemonManage,
	protocol.MsgPluginSourceInstallReq:   reqDaemonManage,
	protocol.MsgPluginUpdatePreviewReq:   reqDaemonManage,
	protocol.MsgPluginUpdateApplyReq:     reqDaemonManage,
	protocol.MsgPluginRPCSubscribeReq:    reqDaemonManage,
	protocol.MsgPluginRPCUnsubscribeReq:  reqDaemonManage,
	protocol.MsgPluginGlobalSetReq:       reqDaemonManage,
	protocol.MsgSessionTimelineAppendReq: reqDaemonManage,

	// Automation
	protocol.MsgWorkflowListReq:        reqAutomation,
	protocol.MsgWorkflowSaveReq:        reqAutomation,
	protocol.MsgWorkflowDeleteReq:      reqAutomation,
	protocol.MsgWorkflowRunReq:         reqAutomation,
	protocol.MsgWorkflowRunsReq:        reqAutomation,
	protocol.MsgWorkflowCancelReq:      reqAutomation,
	protocol.MsgWorkflowGateResolveReq: reqAutomation,
	protocol.MsgScheduleListReq:        reqAutomation,
	protocol.MsgScheduleCreateReq:      reqAutomation,
	protocol.MsgScheduleUpdateReq:      reqAutomation,
	protocol.MsgScheduleDeleteReq:      reqAutomation,
	protocol.MsgScheduleRunOnceReq:     reqAutomation,
	protocol.MsgScheduleLoopStartReq:   reqAutomation,
	protocol.MsgScheduleLoopStopReq:    reqAutomation,
	protocol.MsgScheduleLogsReq:        reqAutomation,
	protocol.MsgScheduleRuntimeReq:     reqAutomation,
	protocol.MsgScheduleHooksReq:       reqAutomation,
	protocol.MsgScheduleHookSecretReq:  reqAutomation,
	protocol.MsgScheduleHookLogReq:     reqAutomation,
	protocol.MsgScheduleHookTestReq:    reqAutomation,

	// Tunnels, hub, connected hosts
	protocol.MsgTunnelStatusReq: reqTunnelRead,
	protocol.MsgTunnelStartReq:  reqTunnelManage,
	protocol.MsgTunnelStopReq:   reqTunnelManage,
	protocol.MsgHubHostsReq:     reqDaemonRead,
	protocol.MsgHubAddHostReq:   reqTunnelManage,
	protocol.MsgHubRemoveReq:    reqTunnelManage,
	protocol.MsgHubProbeReq:     reqTunnelManage,
	// Routes act on a linked daemon with this daemon's link credential, so they need daemon.manage.
	protocol.MsgHubUpdateHostReq:       reqTunnelManage,
	protocol.MsgHubFleetSyncReq:        reqTunnelManage,
	protocol.MsgHubRouteOpenReq:        reqDaemonManage,
	protocol.MsgHubRouteFrame:          reqDaemonManage,
	protocol.MsgHubRouteCloseReq:       reqDaemonManage,
	protocol.MsgHubRouteCallReq:        reqDaemonManage,
	protocol.MsgTunnelProvidersReq:     reqTunnelRead,
	protocol.MsgTunnelExposuresReq:     reqTunnelRead,
	protocol.MsgTunnelExposureOpenReq:  reqTunnelManage,
	protocol.MsgTunnelExposureCloseReq: reqTunnelManage,
	protocol.MsgScriptTunnelOpenReq:    reqTunnelManage,
	protocol.MsgScriptTunnelCloseReq:   reqTunnelManage,
	protocol.MsgNetTunnelTicketReq:     reqTunnelManage,

	// Directory sync, push, speech, browser
	protocol.MsgDirSyncReq:          reqWorkspaceWrite,
	protocol.MsgDirSyncManifestReq:  reqWorkspaceRead,
	protocol.MsgDirSyncReadReq:      reqWorkspaceRead,
	protocol.MsgDirSyncApplyReq:     reqWorkspaceWrite,
	protocol.MsgPushRegisterReq:     reqWorkspaceRead,
	protocol.MsgPushUnregisterReq:   reqWorkspaceRead,
	protocol.MsgPushListReq:         reqDaemonRead,
	protocol.MsgPushTestReq:         reqWorkspaceRead,
	protocol.MsgSpeechStatusReq:     reqDaemonRead,
	protocol.MsgSpeechTranscribeReq: reqWorkspaceWrite,
	protocol.MsgSpeechSynthesizeReq: reqWorkspaceWrite,
	// Streaming dictation, local speech models and the voice assistant session.
	protocol.MsgDictationStartReq:            reqWorkspaceWrite,
	protocol.MsgDictationChunk:               reqWorkspaceWrite,
	protocol.MsgDictationFinishReq:           reqWorkspaceWrite,
	protocol.MsgDictationCancel:              reqWorkspaceWrite,
	protocol.MsgSpeechLocalModelsListReq:     reqDaemonRead,
	protocol.MsgSpeechLocalModelsDownloadReq: reqDaemonManage,
	protocol.MsgSpeechLocalModelsDeleteReq:   reqDaemonManage,
	protocol.MsgVoiceSessionEnsureReq:        reqWorkspaceWrite,
	protocol.MsgBrowserResultReq:             reqWorkspaceWrite,
	// Browser hosts receive session browser_* commands and return their results.
	protocol.MsgBrowserHostRegisterReq:     reqWorkspaceWrite,
	protocol.MsgBrowserAutomationResultReq: reqWorkspaceWrite,

	// Projects, workspaces, labels
	protocol.MsgProjectListReq:              reqReadOrHub,
	protocol.MsgProjectIconReq:              reqReadOrHub,
	protocol.MsgProjectCreateReq:            reqWorkspaceManage,
	protocol.MsgProjectRenameReq:            reqWorkspaceManage,
	protocol.MsgProjectUpdateReq:            reqWorkspaceManage,
	protocol.MsgProjectRemoveReq:            reqWorkspaceManage,
	protocol.MsgProjectSuggestReq:           reqWorkspaceRead,
	protocol.MsgProjectCreateDirReq:         reqWorkspaceManage,
	protocol.MsgFetchWorkspacesReq:          reqReadOrHub,
	protocol.MsgCreateWorkspaceReq:          reqWorkspaceManage,
	protocol.MsgCreateDemoWorkspaceReq:      reqWorkspaceManage,
	protocol.MsgRenameWorkspaceReq:          reqWorkspaceManage,
	protocol.MsgPinWorkspaceReq:             reqWorkspaceManage,
	protocol.MsgArchiveWorkspaceReq:         reqWorkspaceManage,
	protocol.MsgUndoArchiveReq:              reqWorkspaceManage,
	protocol.MsgWorkspaceBoardStatusReq:     reqWorkspaceWrite,
	protocol.MsgWorkspaceClearAttentionReq:  reqWorkspaceWrite,
	protocol.MsgWorkspaceMarkUnreadReq:      reqWorkspaceWrite,
	protocol.MsgWorkspaceSnoozeReq:          reqWorkspaceWrite,
	protocol.MsgWorkspaceStatusSetReq:       reqWorkspaceWrite,
	protocol.MsgWorkspaceMuteSetReq:         reqWorkspaceWrite,
	protocol.MsgWorkspaceColorSetReq:        reqWorkspaceWrite,
	protocol.MsgWorkspaceLabelsEditReq:      reqWorkspaceWrite,
	protocol.MsgWorkspaceEnvGetReq:          reqWorkspaceRead,
	protocol.MsgWorkspaceEnvSetReq:          reqWorkspaceWrite,
	protocol.MsgSecretListReq:               reqSecretRead,
	protocol.MsgSecretSetReq:                reqSecretManage,
	protocol.MsgSecretDeleteReq:             reqSecretManage,
	protocol.MsgMcpServerListReq:            reqSecretRead,
	protocol.MsgMcpServerSetReq:             reqSecretManage,
	protocol.MsgMcpServerDeleteReq:          reqSecretManage,
	protocol.MsgMcpServerTestReq:            reqSecretManage,
	protocol.MsgMcpSignInStartReq:           reqSecretManage,
	protocol.MsgMcpSignInFinishReq:          reqSecretManage,
	protocol.MsgMcpSignOutReq:               reqSecretManage,
	protocol.MsgMcpDirectorySearchReq:       reqSecretManage,
	protocol.MsgWorkspaceSetupRunReq:        reqWorkspaceManage,
	protocol.MsgWorkspaceSetupStatusReq:     reqWorkspaceRead,
	protocol.MsgWorkspaceRecoveryInspectReq: reqWorkspaceRead,
	protocol.MsgWorkspaceArchiveInspectReq:  reqWorkspaceRead,
	protocol.MsgWorkspaceRecoveryRestoreReq: reqWorkspaceManage,
	protocol.MsgPortsListReq:                reqWorkspaceRead,
	protocol.MsgLabelListReq:                reqWorkspaceRead,
	protocol.MsgLabelAssignReq:              reqWorkspaceManage,
	protocol.MsgLabelUpdateReq:              reqWorkspaceManage,
	protocol.MsgLabelDeleteReq:              reqWorkspaceManage,

	// Workspace cleanup and disk usage
	protocol.MsgWorkspaceCleanupPreviewReq:        reqWorkspaceRead,
	protocol.MsgWorkspaceCleanupReportReq:         reqWorkspaceRead,
	protocol.MsgWorkspaceCleanupRunReq:            reqWorkspaceManage,
	protocol.MsgWorkspaceCleanupDeleteBranchesReq: reqWorkspaceManage,
	protocol.MsgWorkspaceSpaceScanReq:             reqWorkspaceRead,

	// Files, terminals, scripts
	protocol.MsgFileListReq:           reqWorkspaceRead,
	protocol.MsgFileReadReq:           reqWorkspaceRead,
	protocol.MsgFileWriteReq:          reqWorkspaceWrite,
	protocol.MsgFileDeleteReq:         reqWorkspaceWrite,
	protocol.MsgFileRestoreReq:        reqWorkspaceWrite,
	protocol.MsgFileRenameReq:         reqWorkspaceWrite,
	protocol.MsgFileVersionReq:        reqWorkspaceRead,
	protocol.MsgFileSaveReq:           reqWorkspaceWrite,
	protocol.MsgCanvasWatchReq:        reqWorkspaceRead,
	protocol.MsgCanvasUnwatchReq:      reqWorkspaceRead,
	protocol.MsgFileSubscribeReq:      reqWorkspaceRead,
	protocol.MsgFileUnsubscribeReq:    reqWorkspaceRead,
	protocol.MsgFileEntryCreateReq:    reqWorkspaceWrite,
	protocol.MsgFileEntryDuplicateReq: reqWorkspaceWrite,
	protocol.MsgFileSearchReq:         reqWorkspaceRead,
	protocol.MsgFileContentSearchReq:  reqWorkspaceRead,
	protocol.MsgDirectoryChangesReq:   reqWorkspaceRead,
	protocol.MsgDirSuggestReq:         reqWorkspaceRead,
	protocol.MsgTerminalListReq:       reqWorkspaceRead,
	protocol.MsgTerminalCreateReq:     reqWorkspaceWrite,
	protocol.MsgTerminalAttachReq:     reqWorkspaceRead,
	protocol.MsgTerminalKillReq:       reqWorkspaceWrite,
	protocol.MsgTerminalCaptureReq:    reqWorkspaceRead,
	protocol.MsgTerminalRenameReq:     reqWorkspaceWrite,
	protocol.MsgTerminalInputReq:      reqWorkspaceWrite,
	protocol.MsgTerminalFocusReq:      reqWorkspaceRead,
	protocol.MsgTerminalRunningReq:    reqWorkspaceRead,
	protocol.MsgScriptListReq:         reqWorkspaceRead,
	protocol.MsgScriptRunningReq:      reqWorkspaceRead,
	protocol.MsgScriptOutputReq:       reqWorkspaceRead,
	protocol.MsgScriptStartReq:        reqWorkspaceWrite,
	protocol.MsgScriptStopReq:         reqWorkspaceWrite,
	protocol.MsgGitHostRunReq:         reqWorkspaceWrite,
	protocol.MsgGitHostReadReq:        reqWorkspaceWrite,
	protocol.MsgGitHostCancelReq:      reqWorkspaceWrite,
	protocol.MsgGitHostFileReq:        reqWorkspaceWrite,
	protocol.MsgDeployProjectReq:      reqWorkspaceWrite,
	protocol.MsgDeployStatusReq:       reqWorkspaceWrite,
	protocol.MsgDeployReleasesReq:     reqWorkspaceWrite,
	protocol.MsgDeployPlanReq:         reqWorkspaceWrite,
	protocol.MsgDeployApplyReq:        reqWorkspaceWrite,
	protocol.MsgDeployLogsReq:         reqWorkspaceWrite,
	protocol.MsgDeployReadReq:         reqWorkspaceWrite,
	protocol.MsgDeployCancelReq:       reqWorkspaceWrite,
	protocol.MsgDeployAppliesReq:      reqWorkspaceWrite,
	protocol.MsgDeployFollowReq:       reqWorkspaceWrite,

	// Daemon and access
	protocol.MsgDaemonStatusReq:                 reqDaemonRead,
	protocol.MsgDaemonConfigGetReq:              reqDaemonRead,
	protocol.MsgDaemonConfigSetReq:              reqDaemonManage,
	protocol.MsgTailnetReq:                      reqAccessManage,
	protocol.MsgDaemonPairingReq:                reqAccessManage,
	protocol.MsgDaemonReloadReq:                 reqDaemonManage,
	protocol.MsgRestartServerReq:                reqDaemonManage,
	protocol.MsgShutdownServerReq:               reqDaemonManage,
	protocol.MsgDiagnosticsReq:                  reqDaemonRead,
	protocol.MsgProxyTestReq:                    reqDaemonManage,
	protocol.MsgGCRunReq:                        reqDaemonManage,
	protocol.MsgMachineStatusReq:                reqDaemonRead,
	protocol.MsgResourcesSnapshotReq:            reqDaemonRead,
	protocol.MsgResourcesEndReq:                 reqWorkspaceWrite,
	protocol.MsgRemoteDesktopStatusReq:          reqDaemonRead,
	protocol.MsgRemoteDesktopPermissionsReq:     reqDaemonManage,
	protocol.MsgRemoteDesktopStartReq:           reqDaemonManage,
	protocol.MsgRemoteDesktopStopReq:            reqDaemonManage,
	protocol.MsgRemoteDesktopInput:              reqDaemonManage,
	protocol.MsgRemoteDesktopVideoReq:           reqDaemonManage,
	protocol.MsgDaemonLogsReq:                   reqDaemonRead,
	protocol.MsgKeepAwakeGetReq:                 reqDaemonRead,
	protocol.MsgStorageUsageReq:                 reqDaemonRead,
	protocol.MsgStorageTidyReq:                  reqDaemonManage,
	protocol.MsgKeepAwakeSetReq:                 reqDaemonManage,
	protocol.MsgDaemonBusyReq:                   reqDaemonRead,
	protocol.MsgClusterStatusReq:                reqDaemonRead,
	protocol.MsgHostLoadReq:                     reqDaemonRead,
	protocol.MsgPlacementStatusReq:              reqDaemonRead,
	protocol.MsgCloudStatusReq:                  reqDaemonRead,
	protocol.MsgCloudActivityReq:                reqDaemonRead,
	protocol.MsgCloudLoginReq:                   reqDaemonManage,
	protocol.MsgCloudLogoutReq:                  reqDaemonManage,
	protocol.MsgCloudQuoteReq:                   reqDaemonManage,
	protocol.MsgCloudApproveReq:                 reqDaemonManage,
	protocol.MsgCloudDestroyReq:                 reqDaemonManage,
	protocol.MsgHostReserveReq:                  reqWorkspaceManage,
	protocol.MsgControlWatchReq:                 reqWorkspaceRead,
	protocol.MsgControlSessionsReq:              reqWorkspaceRead,
	protocol.MsgControlHostReq:                  reqDaemonRead,
	protocol.MsgControlStatusReq:                reqDaemonRead,
	protocol.MsgControlTaskRegisterReq:          reqWorkspaceManage,
	protocol.MsgControlDigestReq:                reqDaemonRead,
	protocol.MsgControlTestReq:                  reqDaemonManage,
	protocol.MsgControlPagesReq:                 reqDaemonRead,
	protocol.MsgControlLinkCreateReq:            reqAccessManage,
	protocol.MsgTaskListReq:                     reqDaemonRead,
	protocol.MsgTaskGetReq:                      reqDaemonRead,
	protocol.MsgTaskAcceptReq:                   reqWorkspaceManage,
	protocol.MsgTaskSyncReq:                     reqWorkspaceRead,
	protocol.MsgClusterActionReq:                reqDaemonManage,
	protocol.MsgDaemonPrepareRestartReq:         reqDaemonManage,
	protocol.MsgDaemonPrepareRestartCancelReq:   reqDaemonManage,
	protocol.MsgUnsubscribeReq:                  reqNone,
	protocol.MsgSessionEventsSetSubscriptionReq: reqNone,
	protocol.MsgClientHeartbeat:                 reqWorkspaceRead,
	protocol.MsgDaemonClientsListReq:            reqAccessManage,
	protocol.MsgDaemonClientKickReq:             reqAccessManage,
	protocol.MsgAccessPrincipalsListReq:         reqAccessManage,
	protocol.MsgAccessPrincipalUpdateReq:        reqAccessManage,
	protocol.MsgAccessPrincipalRevokeReq:        reqAccessManage,
	protocol.MsgAccessInvitesListReq:            reqAccessManage,
	protocol.MsgAccessInviteCreateReq:           reqAccessManage,
	protocol.MsgAccessInviteRevokeReq:           reqAccessManage,
	protocol.MsgAccessMCPClientCreateReq:        reqAccessManage,

	// Orca Bots
	protocol.MsgBotListReq:               reqWorkspaceRead,
	protocol.MsgBotGetReq:                reqWorkspaceRead,
	protocol.MsgBotCreateReq:             reqWorkspaceWrite,
	protocol.MsgBotUpdateReq:             reqWorkspaceWrite,
	protocol.MsgBotDeleteReq:             reqWorkspaceManage,
	protocol.MsgBotSetPrimaryReq:         reqWorkspaceWrite,
	protocol.MsgBotTemplatesReq:          reqWorkspaceRead,
	protocol.MsgBotChatReq:               reqWorkspaceWrite,
	protocol.MsgStudioPackageReq:         reqWorkspaceManage,
	protocol.MsgStudioLimitsReq:          reqDaemonManage,
	protocol.MsgStudioProfileReq:         reqDaemonManage,
	protocol.MsgStudioOperationsReq:      reqWorkspaceRead,
	protocol.MsgStudioReportsReq:         reqWorkspaceRead,
	protocol.MsgStudioStaffReq:           reqWorkspaceRead,
	protocol.MsgStudioEmployReq:          reqWorkspaceWrite,
	protocol.MsgStudioControlReq:         reqWorkspaceWrite,
	protocol.MsgStudioOrderReq:           reqWorkspaceWrite,
	protocol.MsgBotWorkerSpawnReq:        reqWorkspaceWrite,
	protocol.MsgBotMemoryGetReq:          reqWorkspaceRead,
	protocol.MsgBotSoulSetReq:            reqWorkspaceWrite,
	protocol.MsgBotMemorySetReq:          reqWorkspaceWrite,
	protocol.MsgBotMemoryTopicSetReq:     reqWorkspaceWrite,
	protocol.MsgBotSkillSetReq:           reqWorkspaceWrite,
	protocol.MsgBotMemoryUpkeepReq:       reqWorkspaceWrite,
	protocol.MsgBotMemoryUndoReq:         reqWorkspaceWrite,
	protocol.MsgBotItemListReq:           reqWorkspaceRead,
	protocol.MsgBotItemUpsertReq:         reqWorkspaceWrite,
	protocol.MsgBotItemReplyReq:          reqWorkspaceWrite,
	protocol.MsgBotItemReassignReq:       reqWorkspaceWrite,
	protocol.MsgBotItemDeleteReq:         reqWorkspaceWrite,
	protocol.MsgBotLookAroundReq:         reqWorkspaceRead,
	protocol.MsgBotSuggestionListReq:     reqWorkspaceRead,
	protocol.MsgBotSuggestionAcceptReq:   reqWorkspaceWrite,
	protocol.MsgBotSuggestionDismissReq:  reqWorkspaceWrite,
	protocol.MsgBotGroupListReq:          reqWorkspaceRead,
	protocol.MsgBotGroupUpsertReq:        reqWorkspaceWrite,
	protocol.MsgBotGroupDeleteReq:        reqWorkspaceManage,
	protocol.MsgBotGroupMessagesReq:      reqWorkspaceRead,
	protocol.MsgBotGroupSendReq:          reqWorkspaceWrite,
	protocol.MsgBotGroupStopReq:          reqWorkspaceWrite,
	protocol.MsgBotGroupClearReq:         reqWorkspaceWrite,
	protocol.MsgBotGroupContinueReq:      reqWorkspaceWrite,
	protocol.MsgBotGroupMemoryGetReq:     reqWorkspaceRead,
	protocol.MsgBotGroupMemorySetReq:     reqWorkspaceWrite,
	protocol.MsgBotGroupFileWriteReq:     reqWorkspaceWrite,
	protocol.MsgBotGroupFileDeleteReq:    reqWorkspaceWrite,
	protocol.MsgBotAccessListReq:         reqAccessManage,
	protocol.MsgBotAccessAddReq:          reqAccessManage,
	protocol.MsgBotAccessRemoveReq:       reqAccessManage,
	protocol.MsgBotAccessOwnerOnlyReq:    reqAccessManage,
	protocol.MsgBotConnectorListReq:      reqWorkspaceRead,
	protocol.MsgBotConnectorUpsertReq:    reqAutomation,
	protocol.MsgBotConnectorRotateKeyReq: reqAccessManage,
	protocol.MsgBotConnectorDeleteReq:    reqAutomation,
	protocol.MsgBotImportScanReq:         reqWorkspaceRead,
	protocol.MsgBotImportApplyReq:        reqWorkspaceManage,

	// Kiln 3D workshop
	protocol.MsgKilnStatusReq:      reqWorkspaceRead,
	protocol.MsgKilnBuildReq:       reqWorkspaceWrite,
	protocol.MsgKilnCancelReq:      reqWorkspaceWrite,
	protocol.MsgKilnExportMovieReq: reqWorkspaceWrite,
	protocol.MsgKilnReadModelReq:   reqWorkspaceRead,

	// Google Workspace
	protocol.MsgGoogleWorkStatusReq:        reqWorkspaceRead,
	protocol.MsgGoogleWorkImportClientReq:  reqDaemonManage,
	protocol.MsgGoogleWorkConnectStartReq:  reqDaemonManage,
	protocol.MsgGoogleWorkConnectCancelReq: reqDaemonManage,
	protocol.MsgGoogleWorkDisconnectReq:    reqDaemonManage,
	protocol.MsgGoogleWorkRecentReq:        reqWorkspaceRead,
	protocol.MsgGoogleWorkCreateReq:        reqWorkspaceWrite,
	protocol.MsgGoogleWorkMailDraftReq:     reqWorkspaceWrite,
	protocol.MsgGoogleWorkMailReviewReq:    reqWorkspaceRead,
	protocol.MsgGoogleWorkMailSendReq:      reqWorkspaceWrite,

	// Project import and the daemon's GitHub sign-in
	protocol.MsgGitHubStatusReq:        reqWorkspaceRead,
	protocol.MsgGitHubConnectStartReq:  reqDaemonManage,
	protocol.MsgGitHubConnectCancelReq: reqDaemonManage,
	protocol.MsgGitHubDisconnectReq:    reqDaemonManage,
	protocol.MsgGitHubRepoListReq:      reqWorkspaceRead,
	protocol.MsgProjectImportReq:       reqWorkspaceManage,
	protocol.MsgProjectSyncReq:         reqWorkspaceManage,
}

var outboundPermissions = map[string]permissionRequirement{
	protocol.MsgProjectUpdateEvent:            reqReadOrHub,
	protocol.MsgWorkspaceUpdateEvent:          reqReadOrHub,
	protocol.MsgLabelUpdateEvent:              reqWorkspaceRead,
	protocol.MsgSessionUpdateEvent:            reqReadOrHub,
	protocol.MsgSessionStreamEvent:            reqReadOrHub,
	protocol.MsgCanvasFrameEvent:              reqWorkspaceRead,
	protocol.MsgSessionDeletedEvent:           reqReadOrHub,
	protocol.MsgSessionArchivedEvent:          reqReadOrHub,
	protocol.MsgPermissionReqEvent:            reqWorkspaceRead,
	protocol.MsgPermissionResEvent:            reqWorkspaceRead,
	protocol.MsgCheckoutStatusEvent:           reqWorkspaceRead,
	protocol.MsgSessionPRRefsEvent:            reqWorkspaceRead,
	protocol.MsgAgentWorkerEvent:              reqWorkspaceRead,
	protocol.MsgTerminalUpdateEvent:           reqWorkspaceRead,
	protocol.MsgScriptUpdateEvent:             reqWorkspaceRead,
	protocol.MsgWorkspaceSetupProgressEvent:   reqWorkspaceRead,
	protocol.MsgScheduleUpdateEvent:           reqAutomation,
	protocol.MsgScheduleRuntimeSnapshot:       reqAutomation,
	protocol.MsgWorkflowUpdateEvent:           reqAutomation,
	protocol.MsgBrowserCommandEvent:           reqWorkspaceWrite,
	protocol.MsgBrowserAutomationExecuteEvent: reqWorkspaceWrite,
	protocol.MsgSessionAttentionEvent:         reqReadOrHub,
	protocol.MsgSessionMoveProgress:           reqWorkspaceRead,
	protocol.MsgMirrorChanged:                 reqWorkspaceRead,
	protocol.MsgWorkspaceMirrorChanged:        reqWorkspaceRead,
	protocol.MsgControlEvent:                  reqWorkspaceRead,
	protocol.MsgTasksChangedEvent:             reqWorkspaceRead,
	protocol.MsgTerminalAttentionEvent:        reqWorkspaceRead,
	protocol.MsgChangeRequestWatchesEvent:     reqWorkspaceRead,
	protocol.MsgReviewNotesEvent:              reqWorkspaceRead,
	protocol.MsgBoardChangedEvent:             reqWorkspaceRead,
	protocol.MsgBotChangedEvent:               reqWorkspaceRead,
	protocol.MsgBotItemChangedEvent:           reqWorkspaceRead,
	protocol.MsgBotGroupChangedEvent:          reqWorkspaceRead,
	protocol.MsgBotGroupMessageEvent:          reqWorkspaceRead,
	protocol.MsgBotSuggestionChangedEvent:     reqWorkspaceRead,
	protocol.MsgStudioProfileEvent:            reqWorkspaceRead,
	protocol.MsgSessionPreferencesEvent:       reqDaemonRead,
	protocol.MsgProviderSettingsChanged:       reqDaemonRead,
	protocol.MsgReviewUpdatedEvent:            reqWorkspaceRead,
	protocol.MsgPromptsChangedEvent:           reqWorkspaceRead,
	protocol.MsgRulesChangedEvent:             reqWorkspaceRead,
	protocol.MsgHubHostsChanged:               reqDaemonRead,
	protocol.MsgCloudNodesChanged:             reqDaemonRead,
	protocol.MsgKeepAwakeChanged:              reqDaemonRead,
	protocol.MsgDaemonBusyChanged:             reqDaemonRead,
	protocol.MsgHostPressureEvent:             reqDaemonRead,
	protocol.MsgRemoteDesktopSessionsEvent:    reqDaemonRead,
	protocol.MsgTunnelExposureChanged:         reqTunnelRead,
	protocol.MsgWorkspaceSpaceProgressEvent:   reqWorkspaceRead,
	protocol.MsgKilnProgressEvent:             reqWorkspaceRead,
	protocol.MsgGoogleWorkConnectDoneEvent:    reqWorkspaceRead,
	hookActivityEvent:                         reqWorkspaceRead,
}

const hookActivityEvent = "hook_activity"

const (
	// permReqNone marks a known operation that requires no permission (reqNone).
	permReqNone uint32 = 1 << 30
)

var (
	permBitsByName       map[protocol.DaemonPermission]uint32
	allPermsMask         uint32
	ownerPermissionsJSON []byte
	inboundPermMasks     map[string]uint32
	outboundPermMasks    map[string]uint32
)

func init() {
	permBitsByName = make(map[protocol.DaemonPermission]uint32, len(protocol.AllDaemonPermissions))
	ownerJSON := make([]byte, 0, 256)
	ownerJSON = append(ownerJSON, '[')
	for i, p := range protocol.AllDaemonPermissions {
		bit := uint32(1) << uint(i)
		permBitsByName[p] = bit
		allPermsMask |= bit
		if i > 0 {
			ownerJSON = append(ownerJSON, ',')
		}
		ownerJSON = appendJSONString(ownerJSON, string(p))
	}
	ownerJSON = append(ownerJSON, ']')
	ownerPermissionsJSON = ownerJSON
	compileMasks := func(src map[string]permissionRequirement) map[string]uint32 {
		out := make(map[string]uint32, len(src))
		for k, req := range src {
			if req == nil {
				out[k] = permReqNone
				continue
			}
			var mask uint32
			for _, p := range req {
				mask |= permBit(p)
			}
			out[k] = mask
		}
		return out
	}
	inboundPermMasks = compileMasks(inboundPermissions)
	outboundPermMasks = compileMasks(outboundPermissions)
}

func permBit(p protocol.DaemonPermission) uint32 {
	switch p {
	case protocol.PermDaemonRead:
		return 1 << 0
	case protocol.PermDaemonManage:
		return 1 << 1
	case protocol.PermTunnelManage:
		return 1 << 2
	case protocol.PermAccessManage:
		return 1 << 3
	case protocol.PermWorkspaceRead:
		return 1 << 4
	case protocol.PermWorkspaceWrite:
		return 1 << 5
	case protocol.PermWorkspaceManage:
		return 1 << 6
	case protocol.PermAutomationManage:
		return 1 << 7
	case protocol.PermHubExecute:
		return 1 << 8
	default:
		return permBitsByName[p]
	}
}

// sessionPermissions is the immutable authority bitmask of one socket session.
type sessionPermissions uint32

func newSessionPermissions(perms []protocol.DaemonPermission) sessionPermissions {
	var out uint32
	for _, p := range perms {
		out |= permBit(p)
	}
	return sessionPermissions(out)
}

func (s sessionPermissions) has(p protocol.DaemonPermission) bool {
	bit := permBit(p)
	return bit != 0 && (uint32(s)&bit) != 0
}

func (s sessionPermissions) list() []protocol.DaemonPermission {
	out := make([]protocol.DaemonPermission, 0, bits.OnesCount32(uint32(s)&allPermsMask))
	for _, p := range protocol.AllDaemonPermissions {
		if s.has(p) {
			out = append(out, p)
		}
	}
	return out
}

// appendJSON encodes s as a JSON string array matching s.list() without allocating a slice.
func (s sessionPermissions) appendJSON(dst []byte) []byte {
	if s.isOwner() {
		return append(dst, ownerPermissionsJSON...)
	}
	dst = append(dst, '[')
	first := true
	for _, p := range protocol.AllDaemonPermissions {
		if s.has(p) {
			if !first {
				dst = append(dst, ',')
			}
			dst = appendJSONString(dst, string(p))
			first = false
		}
	}
	return append(dst, ']')
}

// isOwner reports whether the session holds every permission.
func (s sessionPermissions) isOwner() bool {
	return (uint32(s) & allPermsMask) == allPermsMask
}

// covers reports whether every permission in perms is held, enforcing that a principal can only delegate authority it already has.
func (s sessionPermissions) covers(perms []protocol.DaemonPermission) bool {
	var need uint32
	for _, p := range perms {
		bit := permBit(p)
		if bit == 0 {
			return false
		}
		need |= bit
	}
	return (uint32(s) & need) == need
}

func (s sessionPermissions) allowsMask(mask uint32) bool {
	if mask == permReqNone {
		return true
	}
	if mask == 0 {
		return s.isOwner()
	}
	return (uint32(s) & mask) != 0
}

func (s sessionPermissions) allows(req permissionRequirement, known bool) bool {
	if !known {
		return s.isOwner()
	}
	if req == nil {
		return true
	}
	for _, p := range req {
		if s.has(p) {
			return true
		}
	}
	return false
}

func (s sessionPermissions) allowsInbound(msgType string) bool {
	return s.allowsMask(inboundPermMasks[msgType])
}

func (s sessionPermissions) allowsOutbound(eventType string) bool {
	return s.allowsMask(outboundPermMasks[eventType])
}

func outboundPermMask(eventType string) uint32 {
	return outboundPermMasks[eventType]
}

// requiredForInbound describes the requirement for error messages.
func requiredForInbound(msgType string) []protocol.DaemonPermission {
	req, known := inboundPermissions[msgType]
	if !known {
		return protocol.AllDaemonPermissions
	}
	return req
}
