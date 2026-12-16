// Server routes shared by the endpoint modules.
export const statusPath = (key: string) => `/api/statuses/${encodeURIComponent(key)}`;
export const labelPath = (id: string) => `/api/labels/${encodeURIComponent(id)}`;
export const issueTypesPath = "/api/issue-types";
export const issueTypePath = (id: string) => `${issueTypesPath}/${encodeURIComponent(id)}`;
export const issuePropertiesPath = "/api/issue-properties";
export const issuePropertyPath = (id: string) => `${issuePropertiesPath}/${encodeURIComponent(id)}`;
export const issueViewPath = (id: string) => `/api/issue-views/${encodeURIComponent(id)}`;
export const workflowPath = (id: string) => `/api/workflows/${encodeURIComponent(id)}`;
export const projectPath = (id: string) => `/api/projects/${encodeURIComponent(id)}`;
export const projectProgressPath = (id: string) => `${projectPath(id)}/progress`;
export const projectFoldersPath = "/api/project-folders";
export const projectFolderPath = (id: string) => `${projectFoldersPath}/${encodeURIComponent(id)}`;
export const resourcesPath = (id: string) => `${projectPath(id)}/resources`;
export const issuePath = (id: string) => `/api/issues/${encodeURIComponent(id)}`;
export const commentPath = (id: string) => `/api/comments/${encodeURIComponent(id)}`;
export const attachmentsPath = "/api/attachments";
export const pinsPath = "/api/pins";
export const runsPath = "/api/runs";
export const runPath = (id: string) => `${runsPath}/${encodeURIComponent(id)}`;
export const runtimesPath = "/api/runtimes";
export const runtimeProfilesPath = "/api/runtime-profiles";
export const runtimeProfilePath = (id: string) => `${runtimeProfilesPath}/${encodeURIComponent(id)}`;
export const agentsPath = "/api/agents";
export const squadsPath = "/api/squads";
export const chatsPath = "/api/chats";
export const chatPinnedAgentsPath = "/api/chat/pinned-agents";
export const chatPinnedAgentPath = (agentId: string) => `${chatPinnedAgentsPath}/${encodeURIComponent(agentId)}`;
export const chatPinnedAgentsOrderPath = `${chatPinnedAgentsPath}/order`;
export const skillsPath = "/api/skills";
export const mcpServersPath = "/api/mcp-servers";
export const webhooksPath = "/api/webhooks";
export const webhookPath = (id: string) => `${webhooksPath}/${encodeURIComponent(id)}`;
export const workspaceCodeSettingsPath = "/api/workspace/code-settings";
export const workspaceRepositoriesPath = "/api/workspace/repositories";
export const notificationPreferencesPath = "/api/me/notification-preferences";
export const messagingChannelsPath = "/api/messaging-channels";
export const messagingChannelPath = (id: string) => `${messagingChannelsPath}/${encodeURIComponent(id)}`;
export const agentMessagingChannelPath = (agentId: string, provider: string) =>
  `${agentPath(agentId)}/messaging-channels/${encodeURIComponent(provider)}`;
export const searchPath = "/api/search";
export const agentWeixinQRPath = (agentId: string) => `${agentPath(agentId)}/weixin/qr`;
export const agentWeixinQRSessionPath = (agentId: string, sessionId: string) =>
  `${agentWeixinQRPath(agentId)}/${encodeURIComponent(sessionId)}`;
export const runtimePath = (id: string) => `${runtimesPath}/${encodeURIComponent(id)}`;
export const agentPath = (id: string) => `${agentsPath}/${encodeURIComponent(id)}`;
export const squadPath = (id: string) => `${squadsPath}/${encodeURIComponent(id)}`;
export const chatPath = (id: string) => `${chatsPath}/${encodeURIComponent(id)}`;
export const chatIssuePath = (chatId: string, messageId: string) => `${chatPath(chatId)}/messages/${encodeURIComponent(messageId)}/issue`;
export const skillPath = (id: string) => `${skillsPath}/${encodeURIComponent(id)}`;
export const mcpServerPath = (id: string) => `${mcpServersPath}/${encodeURIComponent(id)}`;
export const mcpServerOAuthStartPath = (id: string) => `${mcpServerPath(id)}/oauth/start`;
export const mcpServerOAuthDisconnectPath = (id: string) => `${mcpServerPath(id)}/oauth/disconnect`;
export const chatSuggestionsPath = (chatId: string) => `${chatPath(chatId)}/suggestions`;
export const agentSkillsPath = (id: string) => `${agentPath(id)}/skills`;
export const skillRevisionsPath = (id: string) => `${skillPath(id)}/revisions`;
export const skillRevisionPath = (id: string, revision: number) => `${skillRevisionsPath(id)}/${encodeURIComponent(String(revision))}`;
export const agentPromptRevisionsPath = (id: string) => `${agentPath(id)}/prompt-revisions`;
export const agentPromptRevisionPath = (id: string, revision: number) =>
  `${agentPromptRevisionsPath(id)}/${encodeURIComponent(String(revision))}`;
export const agentMCPPath = (id: string) => `${agentPath(id)}/mcp-servers`;
export const agentPrivateMCPPath = (id: string) => `${agentPath(id)}/private-mcp-servers`;
export const agentPluginsPath = (id: string) => `${agentPath(id)}/plugins`;
export const inboxPath = "/api/inbox";
export const inboxItemPath = (id: string) => `${inboxPath}/${encodeURIComponent(id)}`;
export const pluginsPath = "/api/plugins";
export const pluginPath = (id: string) => `${pluginsPath}/${encodeURIComponent(id)}`;
export const pluginCatalogPath = `${pluginsPath}/catalog`;
export const pluginInstallTemplatePath = `${pluginsPath}/install-template`;
export const pluginPreviewGitPath = `${pluginsPath}/preview-git`;
export const pluginInstallGitPath = `${pluginsPath}/install-git`;
export const pluginSyncGitPath = (id: string) => `${pluginPath(id)}/sync-git`;
export const pluginPreviewUIPath = `${pluginsPath}/preview-ui`;
export const pluginUIPath = (id: string) => `${pluginPath(id)}/ui`;
export const reviewDiffPath = (issueId: string, reviewId: string) =>
  `${issuePath(issueId)}/reviews/${encodeURIComponent(reviewId)}/diff`;
export const reviewLineCommentsPath = (issueId: string, reviewId: string) =>
  `${issuePath(issueId)}/reviews/${encodeURIComponent(reviewId)}/line-comments`;
export const reviewLineCommentPath = (issueId: string, reviewId: string, commentId: string) =>
  `${reviewLineCommentsPath(issueId, reviewId)}/${encodeURIComponent(commentId)}`;
export const issuePullRequestsPath = (issueId: string) => `${issuePath(issueId)}/pull-requests`;
export const issueEnvironmentsPath = (issueId: string) => `${issuePath(issueId)}/environments`;
export const issueEnvironmentsControlPath = (issueId: string) => `${issueEnvironmentsPath(issueId)}/control`;
export const issueEnvironmentLogsPath = (issueId: string, envId: string) =>
  `${issueEnvironmentsPath(issueId)}/${encodeURIComponent(envId)}/logs`;
export const issueDeliverablesPath = (issueId: string) => `${issuePath(issueId)}/deliverables`;
export const issueDeliverablePath = (issueId: string, id: string) =>
  `${issueDeliverablesPath(issueId)}/${encodeURIComponent(id)}`;
export const issueDeliverableVersionsPath = (issueId: string, id: string) =>
  `${issueDeliverablePath(issueId, id)}/versions`;
export const docsPath = "/api/docs";
export const docsPrivatePath = `${docsPath}/private`;
export const docPath = (id: string) => `${docsPath}/${encodeURIComponent(id)}`;
export const docVisibilityPath = (id: string) => `${docPath(id)}/visibility`;
export const docMovePath = (id: string) => `${docPath(id)}/move`;
export const docRevisionsPath = (id: string) => `${docPath(id)}/revisions`;
export const docRollbackPath = (id: string) => `${docPath(id)}/rollback`;
export const docCommentsPath = (id: string) => `${docPath(id)}/comments`;
export const docCommentPath = (docId: string, commentId: string) =>
  `${docCommentsPath(docId)}/${encodeURIComponent(commentId)}`;
export const docFoldersPath = "/api/doc-folders";
export const docFolderPath = (id: string) => `${docFoldersPath}/${encodeURIComponent(id)}`;
export const docFolderMovePath = (id: string) => `${docFolderPath(id)}/move`;
export const quickActionsPath = "/api/quick-actions";
export const quickActionPath = (id: string) => `${quickActionsPath}/${encodeURIComponent(id)}`;
export const autopilotsPath = "/api/autopilots";
export const autopilotPath = (id: string) => `${autopilotsPath}/${encodeURIComponent(id)}`;
export const autopilotCronPreviewPath = `${autopilotsPath}/cron-preview`;
export const issuesBatchPath = "/api/issues/batch";
export const issueDuplicatePath = (id: string) => `${issuePath(id)}/duplicate`;
export const issueReactionsPath = (id: string) => `${issuePath(id)}/reactions`;
export const issuePropertyValuePath = (issueId: string, propertyId: string) =>
  `${issuePath(issueId)}/properties/${encodeURIComponent(propertyId)}`;
export const issueSubscribePath = (id: string) => `${issuePath(id)}/subscribe`;
export const issueSubscriberPath = (id: string, userId: string) =>
  `${issuePath(id)}/subscribers/${encodeURIComponent(userId)}`;
export const issueReadPath = (id: string) => `${issuePath(id)}/read`;
export const issueSnoozePath = (id: string) => `${issuePath(id)}/snooze`;
export const issueUnsnoozePath = (id: string) => `${issuePath(id)}/unsnooze`;
export const cliRemoteLoginPath = (code: string) => `/api/auth/cli-remote/${encodeURIComponent(code)}`;
export const issueCommentResolvePath = (issueId: string, commentId: string) =>
  `${issuePath(issueId)}/comments/${encodeURIComponent(commentId)}/resolve`;
export const issueCommentPinPath = (issueId: string, commentId: string) =>
  `${issuePath(issueId)}/comments/${encodeURIComponent(commentId)}/pin`;
export const issueCommentReactionsPath = (issueId: string, commentId: string) =>
  `${issuePath(issueId)}/comments/${encodeURIComponent(commentId)}/reactions`;
export const issueWakeupsPath = (issueId: string) => `${issuePath(issueId)}/wakeups`;
export const issuePeerAsksPath = (issueRef: string) => `${issuePath(issueRef)}/peer-asks`;
export const issuePeerAskReplyPath = (issueRef: string, askId: string) =>
  `${issuePeerAsksPath(issueRef)}/${encodeURIComponent(askId)}/reply`;
export const issuePeerAskCancelPath = (issueRef: string, askId: string) =>
  `${issuePeerAsksPath(issueRef)}/${encodeURIComponent(askId)}/cancel`;
export const chatWakeupsPath = (chatId: string) => `${chatPath(chatId)}/wakeups`;
export const wakeupPath = (id: string) => `/api/wakeups/${encodeURIComponent(id)}`;
export const dashboardSummary = "/api/dashboard/summary";
export const runtimeMetrics = (id: string) => `/api/runtimes/${encodeURIComponent(id)}/metrics`;
export const runtimeRateLimits = (id: string) => `/api/runtimes/${encodeURIComponent(id)}/rate-limits`;
export const usageModelPricing = "/api/usage/model-pricing";
export const usageModelPricingById = (id: string) => `/api/usage/model-pricing/${encodeURIComponent(id)}`;
export const securityEncryption = "/api/security/encryption";
export const securityRotateDek = "/api/security/rotate-dek";
export const projectMembers = (id: string) => `/api/projects/${encodeURIComponent(id)}/members`;
export const projectMember = (id: string, userId: string) =>
  `/api/projects/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`;
export const projectSubscription = (id: string) => `/api/projects/${encodeURIComponent(id)}/subscription`;
