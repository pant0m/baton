import { matchQuery, type QueryClient, type QueryFilters, type QueryKey } from "@tanstack/react-query";
import type { Agent } from "../agents/schema";
import { ApiError } from "../api/errors";
import type { Me } from "../api/schema";
import { authKeys } from "../auth/queries";
import type { CommentList } from "../comments/schema";
import type { DocDetail } from "../docs/schema";
import type { SavedIssueView, SavedIssueViewList } from "../issue-views/schema";
import type { IssueDetail } from "../issues/schema";
import { notificationKeys } from "../notifications/queries";
import { tokenKeys } from "./tokens";
import { workKeys, workPrefixes, workspaceKey } from "./work-keys";

/**
 * Cache rules for writes that views perform outside a `@baton/core` mutation hook (for example, to keep write-only
 * secrets out of the mutation cache). Views call these instead of touching the `QueryClient` directly, so every
 * entity's invalidation rule lives in `@baton/core`.
 */

async function refreshQueries(client: QueryClient, filters: readonly QueryFilters[]) {
  // Cancel first so a read that started before the write cannot land after the invalidation.
  await Promise.all(filters.map(filter => client.cancelQueries(filter)));
  await Promise.all(filters.map(filter => client.invalidateQueries(filter)));
}

/** Cancels an in-flight read of one exact key, then marks it stale so its observers refetch. */
export function refreshExactQuery(client: QueryClient, queryKey: QueryKey): Promise<void> {
  return refreshQueries(client, [{ queryKey, exact: true }]);
}

// Account

export function setCachedMe(client: QueryClient, me: Me): void {
  client.setQueryData(authKeys.me, me);
}

export function clearWorkspaceCache(client: QueryClient, wsId: string): void {
  client.removeQueries({ queryKey: workspaceKey(wsId) });
}

export async function forgetWorkspaceMembership(client: QueryClient, wsId: string): Promise<void> {
  await client.cancelQueries({ queryKey: authKeys.me, exact: true });
  client.setQueryData<Me>(authKeys.me, me => me && {
    ...me, workspaces: me.workspaces.filter(ws => ws.id !== wsId),
  });
  clearWorkspaceCache(client, wsId);
  void client.invalidateQueries({ queryKey: authKeys.me, exact: true });
}

export function watchWorkspaceAccess(client: QueryClient, wsId: string): () => void {
  // Resource permissions also return 403. Only a fresh session can establish that membership ended.
  const recheck = (error: unknown) => {
    if (error instanceof ApiError && error.status === 403) {
      void client.invalidateQueries({ queryKey: authKeys.me, exact: true }, { cancelRefetch: false });
    }
  };
  const stopQueries = client.getQueryCache().subscribe(event => {
    if (event.type === "updated" && event.action.type === "error" && matchQuery({ queryKey: workspaceKey(wsId) }, event.query)) {
      recheck(event.action.error);
    }
  });
  const stopMutations = client.getMutationCache().subscribe(event => {
    if (event.type === "updated" && event.action.type === "error") recheck(event.action.error);
  });
  return () => {
    stopQueries();
    stopMutations();
  };
}

export function invalidateAccessTokens(client: QueryClient): Promise<void> {
  return client.invalidateQueries({ queryKey: tokenKeys.all });
}

export function refreshWebhooks(client: QueryClient, wsId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.webhooks(wsId));
}

export function refreshWorkspaceCodeSettings(client: QueryClient, wsId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.codeSettings(wsId));
}

export function refreshWorkspaceRepositories(client: QueryClient, wsId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.workspaceRepositories(wsId));
}

export function refreshNotificationPreferences(client: QueryClient): Promise<void> {
  return refreshExactQuery(client, notificationKeys.preferences);
}

export function refreshMessagingBindings(client: QueryClient, wsId: string, userId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.messagingBindings(wsId, userId));
}

export function refreshMessagingChannels(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [{ queryKey: workPrefixes.messagingChannels(wsId) }]);
}

export function refreshInbox(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [{ queryKey: workPrefixes.inbox(wsId) }]);
}

export function refreshPlugins(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workKeys.plugins(wsId), exact: true },
    { queryKey: workPrefixes.agentPlugins(wsId) },
  ]);
}

export function refreshIssuePullRequests(client: QueryClient, wsId: string, issueId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.issuePullRequests(wsId, issueId));
}

export function refreshRuntimeProfiles(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workKeys.runtimeProfiles(wsId), exact: true },
    { queryKey: workPrefixes.runtimes(wsId) },
  ]);
}

export function refreshIssueEnvironments(client: QueryClient, wsId: string, issueId: string): Promise<void> {
  return refreshQueries(client, [{ queryKey: workKeys.issueEnvironments(wsId, issueId) }]);
}

export function refreshIssueDeliverables(client: QueryClient, wsId: string, issueId: string): Promise<void> {
  return refreshQueries(client, [{ queryKey: workKeys.issueDeliverables(wsId, issueId) }]);
}

export function refreshDocs(client: QueryClient, wsId: string, docId?: string): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workPrefixes.docs(wsId) },
    ...(docId
      ? [
        { queryKey: workKeys.doc(wsId, docId), exact: true },
        { queryKey: workKeys.docRevisions(wsId, docId), exact: true },
      ]
      : []),
  ]);
}

export function adoptDocDetail(client: QueryClient, wsId: string, doc: DocDetail): void {
  const key = workKeys.doc(wsId, doc.id);
  void client.cancelQueries({ queryKey: key, exact: true });
  client.setQueryData<DocDetail>(key, doc);
  void client.invalidateQueries({ queryKey: workPrefixes.docs(wsId) });
  void client.invalidateQueries({ queryKey: workKeys.docRevisions(wsId, doc.id), exact: true });
}

export function refreshIssueTypes(client: QueryClient, wsId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.issueTypes(wsId));
}

export function refreshIssueSummons(client: QueryClient, wsId: string, issueId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.issueSummons(wsId, issueId));
}

export function refreshQuickActions(client: QueryClient, wsId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.quickActions(wsId));
}

export function refreshAutopilots(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workKeys.autopilots(wsId), exact: true },
    { queryKey: workPrefixes.autopilotRuns(wsId) },
  ]);
}

// Projects

export function refreshProjectResources(client: QueryClient, wsId: string, projectId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.projectResources(wsId, projectId));
}

export function refreshProjectMembers(client: QueryClient, wsId: string, projectId: string): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workKeys.projectMembers(wsId, projectId), exact: true },
    { queryKey: workKeys.project(wsId, projectId), exact: true },
    { queryKey: workKeys.projects(wsId), exact: true },
  ]);
}

export function refreshDashboard(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [{ queryKey: workPrefixes.dashboard(wsId) }]);
}

export function refreshRuntimeMetrics(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [{ queryKey: workPrefixes.runtimeMetrics(wsId) }]);
}

export function refreshModelPricing(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workKeys.modelPricing(wsId), exact: true },
    { queryKey: workPrefixes.usage(wsId) },
    { queryKey: workPrefixes.dashboard(wsId) },
    { queryKey: workPrefixes.runtimeMetrics(wsId) },
  ]);
}

export function refreshEncryptionStatus(client: QueryClient, wsId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.securityEncryption(wsId));
}

// Agents, skills, and MCP servers

/**
 * Writes a saved agent into its detail cache and marks the agent lists, detail and prompt history stale. When the
 * saving dialog is no longer on screen (`isCurrent` is false), nothing refetches until the caches are observed again.
 */
export async function cacheSavedAgent(client: QueryClient, wsId: string, saved: Agent, isCurrent: () => boolean) {
  const list = { queryKey: workPrefixes.agents(wsId) };
  const detail = { queryKey: workKeys.agent(wsId, saved.id), exact: true };
  await Promise.all([client.cancelQueries(list), client.cancelQueries(detail)]);
  client.setQueryData(detail.queryKey, saved);
  const refetchType = isCurrent() ? "active" : "none";
  void client.invalidateQueries({ ...list, refetchType });
  void client.invalidateQueries({ ...detail, refetchType });
  void client.invalidateQueries({ queryKey: workKeys.agentPromptRevisions(wsId, saved.id), exact: true, refetchType });
}

export function refreshAgentSkills(client: QueryClient, wsId: string, agentId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.agentSkills(wsId, agentId));
}

export function refreshAgentPrivateMCPServers(client: QueryClient, wsId: string, agentId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.agentPrivateMCPServers(wsId, agentId));
}

/** Refreshes the shared MCP server list; an edit also changes every agent binding that embeds the server. */
export function refreshMCPServers(client: QueryClient, wsId: string, { edited = false } = {}): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workKeys.mcpServers(wsId), exact: true },
    { queryKey: workPrefixes.apps(wsId) },
    ...(edited ? [{ queryKey: workPrefixes.agentMCPServers(wsId) }] : []),
  ]);
}

// Issues, comments, and reviews

export function invalidateIssueActivities(client: QueryClient, wsId: string, issueId: string): Promise<void> {
  return client.invalidateQueries({ queryKey: workKeys.activities(wsId, issueId), exact: true });
}

export function refreshReviewDiff(client: QueryClient, wsId: string, issueId: string, reviewId: string): Promise<void> {
  return refreshQueries(client, [{ queryKey: workKeys.reviewDiff(wsId, issueId, reviewId) }]);
}

export function refreshSubtaskGraph(client: QueryClient, wsId: string, issueId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.issueSubtaskGraph(wsId, issueId));
}

export function refreshSquadActiveGraph(client: QueryClient, wsId: string, squadId: string): Promise<void> {
  return refreshExactQuery(client, workKeys.squadActiveGraph(wsId, squadId));
}

export function invalidateGraphViews(client: QueryClient, wsId: string): Promise<void> {
  return refreshQueries(client, [
    { queryKey: workPrefixes.issueSubtaskGraph(wsId) },
    { queryKey: workPrefixes.squadActiveGraph(wsId) },
  ]);
}

/** A review decision, reassignment, or gate change moves the issue and records activity. */
export async function invalidateIssueReviewState(client: QueryClient, wsId: string, issueId: string): Promise<void> {
  await Promise.all([
    client.invalidateQueries({ queryKey: workPrefixes.issueReviews(wsId) }),
    client.invalidateQueries({ queryKey: workPrefixes.issueDeliverables(wsId) }),
    client.invalidateQueries({ queryKey: workPrefixes.issue(wsId) }),
    client.invalidateQueries({ queryKey: workPrefixes.issues(wsId) }),
    client.invalidateQueries({ queryKey: workPrefixes.issueSubtaskGraph(wsId) }),
    client.invalidateQueries({ queryKey: workPrefixes.squadActiveGraph(wsId) }),
    client.invalidateQueries({ queryKey: workKeys.activities(wsId, issueId) }),
  ]);
}

/** Seeds the detail cache under another reference (such as the identifier) unless it already holds a snapshot. */
export function primeIssueDetail(client: QueryClient, wsId: string, ref: string, issue: IssueDetail): void {
  const key = workKeys.issue(wsId, ref);
  if (!client.getQueryData(key)) client.setQueryData(key, issue);
}

/**
 * After a revision conflict is resolved by keeping the server's text, adopts that text in every cached detail of
 * the issue that is not newer, then refetches a complete snapshot (the conflict response has no attachment set).
 */
export function adoptIssueText(
  client: QueryClient, wsId: string, refs: Iterable<string>,
  current: { title: string; description: string; revision: number },
): void {
  for (const ref of new Set(refs)) {
    const key = workKeys.issue(wsId, ref);
    void client.cancelQueries({ queryKey: key, exact: true });
    client.setQueryData<IssueDetail>(key, previous => previous && previous.revision <= current.revision
      ? { ...previous, title: current.title, description: current.description }
      : previous);
    void client.invalidateQueries({ queryKey: key, exact: true });
  }
}

/** Adopts a comment revision in the issue's comment list unless the cached comment is newer, then refetches. */
export function adoptCommentRevision(
  client: QueryClient, wsId: string, issueId: string, commentId: string,
  current: { body: string; revision: number },
): void {
  const key = workKeys.comments(wsId, issueId);
  void client.cancelQueries({ queryKey: key, exact: true });
  client.setQueryData<CommentList>(key, list => list && ({
    ...list, comments: list.comments.map(entry => entry.id === commentId && entry.revision <= current.revision
      ? { ...entry, ...current }
      : entry),
  }));
  void client.invalidateQueries({ queryKey: key, exact: true });
}

// Saved issue views

/** Adds or replaces one saved view in the cached list of its page (the issues page or one project page). */
export function upsertCachedIssueView(client: QueryClient, wsId: string, projectId: string | undefined, view: SavedIssueView) {
  client.setQueryData<SavedIssueViewList>(workKeys.issueViews(wsId, projectId), current => current && {
    views: current.views.some(row => row.id === view.id)
      ? current.views.map(row => row.id === view.id ? view : row) : [...current.views, view],
  });
}

export function invalidateIssueViews(client: QueryClient, wsId: string, projectId: string | undefined): Promise<void> {
  return client.invalidateQueries({ queryKey: workKeys.issueViews(wsId, projectId) });
}
