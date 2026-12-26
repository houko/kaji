//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/acceptance"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/automation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/gitops"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/hosts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/mobile"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/sessions"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/settings"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/site"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/workspaces"
)

// NSGo discovers native tests in the app package. Each entry runs the same scenario on the native and headless hosts.

func TestKajiAcceptAutomations(t *testing.T)            { acceptance.AcceptAutomations(t) }
func TestKajiAcceptBots(t *testing.T)                   { acceptance.AcceptBots(t) }
func TestKajiAcceptChatComposer(t *testing.T)           { acceptance.AcceptChatComposer(t) }
func TestKajiAcceptDiffGit(t *testing.T)                { acceptance.AcceptDiffGit(t) }
func TestKajiAcceptFleetHome(t *testing.T)              { acceptance.AcceptFleetHome(t) }
func TestKajiAcceptMobileI18nPhone(t *testing.T)        { acceptance.AcceptMobileI18nPhone(t) }
func TestKajiAcceptMobileI18nDesktop(t *testing.T)      { acceptance.AcceptMobileI18nDesktop(t) }
func TestKajiAcceptPhoneThread(t *testing.T)            { acceptance.AcceptPhoneThread(t) }
func TestKajiAcceptPhoneTools(t *testing.T)             { acceptance.AcceptPhoneTools(t) }
func TestKajiAcceptDeploy(t *testing.T)                 { acceptance.AcceptDeploy(t) }
func TestKajiAcceptDeployGoesOn(t *testing.T)           { acceptance.AcceptDeployGoesOn(t) }
func TestKajiAcceptDeployFound(t *testing.T)            { acceptance.AcceptDeployFound(t) }
func TestKajiAcceptDeployStops(t *testing.T)            { acceptance.AcceptDeployStops(t) }
func TestKajiAcceptDeployTakeOver(t *testing.T)         { acceptance.AcceptDeployTakeOver(t) }
func TestKajiAcceptDeployFile(t *testing.T)             { acceptance.AcceptDeployFile(t) }
func TestKajiAcceptDeployPhone(t *testing.T)            { acceptance.AcceptDeployPhone(t) }
func TestKajiAcceptModals(t *testing.T)                 { acceptance.AcceptModals(t) }
func TestKajiAcceptPanes(t *testing.T)                  { acceptance.AcceptPanes(t) }
func TestKajiAcceptSettings(t *testing.T)               { acceptance.AcceptSettings(t) }
func TestKajiAcceptShellNavigation(t *testing.T)        { acceptance.AcceptShellNavigation(t) }
func TestKajiDesktopFullWorkflow(t *testing.T)          { acceptance.DesktopFullWorkflow(t) }
func TestKajiPhaseADVisualAcceptance(t *testing.T)      { acceptance.PhaseADVisualAcceptance(t) }
func TestKajiDeepParityVisualAcceptance(t *testing.T)   { acceptance.DeepParityVisualAcceptance(t) }
func TestKajiOrcaFeaturesVisualAcceptance(t *testing.T) { acceptance.OrcaFeaturesVisualAcceptance(t) }

func TestKajiSessionReferences(t *testing.T)              { sessions.SessionReferences(t) }
func TestKajiSessionSearchQuery(t *testing.T)             { sessions.SessionSearchQuery(t) }
func TestKajiSessionTitlesVisualAcceptance(t *testing.T)  { sessions.SessionTitlesVisualAcceptance(t) }
func TestKajiAutoPermissionMode(t *testing.T)             { sessions.AutoPermissionMode(t) }
func TestKajiPermissionRules(t *testing.T)                { sessions.PermissionRules(t) }
func TestKajiSubagentModel(t *testing.T)                  { sessions.SubagentModel(t) }
func TestKajiSessionBrief(t *testing.T)                   { sessions.SessionBrief(t) }
func TestKajiImprovePrompt(t *testing.T)                  { sessions.ImprovePrompt(t) }
func TestKajiSessionRecap(t *testing.T)                   { sessions.SessionRecap(t) }
func TestKajiReplyTranslation(t *testing.T)               { sessions.ReplyTranslation(t) }
func TestKajiSuggestedReplies(t *testing.T)               { sessions.SuggestedReplies(t) }
func TestKajiSessionProfile(t *testing.T)                 { sessions.SessionProfile(t) }
func TestKajiGoalModeChip(t *testing.T)                   { sessions.GoalModeChip(t) }
func TestKajiKanbanDispatchVisualAcceptance(t *testing.T) { sessions.KanbanDispatchVisualAcceptance(t) }
func TestKajiLeadSessionToolGroupsVisual(t *testing.T)    { sessions.LeadSessionToolGroupsVisual(t) }
func TestKajiAIMetadataVisual(t *testing.T)               { sessions.AIMetadataVisual(t) }
func TestKajiMultiSessionSplit(t *testing.T)              { sessions.MultiSessionSplit(t) }
func TestKajiMutableHooks(t *testing.T)                   { sessions.MutableHooks(t) }
func TestKajiOrcaBotsEndToEndUI(t *testing.T)             { sessions.OrcaBotsEndToEndUI(t) }
func TestKajiOrcaBotsChineseDarkVisual(t *testing.T)      { sessions.OrcaBotsChineseDarkVisual(t) }
func TestKajiAllScreensVisualAcceptance(t *testing.T)     { sessions.AllScreensVisualAcceptance(t) }
func TestKajiOrcaBotsJapaneseAndMobileVisual(t *testing.T) {
	sessions.OrcaBotsJapaneseAndMobileVisual(t)
}
func TestKajiCompleteCoverageVisualAudit(t *testing.T) { sessions.CompleteCoverageVisualAudit(t) }
func TestKajiBotsRealCodexLiveGUI(t *testing.T)        { sessions.BotsRealCodexLiveGUI(t) }
func TestKajiBotGroupChatVisual(t *testing.T)          { sessions.BotGroupChatVisual(t) }
func TestKajiBotGroupChatLiveCodex(t *testing.T)       { sessions.BotGroupChatLiveCodex(t) }
func TestKajiPrimaryBotVisual(t *testing.T)            { sessions.PrimaryBotVisual(t) }
func TestKajiPrimaryBotLiveCodexCreatesGroup(t *testing.T) {
	sessions.PrimaryBotLiveCodexCreatesGroup(t)
}
func TestKajiPrimaryBotLiveClaudeCreatesGroup(t *testing.T) {
	sessions.PrimaryBotLiveClaudeCreatesGroup(t)
}
func TestKajiSessionPermissionPromptFlow(t *testing.T) { sessions.SessionPermissionPromptFlow(t) }
func TestKajiSessionToolsSettingsVisual(t *testing.T)  { sessions.SessionToolsSettingsVisual(t) }
func TestKajiBackgroundWorkAndSubagentTracks(t *testing.T) {
	sessions.BackgroundWorkAndSubagentTracks(t)
}
func TestKajiTurnLimitCard(t *testing.T)          { sessions.TurnLimitCard(t) }
func TestKajiTurnStallWatchdog(t *testing.T)      { sessions.TurnStallWatchdog(t) }
func TestKajiTurnRepeatGuard(t *testing.T)        { sessions.TurnRepeatGuard(t) }
func TestKajiSessionFiles(t *testing.T)           { sessions.SessionFiles(t) }
func TestKajiTurnRetry(t *testing.T)              { sessions.TurnRetry(t) }
func TestKajiBackupModel(t *testing.T)            { sessions.BackupModel(t) }
func TestKajiLostSession(t *testing.T)            { sessions.LostSession(t) }
func TestKajiCompletionTriggers(t *testing.T)     { sessions.CompletionTriggers(t) }
func TestKajiCompletionForgeTrigger(t *testing.T) { sessions.CompletionForgeTrigger(t) }
func TestKajiNewSessionUnify(t *testing.T)        { sessions.NewSessionUnify(t) }
func TestKajiNewWorkspaceRemembersWorktreePerProject(t *testing.T) {
	sessions.NewWorkspaceRemembersWorktreePerProject(t)
}
func TestKajiUsageLimitAutoResumeBanner(t *testing.T) { sessions.UsageLimitAutoResumeBanner(t) }

func TestKajiSkillsFromRepository(t *testing.T) {
	automation.SkillsFromRepository(t)
}

func TestKajiPluginRuntimeVisualAcceptance(t *testing.T) { automation.PluginRuntimeVisualAcceptance(t) }
func TestKajiSavedPromptsVisualAcceptance(t *testing.T)  { automation.SavedPromptsVisualAcceptance(t) }
func TestKajiSchedulePreRunSilentVisual(t *testing.T)    { automation.SchedulePreRunSilentVisual(t) }
func TestKajiScheduleRunnerReliabilityVisual(t *testing.T) {
	automation.ScheduleRunnerReliabilityVisual(t)
}
func TestKajiScheduleWebhookTriggersVisual(t *testing.T) { automation.ScheduleWebhookTriggersVisual(t) }
func TestKajiSchedulesAndScriptsVisual(t *testing.T)     { automation.SchedulesAndScriptsVisual(t) }
func TestKajiHeaderRun(t *testing.T)                     { automation.HeaderRun(t) }
func TestKajiScriptsConfigDesktop(t *testing.T)          { automation.ScriptsConfigDesktop(t) }
func TestKajiScriptsConfigPhone(t *testing.T)            { automation.ScriptsConfigPhone(t) }
func TestKajiWorkflowsSkillsVisualAcceptance(t *testing.T) {
	automation.WorkflowsSkillsVisualAcceptance(t)
}

func TestKajiFailedUpload(t *testing.T)            { chat.FailedUpload(t) }
func TestKajiComposerPowerTools(t *testing.T)      { chat.ComposerPowerTools(t) }
func TestKajiQuickReplies(t *testing.T)            { chat.QuickReplies(t) }
func TestKajiSendLater(t *testing.T)               { chat.SendLater(t) }
func TestKajiAttachmentsSentAlone(t *testing.T)    { chat.AttachmentsSentAlone(t) }
func TestKajiComposerPictures(t *testing.T)        { chat.ComposerPictures(t) }
func TestKajiLargeComposer(t *testing.T)           { chat.LargeComposer(t) }
func TestKajiComposerPromptLinks(t *testing.T)     { chat.ComposerPromptLinks(t) }
func TestKajiPictureMarkup(t *testing.T)           { chat.PictureMarkup(t) }
func TestKajiNativeCompaction(t *testing.T)        { chat.NativeCompaction(t) }
func TestKajiAgentWorker(t *testing.T)             { chat.AgentWorker(t) }
func TestKajiSideChats(t *testing.T)               { chat.SideChats(t) }
func TestKajiUnreadHistoryIsNotEmpty(t *testing.T) { chat.UnreadHistoryIsNotEmpty(t) }
func TestKajiTimelineHistoryWindow(t *testing.T)   { chat.TimelineHistoryWindow(t) }
func TestKajiRewindShowsFiles(t *testing.T)        { chat.RewindShowsFiles(t) }
func TestKajiRewindRestoresPrompt(t *testing.T)    { chat.RewindRestoresPrompt(t) }
func TestKajiTurnFoldWaitsForReader(t *testing.T)  { chat.TurnFoldWaitsForReader(t) }
func TestKajiComposerSubmenuSurvivesProviderRefresh(t *testing.T) {
	chat.ComposerSubmenuSurvivesProviderRefresh(t)
}
func TestKajiToolRowStatus(t *testing.T) {
	chat.ToolRowStatus(t)
}
func TestKajiChatUXVisualAcceptance(t *testing.T) { chat.ChatUXVisualAcceptance(t) }
func TestKajiComposerSlim(t *testing.T)           { chat.ComposerSlim(t) }
func TestKajiFavoriteModels(t *testing.T)         { chat.FavoriteModels(t) }
func TestKajiStepGroupStaysOpen(t *testing.T)     { chat.StepGroupStaysOpen(t) }
func TestKajiTurnElapsed(t *testing.T)            { chat.TurnElapsed(t) }
func TestKajiSessionFolder(t *testing.T)          { chat.SessionFolder(t) }
func TestKajiUnreadLine(t *testing.T)             { chat.UnreadLine(t) }
func TestKajiMessageActions(t *testing.T)         { chat.MessageActions(t) }
func TestKajiCalmTranscript(t *testing.T)         { chat.CalmTranscript(t) }
func TestKajiFileReferences(t *testing.T)         { chat.FileReferences(t) }
func TestKajiClaudeLiveReply(t *testing.T)        { chat.ClaudeLiveReply(t) }

func TestKajiDiffFileOrdering(t *testing.T) { gitops.DiffFileOrdering(t) }
func TestKajiDurableDiffNotesVisualAcceptance(t *testing.T) {
	gitops.DurableDiffNotesVisualAcceptance(t)
}
func TestKajiGitFailureRecovery(t *testing.T)     { gitops.GitFailureRecovery(t) }
func TestKajiPRLoopVisualAcceptance(t *testing.T) { gitops.PRLoopVisualAcceptance(t) }
func TestKajiReviewSessionChecksVisualAcceptance(t *testing.T) {
	gitops.ReviewSessionChecksVisualAcceptance(t)
}
func TestKajiShipRestackVisualAcceptance(t *testing.T)    { gitops.ShipRestackVisualAcceptance(t) }
func TestKajiGitCheckoutOpsVisualAcceptance(t *testing.T) { gitops.GitCheckoutOpsVisualAcceptance(t) }
func TestKajiChangeRequestsVisualAcceptance(t *testing.T) { gitops.ChangeRequestsVisualAcceptance(t) }
func TestKajiMultiForgeVisualAcceptance(t *testing.T)     { gitops.MultiForgeVisualAcceptance(t) }
func TestKajiIssueCards(t *testing.T)                     { gitops.IssueCards(t) }
func TestKajiBoardProject(t *testing.T)                   { gitops.BoardProject(t) }
func TestKajiForgeSignIn(t *testing.T)                    { gitops.ForgeSignIn(t) }
func TestKajiForgeSignInTerminal(t *testing.T)            { gitops.ForgeSignInTerminal(t) }
func TestKajiTurnDiffFileTree(t *testing.T)               { gitops.TurnDiffFileTree(t) }
func TestKajiReviewCommentColumn(t *testing.T)            { gitops.ReviewCommentColumn(t) }
func TestKajiReviewThreadsMovedToReview(t *testing.T)     { gitops.ReviewThreadsMovedToReview(t) }
func TestKajiShipPrimaryAction(t *testing.T)              { gitops.ShipPrimaryAction(t) }
func TestKajiFailedChecks(t *testing.T)                   { gitops.FailedChecks(t) }
func TestKajiDiffImages(t *testing.T)                     { gitops.DiffImages(t) }
func TestKajiChangesWithoutLines(t *testing.T)            { gitops.ChangesWithoutLines(t) }
func TestKajiVeryLargeDiff(t *testing.T)                  { gitops.VeryLargeDiff(t) }
func TestKajiGitSurfaceBelongsToWorkspace(t *testing.T)   { gitops.GitSurfaceBelongsToWorkspace(t) }
func TestKajiGitPaneTrueNumbers(t *testing.T)             { gitops.GitPaneTrueNumbers(t) }
func TestKajiCommitHistory(t *testing.T)                  { gitops.CommitHistory(t) }
func TestKajiCommitFiles(t *testing.T)                    { gitops.CommitFiles(t) }
func TestKajiFolderRepositories(t *testing.T)             { gitops.FolderRepositories(t) }
func TestKajiFolderWorktrees(t *testing.T)                { gitops.FolderWorktrees(t) }
func TestKajiSwitchRepository(t *testing.T)               { gitops.SwitchRepository(t) }

func TestSessionComputerUseSettingsSwitch(t *testing.T) { hosts.SessionComputerUseSettingsSwitch(t) }
func TestSessionComputerUseShowsInTheDot(t *testing.T)  { hosts.SessionComputerUseShowsInTheDot(t) }
func TestKajiSessionHostMigrationVisualAcceptance(t *testing.T) {
	hosts.SessionHostMigrationVisualAcceptance(t)
}
func TestKajiDaemonUpdateIdleGateVisualAcceptance(t *testing.T) {
	hosts.DaemonUpdateIdleGateVisualAcceptance(t)
}
func TestKajiDaemonCluster(t *testing.T)                 { hosts.DaemonCluster(t) }
func TestKajiUpdateChannel(t *testing.T)                 { hosts.UpdateChannel(t) }
func TestKajiUpdateChannelNeedsAnAppcast(t *testing.T)   { hosts.UpdateChannelNeedsAnAppcast(t) }
func TestKajiNodesDesktop(t *testing.T)                  { hosts.NodesDesktop(t) }
func TestKajiNodesPhone(t *testing.T)                    { hosts.NodesPhone(t) }
func TestKajiNodesCluster(t *testing.T)                  { hosts.NodesCluster(t) }
func TestKajiNodesClusterPhone(t *testing.T)             { hosts.NodesClusterPhone(t) }
func TestKajiAutomaticPlacement(t *testing.T)            { hosts.AutomaticPlacement(t) }
func TestKajiHostResourcesVisualAcceptance(t *testing.T) { hosts.HostResourcesVisualAcceptance(t) }
func TestKajiKeepSessionsAliveVisualAcceptance(t *testing.T) {
	hosts.KeepSessionsAliveVisualAcceptance(t)
}
func TestKajiQuitAsksAboutSubagents(t *testing.T)       { hosts.QuitAsksAboutSubagents(t) }
func TestKajiNoticesPopoverClosesWithBell(t *testing.T) { hosts.NoticesPopoverClosesWithBell(t) }
func TestKajiKeepAwakeRefused(t *testing.T)             { hosts.KeepAwakeRefused(t) }
func TestKajiKeepAwakePartial(t *testing.T)             { hosts.KeepAwakePartial(t) }
func TestKajiLiveWorkspaceMirrorVisualAcceptance(t *testing.T) {
	hosts.LiveWorkspaceMirrorVisualAcceptance(t)
}
func TestAnyTLSHost(t *testing.T)               { hosts.AnyTLSHost(t) }
func TestRemoteDesktopFromDesktop(t *testing.T) { hosts.RemoteDesktopFromDesktop(t) }
func TestRemoteDesktopFallsBackToFrames(t *testing.T) {
	hosts.RemoteDesktopFallsBackToFrames(t)
}
func TestRemoteDesktopEncoderFails(t *testing.T)   { hosts.RemoteDesktopEncoderFails(t) }
func TestRemoteDesktopShowsDevice(t *testing.T)    { hosts.RemoteDesktopShowsDevice(t) }
func TestRemoteDesktopSettingsSwitch(t *testing.T) { hosts.RemoteDesktopSettingsSwitch(t) }
func TestRemoteDesktopGrants(t *testing.T)         { hosts.RemoteDesktopGrants(t) }
func TestRemoteDesktopHostNoticeEndsControl(t *testing.T) {
	hosts.RemoteDesktopHostNoticeEndsControl(t)
}
func TestRemoteDesktopTransfers(t *testing.T)              { hosts.RemoteDesktopTransfers(t) }
func TestRemoteDesktopUnlockCard(t *testing.T)             { hosts.RemoteDesktopUnlockCard(t) }
func TestRemoteDesktopUnlock(t *testing.T)                 { hosts.RemoteDesktopUnlock(t) }
func TestRemoteDesktopNoScreenSharing(t *testing.T)        { hosts.RemoteDesktopNoScreenSharing(t) }
func TestRemoteDesktopVideoFromPhone(t *testing.T)         { hosts.RemoteDesktopVideoFromPhone(t) }
func TestRemoteDesktopPhoneClipboard(t *testing.T)         { hosts.RemoteDesktopPhoneClipboard(t) }
func TestRemoteDesktopVideoResumes(t *testing.T)           { hosts.RemoteDesktopResumes(t, true) }
func TestRemoteDesktopFramesResume(t *testing.T)           { hosts.RemoteDesktopResumes(t, false) }
func TestRemoteDesktopFromPhone(t *testing.T)              { hosts.RemoteDesktopFromPhone(t) }
func TestRemoteDesktopFitsAWindow(t *testing.T)            { hosts.RemoteDesktopFitsAWindow(t) }
func TestSSHHostBootstrapVisualAcceptance(t *testing.T)    { hosts.SSHHostBootstrapVisualAcceptance(t) }
func TestKajiAddSSHHostInPlace(t *testing.T)               { hosts.AddSSHHostInPlace(t) }
func TestKajiStudioHostSwitch(t *testing.T)                { hosts.StudioHostSwitch(t) }
func TestKajiLocalHostName(t *testing.T)                   { hosts.LocalHostName(t) }
func TestKajiConnectionReason(t *testing.T)                { hosts.ConnectionReason(t) }
func TestKajiSettingsFollowHost(t *testing.T)              { hosts.SettingsFollowHost(t) }
func TestKajiSaveRemoteFiles(t *testing.T)                 { hosts.SaveRemoteFiles(t) }
func TestKajiPhoneSaveFile(t *testing.T)                   { hosts.PhoneSaveFile(t) }
func TestKajiDaemonSecurityVisual(t *testing.T)            { hosts.DaemonSecurityVisual(t) }
func TestKajiDaemonLifecycleVisualAcceptance(t *testing.T) { hosts.DaemonLifecycleVisualAcceptance(t) }
func TestKajiConnectedHostsVisualAcceptance(t *testing.T)  { hosts.ConnectedHostsVisualAcceptance(t) }
func TestKajiHostGroups(t *testing.T)                      { hosts.HostGroups(t) }
func TestKajiHostGroupsPhone(t *testing.T)                 { hosts.HostGroupsPhone(t) }
func TestKajiBrowserToolsVisualAcceptance(t *testing.T)    { hosts.BrowserToolsVisualAcceptance(t) }
func TestKajiBrowserAutomationLivePage(t *testing.T)       { hosts.BrowserAutomationLivePage(t) }
func TestKajiBrowserLinks(t *testing.T)                    { hosts.BrowserLinks(t) }
func TestKajiBrowserMiniView(t *testing.T)                 { hosts.BrowserMiniView(t) }

func TestKajiMobileAllScreensVisualAcceptance(t *testing.T) {
	mobile.MobileAllScreensVisualAcceptance(t)
}
func TestKajiMobileContactOrganize(t *testing.T)          { mobile.MobileContactOrganizeAcceptance(t) }
func TestKajiMobileContactFinds(t *testing.T)             { mobile.MobileContactFinds(t) }
func TestKajiShareInVisualAcceptance(t *testing.T)        { mobile.ShareInVisualAcceptance(t) }
func TestKajiOutboxSendsInOrderOnReconnect(t *testing.T)  { mobile.OutboxSendsInOrderOnReconnect(t) }
func TestKajiShareSheetWaitsForSwitchedHost(t *testing.T) { mobile.ShareSheetWaitsForSwitchedHost(t) }
func TestKajiCompactMobileLayout(t *testing.T)            { mobile.CompactMobileLayout(t) }
func TestKajiMobileShell(t *testing.T)                    { mobile.MobileShell(t) }
func TestKajiMobileNewTask(t *testing.T)                  { mobile.MobileNewTask(t) }
func TestKajiMobileSpaces(t *testing.T)                   { mobile.MobileSpaces(t) }
func TestKajiMobileSpacesViews(t *testing.T)              { mobile.MobileSpacesViews(t) }
func TestKajiMobileSettingsPages(t *testing.T)            { mobile.MobileSettingsPages(t) }
func TestKajiMobileLiveActivitySettings(t *testing.T)     { mobile.MobileLiveActivitySettings(t) }
func TestKajiMobilePairingAnswers(t *testing.T)           { mobile.MobilePairingAnswers(t) }
func TestKajiMobileHostsTab(t *testing.T)                 { mobile.MobileHostsTab(t) }
func TestKajiMobileTwoColumns(t *testing.T)               { mobile.MobileTwoColumns(t) }
func TestKajiMobileHostSwitch(t *testing.T)               { mobile.MobileHostSwitch(t) }

func TestKajiTaskFamily(t *testing.T)             { navigation.TaskFamily(t) }
func TestKajiChildApprovalsInParent(t *testing.T) { navigation.ChildApprovalsInParent(t) }
func TestKajiNotificationActionsAndRetirement(t *testing.T) {
	navigation.NotificationActionsAndRetirement(t)
}
func TestKajiNotificationReplies(t *testing.T) { navigation.NotificationReplies(t) }
func TestKajiNotificationActionsToastFallback(t *testing.T) {
	navigation.NotificationActionsToastFallback(t)
}
func TestKajiQuestionDigitKeysAndAttachments(t *testing.T) {
	navigation.QuestionDigitKeysAndAttachments(t)
}
func TestKajiNotificationSoundSettings(t *testing.T)    { navigation.NotificationSoundSettings(t) }
func TestKajiNotificationSoundBundled(t *testing.T)     { navigation.NotificationSoundBundled(t) }
func TestKajiAttentionVisualAcceptance(t *testing.T)    { navigation.AttentionVisualAcceptance(t) }
func TestKajiAttentionNotificationRouting(t *testing.T) { navigation.AttentionNotificationRouting(t) }
func TestKajiAttentionRank(t *testing.T)                { navigation.AttentionRank(t) }
func TestKajiQueueControls(t *testing.T)                { navigation.QueueControls(t) }
func TestKajiQueueEditJoinsDraft(t *testing.T)          { navigation.QueueEditJoinsDraft(t) }
func TestKajiAttentionSlot(t *testing.T)                { navigation.AttentionSlot(t) }
func TestKajiCrossHostAttention(t *testing.T)           { navigation.CrossHostAttention(t) }
func TestKajiDevelopmentLaunch(t *testing.T)            { navigation.DevelopmentLaunch(t) }
func TestKajiProjectLauncher(t *testing.T)              { navigation.ProjectLauncher(t) }
func TestKajiHomeTriage(t *testing.T)                   { navigation.HomeTriage(t) }
func TestKajiHomeLanding(t *testing.T)                  { navigation.HomeLanding(t) }
func TestKajiHomeRecovery(t *testing.T)                 { navigation.HomeRecovery(t) }
func TestKajiQuickTask(t *testing.T)                    { navigation.QuickTask(t) }
func TestKajiWindowPicture(t *testing.T)                { navigation.WindowPicture(t) }
func TestKajiHomeCompact(t *testing.T)                  { navigation.HomeCompact(t) }
func TestKajiNavConsolidation(t *testing.T)             { navigation.NavConsolidation(t) }
func TestKajiOpenAttention(t *testing.T)                { navigation.OpenAttention(t) }
func TestKajiBackGestureKeepsSessionRunningOnPhone(t *testing.T) {
	navigation.BackGestureKeepsSessionRunningOnPhone(t)
}
func TestKajiEscapeInterruptsSessionOnDesktop(t *testing.T) {
	navigation.EscapeInterruptsSessionOnDesktop(t)
}
func TestKajiPaletteRedesign(t *testing.T)       { navigation.PaletteRedesign(t) }
func TestKajiSidebarStatus(t *testing.T)         { navigation.SidebarStatus(t) }
func TestKajiSidebarRowReadsRight(t *testing.T)  { navigation.SidebarRowReadsRight(t) }
func TestKajiSidebarDetails(t *testing.T)        { navigation.SidebarDetails(t) }
func TestKajiSidebarFooterNarrow(t *testing.T)   { navigation.SidebarFooterNarrow(t) }
func TestKajiWorkingRowsHoldStill(t *testing.T)  { navigation.WorkingRowsHoldStill(t) }
func TestKajiWaitingSessions(t *testing.T)       { navigation.WaitingSessions(t) }
func TestKajiMobileWaitingSessions(t *testing.T) { mobile.MobileWaitingSessions(t) }
func TestKajiMobileSessionActivity(t *testing.T) { mobile.MobileSessionActivity(t) }
func TestKajiSessionActivity(t *testing.T)       { mobile.DesktopSessionActivity(t) }
func TestKajiSidebarModeMigration(t *testing.T)  { navigation.SidebarModeMigration(t) }
func TestKajiWorkspaceMuteLabels(t *testing.T)   { navigation.WorkspaceMuteLabels(t) }

func TestKajiSecretsRedactionVisual(t *testing.T)   { settings.SecretsRedactionVisual(t) }
func TestKajiSharedMcpServers(t *testing.T)         { settings.SharedMcpServers(t) }
func TestKajiMcpDirectory(t *testing.T)             { settings.McpDirectory(t) }
func TestKajiDarkModeVisualAcceptance(t *testing.T) { settings.DarkModeVisualAcceptance(t) }
func TestKajiReadableColors(t *testing.T)           { settings.ReadableColors(t) }
func TestKajiCodeFont(t *testing.T)                 { settings.CodeFont(t) }
func TestKajiProviderCatalogVisualAcceptance(t *testing.T) {
	settings.ProviderCatalogVisualAcceptance(t)
}
func TestKajiVoiceDictationVisualAcceptance(t *testing.T) { settings.VoiceDictationVisualAcceptance(t) }
func TestKajiShortcutOverridesRebind(t *testing.T)        { settings.ShortcutOverridesRebind(t) }
func TestKajiFirstRunOnboarding(t *testing.T)             { settings.FirstRunOnboarding(t) }
func TestKajiFirstRunAgent(t *testing.T)                  { settings.FirstRunAgent(t) }
func TestKajiFirstRunTools(t *testing.T)                  { settings.FirstRunTools(t) }
func TestKajiFirstRunSampleTask(t *testing.T)             { settings.FirstRunTask(t, true) }
func TestKajiFirstRunProjectTask(t *testing.T)            { settings.FirstRunTask(t, false) }
func TestKajiFirstRunLanguage(t *testing.T)               { settings.FirstRunLanguage(t) }
func TestKajiFirstRunCompany(t *testing.T)                { settings.FirstRunCompany(t) }
func TestKajiFirstRunOnPhone(t *testing.T)                { settings.FirstRunOnPhone(t) }
func TestKajiFirstRunCompanyNarrow(t *testing.T)          { settings.FirstRunCompanyNarrow(t) }
func TestKajiFirstRunExistingUserCompany(t *testing.T)    { settings.ExistingUserCompany(t) }
func TestKajiSecondClientSkipsCompany(t *testing.T)       { settings.SecondClientSkipsCompany(t) }
func TestKajiFirstRunCompanyConflict(t *testing.T)        { settings.FirstRunCompanyConflict(t) }
func TestKajiFirstRunCompanyOnNewHost(t *testing.T)       { settings.CompanyOnNewHost(t) }
func TestKajiFirstRunReadOnlyDevice(t *testing.T)         { settings.FirstRunReadOnlyDevice(t) }
func TestKajiKeymapMigrationWhatsNew(t *testing.T)        { settings.KeymapMigrationWhatsNew(t) }
func TestKajiKeymapMigrationNewUser(t *testing.T)         { settings.KeymapMigrationNewUser(t) }
func TestKajiKeymapMigrationNotOnPhones(t *testing.T)     { settings.KeymapMigrationNotOnPhones(t) }
func TestKajiCloudflare(t *testing.T)                     { settings.Cloudflare(t) }
func TestKajiCloudflareLeaving(t *testing.T)              { settings.CloudflareLeaving(t) }
func TestKajiCloudflareUnsaved(t *testing.T)              { settings.CloudflareUnsaved(t) }
func TestKajiCloudflarePhone(t *testing.T)                { settings.CloudflarePhone(t) }
func TestKajiLocalUpdate(t *testing.T)                    { settings.LocalUpdate(t) }
func TestKajiSettingsRegroup(t *testing.T)                { settings.SettingsRegroup(t) }
func TestKajiSettingsRegroupOpenSettingScrolls(t *testing.T) {
	settings.SettingsRegroupOpenSettingScrolls(t)
}
func TestKajiSettingsRegroupSavedPlugins(t *testing.T) { settings.SettingsRegroupSavedPlugins(t) }
func TestKajiSettingsRegroupOpenTunnelsAndIntegrations(t *testing.T) {
	settings.SettingsRegroupOpenTunnelsAndIntegrations(t)
}
func TestKajiSettingsPhoneGroups(t *testing.T)       { settings.SettingsPhoneGroups(t) }
func TestKajiSettingsDisclosure(t *testing.T)        { settings.SettingsDisclosure(t) }
func TestKajiSettingsCrashReports(t *testing.T)      { settings.SettingsCrashReports(t) }
func TestKajiSettingsLaunchAtLogin(t *testing.T)     { settings.SettingsLaunchAtLogin(t) }
func TestKajiAgentUpdates(t *testing.T)              { settings.AgentUpdates(t) }
func TestKajiSettingsStudio(t *testing.T)            { settings.SettingsStudio(t) }
func TestKajiSettingsStudioFollowsHost(t *testing.T) { settings.SettingsStudioFollowsHost(t) }
func TestKajiSettingsStudioReadOnly(t *testing.T)    { settings.SettingsStudioReadOnly(t) }
func TestKajiShortcutScopes(t *testing.T)            { settings.ShortcutScopes(t) }
func TestKajiReturnKey(t *testing.T)                 { settings.ReturnKey(t) }
func TestKajiInterfaceSize(t *testing.T)             { settings.InterfaceSize(t) }
func TestKajiInterfaceSizePhone(t *testing.T)        { settings.InterfaceSizePhone(t) }
func TestKajiUsageHistory(t *testing.T)              { settings.UsageHistory(t) }
func TestKajiUsagePaceAndPinsVisualAcceptance(t *testing.T) {
	settings.UsagePaceAndPinsVisualAcceptance(t)
}
func TestKajiUsageKeptAfterFailedReading(t *testing.T) { settings.UsageKeptAfterFailedReading(t) }
func TestKajiUsageKeptAfterFailedReadingPhone(t *testing.T) {
	settings.UsageKeptAfterFailedReadingPhone(t)
}

func TestKajiExplorerKeepsEntriesOverStaleFileList(t *testing.T) {
	workspaces.ExplorerKeepsEntriesOverStaleFileList(t)
}
func TestKajiExplorerTreeMarksAndMergedFolders(t *testing.T) {
	workspaces.ExplorerTreeMarksAndMergedFolders(t)
}
func TestKajiExplorerDropFiles(t *testing.T)             { workspaces.ExplorerDropFiles(t) }
func TestKajiExplorerMoveFiles(t *testing.T)             { workspaces.ExplorerMoveFiles(t) }
func TestKajiOfficeDocuments(t *testing.T)               { workspaces.OfficeDocuments(t) }
func TestKajiOfficeDocumentAfterRestart(t *testing.T)    { workspaces.OfficeDocumentAfterRestart(t) }
func TestKajiPhoneOfficeDocument(t *testing.T)           { workspaces.PhoneOfficeDocument(t) }
func TestKajiTableFiles(t *testing.T)                    { workspaces.TableFiles(t) }
func TestKajiPhoneTableFile(t *testing.T)                { workspaces.PhoneTableFile(t) }
func TestKajiMediaFiles(t *testing.T)                    { workspaces.MediaFiles(t) }
func TestKajiMediaFilesPhone(t *testing.T)               { workspaces.MediaFilesPhone(t) }
func TestKajiPhoneFilesMergedFolders(t *testing.T)       { workspaces.PhoneFilesMergedFolders(t) }
func TestKajiExplorerRenameKeepsTakenNames(t *testing.T) { workspaces.ExplorerRenameKeepsTakenNames(t) }
func TestKajiPhoneRenameKeepsTakenNames(t *testing.T)    { workspaces.PhoneRenameKeepsTakenNames(t) }
func TestKajiFileQuotes(t *testing.T)                    { workspaces.FileQuotes(t) }
func TestKajiDocumentOutline(t *testing.T)               { workspaces.DocumentOutline(t) }
func TestKajiDocumentOutlinePhone(t *testing.T)          { workspaces.DocumentOutlinePhone(t) }
func TestKajiTerminalQuotes(t *testing.T)                { workspaces.TerminalQuotes(t) }
func TestKajiPhoneTerminalQuotes(t *testing.T)           { workspaces.PhoneTerminalQuotes(t) }
func TestKajiFileFind(t *testing.T)                      { workspaces.FileFind(t) }
func TestKajiFilePlace(t *testing.T)                     { workspaces.FilePlace(t) }
func TestKajiWrapLines(t *testing.T)                     { workspaces.WrapLines(t) }
func TestKajiBrowserConsole(t *testing.T)                { workspaces.BrowserConsole(t) }
func TestKajiBrowserProfiles(t *testing.T)               { workspaces.BrowserProfiles(t) }
func TestKajiBrowserProfilesPhone(t *testing.T)          { workspaces.BrowserProfilesPhone(t) }
func TestKajiProjectContentSearch(t *testing.T)          { workspaces.ProjectContentSearch(t) }
func TestKajiNewWorkspaceCreationProgress(t *testing.T)  { workspaces.NewWorkspaceCreationProgress(t) }
func TestKajiWorktreeCreationFailed(t *testing.T)        { workspaces.WorktreeCreationFailed(t) }
func TestKajiFileObservationVisualAcceptance(t *testing.T) {
	workspaces.FileObservationVisualAcceptance(t)
}
func TestKajiTerminalDepthVisualAcceptance(t *testing.T) { workspaces.TerminalDepthVisualAcceptance(t) }
func TestKajiWorkspaceShellVisual(t *testing.T)          { workspaces.WorkspaceShellVisual(t) }
func TestKajiDirtyTabCloseConfirm(t *testing.T)          { workspaces.DirtyTabCloseConfirm(t) }
func TestKajiArchiveUndoKeepsWorktree(t *testing.T)      { workspaces.ArchiveUndoKeepsWorktree(t) }
func TestKajiConfirmedArchiveUndo(t *testing.T)          { workspaces.ConfirmedArchiveUndo(t) }
func TestKajiWorkspaceHeader(t *testing.T)               { workspaces.WorkspaceHeader(t) }
func TestKajiSyncedToolbar(t *testing.T)                 { workspaces.SyncedToolbar(t) }
func TestKajiWorkspaceStatusBar(t *testing.T)            { workspaces.WorkspaceStatusBar(t) }
func TestKajiWorkspaceCleanupVisual(t *testing.T)        { workspaces.WorkspaceCleanupVisual(t) }
func TestKajiWorktreeSharedDirsAtRiskVisual(t *testing.T) {
	workspaces.WorktreeSharedDirsAtRiskVisual(t)
}
func TestKajiWorktreeLifecycleVisualAcceptance(t *testing.T) {
	workspaces.WorktreeLifecycleVisualAcceptance(t)
}
func TestKajiWorktreeRemovalTold(t *testing.T) { workspaces.WorktreeRemovalTold(t) }

func TestKajiOutsideAgentMCPAccess(t *testing.T) { sessions.OutsideAgentMCPAccess(t) }

func TestKajiCommandOutputEnd(t *testing.T) { chat.CommandOutputEnd(t) }

func TestKajiVisualRepliesVisualAcceptance(t *testing.T) { chat.VisualRepliesVisualAcceptance(t) }
func TestKajiSwarmCanvas(t *testing.T)                   { chat.SwarmCanvas(t) }

func TestKajiTurnEnds(t *testing.T) { chat.TurnEnds(t) }

func TestKajiAttentionInboxSnooze(t *testing.T) { navigation.AttentionInboxSnooze(t) }

func TestKajiTypingGoesToTheComposer(t *testing.T)    { chat.TypingGoesToTheComposer(t) }
func TestKajiComposerSaysWhatReturnDoes(t *testing.T) { chat.ComposerSaysWhatReturnDoes(t) }

func TestKajiBrandMark(t *testing.T)                   { settings.BrandMark(t) }
func TestSidebarShowsEachProjectsOwnIcon(t *testing.T) { settings.SidebarShowsEachProjectsOwnIcon(t) }
func TestKajiProviderLogos(t *testing.T)               { settings.ProviderLogos(t) }
func TestKajiProviderLogosDark(t *testing.T)           { settings.ProviderLogosDark(t) }
func TestKajiAgentSetup(t *testing.T)                  { settings.KajiAgentSetup(t) }
func TestKajiAgentKeyStaysWithItsService(t *testing.T) { settings.KajiAgentKeyStaysWithItsService(t) }
func TestNSGoBotSetup(t *testing.T)                    { settings.NSGoBotSetup(t) }
func TestAgentAccount(t *testing.T)                    { settings.AgentAccount(t) }
func TestSettingsHidesTheSidebar(t *testing.T)         { settings.SettingsHidesTheSidebar(t) }
func TestKajiSettingsSayWhatHappened(t *testing.T)     { settings.SettingsSayWhatHappened(t) }

func TestKajiWorkspaceStatusLineage(t *testing.T) { workspaces.WorkspaceStatusLineage(t) }

func TestKajiAddProjectReadyForATask(t *testing.T) { workspaces.AddProjectReadyForATask(t) }

func TestKajiRuleReview(t *testing.T)   { workspaces.RuleReview(t) }
func TestKajiRuleProposal(t *testing.T) { sessions.RuleProposal(t) }
func TestKajiDesign(t *testing.T)       { workspaces.Design(t) }

func TestKajiDesignLive(t *testing.T) { workspaces.DesignLive(t) }

func TestKajiDesignCompact(t *testing.T) { workspaces.DesignCompact(t) }

func TestKajiDesignLogo(t *testing.T) { workspaces.DesignLogo(t) }

func TestKajiDesignPicker(t *testing.T) { workspaces.DesignPicker(t) }

func TestKajiDesignNavigation(t *testing.T) { workspaces.DesignNavigation(t) }

func TestKajiInteractionMotion(t *testing.T) { workspaces.InteractionMotion(t) }

func TestKajiMotionIsolation(t *testing.T)    { acceptance.MotionIsolation(t) }
func TestKajiPaneNavigation(t *testing.T)     { acceptance.PaneNavigation(t) }
func TestKajiDesktopNavigation(t *testing.T)  { acceptance.DesktopNavigation(t) }
func TestKajiTerminalSplits(t *testing.T)     { acceptance.TerminalSplits(t) }
func TestKajiTerminalLook(t *testing.T)       { acceptance.TerminalLook(t) }
func TestKajiIdleScreens(t *testing.T)        { navigation.IdleScreens(t) }
func TestKajiDisplaySleep(t *testing.T)       { navigation.DisplaySleep(t) }
func TestKajiStudioTeam(t *testing.T)         { navigation.StudioTeam(t) }
func TestKajiStudioFloors(t *testing.T)       { navigation.StudioFloors(t) }
func TestKajiStudioReactions(t *testing.T)    { navigation.StudioReactions(t) }
func TestKajiStudioPractice(t *testing.T)     { navigation.StudioPractice(t) }
func TestKajiStudioStrategy(t *testing.T)     { navigation.StudioStrategy(t) }
func TestKajiStudioManaged(t *testing.T)      { navigation.StudioManaged(t) }
func TestKajiStudioCycle(t *testing.T)        { navigation.StudioCycle(t) }
func TestKajiStudioCompany(t *testing.T)      { navigation.StudioCompany(t) }
func TestKajiStudioAtrium(t *testing.T)       { navigation.StudioAtrium(t) }
func TestKajiStudioPinch(t *testing.T)        { navigation.StudioPinch(t) }
func TestKajiStudioGame(t *testing.T)         { navigation.StudioGame(t) }
func TestKajiStudioDecisions(t *testing.T)    { navigation.StudioDecisions(t) }
func TestKajiStudioOffice(t *testing.T)       { navigation.StudioOffice(t) }
func TestKajiStudioSmallCompany(t *testing.T) { navigation.StudioSmallCompany(t) }
func TestKajiStudioDelivery(t *testing.T)     { navigation.StudioDelivery(t) }
func TestKajiStudioLiveCodex(t *testing.T)    { navigation.StudioLiveCodex(t) }
func TestKajiStudioRecovery(t *testing.T)     { navigation.StudioRecovery(t) }
func TestKajiStudioProject(t *testing.T)      { navigation.StudioProject(t) }
func TestKajiMobileControlRoom(t *testing.T)  { mobile.MobileControlRoom(t) }
func TestKajiStudioMobile(t *testing.T)       { mobile.StudioMobile(t) }
func TestKajiMobileWork(t *testing.T)         { mobile.MobileWork(t) }
func TestKajiMobileNotify(t *testing.T)       { mobile.MobileNotificationsPage(t) }
func TestKajiCity(t *testing.T)               { navigation.City(t) }
func TestKajiBeach(t *testing.T)              { navigation.Beach(t) }
func TestKajiCampusGate(t *testing.T)         { navigation.CampusGate(t) }
func TestKajiCampusWalk(t *testing.T)         { navigation.CampusWalk(t) }
func TestKajiCampusStars(t *testing.T)        { navigation.CampusStars(t) }
func TestKajiCampusQuest(t *testing.T)        { navigation.CampusQuest(t) }
func TestKajiCampusPairing(t *testing.T)      { mobile.CampusPairing(t) }
func TestKajiMobilePairAgain(t *testing.T)    { mobile.MobilePairAgain(t) }
func TestKajiCampusLandscape(t *testing.T)    { navigation.CampusLandscape(t) }
func TestKajiJournalReturn(t *testing.T)      { navigation.JournalReturn(t) }
func TestKajiCampus(t *testing.T)             { navigation.Campus(t) }
func TestKajiCampusEquipment(t *testing.T)    { navigation.CampusEquipment(t) }

func TestKajiSiteShots(t *testing.T) { site.Shots(t) }
