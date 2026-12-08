import type { IssueAggregateInput } from "../plugins/pages";
import type { QueryKey } from "@tanstack/react-query";
import { normalizeChatListFilters, type GetChatInput, type ListChatsInput } from "../chats/schema";
import { normalizeDocListFilters, type ListDocsInput } from "../docs/schema";
import type { InboxTab } from "../inbox/schema";
import { normalizeIssueFilters, type IssueListFilters } from "../issues/schema";

import type { IssueRunListFilters, RunListFilters } from "../runs/schema";
import type { DashboardRange } from "../dashboard/schema";
import type { RuntimeMetricsScope } from "../runtimes/schema";
import type { SearchCategory } from "../search/schema";
import type { UsageRange, UsageScope } from "../usage/schema";

/**
 * The single registry of workspace-scoped TanStack Query keys. Every key starts with `["ws", wsId, resource]`,
 * so a workspace switch, a reconnect resync, or a realtime event can address one workspace's caches at once.
 * Key layout is private to this file: other modules read key segments through the inspectors at the bottom.
 */
const work = <const T extends string>(wsId: string, resource: T) => ["ws", wsId, resource] as const;

/** The root of every query that belongs to one workspace. */
export const workspaceKey = (wsId: string) => ["ws", wsId] as const;

export const workPrefixes = {
  runs: (wsId: string) => work(wsId, "runs"),
  run: (wsId: string) => work(wsId, "run"),
  issueUsage: (wsId: string) => work(wsId, "issue-usage"),
  issueRuns: (wsId: string) => work(wsId, "issue-runs"),
  runEvents: (wsId: string) => work(wsId, "run-events"),
  runInputs: (wsId: string) => work(wsId, "run-inputs"),
  runtimes: (wsId: string) => work(wsId, "runtimes"),
  usage: (wsId: string) => work(wsId, "usage"),
  localSkills: (wsId: string) => work(wsId, "local-skills"),
  runtimeModels: (wsId: string) => work(wsId, "runtime-models"),
  runtimeProviders: (wsId: string) => work(wsId, "runtime-providers"),
  runtimeProfiles: (wsId: string) => work(wsId, "runtime-profiles"),
  agents: (wsId: string) => work(wsId, "agents"),
  agent: (wsId: string) => work(wsId, "agent"),
  guestProjects: (wsId: string) => work(wsId, "guest-projects"),
  squads: (wsId: string) => work(wsId, "squads"),
  memberOverviews: (wsId: string) => work(wsId, "memberOverview"),
  squad: (wsId: string) => work(wsId, "squad"),
  squadActiveGraph: (wsId: string) => work(wsId, "squad-active-graph"),
  chats: (wsId: string) => work(wsId, "chats"),
  chatSummary: (wsId: string) => work(wsId, "chat-summary"),
  chatPinnedAgents: (wsId: string) => work(wsId, "chat-pinned-agents"),
  chat: (wsId: string) => work(wsId, "chat"),
  chatRunEvents: (wsId: string, chatId?: string) =>
    chatId === undefined ? work(wsId, "chat-run-events") : [...work(wsId, "chat-run-events"), chatId] as const,
  chatIssueReceipts: (wsId: string) => work(wsId, "chat-issue-receipt"),
  skills: (wsId: string) => work(wsId, "skills"),
  skill: (wsId: string) => work(wsId, "skill"),
  skillRevisions: (wsId: string) => work(wsId, "skill-revisions"),
  agentSkills: (wsId: string) => work(wsId, "agent-skills"),
  agentPromptRevisions: (wsId: string) => work(wsId, "agent-prompt-revisions"),
  apps: (wsId: string) => work(wsId, "apps"),
  mcpServers: (wsId: string) => work(wsId, "mcp-servers"),
  agentMCPServers: (wsId: string) => work(wsId, "agent-mcp-servers"),
  agentPrivateMCPServers: (wsId: string) => work(wsId, "agent-private-mcp-servers"),
  comments: (wsId: string) => work(wsId, "comments"),
  commentRoutingPreviews: (wsId: string, issueId?: string) =>
    issueId === undefined ? work(wsId, "comment-routing-preview") : [...work(wsId, "comment-routing-preview"), issueId] as const,
  activities: (wsId: string) => work(wsId, "activities"),
  issueAttachments: (wsId: string) => work(wsId, "issue-attachments"),
  projectResources: (wsId: string) => work(wsId, "project-resources"),
  workflow: (wsId: string) => work(wsId, "workflow"),
  project: (wsId: string) => work(wsId, "project"),
  issues: (wsId: string) => work(wsId, "issues"),
  issue: (wsId: string) => work(wsId, "issue"),
  issueSearch: (wsId: string) => work(wsId, "issue-search"),
  issueChildren: (wsId: string) => work(wsId, "issue-children"),
  issueViews: (wsId: string) => work(wsId, "issue-views"),
  issueDependencies: (wsId: string) => work(wsId, "issue-dependencies"),
  issueSubtaskGraph: (wsId: string) => work(wsId, "issue-subtask-graph"),
  issueReviews: (wsId: string) => work(wsId, "issue-reviews"),
  issuePullRequests: (wsId: string) => work(wsId, "issue-pull-requests"),
  issueEnvironments: (wsId: string) => work(wsId, "issue-environments"),
  issueDeliverables: (wsId: string) => work(wsId, "issue-deliverables"),
  issuePeerAsks: (wsId: string) => work(wsId, "issue-peer-asks"),
  issueSummons: (wsId: string) => work(wsId, "issue-summons"),
  issueWakeups: (wsId: string) => work(wsId, "issue-wakeups"),
  chatWakeups: (wsId: string) => work(wsId, "chat-wakeups"),
  docs: (wsId: string) => work(wsId, "docs"),
  doc: (wsId: string) => work(wsId, "doc"),
  docFolders: (wsId: string) => work(wsId, "doc-folders"),
  docRevisions: (wsId: string) => work(wsId, "doc-revisions"),
  docComments: (wsId: string) => work(wsId, "doc-comments"),
  issueTypes: (wsId: string) => work(wsId, "issue-types"),
  messagingChannels: (wsId: string) => work(wsId, "messaging-channels"),
  inbox: (wsId: string) => work(wsId, "inbox"),
  plugins: (wsId: string) => work(wsId, "plugins"),
  agentPlugins: (wsId: string) => work(wsId, "agent-plugins"),
  quickActions: (wsId: string) => work(wsId, "quick-actions"),
  autopilots: (wsId: string) => work(wsId, "autopilots"),
  autopilotRuns: (wsId: string) => work(wsId, "autopilot-runs"),
  workspaceSearch: (wsId: string) => work(wsId, "workspace-search"),
  chatSuggestions: (wsId: string) => work(wsId, "chat-suggestions"),
  dashboard: (wsId: string) => work(wsId, "dashboard"),
  runtimeMetrics: (wsId: string) => work(wsId, "runtime-metrics"),
  modelPricing: (wsId: string) => work(wsId, "model-pricing"),
  securityEncryption: (wsId: string) => work(wsId, "security-encryption"),
  projectMembers: (wsId: string) => work(wsId, "project-members"),
  projectActivities: (wsId: string) => work(wsId, "project-activities"),
  projectSubscription: (wsId: string) => work(wsId, "project-subscription"),
  projectProgress: (wsId: string) => work(wsId, "project-progress"),
  projectFolders: (wsId: string) => work(wsId, "project-folders"),
};

export const workKeys = {
  messageDraft: (wsId: string, userId: string, id: string) => [...work(wsId, "message-draft"), userId, id] as const,
  messagingBindings: (wsId: string, userId: string) => [...work(wsId, "messaging-bindings"), userId] as const,
  runs: (wsId: string, filters: RunListFilters = {}) => [...workPrefixes.runs(wsId), filters] as const,
  issueRuns: (wsId: string, issueRef: string, filters?: IssueRunListFilters) =>
    [...workPrefixes.issueRuns(wsId), issueRef, ...(filters ? [filters] : [])] as const,
  issueRunsInfinite: (wsId: string, issueRef: string, filters?: IssueRunListFilters) =>
    [...workKeys.issueRuns(wsId, issueRef, filters), "infinite"] as const,
  issueRunsAll: (wsId: string, issueRef: string, filters: IssueRunListFilters) =>
    [...workKeys.issueRuns(wsId, issueRef, filters), "all"] as const,
  run: (wsId: string, id: string) => [...workPrefixes.run(wsId), id] as const,
  issueUsage: (wsId: string, issueRef: string, includeDescendants?: boolean) =>
    [...workPrefixes.issueUsage(wsId), issueRef, ...(includeDescendants ? ["descendants"] : [])] as const,
  agentWorkload: (wsId: string) => work(wsId, "agent-workload"),
  runEvents: (wsId: string, id: string) => [...workPrefixes.runEvents(wsId), id] as const,
  runInputs: (wsId: string, id: string) => [...workPrefixes.runInputs(wsId), id] as const,
  runUsage: (wsId: string, id: string) => [...work(wsId, "run-usage"), id] as const,
  runCompare: (wsId: string, leftRunId: string, rightRunId: string) => [...work(wsId, "run-compare"), leftRunId, rightRunId] as const,
  usageSummary: (wsId: string, range: UsageRange, scope: UsageScope) =>
    [...workPrefixes.usage(wsId), "summary", range, scope] as const,
  usageBudget: (wsId: string) => [...workPrefixes.usage(wsId), "budget"] as const,
  runtimes: workPrefixes.runtimes,
  localSkills: (wsId: string, runtimeId: string) => [...workPrefixes.localSkills(wsId), runtimeId] as const,
  runtimeModels: (wsId: string, runtimeId: string) => [...workPrefixes.runtimeModels(wsId), runtimeId] as const,
  runtimeProviders: (wsId: string, runtimeId: string) => [...workPrefixes.runtimeProviders(wsId), runtimeId] as const,
  runtimeProfiles: workPrefixes.runtimeProfiles,
  agents: (wsId: string, includeArchived = false) => [...workPrefixes.agents(wsId), includeArchived] as const,
  agent: (wsId: string, id: string) => [...workPrefixes.agent(wsId), id] as const,
  squads: (wsId: string, includeArchived = false) => [...workPrefixes.squads(wsId), includeArchived] as const,
  squad: (wsId: string, id: string) => [...workPrefixes.squad(wsId), id] as const,
  squadBriefPreview: (wsId: string, id: string) => [...workPrefixes.squad(wsId), id, "brief-preview"] as const,
  squadActiveGraph: (wsId: string, id: string) => [...workPrefixes.squadActiveGraph(wsId), id] as const,
  chats: (wsId: string, filters: ListChatsInput = {}) => [...workPrefixes.chats(wsId), normalizeChatListFilters(filters)] as const,
  chatSummary: workPrefixes.chatSummary,
  chatPinnedAgents: workPrefixes.chatPinnedAgents,
  chatsInfinite: (wsId: string, filters: Omit<ListChatsInput, "cursor"> = {}) =>
    [...workKeys.chats(wsId, filters), "infinite"] as const,
  chat: (wsId: string, id: string, options?: GetChatInput) =>
    [...workPrefixes.chat(wsId), id, ...(options && (options.limit !== undefined || options.beforeTurnSeq !== undefined) ? [options] : [])] as const,
  chatRunEvents: (wsId: string, chatId: string, runId: string) => [...workPrefixes.chatRunEvents(wsId, chatId), runId] as const,
  chatIssueReceipt: (wsId: string, userId: string, chatId: string, messageId: string, issueId: string | null) =>
    [...workPrefixes.chatIssueReceipts(wsId), userId, chatId, messageId, issueId] as const,
  skills: workPrefixes.skills,
  skill: (wsId: string, id: string) => [...workPrefixes.skill(wsId), id] as const,
  skillRevisions: (wsId: string, skillId: string) => [...workPrefixes.skillRevisions(wsId), skillId] as const,
  skillRevision: (wsId: string, skillId: string, revision: number) =>
    [...workPrefixes.skillRevisions(wsId), skillId, revision] as const,
  agentSkills: (wsId: string, agentId: string) => [...workPrefixes.agentSkills(wsId), agentId] as const,
  agentPromptRevisions: (wsId: string, agentId: string) => [...workPrefixes.agentPromptRevisions(wsId), agentId] as const,
  agentPromptRevision: (wsId: string, agentId: string, revision: number) =>
    [...workPrefixes.agentPromptRevisions(wsId), agentId, revision] as const,
  apps: (wsId: string, userId: string) => [...workPrefixes.apps(wsId), userId] as const,
  mcpServers: workPrefixes.mcpServers,
  agentMCPServers: (wsId: string, agentId: string) => [...workPrefixes.agentMCPServers(wsId), agentId] as const,
  agentPrivateMCPServers: (wsId: string, agentId: string) => [...workPrefixes.agentPrivateMCPServers(wsId), agentId] as const,
  memberOverview: (wsId: string, userId: string) => [...workPrefixes.memberOverviews(wsId), userId] as const,
  members: (wsId: string) => work(wsId, "members"),
  departureImpact: (wsId: string, userId: string) => [...work(wsId, "departure-impact"), userId] as const,
  guestProjects: (wsId: string, userId: string) => [...workPrefixes.guestProjects(wsId), userId] as const,
  invites: (wsId: string) => work(wsId, "invites"),
  statuses: (wsId: string) => work(wsId, "statuses"),
  labels: (wsId: string) => work(wsId, "labels"),
  issueTypes: workPrefixes.issueTypes,
  issueProperties: (wsId: string) => work(wsId, "issue-properties"),
  webhooks: (wsId: string) => work(wsId, "webhooks"),
  codeSettings: (wsId: string) => work(wsId, "code-settings"),
  workspaceRepositories: (wsId: string) => work(wsId, "workspace-repositories"),
  messagingChannels: (wsId: string, agentId?: string) => [...workPrefixes.messagingChannels(wsId), agentId ?? null] as const,
  workflows: (wsId: string) => work(wsId, "workflows"),
  workflow: (wsId: string, id: string) => [...workPrefixes.workflow(wsId), id] as const,
  projects: (wsId: string) => work(wsId, "projects"),
  project: (wsId: string, id: string) => [...workPrefixes.project(wsId), id] as const,
  projectResources: (wsId: string, projectId: string) => [...workPrefixes.projectResources(wsId), projectId] as const,
  issues: (wsId: string, filters: IssueListFilters) => [...workPrefixes.issues(wsId), normalizeIssueFilters(filters)] as const,
  issue: (wsId: string, idOrIdentifier: string) => [...workPrefixes.issue(wsId), idOrIdentifier] as const,
  issueSearch: (wsId: string, q: string, limit: number) => [...workPrefixes.issueSearch(wsId), q, limit] as const,
  comments: (wsId: string, issueId: string) => [...workPrefixes.comments(wsId), issueId] as const,
  commentRoutingPreview: (wsId: string, issueId: string, body: string, replyToId?: string) =>
    [...workPrefixes.commentRoutingPreviews(wsId, issueId), body, replyToId] as const,
  activities: (wsId: string, issueId: string) => [...workPrefixes.activities(wsId), issueId] as const,
  issueAttachments: (wsId: string, issueId: string) => [...workPrefixes.issueAttachments(wsId), issueId] as const,
  attachmentPreview: (wsId: string, id: string) => [...work(wsId, "attachment-preview"), id] as const,
  attachmentText: (wsId: string, id: string) => [...work(wsId, "attachment-text"), id] as const,
  pins: (wsId: string) => work(wsId, "pins"),
  issueViews: (wsId: string, projectId?: string, includeCounts = false) =>
    includeCounts
      ? [...workPrefixes.issueViews(wsId), "list", projectId ?? null, "counts"] as const
      : [...workPrefixes.issueViews(wsId), "list", projectId ?? null] as const,
  issueView: (wsId: string, id: string) => [...workPrefixes.issueViews(wsId), "detail", id] as const,
  issueDependencies: (wsId: string, issueId: string) => [...workPrefixes.issueDependencies(wsId), issueId] as const,
  issueDependenciesAmong: (wsId: string, issueIds: readonly string[]) =>
    [...workPrefixes.issueDependencies(wsId), "among", [...issueIds].sort().join(",")] as const,
  issueSubtaskGraph: (wsId: string, issueId: string) => [...workPrefixes.issueSubtaskGraph(wsId), issueId] as const,
  issueChildren: (wsId: string, issueId: string) => [...workPrefixes.issueChildren(wsId), issueId] as const,
  issueReviews: (wsId: string, issueId: string) => [...workPrefixes.issueReviews(wsId), "issue", issueId] as const,
  myIssueReviews: (wsId: string, userId: string) => [...workPrefixes.issueReviews(wsId), "mine", userId] as const,
  reviewDiff: (wsId: string, issueId: string, reviewId: string) => [...workPrefixes.issueReviews(wsId), "diff", issueId, reviewId] as const,
  issuePullRequests: (wsId: string, issueId: string) => [...workPrefixes.issuePullRequests(wsId), issueId] as const,
  issueEnvironments: (wsId: string, issueId: string) => [...workPrefixes.issueEnvironments(wsId), issueId] as const,
  issueEnvironmentLogs: (wsId: string, issueId: string, envId: string) =>
    [...workPrefixes.issueEnvironments(wsId), issueId, "logs", envId] as const,
  issueDeliverables: (wsId: string, issueId: string) => [...workPrefixes.issueDeliverables(wsId), issueId] as const,
  issuePeerAsks: (wsId: string, issueId: string) => [...workPrefixes.issuePeerAsks(wsId), issueId] as const,
  issueSummons: (wsId: string, issueId: string) => [...workPrefixes.issueSummons(wsId), issueId] as const,
  issueWakeups: (wsId: string, issueId: string) => [...workPrefixes.issueWakeups(wsId), issueId] as const,
  chatWakeups: (wsId: string, chatId: string) => [...workPrefixes.chatWakeups(wsId), chatId] as const,
  docs: (wsId: string, filters: ListDocsInput = {}) => [...workPrefixes.docs(wsId), normalizeDocListFilters(filters)] as const,
  doc: (wsId: string, id: string) => [...workPrefixes.doc(wsId), id] as const,
  docFolders: workPrefixes.docFolders,
  docRevisions: (wsId: string, docId: string) => [...workPrefixes.docRevisions(wsId), docId] as const,
  docComments: (wsId: string, docId: string) => [...workPrefixes.docComments(wsId), docId] as const,
  docDiscussionRuns: (wsId: string, docId: string) => [...workPrefixes.docComments(wsId), docId, "runs"] as const,
  inbox: (wsId: string, tab: InboxTab = "inbox") => [...workPrefixes.inbox(wsId), tab] as const,
  inboxCount: (wsId: string) => [...workPrefixes.inbox(wsId), "count"] as const,
  plugins: workPrefixes.plugins,
  pluginPages: (wsId: string) => [...workPrefixes.plugins(wsId), "pages"] as const,
  pluginData: (wsId: string, plugin: string, key: string, project?: string) => [...work(wsId, "plugin-data"), plugin, key, project ?? null] as const,
  issueAggregate: (wsId: string, input: IssueAggregateInput) => [...work(wsId, "issue-aggregate"), input] as const,
  pluginCatalog: (wsId: string) => work(wsId, "plugin-catalog"),
  agentPlugins: (wsId: string, agentId: string) => [...workPrefixes.agentPlugins(wsId), agentId] as const,
  quickActions: workPrefixes.quickActions,
  autopilots: workPrefixes.autopilots,
  autopilotRuns: (wsId: string, autopilotId: string) => [...workPrefixes.autopilotRuns(wsId), autopilotId] as const,
  workspaceSearch: (wsId: string, q: string, category: SearchCategory = "all", limit = 24) =>
    [...workPrefixes.workspaceSearch(wsId), q, category, limit] as const,
  chatSuggestions: (wsId: string, chatId: string, messageId?: string) =>
    [...workPrefixes.chatSuggestions(wsId), chatId, ...(messageId ? [messageId] : [])] as const,
  dashboardSummary: (wsId: string, range: DashboardRange = "30d", projectId: string | null = null) =>
    [...workPrefixes.dashboard(wsId), "summary", range, projectId] as const,
  runtimeMetrics: (wsId: string, runtimeId: string, days = 180, scope: RuntimeMetricsScope = "runtime") =>
    [...workPrefixes.runtimeMetrics(wsId), runtimeId, days, scope] as const,
  modelPricing: workPrefixes.modelPricing,
  securityEncryption: workPrefixes.securityEncryption,
  projectMembers: (wsId: string, projectId: string) => [...workPrefixes.projectMembers(wsId), projectId] as const,
  projectActivities: (wsId: string, projectId: string) => [...workPrefixes.projectActivities(wsId), projectId] as const,
  projectSubscription: (wsId: string, projectId: string) => [...workPrefixes.projectSubscription(wsId), projectId] as const,
  projectProgress: (wsId: string, projectId: string) => [...workPrefixes.projectProgress(wsId), projectId] as const,
  projectFolders: workPrefixes.projectFolders,
};

// Key inspectors. Cache predicates read key segments through these instead of positional indexes.

/** The workspace a work key belongs to, or `undefined` for keys outside the workspace key space. */
export function workKeyWorkspaceId(queryKey: QueryKey): string | undefined {
  return queryKey[0] === "ws" && typeof queryKey[1] === "string" ? queryKey[1] : undefined;
}

/** The resource segment of a work key, such as `"issue"` or `"agent-skills"`. */
export function workKeyResource(queryKey: QueryKey): string | undefined {
  return workKeyWorkspaceId(queryKey) !== undefined && typeof queryKey[2] === "string" ? queryKey[2] : undefined;
}

/**
 * The entity segment that follows the resource, such as the issue reference of `workKeys.issue`, the project ID of
 * `workKeys.project`, the workflow ID of `workKeys.workflow`, or the issue reference of `workKeys.issueRuns`.
 */
export function workKeyEntityId(queryKey: QueryKey): string | undefined {
  return workKeyResource(queryKey) !== undefined && typeof queryKey[3] === "string" ? queryKey[3] : undefined;
}

export type NormalizedIssueListFilters = ReturnType<typeof normalizeIssueFilters>;

/** The normalized filters of a `workKeys.issues` key. The `workPrefixes.issues` prefix is reserved for those keys. */
export function issueListKeyFilters(queryKey: QueryKey): NormalizedIssueListFilters {
  return queryKey[3] as NormalizedIssueListFilters;
}

/** The chat and run of a `workKeys.chatRunEvents` key, or `undefined` for other keys. */
export function chatRunEventsKeyIds(queryKey: QueryKey): { chatId: string; runId: string } | undefined {
  if (workKeyResource(queryKey) !== "chat-run-events") return undefined;
  const [, , , chatId, runId] = queryKey;
  return typeof chatId === "string" && typeof runId === "string" ? { chatId, runId } : undefined;
}
