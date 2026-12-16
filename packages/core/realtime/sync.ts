import { hashKey, matchQuery, type Query, type QueryClient, type QueryFilters, type QueryKey } from "@tanstack/react-query";
import { z } from "zod";
import type { Me } from "../api/schema";
import { authKeys } from "../auth/queries";
import { CommentSchema } from "../comments/schema";
import { inviteKeys } from "../members/queries";
import { patchInboxIssueTitle } from "../inbox/cache";
import { cachedIssue, invalidateWithFreshRead, issueDetailFilter, patchIssueReadInCache, removeUnobservedQueries } from "../issues/cache";
import { deferIssueListInvalidation } from "../issues/move";
import { ProjectSchema } from "../projects/schema";
import { resetRunEventCaches } from "../runs/cache";
import type { Run } from "../runs/schema";
import { chatRunEventsKeyIds, issueListKeyFilters, workKeys, workPrefixes, workspaceKey } from "../workspace/work-keys";
import type { RealtimeEvent } from "./socket";

const deleteSchema = z.object({ id: z.string() });
const issueChangeSchema = deleteSchema.extend({ identifier: z.string().optional().catch(undefined) });
const issueTitleSchema = deleteSchema.extend({ title: z.string() });
const issueRefSchema = z.object({ issue_id: z.string() });
const chatRefSchema = z.object({ chat_id: z.string() });
const runChangeSchema = z.object({
  status: z.string().optional(),
  id: z.string(),
  scope: z.string().optional(),
  issue_id: z.string().nullish(),
  chat_id: z.string().nullish(),
  transcript_purged: z.boolean().optional(),
});
const runEventSchema = z.object({
  run_id: z.string(),
  chat_id: z.string().nullish(),
});
const runInputChangeSchema = z.object({
  id: z.string().optional(),
  kind: z.string().optional(),
  run_id: z.string(),
  issue_id: z.string().nullish(),
  chat_id: z.string().nullish(),
});
const commentDeleteSchema = issueRefSchema.extend({ id: z.string(), placeholder: z.boolean() });
const projectRefSchema = z.object({ project_id: z.string() });
const docRefSchema = z.object({ doc_id: z.string() });
const positionChangeSchema = z.object({ status_key: z.string() });
const wakeupChangeSchema = z.object({
  id: z.string().optional(),
  issue_id: z.string().nullish(),
  chat_id: z.string().nullish(),
});

const guestIdentityEvents = new Set([
  "project:created", "project:updated", "project:deleted", "issue:created", "issue:updated", "issue:deleted",
  "run:changed", "comment:created", "comment:updated", "comment:deleted",
  "doc:access_changed", "doc:changed", "doc:deleted", "doc_comment:changed",
]);

const pendingLogRefresh = new WeakSet<Query>();

function refreshRunEvents(client: QueryClient, queryKey: QueryKey) {
  const filter = { queryKey, exact: true };
  const cache = client.getQueryCache();
  const query = cache.find(filter);
  if (!query || pendingLogRefresh.has(query)) return;
  if (query.state.fetchStatus === "idle") {
    void client.invalidateQueries(filter);
    return;
  }

  pendingLogRefresh.add(query);
  const unsubscribe = cache.subscribe(event => {
    if (event.query !== query) return;
    if (event.type !== "removed" && query.state.fetchStatus !== "idle") return;
    unsubscribe();
    // Refetch after the current action has committed the cursor and notified observers.
    queueMicrotask(() => {
      pendingLogRefresh.delete(query);
      if (cache.find(filter) !== query) return;
      const completed = event.type === "updated" && event.action.type === "success";
      void client.invalidateQueries({ ...filter, refetchType: completed ? "all" : "active" }, { cancelRefetch: false });
    });
  });
}

export function refreshPersonalInvites(client: QueryClient): Promise<void> {
  return invalidateWithFreshRead(client, { queryKey: inviteKeys.personal });
}

function applyPersonalEvents(client: QueryClient, events: readonly RealtimeEvent[]): void {
  for (const { type } of events) {
    switch (type) {
      case "personal_invites:changed":
        void refreshPersonalInvites(client);
        void invalidateWithFreshRead(client, { queryKey: authKeys.me, exact: true });
        return;
    }
  }
}

export function applyRealtimeEvents(client: QueryClient, wsId: string | null, events: readonly RealtimeEvent[]): void {
  applyPersonalEvents(client, events);
  if (wsId === null) return;
  const guest = client.getQueryData<Me>(authKeys.me)?.workspaces?.some(ws => ws.id === wsId && ws.role === "guest");
  const byKey = new Map<string, QueryFilters>();
  const logKeys = new Map<string, QueryKey>();
  const purgedRuns = new Set<string>();
  const broadPrefixes = new Map<string, QueryFilters>();
  const detailRefs = new Map<string, string | undefined>();
  const deletedFilters: QueryFilters[] = [];
  const positionStatuses = new Set<string>();
  let allLists = false;
  let readFilteredLists = false;
  let workspaceChanged = false;
  let waitReasonsChanged = false;

  const include = (queryKey: QueryKey, exact = true) => {
    const filters = exact ? byKey : broadPrefixes;
    filters.set(hashKey(queryKey), { queryKey, exact });
  };
  const includeIssueDetail = (id: string, identifier?: string) => {
    detailRefs.set(id, identifier ?? detailRefs.get(id));
  };
  const includeIssueFamilies = () => {
    include(workPrefixes.issue(wsId), false);
    include(workPrefixes.issueChildren(wsId), false);
    include(workPrefixes.issueDependencies(wsId), false);
    include(workPrefixes.issueSubtaskGraph(wsId), false);
    include(workPrefixes.squadActiveGraph(wsId), false);
    include(workPrefixes.activities(wsId), false);
  };
  const includeDocAccess = () => {
    include(workPrefixes.docs(wsId), false);
    include(workPrefixes.doc(wsId), false);
    include(workPrefixes.docComments(wsId), false);
    include(workPrefixes.docRevisions(wsId), false);
    include(workPrefixes.issueReviews(wsId), false);
    include(workPrefixes.issueDeliverables(wsId), false);
    include(workPrefixes.inbox(wsId), false);
    include(workPrefixes.workspaceSearch(wsId), false);
  };
  const includeProjects = () => {
    include(workKeys.projects(wsId));
    include(workPrefixes.project(wsId), false);
    include(workPrefixes.projectProgress(wsId), false);
  };
  const includeWorkflows = () => {
    include(workKeys.workflows(wsId));
    include(workPrefixes.workflow(wsId), false);
  };
  const removeIdleDetail = (filter: QueryFilters) => {
    // Keep pending imperative reads so their callers receive the replacement result.
    removeUnobservedQueries(client, {
      ...filter,
      predicate: query => query.state.fetchStatus === "idle" && (filter.predicate?.(query) ?? true),
    });
  };

  for (const { type, payload, workspace_id } of events) {
    if (workspace_id !== wsId) continue;
    if (guest && guestIdentityEvents.has(type)) include(workPrefixes.agents(wsId), false);
    if (["agent:changed", "runtime:changed", "run:changed", "issue:created", "issue:updated", "issue:deleted",
      "project:updated", "project:deleted", "member:changed", "workspace:changed"].includes(type)) {
      include(workPrefixes.memberOverviews(wsId), false);
      include(workPrefixes.squad(wsId), false);
    }
    switch (type) {
      case "issue:created":
      case "issue:updated":
      case "issue:deleted": {
        if (type === "issue:deleted") include(workPrefixes.issueReviews(wsId), false);
        const renamed = type === "issue:updated" ? issueTitleSchema.safeParse(payload).data : undefined;
        if (renamed) patchInboxIssueTitle(client, wsId, renamed.id, renamed.title);
        const parsed = issueChangeSchema.safeParse(payload);
        if (parsed.success) {
          const { id, identifier } = parsed.data;
          const alias = identifier ?? cachedIssue(client, wsId, id)?.identifier;
          includeIssueDetail(id, alias);
          include(workPrefixes.commentRoutingPreviews(wsId, id), false);
          if (type === "issue:deleted") {
            const detail = issueDetailFilter(client, wsId, id, alias);
            deletedFilters.push(detail);
            removeIdleDetail(detail);
            include(workKeys.comments(wsId, id));
            include(workKeys.issueAttachments(wsId, id));
            include(workKeys.issueEnvironments(wsId, id), false);
            include(workKeys.issueDeliverables(wsId, id));
            include(workKeys.issuePeerAsks(wsId, id));
            include(workKeys.issueWakeups(wsId, id));
          }
        }
        allLists = true;
        includeIssueFamilies();
        includeProjects();
        include(workKeys.pins(wsId));
        break;
      }
      case "issue_positions:changed": {
        const parsed = positionChangeSchema.safeParse(payload);
        if (parsed.success) positionStatuses.add(parsed.data.status_key);
        else allLists = true;
        includeIssueFamilies();
        break;
      }
      case "comment:created":
      case "comment:updated":
      case "comment:deleted": {
        const issueId = type === "comment:deleted"
          ? commentDeleteSchema.safeParse(payload).data?.issue_id
          : CommentSchema.safeParse(payload).data?.issueId;
        if (issueId !== undefined) {
          include(workKeys.comments(wsId, issueId));
          if (type !== "comment:created") include(workKeys.issueRuns(wsId, issueId), false);
          include(workPrefixes.commentRoutingPreviews(wsId, issueId), false);
          include(workKeys.issueAttachments(wsId, issueId));
        } else {
          include(workPrefixes.comments(wsId), false);
          include(workPrefixes.commentRoutingPreviews(wsId), false);
          include(workPrefixes.issueAttachments(wsId), false);
        }
        break;
      }
      case "activity:created": {
        include(workPrefixes.issueReviews(wsId), false);
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.activities(wsId, parsed.data.issue_id));
          include(workKeys.issueSummons(wsId, parsed.data.issue_id));
        } else {
          include(workPrefixes.activities(wsId), false);
          include(workPrefixes.issueSummons(wsId), false);
        }
        break;
      }
      case "issue_attachments:changed": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          const issueId = parsed.data.issue_id;
          includeIssueDetail(issueId);
          include(workKeys.issueAttachments(wsId, issueId));
          include(workKeys.comments(wsId, issueId));
        } else {
          include(workPrefixes.issue(wsId), false);
          include(workPrefixes.issueAttachments(wsId), false);
          include(workPrefixes.comments(wsId), false);
        }
        break;
      }
      case "project:created":
      case "project:updated": {
        if (type === "project:updated") includeDocAccess();
        const parsed = ProjectSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.project(wsId, parsed.data.id));
          include(workKeys.projectMembers(wsId, parsed.data.id));
        } else {
          include(workPrefixes.project(wsId), false);
          include(workPrefixes.projectMembers(wsId), false);
        }
        include(workKeys.projects(wsId));
        include(workPrefixes.projectProgress(wsId), false);
        include(workKeys.workspaceRepositories(wsId));
        include(workKeys.pins(wsId));
        break;
      }
      case "project:deleted": {
        includeDocAccess();
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          const detail = workKeys.project(wsId, parsed.data.id);
          const filter = { queryKey: detail, exact: true };
          deletedFilters.push(filter);
          removeIdleDetail(filter);
          include(detail);
        } else include(workPrefixes.project(wsId), false);
        includeIssueFamilies();
        include(workKeys.projects(wsId));
        include(workPrefixes.projectProgress(wsId), false);
        include(workKeys.workspaceRepositories(wsId));
        allLists = true;
        include(workKeys.pins(wsId));
        // Views saved on the deleted project's page are removed with it.
        include(workPrefixes.issueViews(wsId), false);
        break;
      }
      case "project_resource:changed": {
        const parsed = projectRefSchema.safeParse(payload);
        if (parsed.success) include(workKeys.projectResources(wsId, parsed.data.project_id));
        else include(workPrefixes.projectResources(wsId), false);
        include(workKeys.workspaceRepositories(wsId));
        break;
      }
      case "project_folder:changed": {
        include(workKeys.projectFolders(wsId));
        include(workKeys.projects(wsId));
        include(workPrefixes.project(wsId), false);
        break;
      }
      case "quick_action:changed": {
        include(workKeys.quickActions(wsId));
        break;
      }
      case "label:changed":
        include(workKeys.labels(wsId));
        // Issues embed label summaries, so renames, recolours and deletions reach every issue cache.
        allLists = true;
        includeIssueFamilies();
        break;
      case "issue_property:changed":
        // Issues key their values by property ID, so only the definitions change.
        include(workKeys.issueProperties(wsId));
        break;
      case "issue_type:changed":
        include(workKeys.issueTypes(wsId));
        include(workPrefixes.issueViews(wsId), false);
        allLists = true;
        includeIssueFamilies();
        break;
      case "workspace:changed":
        include(workKeys.codeSettings(wsId));
        workspaceChanged = true;
        break;
      case "member:changed":
        include(workKeys.members(wsId), false);
        include(workPrefixes.agents(wsId), false);
        include(workPrefixes.guestProjects(wsId), false);
        // A role change or a guest's new project list changes what this reader may open.
        includeProjects();
        includeDocAccess();
        includeIssueFamilies();
        allLists = true;
        workspaceChanged = true;
        break;
      case "invite:changed":
        include(workKeys.invites(wsId));
        break;
      case "issue_status:changed":
        include(workKeys.statuses(wsId));
        includeWorkflows();
        break;
      case "issue_workflow:changed":
        include(workPrefixes.issueReviews(wsId), false);
        includeIssueFamilies();
        includeWorkflows();
        includeProjects();
        break;
      case "runtime:changed": {
        include(workKeys.agentWorkload(wsId));
        waitReasonsChanged = true;
        include(workKeys.runtimes(wsId));
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.localSkills(wsId, parsed.data.id));
          include(workKeys.runtimeModels(wsId, parsed.data.id));
        } else {
          include(workPrefixes.localSkills(wsId), false);
          include(workPrefixes.runtimeModels(wsId), false);
        }
        break;
      }
      case "runtime_profile:changed":
        include(workKeys.runtimeProfiles(wsId));
        include(workKeys.runtimes(wsId));
        break;
      case "agent:changed": {
        include(workPrefixes.commentRoutingPreviews(wsId), false);
        include(workKeys.agentWorkload(wsId));
        include(workKeys.chatPinnedAgents(wsId));
        waitReasonsChanged = true;
        include(workPrefixes.agents(wsId), false);
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.agent(wsId, parsed.data.id));
          include(workKeys.agentPromptRevisions(wsId, parsed.data.id));
        } else {
          include(workPrefixes.agent(wsId), false);
          include(workPrefixes.agentPromptRevisions(wsId), false);
        }
        break;
      }
      case "squad:changed": {
        include(workPrefixes.commentRoutingPreviews(wsId), false);
        include(workPrefixes.squads(wsId), false);
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.squad(wsId, parsed.data.id));
          include(workKeys.squadActiveGraph(wsId, parsed.data.id));
        } else {
          include(workPrefixes.squad(wsId), false);
          include(workPrefixes.squadActiveGraph(wsId), false);
        }
        break;
      }
      case "chat:changed": {
        include(workKeys.chatSummary(wsId));
        include(workKeys.agentWorkload(wsId));
        include(workPrefixes.issueSummons(wsId), false);
        include(workPrefixes.chats(wsId), false);
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          const detail = workKeys.chat(wsId, parsed.data.id);
          include(detail, true);
          include(detail, false);
        } else {
          include(workPrefixes.chat(wsId), false);
        }
        break;
      }
      case "chat:deleted": {
        include(workKeys.chatSummary(wsId));
        include(workKeys.agentWorkload(wsId));
        include(workPrefixes.issueSummons(wsId), false);
        include(workPrefixes.chats(wsId), false);
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          const detail = workKeys.chat(wsId, parsed.data.id);
          const filter = { queryKey: detail, exact: false };
          deletedFilters.push(filter);
          removeIdleDetail(filter);
          include(detail, true);
          include(detail, false);
          const eventsFilter = { queryKey: workPrefixes.chatRunEvents(wsId, parsed.data.id), exact: false };
          deletedFilters.push(eventsFilter);
          removeIdleDetail(eventsFilter);
          include(workKeys.chatWakeups(wsId, parsed.data.id));
        } else {
          include(workPrefixes.chat(wsId), false);
        }
        break;
      }
      case "chat_message:changed": {
        include(workKeys.chatSummary(wsId));
        include(workPrefixes.chats(wsId), false);
        const parsed = chatRefSchema.safeParse(payload);
        if (parsed.success) {
          const detail = workKeys.chat(wsId, parsed.data.chat_id);
          include(detail, true);
          include(detail, false);
          include(workKeys.chatSuggestions(wsId, parsed.data.chat_id), false);
        } else {
          include(workPrefixes.chat(wsId), false);
          include(workPrefixes.chatSuggestions(wsId), false);
        }
        break;
      }
      case "chat_view:changed": {
        include(workKeys.chatSummary(wsId));
        include(workPrefixes.chats(wsId), false);
        break;
      }
      case "chat_pinned_agents:changed": {
        include(workKeys.chatPinnedAgents(wsId));
        break;
      }
      case "skill:changed": {
        include(workKeys.skills(wsId));
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.skill(wsId, parsed.data.id));
          include(workKeys.skillRevisions(wsId, parsed.data.id));
        } else {
          include(workPrefixes.skill(wsId), false);
          include(workPrefixes.skillRevisions(wsId), false);
        }
        // Bind, unbind, and catalogue edits only identify the skill on the wire.
        include(workPrefixes.agentSkills(wsId), false);
        break;
      }
      case "mcp:changed":
        include(workPrefixes.apps(wsId), false);
        include(workKeys.mcpServers(wsId));
        // The ID may identify a shared or private server, without an agent ID.
        include(workPrefixes.agentMCPServers(wsId), false);
        include(workPrefixes.agentPrivateMCPServers(wsId), false);
        break;
      case "run:changed": {
        include(workKeys.agentWorkload(wsId));
        const change = runChangeSchema.safeParse(payload).data;
        if (!change) {
          include(workKeys.chatSummary(wsId));
          waitReasonsChanged = true;
          include(workPrefixes.issueUsage(wsId), false);
          include(workPrefixes.runs(wsId), false);
          include(workPrefixes.issueRuns(wsId), false);
          include(workPrefixes.issueSubtaskGraph(wsId), false);
          include(workPrefixes.squadActiveGraph(wsId), false);
          include(workPrefixes.chat(wsId), false);
          include(workPrefixes.issueSummons(wsId), false);
          break;
        }
        if (change.transcript_purged) purgedRuns.add(change.id);
        const isChat = change.scope === "chat" || (change.chat_id != null && change.chat_id !== "");
        if (isChat) {
          include(workKeys.chatSummary(wsId));
          include(workPrefixes.chats(wsId), false);
          include(workPrefixes.issueSummons(wsId), false);
          include(workKeys.runInputs(wsId, change.id));
          if (change.chat_id) {
            const detail = workKeys.chat(wsId, change.chat_id);
            include(detail, true);
            include(detail, false);
          } else {
            include(workPrefixes.chat(wsId), false);
          }
          break;
        }
        waitReasonsChanged = true;
        if (change.status === "completed") include(workPrefixes.issueReviews(wsId), false);
        include(workKeys.run(wsId, change.id));
        include(workKeys.runUsage(wsId, change.id));
        include(workKeys.runInputs(wsId, change.id));
        include(workPrefixes.issueSubtaskGraph(wsId), false);
        include(workPrefixes.squadActiveGraph(wsId), false);
        if (change.issue_id) {
          include(workKeys.issueRuns(wsId, change.issue_id));
          include(workPrefixes.commentRoutingPreviews(wsId, change.issue_id), false);
          include(workKeys.issueUsage(wsId, change.issue_id));
          const identifier = cachedIssue(client, wsId, change.issue_id)?.identifier;
          if (identifier) include(workKeys.issueUsage(wsId, identifier));
          // The issue detail carries each done check's latest result.
          if (change.status === "completed" || change.status === "failed") includeIssueDetail(change.issue_id, identifier);
          for (const query of client.getQueryCache().findAll({ queryKey: workPrefixes.issueUsage(wsId) })) {
            if (query.queryKey[query.queryKey.length - 1] === "descendants") {
              include(query.queryKey);
            }
          }
          include(workKeys.activities(wsId, change.issue_id));
        }
        break;
      }
      case "run_input:changed": {
        const change = runInputChangeSchema.safeParse(payload).data;
        if (!change) {
          include(workPrefixes.runInputs(wsId), false);
          break;
        }
        include(workKeys.runInputs(wsId, change.run_id));
        if (change.chat_id) {
          const detail = workKeys.chat(wsId, change.chat_id);
          include(detail, true);
          include(detail, false);
        } else {
          include(workKeys.run(wsId, change.run_id));
          if (change.issue_id) {
            include(workKeys.issueRuns(wsId, change.issue_id));
            if (change.kind === "steer_comment") include(workKeys.comments(wsId, change.issue_id));
          }
        }
        break;
      }
      case "run_event:created": {
        const event = runEventSchema.safeParse(payload).data;
        if (event) {
          if (event.chat_id) {
            const key = workKeys.chatRunEvents(wsId, event.chat_id, event.run_id);
            logKeys.set(hashKey(key), key);
          } else {
            const key = workKeys.runEvents(wsId, event.run_id);
            logKeys.set(hashKey(key), key);
            for (const query of client.getQueryCache().findAll({ queryKey: workPrefixes.chatRunEvents(wsId) })) {
              if (chatRunEventsKeyIds(query.queryKey)?.runId === event.run_id) {
                logKeys.set(hashKey(query.queryKey), query.queryKey);
              }
            }
          }
        }
        break;
      }
      case "pin:changed":
        include(workKeys.pins(wsId));
        break;
      case "issue_view:changed":
        include(workPrefixes.issueViews(wsId), false);
        break;
      case "inbox:changed":
        include(workPrefixes.inbox(wsId), false);
        break;
      case "issue_pr:changed": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          const issueId = parsed.data.issue_id;
          const alias = cachedIssue(client, wsId, issueId)?.identifier;
          include(workKeys.issuePullRequests(wsId, issueId));
          if (alias) include(workKeys.issuePullRequests(wsId, alias));
          includeIssueDetail(issueId, alias);
        } else {
          include(workPrefixes.issuePullRequests(wsId), false);
          include(workPrefixes.issue(wsId), false);
        }
        break;
      }
      case "issue_environment:changed": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          const issueId = parsed.data.issue_id;
          const alias = cachedIssue(client, wsId, issueId)?.identifier;
          include(workKeys.issueEnvironments(wsId, issueId), false);
          if (alias) include(workKeys.issueEnvironments(wsId, alias), false);
        } else {
          include(workPrefixes.issueEnvironments(wsId), false);
        }
        break;
      }
      case "doc:access_changed":
        includeDocAccess();
        break;
      case "doc:changed": {
        include(workPrefixes.docs(wsId), false);
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.doc(wsId, parsed.data.id), false);
          include(workKeys.docRevisions(wsId, parsed.data.id));
        } else {
          includeDocAccess();
        }
        break;
      }
      case "doc:deleted": {
        include(workPrefixes.docs(wsId), false);
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          const detail = workKeys.doc(wsId, parsed.data.id);
          const filter = { queryKey: detail, exact: true };
          deletedFilters.push(filter);
          removeIdleDetail(filter);
          include(detail, false);
          include(workKeys.docRevisions(wsId, parsed.data.id));
          include(workKeys.docComments(wsId, parsed.data.id), false);
        } else {
          include(workPrefixes.doc(wsId), false);
          include(workPrefixes.docRevisions(wsId), false);
          include(workPrefixes.docComments(wsId), false);
        }
        break;
      }
      case "doc_comment:changed": {
        const parsed = docRefSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.docComments(wsId, parsed.data.doc_id), false);
        } else {
          include(workPrefixes.docComments(wsId), false);
        }
        break;
      }
      case "doc_folder:changed": {
        include(workPrefixes.docFolders(wsId));
        include(workPrefixes.docs(wsId), false);
        break;
      }
      case "issue_deliverable:changed": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          const issueId = parsed.data.issue_id;
          const alias = cachedIssue(client, wsId, issueId)?.identifier;
          include(workKeys.issueDeliverables(wsId, issueId));
          if (alias) include(workKeys.issueDeliverables(wsId, alias));
        } else {
          include(workPrefixes.issueDeliverables(wsId), false);
        }
        break;
      }
      case "peer_ask:changed": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          const issueId = parsed.data.issue_id;
          const alias = cachedIssue(client, wsId, issueId)?.identifier;
          include(workKeys.issuePeerAsks(wsId, issueId));
          if (alias) include(workKeys.issuePeerAsks(wsId, alias));
        } else {
          include(workPrefixes.issuePeerAsks(wsId), false);
        }
        break;
      }
      case "comment_reaction:changed": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          include(workKeys.comments(wsId, parsed.data.issue_id));
        } else {
          include(workPrefixes.comments(wsId), false);
        }
        break;
      }
      case "wakeup:changed": {
        const parsed = wakeupChangeSchema.safeParse(payload);
        if (parsed.success && (parsed.data.issue_id || parsed.data.chat_id)) {
          if (parsed.data.issue_id) {
            const issueId = parsed.data.issue_id;
            const alias = cachedIssue(client, wsId, issueId)?.identifier;
            include(workKeys.issueWakeups(wsId, issueId));
            include(workPrefixes.issues(wsId), false);
            includeIssueDetail(issueId, alias);
            if (alias) include(workKeys.issueWakeups(wsId, alias));
          }
          if (parsed.data.chat_id) {
            include(workKeys.chatWakeups(wsId, parsed.data.chat_id));
            include(workKeys.chat(wsId, parsed.data.chat_id), false);
            include(workPrefixes.chats(wsId), false);
          }
        } else {
          include(workPrefixes.issueWakeups(wsId), false);
          include(workPrefixes.chatWakeups(wsId), false);
          include(workPrefixes.chat(wsId), false);
          include(workPrefixes.chats(wsId), false);
        }
        break;
      }
      case "issue_subscriber:changed": {
        include(workPrefixes.inbox(wsId), false);
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          const issueId = parsed.data.issue_id;
          const alias = cachedIssue(client, wsId, issueId)?.identifier;
          includeIssueDetail(issueId, alias);
        } else {
          include(workPrefixes.issue(wsId), false);
        }
        allLists = true;
        break;
      }
      case "issue_read:changed": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) {
          patchIssueReadInCache(client, wsId, parsed.data.issue_id);
          readFilteredLists = true;
        } else {
          include(workPrefixes.issue(wsId), false);
          allLists = true;
        }
        break;
      }
      case "messaging_channel:changed": {
        include(workPrefixes.messagingChannels(wsId), false);
        break;
      }
      case "autopilot:changed": {
        include(workKeys.autopilots(wsId));
        include(workPrefixes.autopilotRuns(wsId), false);
        break;
      }
    }
  }

  if (waitReasonsChanged) {
    include(workPrefixes.runs(wsId), false);
    include(workPrefixes.issueRuns(wsId), false);
    for (const [key, run] of client.getQueriesData<Run>({ queryKey: workPrefixes.run(wsId) })) {
      if (run?.status === "queued" || run?.status === "claimed") include(key);
    }
  }
  for (const key of logKeys.values()) refreshRunEvents(client, key);
  for (const runId of purgedRuns) void resetRunEventCaches(client, wsId, runId);
  // The workspace record lives in the account-wide me query, outside the workspace key space.
  if (workspaceChanged) void client.invalidateQueries({ queryKey: authKeys.me });

  const targeted = [...byKey.values(), ...Array.from(detailRefs, ([id, identifier]) =>
    issueDetailFilter(client, wsId, id, identifier))];
  const broad = [...broadPrefixes.values()];
  if (allLists || positionStatuses.size > 0 || readFilteredLists) {
    const lists: QueryFilters = {
      queryKey: workPrefixes.issues(wsId),
      predicate: allLists ? undefined : ({ queryKey }) => {
        const filters = issueListKeyFilters(queryKey);
        if (readFilteredLists && filters?.readState !== undefined) return true;
        if (positionStatuses.size === 0) return false;
        const statuses = filters?.statusKey;
        return !statuses?.length || statuses.some(status => positionStatuses.has(status));
      },
    };
    if (!deferIssueListInvalidation(client, wsId, lists)) broad.push(lists);
  }
  const filters = [...targeted, ...broad];
  if (filters.length > 0) {
    void invalidateWithFreshRead(client, {
      queryKey: workspaceKey(wsId),
      predicate: query => filters.some(filter => matchQuery(filter, query)),
    }, {
      shouldRestart: query => query.getObserversCount() > 0 || targeted.some(filter => matchQuery(filter, query)),
      evictUnobservedOnNotFound: query => deletedFilters.some(filter => matchQuery(filter, query)),
    });
  }
}

export async function resyncAfterReconnect(client: QueryClient, wsId: string | null, { sessionChecked = false } = {}): Promise<void> {
  const reads = [refreshPersonalInvites(client)];
  if (!sessionChecked) reads.push(invalidateWithFreshRead(client, { queryKey: authKeys.me, exact: true }));
  if (wsId !== null) reads.push(resyncWorkspace(client, wsId));
  await Promise.all(reads);
}

function resyncWorkspace(client: QueryClient, wsId: string): Promise<void> {
  const lists = { queryKey: workPrefixes.issues(wsId) };
  const deferred = deferIssueListInvalidation(client, wsId, lists);
  return invalidateWithFreshRead(client, {
    queryKey: workspaceKey(wsId),
    predicate: deferred ? query => !matchQuery(lists, query) : undefined,
  });
}
