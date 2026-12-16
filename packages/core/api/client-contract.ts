import type { MessageDraft, MessagingBindingPreview, MessagingBindings } from "../messaging-channels/message-drafts";
import type { PublishedPluginPages, IssueAggregateInput, IssueAggregate, PluginData, PluginUIPreview } from "../plugins/pages";
/** The API client contract. Type-only, so endpoint modules can type against it without importing the factory. */
import type {
  CreateWorkspaceInviteInput, CreateWorkspaceInviteResponse, DepartureImpact, GuestProjects, Member, MemberList, MemberOverview, PersonalInvite, PublicInvite,
  WorkspaceInviteList,
} from "../members/schema";
import type { IssueDependencies, IssueDependencyEdges } from "../issues/dependencies-schema";
import type { CollabTicket } from "./collab-ticket";
import type { SquadActiveGraph, SubtaskGraph } from "../issues/dag-schema";
import type { IssueReviews, PendingReviews, ReviewDecisionInput } from "../issues/reviews-schema";
import type {
  CreateReviewLineCommentInput, ReviewDiffResponse, ReviewLineComment,
} from "../reviews/schema";
import type { ActivityList, ProjectActivityList } from "../activities/schema";
import type { Attachment, AttachmentPreview, IssueAttachmentList } from "../attachments/schema";
import type { UploadAttachmentOptions } from "../attachments/upload";
import type {
  Comment, CommentList, CommentRoutingPreview, CommentReactionsResponse, CreateCommentInput, CreateCommentResponse, UpdateCommentInput,
} from "../comments/schema";
import type { Pin, PinList, CreatePinInput, PinItemType } from "../pins/schema";
import type {
  AgentPromptRevision, AgentPromptRevisionList, AgentSmokeTestResult, AgentWorkloadList, Agent, AgentList, CreateAgentInput,
  GenerateAgentDraft, GenerateAgentDraftInput, ListAgentsInput, UpdateAgentInput,
} from "../agents/schema";
import type { Squad, SquadList, SquadArchiveResult, SquadBriefPreviewList, ListSquadsInput, CreateSquadInput, UpdateSquadInput } from "../squads/schema";
import type {
  Chat, ChatDetail, ChatListPage, ChatPinnedAgent, ChatPinnedAgentList, ChatSuggestionList, ChatSummary, PublishChatIssueBundleInput, PublishedIssueBundle, SendChatMessageResponse,
  StopChatRunResponse, ChatQueuedAction, SynthesizeChatDraftInput, SynthesizedChatDraft, ListChatsInput, CreateChatInput, GetChatInput,
  UpdateChatInput, SendChatMessageInput,
} from "../chats/schema";
import type { Apps, AppRegistration } from "../mcp/apps";
import type { AccountScope, MCPServer, MCPServerList, MCPOAuthStartResponse, WorkspaceMCPServer, AgentMCPBinding, AgentMCPList, AgentPrivateMCPServer, AgentPrivateMCPList, UpdateMCPServerInput, CreateMCPServerInput, CreateAgentPrivateMCPInput, UpdateAgentPrivateMCPInput } from "../mcp/schema";
import type {
  BrowseDirsResponse, CreateRuntimeProfileInput, DaemonSetupTokenResponse, DeleteRuntimeProfileResult,
  DeleteRuntimeResult, GetRuntimeMetricsInput, ListRuntimeModelsInput, ListRuntimeProvidersInput, LocalSkillScan, RuntimeList,
  RuntimeMetrics, RuntimeModelList, RuntimeProfile, RuntimeProfileList, RuntimeProviderList, RuntimeRateLimitList,
  UpdateRuntimeProfileInput, UpdateRuntimeSharingInput, UpsertRuntimeRateLimitsInput,
} from "../runtimes/schema";
import type { DashboardSummary, DashboardSummaryInput } from "../dashboard/schema";
import type { EncryptionStatus } from "../security/schema";
import type { SkillList, SkillDetail, SkillFile, SkillImportResult, SkillRevision, SkillRevisionList, AgentSkillList, AgentSkillBinding, CreateSkillInput, UpdateSkillInput, UpsertSkillFileInput, ImportSkillUploadInput, ImportSkillGitHubInput, ImportSkillRuntimeInput } from "../skills/schema";
import type {
  Run, RunCompare, RunList, RunEventPage, RunTranscriptPurge, RunUsageList, RunInputList, FallbackRunInputResult, RunListFilters,
  IssueRunListFilters, ListRunEventsInput,
} from "../runs/schema";
import type {
  IssueUsage, ModelPricing, ModelPricingList, UpsertModelPricingInput, UsageBudget, UsageBudgetUpdateInput, UsageSummary, UsageSummaryInput,
} from "../usage/schema";
import type { Status, CreateStatusInput, UpdateStatusInput, ReorderStatusesInput } from "../statuses/schema";
import type { CreateLabelInput, Label, LabelList, UpdateLabelInput } from "../labels/schema";
import type { CreateIssueTypeInput, IssueType, IssueTypeList, UpdateIssueTypeInput } from "../issue-types/schema";
import type {
  CreateIssuePropertyInput, IssueProperty, IssuePropertyList, IssuePropertyWriteValue, UpdateIssuePropertyInput,
} from "../issue-properties/schema";
import type { CreatedWebhook, CreateWebhookInput, UpdateWebhookInput, Webhook, WebhookList } from "../webhooks/schema";
import type {
  UpdateWorkspaceCodeSettingsInput, WorkspaceCodeSettings, WorkspaceRepositoryList,
} from "../code-settings/schema";
import type {
  NotificationPreferences, UpdateNotificationPreferencesInput,
} from "../notifications/schema";
import type {
  MessagingChannel, MessagingChannelList, MessagingChannelProvider, UpsertMessagingChannelInput, WeixinQRPoll, WeixinQRSession,
} from "../messaging-channels/schema";
import type { SearchWorkspaceInput, SearchWorkspaceResponse } from "../search/schema";
import type { ArchiveAllInboxInput, InboxArchiveAllResult, InboxCount, InboxList, InboxTab, IssueSnoozeResult } from "../inbox/schema";
import type {
  AgentPlugin, AgentPluginList, CreatePluginInput, GitPluginPreview, InstallGitPluginInput, InstallPluginTemplateInput,
  Plugin, PluginCatalog, PluginList, PreviewGitPluginInput, PreviewPluginUIInput, ReplacePluginUIInput, SyncGitPluginOptions, UpdatePluginInput,
} from "../plugins/schema";
import type {
  IssuePullRequest, IssuePullRequestList, LinkIssuePullRequestInput,
} from "../pull-requests/schema";
import type {
  CreateQuickActionInput, QuickAction, QuickActionList, RunQuickActionResult, UpdateQuickActionInput,
} from "../quick-actions/schema";
import type {
  Autopilot, AutopilotList, AutopilotRun, AutopilotRunList, CreateAutopilotInput, CronPreview, UpdateAutopilotInput,
} from "../autopilots/schema";
import type { CreateSavedIssueViewInput, SavedIssueView, SavedIssueViewList, UpdateSavedIssueViewInput } from "../issue-views/schema";
import type { Workflow, CreateWorkflowInput, UpdateWorkflowInput } from "../workflows/schema";
import type {
  AddProjectMemberInput, CreateProjectFolderInput, CreateProjectInput, Project, ProjectArchiveResult, ProjectFolder,
  ProjectFolderList, ProjectList, ProjectMember, ProjectMemberList, ProjectProgressTrend, ProjectSubscription,
  ProjectWorkflowPreview, UpdateProjectFolderInput, UpdateProjectInput, UpdateProjectWorkflowInput,
} from "../projects/schema";
import type { ProjectResource, ProjectResourceList, AddProjectResourceInput, UpdateProjectResourceInput } from "../projects/resource-schema";
import type {
  IssueDetail, IssueList, MovedIssue, IssueChildren, ListIssuesInput, CreateIssueInput, UpdateIssueInput, MoveIssueInput,
  BatchIssuesInput, BatchIssuesResult, IssueSubscriptionResult, IssueSubscriberManageResult, IssueReactionsResponse, IssueReadResult,
  DelegateIssueCreationInput, DelegatedIssueCreation,
} from "../issues/schema";
import type {
  CreateChatWakeupInput, CreateIssueWakeupInput, DeleteWakeupResult, UpdateWakeupInput, Wakeup, WakeupList,
} from "../issues/wakeups-schema";
import type { PeerAsk, PeerAskList, ReplyPeerAskInput } from "../issues/peer-asks-schema";
import type { CreateIssueSummonInput, IssueSummon, IssueSummonList } from "../issues/summons-schema";
import type {
  ControlIssueEnvironmentInput, IssueEnvironmentList, IssueEnvironmentLogs,
} from "../issues/environments-schema";
import type {
  CreateIssueDeliverableInput, CreateIssueDeliverableVersionInput, DeleteIssueDeliverableResult,
  IssueDeliverable, IssueDeliverableList,
} from "../issues/deliverables-schema";
import type {
  CreateDocCommentInput, CreateDocFolderInput, CreateDocInput, CreatePrivateDocInput, DeleteDocResult, DocComment, DocCommentList, DocDetail,
  DocDiscussionRuns, DocFolder, DocFolderList, DocList, DocRecoveredDraftSummary, DocRevisionList, ListDocsInput, MoveDocFolderInput,
  MoveDocInput, RollbackDocInput, SetDocVisibilityInput, UpdateDocCommentInput, UpdateDocFolderInput, UpdateDocInput,
} from "../docs/schema";
import type {
  AccessToken, AccountDeletionPreflight, AgentIssueCompletion, AuthProviders, AuthSession, CliRemoteLogin, CreatedAccessToken, InterfaceLanguage, Me,
  LogoutResult, RevokeOtherSessionsResult, SendCodeResult, User,
  VerifyCodeResult, Workspace, WorkspaceRole,
} from "./schema";
import type { RequestScope, WriteScope } from "./request";

export interface CreateWorkspaceInput {
  name: string;
  slug: string;
  issuePrefix?: string;
}

export interface UpdateWorkspaceInput {
  name?: string;
  agentIssueCompletion?: AgentIssueCompletion;
}

export interface CreateTokenInput {
  name: string;
  expiresInDays: 30 | 90 | 365 | null;
}

export interface UpdateMeInput {
  name?: string;
  aboutMe?: string;
  avatar?: string;
  interfaceLanguage?: InterfaceLanguage;
  interfaceLanguageIfUnset?: boolean;
  timezone?: string | null;
}

export interface DeleteAccountInput {
  email: string;
  code: string;
  /** The workspaces the person confirmed will be deleted with the account. */
  workspaceIdsToDelete: string[];
}

export type RunExportFormat = "html" | "mermaid";

export interface ApiClient {
  readonly baseUrl?: string;
  getWorkspaceId(): string | null;
  getAuthProviders(scope?: RequestScope): Promise<AuthProviders>;
  sendCode(email: string): Promise<SendCodeResult>;
  verifyCode(email: string, code: string): Promise<VerifyCodeResult>;
  logout(): Promise<LogoutResult>;
  getCliRemoteLogin(code: string, scope?: RequestScope): Promise<CliRemoteLogin>;
  approveCliRemoteLogin(code: string, scope?: WriteScope): Promise<CliRemoteLogin>;
  cancelCliRemoteLogin(code: string, scope?: WriteScope): Promise<CliRemoteLogin>;
  getMe(scope?: RequestScope): Promise<Me>;
  updateName(name: string): Promise<{ user: User }>;
  updateMe(input: UpdateMeInput): Promise<{ user: User }>;
  getNotificationPreferences(scope?: RequestScope): Promise<NotificationPreferences>;
  updateNotificationPreferences(input: UpdateNotificationPreferencesInput): Promise<NotificationPreferences>;
  listSessions(scope?: RequestScope): Promise<{ sessions: AuthSession[] }>;
  revokeSession(id: string): Promise<void>;
  revokeOtherSessions(): Promise<RevokeOtherSessionsResult>;
  getAccountDeletionPreflight(scope?: RequestScope): Promise<AccountDeletionPreflight>;
  sendAccountDeletionCode(email: string): Promise<SendCodeResult>;
  deleteAccount(input: DeleteAccountInput): Promise<{ deleted: true }>;
  createWorkspace(input: CreateWorkspaceInput): Promise<Workspace>;
  updateWorkspace(input: UpdateWorkspaceInput): Promise<Workspace>;
  deleteWorkspace(confirmSlug: string, scope?: RequestScope): Promise<{ deleted: true }>;
  getWorkspaceCodeSettings(scope?: RequestScope): Promise<WorkspaceCodeSettings>;
  updateWorkspaceCodeSettings(input: UpdateWorkspaceCodeSettingsInput, scope?: WriteScope): Promise<WorkspaceCodeSettings>;
  listWorkspaceRepositories(scope?: RequestScope): Promise<WorkspaceRepositoryList>;
  getEncryptionStatus(scope?: RequestScope): Promise<EncryptionStatus>;
  rotateWorkspaceDek(scope?: WriteScope): Promise<EncryptionStatus>;
  listTokens(scope?: RequestScope): Promise<{ tokens: AccessToken[] }>;
  createToken(input: CreateTokenInput): Promise<CreatedAccessToken>;
  revokeToken(id: string): Promise<void>;
  listWebhooks(scope?: RequestScope): Promise<WebhookList>;
  createWebhook(input: CreateWebhookInput): Promise<CreatedWebhook>;
  updateWebhook(id: string, input: UpdateWebhookInput): Promise<Webhook>;
  deleteWebhook(id: string): Promise<void>;
  testWebhook(id: string): Promise<Webhook>;
  getMessageDraft(id: string, scope?: RequestScope): Promise<MessageDraft>;
  confirmMessageDraft(id: string, input: CreateIssueInput, scope?: WriteScope): Promise<IssueDetail>;
  discardMessageDraft(id: string, scope?: WriteScope): Promise<void>;
  listMessagingBindings(scope?: RequestScope): Promise<MessagingBindings>;
  previewMessagingBinding(code: string, scope?: RequestScope): Promise<MessagingBindingPreview>;
  bindMessagingSender(code: string, scope?: WriteScope): Promise<void>;
  removeMessagingBinding(id: string, scope?: WriteScope): Promise<void>;
  listMessagingChannels(agentId?: string, scope?: RequestScope): Promise<MessagingChannelList>;
  upsertAgentMessagingChannel(
    agentId: string,
    provider: MessagingChannelProvider,
    body: UpsertMessagingChannelInput,
    scope?: WriteScope,
  ): Promise<MessagingChannel>;
  startWeixinQR(agentId: string, scope?: WriteScope): Promise<WeixinQRSession>;
  pollWeixinQR(agentId: string, sessionId: string, scope?: RequestScope): Promise<WeixinQRPoll>;
  deleteMessagingChannel(id: string, scope?: WriteScope): Promise<void>;
  searchWorkspace(input: SearchWorkspaceInput, scope?: RequestScope): Promise<SearchWorkspaceResponse>;
  getMemberOverview(userId: string, scope?: RequestScope): Promise<MemberOverview>;
  listMembers(scope?: RequestScope, search?: string, group?: "members" | "guests"): Promise<MemberList>;
  updateMemberRole(userId: string, role: WorkspaceRole, scope?: WriteScope): Promise<Member>;
  removeMember(userId: string, scope?: WriteScope): Promise<void>;
  signOutMember(userId: string, scope?: WriteScope): Promise<void>;
  getDepartureImpact(userId: string, scope?: RequestScope): Promise<DepartureImpact>;
  getGuestProjects(userId: string, scope?: RequestScope): Promise<GuestProjects>;
  setGuestProjects(userId: string, projectIds: readonly string[], scope?: WriteScope): Promise<GuestProjects>;
  listWorkspaceInvites(scope?: RequestScope): Promise<WorkspaceInviteList>;
  createWorkspaceInvite(input: CreateWorkspaceInviteInput, scope?: WriteScope): Promise<CreateWorkspaceInviteResponse>;
  revokeWorkspaceInvite(id: string, scope?: WriteScope): Promise<void>;
  getPublicInvite(token: string, scope?: RequestScope): Promise<PublicInvite>;
  acceptInvite(token: string): Promise<Workspace>;
  declineInvite(token: string): Promise<void>;
  listPersonalInvites(scope?: RequestScope): Promise<PersonalInvite[]>;
  acceptPersonalInvite(id: string): Promise<Workspace>;
  declinePersonalInvite(id: string): Promise<void>;
  listStatuses(scope?: RequestScope): Promise<{ statuses: Status[] }>;
  createStatus(input: CreateStatusInput): Promise<Status>;
  updateStatus(key: string, input: UpdateStatusInput): Promise<Status>;
  reorderStatuses(input: ReorderStatusesInput): Promise<void>;
  archiveStatus(key: string): Promise<void>;
  listLabels(scope?: RequestScope): Promise<LabelList>;
  createLabel(input: CreateLabelInput): Promise<Label>;
  updateLabel(id: string, input: UpdateLabelInput): Promise<Label>;
  deleteLabel(id: string): Promise<void>;
  listIssueTypes(scope?: RequestScope): Promise<IssueTypeList>;
  createIssueType(input: CreateIssueTypeInput, scope?: WriteScope): Promise<IssueType>;
  updateIssueType(id: string, input: UpdateIssueTypeInput, scope?: WriteScope): Promise<IssueType>;
  deleteIssueType(id: string, scope?: WriteScope): Promise<void>;
  listIssueProperties(scope?: RequestScope): Promise<IssuePropertyList>;
  createIssueProperty(input: CreateIssuePropertyInput, scope?: WriteScope): Promise<IssueProperty>;
  updateIssueProperty(id: string, input: UpdateIssuePropertyInput, scope?: WriteScope): Promise<IssueProperty>;
  reorderIssueProperties(ids: readonly string[], scope?: WriteScope): Promise<IssuePropertyList>;
  archiveIssueProperty(id: string, scope?: WriteScope): Promise<IssueProperty>;
  restoreIssueProperty(id: string, scope?: WriteScope): Promise<IssueProperty>;
  /** Writes one property of an issue; null clears it. Answers with the updated issue. */
  setIssuePropertyValue(issueId: string, propertyId: string, value: IssuePropertyWriteValue, scope?: WriteScope): Promise<IssueDetail>;
  listWorkflows(scope?: RequestScope): Promise<{ workflows: Workflow[] }>;
  getWorkflow(id: string, scope?: RequestScope): Promise<Workflow>;
  createWorkflow(input: CreateWorkflowInput): Promise<Workflow>;
  updateWorkflow(id: string, input: UpdateWorkflowInput): Promise<Workflow>;
  deleteWorkflow(id: string): Promise<void>;
  setDefaultWorkflow(id: string, scope?: WriteScope): Promise<Workflow>;
  listProjects(scope?: RequestScope): Promise<ProjectList>;
  getProject(id: string, scope?: RequestScope): Promise<Project>;
  createProject(input: CreateProjectInput): Promise<Project>;
  updateProject(id: string, input: UpdateProjectInput): Promise<Project>;
  archiveProject(id: string, scope?: WriteScope): Promise<ProjectArchiveResult>;
  restoreProject(id: string, scope?: WriteScope): Promise<Project>;
  deleteProject(id: string, acknowledgement?: import("./errors").ProjectContents): Promise<void>;
  getProjectSubscription(projectId: string, scope?: RequestScope): Promise<ProjectSubscription>;
  subscribeProject(projectId: string, scope?: WriteScope): Promise<ProjectSubscription>;
  unsubscribeProject(projectId: string, scope?: WriteScope): Promise<ProjectSubscription>;
  previewProjectWorkflow(id: string, workflowId: string | null, scope?: RequestScope): Promise<ProjectWorkflowPreview>;
  updateProjectWorkflow(id: string, input: UpdateProjectWorkflowInput): Promise<Project>;
  listProjectResources(projectId: string, scope?: RequestScope): Promise<ProjectResourceList>;
  addProjectResource(projectId: string, input: AddProjectResourceInput): Promise<ProjectResource>;
  updateProjectResource(projectId: string, resourceId: string, input: UpdateProjectResourceInput): Promise<ProjectResource>;
  removeProjectResource(projectId: string, resourceId: string): Promise<void>;
  listProjectMembers(projectId: string, scope?: RequestScope): Promise<ProjectMemberList>;
  listProjectActivities(projectId: string, scope?: RequestScope): Promise<ProjectActivityList>;
  getProjectProgress(projectId: string, scope?: RequestScope): Promise<ProjectProgressTrend>;
  listProjectFolders(scope?: RequestScope): Promise<ProjectFolderList>;
  createProjectFolder(input: CreateProjectFolderInput, scope?: WriteScope): Promise<ProjectFolder>;
  updateProjectFolder(id: string, input: UpdateProjectFolderInput, scope?: WriteScope): Promise<ProjectFolder>;
  reorderProjectFolders(folderIds: readonly string[], scope?: WriteScope): Promise<void>;
  deleteProjectFolder(id: string, scope?: WriteScope): Promise<void>;
  addProjectMember(projectId: string, input: AddProjectMemberInput | string, scope?: WriteScope): Promise<ProjectMember>;
  removeProjectMember(projectId: string, userId: string, scope?: WriteScope): Promise<void>;
  listRuntimes(scope?: RequestScope): Promise<RuntimeList>;
  listRuns(filters?: RunListFilters, scope?: RequestScope): Promise<RunList>;
  listIssueRuns(issueRef: string, filters?: IssueRunListFilters, scope?: RequestScope): Promise<RunList>;
  getRun(id: string, scope?: RequestScope): Promise<Run>;
  cancelRun(id: string, scope?: WriteScope): Promise<Run>;
  retryRun(id: string, scope?: WriteScope): Promise<Run>;
  purgeRunTranscript(id: string, scope?: WriteScope): Promise<RunTranscriptPurge>;
  listRunEvents(id: string, input?: ListRunEventsInput, scope?: RequestScope): Promise<RunEventPage>;
  listRunInputs(id: string, scope?: RequestScope): Promise<RunInputList>;
  fallbackRunInput(runId: string, inputId: string, scope?: WriteScope): Promise<FallbackRunInputResult>;
  getRunUsage(id: string, scope?: RequestScope): Promise<RunUsageList>;
  compareRuns(leftRunId: string, rightRunId: string, scope?: RequestScope): Promise<RunCompare>;
  exportRun(id: string, format: RunExportFormat, scope?: RequestScope & { language?: InterfaceLanguage }): Promise<string>;
  browseRuntimeDirs(runtimeId: string, path?: string): Promise<BrowseDirsResponse>;
  listRuntimeLocalSkills(runtimeId: string, scope?: RequestScope): Promise<LocalSkillScan>;
  listRuntimeModels(runtimeId: string, input?: ListRuntimeModelsInput, scope?: RequestScope): Promise<RuntimeModelList>;
  listRuntimeProviders(runtimeId: string, input?: ListRuntimeProvidersInput, scope?: RequestScope): Promise<RuntimeProviderList>;
  deleteRuntime(runtimeId: string, scope?: WriteScope): Promise<DeleteRuntimeResult>;
  /** Names the runtime's whole machine; the response lists every runtime on it. */
  renameRuntimeMachine(runtimeId: string, machineName: string, scope?: WriteScope): Promise<RuntimeList>;
  /** Sets who may use the runtime's whole machine; the response lists every runtime on it. */
  updateRuntimeSharing(runtimeId: string, input: UpdateRuntimeSharingInput, scope?: WriteScope): Promise<RuntimeList>;
  createDaemonSetupToken(scope?: WriteScope): Promise<DaemonSetupTokenResponse>;
  listRuntimeProfiles(scope?: RequestScope): Promise<RuntimeProfileList>;
  createRuntimeProfile(input: CreateRuntimeProfileInput, scope?: WriteScope): Promise<RuntimeProfile>;
  updateRuntimeProfile(id: string, input: UpdateRuntimeProfileInput, scope?: WriteScope): Promise<RuntimeProfile>;
  deleteRuntimeProfile(id: string, scope?: WriteScope): Promise<DeleteRuntimeProfileResult>;
  getDashboardSummary(input?: DashboardSummaryInput, scope?: RequestScope): Promise<DashboardSummary>;
  getRuntimeMetrics(runtimeId: string, input?: GetRuntimeMetricsInput, scope?: RequestScope): Promise<RuntimeMetrics>;
  upsertRuntimeRateLimits(runtimeId: string, input: UpsertRuntimeRateLimitsInput, scope?: WriteScope): Promise<RuntimeRateLimitList>;
  getUsageSummary(input: UsageSummaryInput, scope?: RequestScope): Promise<UsageSummary>;
  getUsageBudget(scope?: RequestScope): Promise<UsageBudget>;
  updateUsageBudget(input: UsageBudgetUpdateInput, scope?: WriteScope): Promise<UsageBudget>;
  listModelPricing(scope?: RequestScope): Promise<ModelPricingList>;
  upsertModelPricing(input: UpsertModelPricingInput, scope?: WriteScope): Promise<ModelPricing>;
  deleteModelPricing(id: string, scope?: WriteScope): Promise<void>;
  getAgentWorkload(scope?: RequestScope): Promise<AgentWorkloadList>;
  getIssueUsage(issueRef: string, scope?: RequestScope & { includeDescendants?: boolean }): Promise<IssueUsage>;
  listAgents(input?: ListAgentsInput, scope?: RequestScope): Promise<AgentList>;
  getAgent(id: string, scope?: RequestScope): Promise<Agent>;
  enableChiefOfStaff(scope?: WriteScope): Promise<Agent>;
  createAgent(input: CreateAgentInput): Promise<Agent>;
  updateAgent(id: string, input: UpdateAgentInput): Promise<Agent>;
  archiveAgent(id: string): Promise<Agent>;
  restoreAgent(id: string): Promise<Agent>;
  listAgentPromptRevisions(agentId: string, scope?: RequestScope): Promise<AgentPromptRevisionList>;
  getAgentPromptRevision(agentId: string, revision: number, scope?: RequestScope): Promise<AgentPromptRevision>;
  rollbackAgentPrompt(agentId: string, revision: number, scope?: WriteScope): Promise<Agent>;
  generateAgentDraft(input: GenerateAgentDraftInput): Promise<GenerateAgentDraft>;
  smokeTestAgent(agentId: string, scope?: RequestScope): Promise<AgentSmokeTestResult>;
  listSquads(input?: ListSquadsInput, scope?: RequestScope): Promise<SquadList>;
  getSquad(id: string, scope?: RequestScope): Promise<Squad>;
  getSquadBriefPreview(id: string, scope?: RequestScope): Promise<SquadBriefPreviewList>;
  getSquadActiveGraph(id: string, scope?: RequestScope): Promise<SquadActiveGraph>;
  createSquad(input: CreateSquadInput): Promise<Squad>;
  updateSquad(id: string, input: UpdateSquadInput): Promise<Squad>;
  archiveSquad(id: string): Promise<SquadArchiveResult>;
  listChats(input?: ListChatsInput, scope?: RequestScope): Promise<ChatListPage>;
  getChatSummary(scope?: RequestScope): Promise<ChatSummary>;
  listChatPinnedAgents(scope?: RequestScope): Promise<ChatPinnedAgentList>;
  pinChatAgent(agentId: string, scope?: RequestScope): Promise<ChatPinnedAgent>;
  unpinChatAgent(agentId: string, scope?: RequestScope): Promise<void>;
  reorderChatPinnedAgents(agentIds: readonly string[], scope?: RequestScope): Promise<ChatPinnedAgentList>;
  createChat(input: CreateChatInput): Promise<Chat>;
  getChat(id: string, input?: GetChatInput, scope?: RequestScope): Promise<ChatDetail>;
  updateChat(id: string, input: UpdateChatInput): Promise<Chat>;
  sendChatMessage(id: string, input: SendChatMessageInput): Promise<SendChatMessageResponse>;
  listChatRunEvents(chatId: string, runId: string, input?: ListRunEventsInput, scope?: RequestScope): Promise<RunEventPage>;
  stopChatRun(chatId: string, runId: string, queuedAction?: ChatQueuedAction): Promise<StopChatRunResponse>;
  ackChatDraftRecovery(chatId: string, runId: string): Promise<void>;
  listChatSuggestions(chatId: string, scope?: RequestScope): Promise<ChatSuggestionList>;
  refreshChatSuggestions(chatId: string, messageId: string, scope?: RequestScope): Promise<ChatSuggestionList>;
  markChatRead(chatId: string, messageId: string, scope?: RequestScope): Promise<void>;
  setChatPinned(chatId: string, pinned: boolean, scope?: RequestScope): Promise<void>;
  archiveChat(id: string): Promise<Chat>;
  restoreChat(id: string): Promise<Chat>;
  deleteChat(id: string): Promise<void>;
  listSkills(scope?: RequestScope): Promise<SkillList>;
  getSkill(id: string, scope?: RequestScope): Promise<SkillDetail>;
  createSkill(input: CreateSkillInput): Promise<SkillDetail>;
  updateSkill(id: string, input: UpdateSkillInput): Promise<SkillDetail>;
  deleteSkill(id: string): Promise<void>;
  upsertSkillFile(id: string, input: UpsertSkillFileInput): Promise<SkillFile>;
  deleteSkillFile(id: string, path: string): Promise<void>;
  importSkillUpload(input: ImportSkillUploadInput): Promise<SkillImportResult>;
  importSkillGitHub(input: ImportSkillGitHubInput): Promise<SkillImportResult>;
  importSkillRuntime(input: ImportSkillRuntimeInput): Promise<SkillImportResult>;
  refreshSkill(id: string): Promise<SkillDetail>;
  listSkillRevisions(skillId: string, scope?: RequestScope): Promise<SkillRevisionList>;
  getSkillRevision(skillId: string, revision: number, scope?: RequestScope): Promise<SkillRevision>;
  rollbackSkill(skillId: string, revision: number, scope?: WriteScope): Promise<SkillDetail>;
  listAgentSkills(agentId: string, scope?: RequestScope): Promise<AgentSkillList>;
  bindAgentSkill(agentId: string, skillId: string, enabled: boolean): Promise<AgentSkillBinding>;
  unbindAgentSkill(agentId: string, skillId: string): Promise<void>;
  listApps(scope?: RequestScope): Promise<Apps>;
  addCatalogApp(id: string, input: AppRegistration, scope?: WriteScope): Promise<MCPServer>;
  startPersonalApp(id: string, shared: boolean, scope?: WriteScope): Promise<MCPOAuthStartResponse>;
  /** Connects the team account and returns to the Apps page afterwards. */
  startTeamApp(id: string, scope?: WriteScope): Promise<MCPOAuthStartResponse>;
  setPersonalAppMachine(id: string, shared: boolean, scope?: WriteScope): Promise<void>;
  disconnectPersonalApp(id: string, scope?: WriteScope): Promise<void>;
  listMCPServers(scope?: RequestScope): Promise<MCPServerList>;
  createMCPServer(input: CreateMCPServerInput): Promise<MCPServer>;
  updateMCPServer(id: string, input: UpdateMCPServerInput): Promise<MCPServer>;
  deleteMCPServer(id: string): Promise<void>;
  startMCPOAuth(id: string, scope?: WriteScope): Promise<MCPOAuthStartResponse>;
  disconnectMCPOAuth(id: string, scope?: WriteScope): Promise<WorkspaceMCPServer>;
  listAgentMCPServers(agentId: string, scope?: RequestScope): Promise<AgentMCPList>;
  bindAgentMCP(agentId: string, mcpServerId: string, enabled: boolean, accountScope?: AccountScope): Promise<AgentMCPBinding>;
  unbindAgentMCP(agentId: string, mcpServerId: string): Promise<void>;
  listAgentPrivateMCPServers(agentId: string, scope?: RequestScope): Promise<AgentPrivateMCPList>;
  createAgentPrivateMCP(agentId: string, input: CreateAgentPrivateMCPInput): Promise<AgentPrivateMCPServer>;
  updateAgentPrivateMCP(agentId: string, id: string, input: UpdateAgentPrivateMCPInput): Promise<AgentPrivateMCPServer>;
  deleteAgentPrivateMCP(agentId: string, id: string): Promise<void>;
  listIssues(input?: ListIssuesInput, scope?: RequestScope): Promise<IssueList>;
  getIssue(idOrIdentifier: string, scope?: RequestScope): Promise<IssueDetail>;
  listIssueDependencies(idOrIdentifier: string, scope?: RequestScope): Promise<IssueDependencies>;
  listIssueDependenciesAmong(issueIds: readonly string[], scope?: RequestScope): Promise<IssueDependencyEdges>;
  addIssueDependency(idOrIdentifier: string, blocker: string): Promise<void>;
  removeIssueDependency(idOrIdentifier: string, blockerId: string): Promise<void>;
  createIssue(input: CreateIssueInput, scope?: WriteScope): Promise<IssueDetail>;
  delegateIssueCreation(input: DelegateIssueCreationInput, scope?: WriteScope): Promise<DelegatedIssueCreation>;
  publishChatIssue(chatId: string, messageId: string, input: CreateIssueInput, replaceDeletedIssueId?: string): Promise<IssueDetail>;
  getChatIssueReceipt(chatId: string, messageId: string, scope?: RequestScope): Promise<{ issueId: string | null; deletedIssueId?: string }>;
  synthesizeChatDraft(chatId: string, input?: SynthesizeChatDraftInput, scope?: WriteScope): Promise<SynthesizedChatDraft>;
  publishChatIssueBundle(chatId: string, input: PublishChatIssueBundleInput, scope?: WriteScope): Promise<PublishedIssueBundle>;
  getIssueSubtaskGraph(idOrIdentifier: string, scope?: RequestScope): Promise<SubtaskGraph>;
  listIssueReviews(issueId: string, scope?: RequestScope & { latestOnly?: boolean }): Promise<IssueReviews>;
  listMyReviews(scope?: RequestScope): Promise<PendingReviews>;
  decideIssueReview(issueId: string, id: string, input: ReviewDecisionInput): Promise<IssueDetail>;
  reassignIssueReview(issueId: string, id: string, reviewerId: string): Promise<void>;
  getReviewDiff(issueId: string, reviewId: string, scope?: RequestScope & { commentsOnly?: boolean }): Promise<ReviewDiffResponse>;
  createReviewLineComment(issueId: string, reviewId: string, input: CreateReviewLineCommentInput, scope?: WriteScope): Promise<ReviewLineComment>;
  deleteReviewLineComment(issueId: string, reviewId: string, commentId: string, scope?: WriteScope): Promise<void>;
  updateIssue(idOrIdentifier: string, input: UpdateIssueInput): Promise<IssueDetail>;
  issueCollabTicket(id: string, scope?: RequestScope): Promise<CollabTicket>;
  deleteIssue(idOrIdentifier: string): Promise<void>;
  moveIssue(idOrIdentifier: string, input: MoveIssueInput, scope?: WriteScope): Promise<MovedIssue>;
  startDeferredIssue(idOrIdentifier: string, scope?: WriteScope): Promise<IssueDetail>;
  listChildren(idOrIdentifier: string, scope?: RequestScope): Promise<IssueChildren>;
  listIssueSummons(issueRef: string, scope?: RequestScope): Promise<IssueSummonList>;
  summonIssueCollaborator(issueRef: string, input: CreateIssueSummonInput, scope?: RequestScope): Promise<IssueSummon>;
  listIssueEnvironments(issueId: string, scope?: RequestScope): Promise<IssueEnvironmentList>;
  controlIssueEnvironment(issueId: string, input: ControlIssueEnvironmentInput, scope?: WriteScope): Promise<void>;
  getIssueEnvironmentLogs(issueId: string, envId: string, scope?: RequestScope): Promise<IssueEnvironmentLogs>;
  listIssueDeliverables(issueId: string, scope?: RequestScope): Promise<IssueDeliverableList>;
  createIssueDeliverable(issueId: string, input: CreateIssueDeliverableInput, scope?: WriteScope): Promise<IssueDeliverable>;
  createIssueDeliverableVersion(
    issueId: string,
    deliverableId: string,
    input: CreateIssueDeliverableVersionInput,
    scope?: WriteScope,
  ): Promise<IssueDeliverable>;
  deleteIssueDeliverable(issueId: string, deliverableId: string, scope?: WriteScope): Promise<DeleteIssueDeliverableResult>;
  batchIssues(input: BatchIssuesInput, scope?: WriteScope): Promise<BatchIssuesResult>;
  markIssueDuplicate(idOrIdentifier: string, duplicateOf: string | null, scope?: WriteScope): Promise<IssueDetail>;
  toggleIssueReaction(idOrIdentifier: string, emoji: string, scope?: WriteScope): Promise<IssueReactionsResponse>;
  removeIssueReaction(idOrIdentifier: string, emoji: string, scope?: WriteScope): Promise<IssueReactionsResponse>;
  setIssueSubscribed(idOrIdentifier: string, subscribed: boolean, scope?: WriteScope): Promise<IssueSubscriptionResult>;
  addIssueSubscriber(idOrIdentifier: string, userId: string, scope?: WriteScope): Promise<IssueSubscriberManageResult>;
  removeIssueSubscriber(idOrIdentifier: string, userId: string, scope?: WriteScope): Promise<IssueSubscriberManageResult>;
  markIssueRead(idOrIdentifier: string, scope?: WriteScope): Promise<IssueReadResult>;
  listIssueWakeups(issueId: string, scope?: RequestScope): Promise<WakeupList>;
  createIssueWakeup(issueId: string, input: CreateIssueWakeupInput, scope?: WriteScope): Promise<Wakeup>;
  listIssuePeerAsks(issueRef: string, scope?: RequestScope): Promise<PeerAskList>;
  replyIssuePeerAsk(issueRef: string, askId: string, input: ReplyPeerAskInput, scope?: WriteScope): Promise<PeerAsk>;
  cancelIssuePeerAsk(issueRef: string, askId: string, scope?: WriteScope): Promise<PeerAsk>;
  listChatWakeups(chatId: string, scope?: RequestScope): Promise<WakeupList>;
  createChatWakeup(chatId: string, input: CreateChatWakeupInput, scope?: WriteScope): Promise<Wakeup>;
  updateWakeup(id: string, input: UpdateWakeupInput, scope?: WriteScope): Promise<Wakeup>;
  deleteWakeup(id: string, scope?: WriteScope): Promise<DeleteWakeupResult>;
  listDocs(input?: ListDocsInput, scope?: RequestScope): Promise<DocList>;
  createDoc(input: CreateDocInput, scope?: WriteScope): Promise<DocDetail>;
  createPrivateDoc(input: CreatePrivateDocInput, scope?: WriteScope): Promise<DocDetail>;
  setDocVisibility(id: string, input: SetDocVisibilityInput, scope?: WriteScope): Promise<DocDetail>;
  getDocReference(id: string, scope?: RequestScope): Promise<{status: "visible" | "forbidden" | "deleted"; title?: string}>;
  docCollabTicket(id: string, scope?: RequestScope): Promise<CollabTicket>;
  listDocRecoveredDrafts(id: string, scope?: RequestScope): Promise<DocRecoveredDraftSummary[]>;
  getDocRecoveredDraft(id: string, draftId: string, scope?: RequestScope): Promise<string>;
  getDoc(id: string, scope?: RequestScope): Promise<DocDetail>;
  updateDoc(id: string, input: UpdateDocInput, scope?: WriteScope): Promise<DocDetail>;
  moveDoc(id: string, input: MoveDocInput, scope?: WriteScope): Promise<DocDetail>;
  deleteDoc(id: string, scope?: WriteScope): Promise<DeleteDocResult>;
  listDocRevisions(id: string, scope?: RequestScope): Promise<DocRevisionList>;
  rollbackDoc(id: string, input: RollbackDocInput, scope?: WriteScope): Promise<DocDetail>;
  listDocComments(id: string, scope?: RequestScope): Promise<DocCommentList>;
  listDocDiscussionRuns(id: string, scope?: RequestScope): Promise<DocDiscussionRuns>;
  createDocComment(id: string, input: CreateDocCommentInput, scope?: WriteScope): Promise<DocComment>;
  updateDocComment(docId: string, commentId: string, input: UpdateDocCommentInput, scope?: WriteScope): Promise<DocComment>;
  deleteDocComment(docId: string, commentId: string, scope?: WriteScope): Promise<DeleteDocResult>;
  listDocFolders(scope?: RequestScope): Promise<DocFolderList>;
  createDocFolder(input: CreateDocFolderInput, scope?: WriteScope): Promise<DocFolder>;
  updateDocFolder(id: string, input: UpdateDocFolderInput, scope?: WriteScope): Promise<DocFolder>;
  moveDocFolder(id: string, input: MoveDocFolderInput, scope?: WriteScope): Promise<DocFolder>;
  deleteDocFolder(id: string, scope?: WriteScope): Promise<DeleteDocResult>;
  listComments(issueId: string, scope?: RequestScope): Promise<CommentList>;
  previewCommentRouting(issueId: string, input: Pick<CreateCommentInput, "body" | "replyToId">, scope?: RequestScope): Promise<CommentRoutingPreview>;
  createComment(issueId: string, input: CreateCommentInput): Promise<CreateCommentResponse>;
  updateComment(id: string, input: UpdateCommentInput): Promise<Comment>;
  deleteComment(id: string): Promise<void>;
  resolveComment(issueId: string, commentId: string, resolved: boolean, scope?: WriteScope): Promise<Comment>;
  pinComment(issueId: string, commentId: string, pinned: boolean, scope?: WriteScope): Promise<Comment>;
  toggleCommentReaction(issueId: string, commentId: string, emoji: string, scope?: WriteScope): Promise<CommentReactionsResponse>;
  listActivities(issueId: string, scope?: RequestScope): Promise<ActivityList>;
  uploadAttachment(file: File, options?: UploadAttachmentOptions): Promise<Attachment>;
  deleteAttachment(id: string): Promise<void>;
  /** The start of a text attachment the caller may download; `unsupported_media_type` for other files. */
  previewAttachment(id: string, scope?: RequestScope): Promise<AttachmentPreview>;
  /** The whole attachment read as text, for copying a file whose preview was cut short. */
  attachmentText(id: string, scope?: RequestScope): Promise<string>;
  listIssueAttachments(issueId: string, scope?: RequestScope): Promise<IssueAttachmentList>;
  listPins(scope?: RequestScope): Promise<PinList>;
  createPin(input: CreatePinInput): Promise<Pin>;
  deletePin(itemType: PinItemType, itemId: string): Promise<void>;
  reorderPins(ids: readonly string[]): Promise<PinList>;
  /** Lists the saved views of the issues page, or of one project page when `projectId` is given. */
  listIssueViews(projectId?: string, scope?: RequestScope & { includeCounts?: boolean }): Promise<SavedIssueViewList>;
  getIssueView(id: string, scope?: RequestScope): Promise<SavedIssueView>;
  createIssueView(input: CreateSavedIssueViewInput): Promise<SavedIssueView>;
  updateIssueView(id: string, input: UpdateSavedIssueViewInput): Promise<SavedIssueView>;
  deleteIssueView(id: string): Promise<void>;
  listInbox(tab?: InboxTab, scope?: RequestScope): Promise<InboxList>;
  getInboxCount(scope?: RequestScope): Promise<InboxCount>;
  markInboxRead(id: string, scope?: WriteScope): Promise<void>;
  markInboxUnread(id: string, scope?: WriteScope): Promise<void>;
  markAllInboxRead(scope?: WriteScope): Promise<void>;
  archiveAllInbox(input: ArchiveAllInboxInput, scope?: WriteScope): Promise<InboxArchiveAllResult>;
  archiveInboxItem(id: string, scope?: WriteScope): Promise<void>;
  unarchiveInboxItem(id: string, scope?: WriteScope): Promise<void>;
  snoozeInboxItem(id: string, snoozedUntil: string, scope?: WriteScope): Promise<void>;
  unsnoozeInboxItem(id: string, scope?: WriteScope): Promise<void>;
  snoozeIssue(idOrIdentifier: string, snoozedUntil: string, scope?: WriteScope): Promise<IssueSnoozeResult>;
  unsnoozeIssue(idOrIdentifier: string, scope?: WriteScope): Promise<IssueSnoozeResult>;
  listPluginPages(scope?: RequestScope): Promise<PublishedPluginPages>;
  getPluginData(pluginId: string, key: string, projectId?: string, scope?: RequestScope): Promise<PluginData>;
  aggregateIssues(input: IssueAggregateInput, scope?: RequestScope): Promise<IssueAggregate>;
  listPlugins(scope?: RequestScope): Promise<PluginList>;
  getPlugin(id: string, scope?: RequestScope): Promise<Plugin>;
  listPluginCatalog(scope?: RequestScope): Promise<PluginCatalog>;
  installPluginTemplate(input: InstallPluginTemplateInput, scope?: WriteScope): Promise<Plugin>;
  previewGitPlugin(input: PreviewGitPluginInput, scope?: WriteScope): Promise<GitPluginPreview>;
  installGitPlugin(input: InstallGitPluginInput, scope?: WriteScope): Promise<Plugin>;
  syncGitPlugin(id: string, options?: SyncGitPluginOptions, scope?: WriteScope): Promise<Plugin>;
  createPlugin(input: CreatePluginInput, scope?: WriteScope): Promise<Plugin>;
  updatePlugin(id: string, input: UpdatePluginInput, scope?: WriteScope): Promise<Plugin>;
  deletePlugin(id: string, scope?: WriteScope): Promise<void>;
  previewPluginUI(input: PreviewPluginUIInput, scope?: WriteScope): Promise<PluginUIPreview>;
  replacePluginUI(id: string, input: ReplacePluginUIInput, scope?: WriteScope): Promise<Plugin>;
  listAgentPlugins(agentId: string, scope?: RequestScope): Promise<AgentPluginList>;
  setAgentPlugin(agentId: string, pluginId: string, enabled: boolean, scope?: WriteScope): Promise<AgentPlugin>;
  removeAgentPlugin(agentId: string, pluginId: string, scope?: WriteScope): Promise<void>;
  listIssuePullRequests(issueId: string, scope?: RequestScope): Promise<IssuePullRequestList>;
  linkIssuePullRequest(issueId: string, input: LinkIssuePullRequestInput, scope?: WriteScope): Promise<IssuePullRequest>;
  unlinkIssuePullRequest(issueId: string, prId: string, scope?: WriteScope): Promise<void>;
  listQuickActions(scope?: RequestScope): Promise<QuickActionList>;
  createQuickAction(input: CreateQuickActionInput, scope?: WriteScope): Promise<QuickAction>;
  updateQuickAction(id: string, input: UpdateQuickActionInput, scope?: WriteScope): Promise<QuickAction>;
  deleteQuickAction(id: string, scope?: WriteScope): Promise<void>;
  runQuickAction(id: string, issueId: string, scope?: WriteScope): Promise<RunQuickActionResult>;
  listAutopilots(scope?: RequestScope): Promise<AutopilotList>;
  createAutopilot(input: CreateAutopilotInput, scope?: WriteScope): Promise<Autopilot>;
  updateAutopilot(id: string, input: UpdateAutopilotInput, scope?: WriteScope): Promise<Autopilot>;
  deleteAutopilot(id: string, scope?: WriteScope): Promise<void>;
  triggerAutopilot(id: string, scope?: WriteScope): Promise<AutopilotRun>;
  listAutopilotRuns(id: string, scope?: RequestScope): Promise<AutopilotRunList>;
  previewAutopilotCron(expression: string, timezone?: string, scope?: RequestScope): Promise<CronPreview>;
}
