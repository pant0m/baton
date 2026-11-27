import { hashKey, matchQuery, type QueryClient, type QueryFilters, type QueryKey } from "@tanstack/react-query";
import { z } from "zod";
import { CommentSchema } from "../comments/schema";
import { invalidateWithFreshRead, issueDetailFilter, listFilters, removeUnobservedQueries } from "../issues/cache";
import { deferIssueListInvalidation } from "../issues/move";
import { ProjectSchema } from "../projects/schema";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { RealtimeEvent } from "./socket";

const deleteSchema = z.object({ id: z.string() });
const issueChangeSchema = deleteSchema.extend({ identifier: z.string().optional().catch(undefined) });
const issueRefSchema = z.object({ issue_id: z.string() });
const commentDeleteSchema = issueRefSchema.extend({ id: z.string(), placeholder: z.boolean() });
const projectRefSchema = z.object({ project_id: z.string() });
const positionChangeSchema = z.object({ status_key: z.string() });

export function applyRealtimeEvents(client: QueryClient, wsId: string, events: readonly RealtimeEvent[]): void {
  const byKey = new Map<string, QueryFilters>();
  const detailRefs = new Map<string, string | undefined>();
  const positionStatuses = new Set<string>();
  const broad: QueryFilters[] = [];
  let allLists = false;

  const include = (queryKey: QueryKey, exact = true) => {
    byKey.set(hashKey([queryKey, exact]), { queryKey, exact });
  };
  const includeIssueDetail = (id: string, identifier?: string) => {
    detailRefs.set(id, identifier ?? detailRefs.get(id));
  };
  const includeIssueFamilies = () => {
    if (broad.length === 0) broad.push(
      { queryKey: workPrefixes.issue(wsId) },
      { queryKey: workPrefixes.issueChildren(wsId) },
      { queryKey: workPrefixes.activities(wsId) },
    );
  };
  const includeProjects = () => {
    include(workKeys.projects(wsId));
    include(workPrefixes.projects(wsId), false);
  };
  const includeWorkflows = () => {
    include(workKeys.workflows(wsId));
    include(workPrefixes.workflows(wsId), false);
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
    switch (type) {
      case "issue:created":
      case "issue:updated":
      case "issue:deleted": {
        const parsed = issueChangeSchema.safeParse(payload);
        if (parsed.success) {
          const { id, identifier } = parsed.data;
          includeIssueDetail(id, type === "issue:deleted" ? undefined : identifier);
          if (type === "issue:deleted") {
            removeIdleDetail(issueDetailFilter(client, wsId, id));
            include(workKeys.comments(wsId, id));
            include(workKeys.issueAttachments(wsId, id));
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
          include(workKeys.issueAttachments(wsId, issueId));
        } else {
          include(workPrefixes.comments(wsId), false);
          include(workPrefixes.issueAttachments(wsId), false);
        }
        break;
      }
      case "activity:created": {
        const parsed = issueRefSchema.safeParse(payload);
        if (parsed.success) include(workKeys.activities(wsId, parsed.data.issue_id));
        else include(workPrefixes.activities(wsId), false);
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
        const parsed = ProjectSchema.safeParse(payload);
        if (parsed.success) include(workKeys.project(wsId, parsed.data.id));
        else include(workPrefixes.projects(wsId), false);
        include(workKeys.projects(wsId));
        include(workKeys.pins(wsId));
        break;
      }
      case "project:deleted": {
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) {
          const detail = workKeys.project(wsId, parsed.data.id);
          removeIdleDetail({ queryKey: detail, exact: true });
          include(detail);
        } else include(workPrefixes.projects(wsId), false);
        includeIssueFamilies();
        include(workKeys.projects(wsId));
        allLists = true;
        include(workKeys.pins(wsId));
        break;
      }
      case "project_resource:changed": {
        const parsed = projectRefSchema.safeParse(payload);
        if (parsed.success) include(workKeys.projectResources(wsId, parsed.data.project_id));
        else include(workPrefixes.projectResources(wsId), false);
        break;
      }
      case "issue_status:changed":
        include(workKeys.statuses(wsId));
        includeWorkflows();
        break;
      case "issue_workflow:changed":
        includeIssueFamilies();
        includeWorkflows();
        includeProjects();
        break;
      case "pin:changed":
        include(workKeys.pins(wsId));
        break;
    }
  }

  const targeted = [...byKey.values(), ...Array.from(detailRefs, ([id, identifier]) =>
    issueDetailFilter(client, wsId, id, identifier))];
  if (allLists || positionStatuses.size > 0) {
    const lists: QueryFilters = {
      queryKey: workPrefixes.issues(wsId),
      predicate: allLists ? undefined : ({ queryKey }) => {
        const statuses = listFilters(queryKey)?.statusKey;
        return !statuses?.length || statuses.some(status => positionStatuses.has(status));
      },
    };
    if (!deferIssueListInvalidation(client, wsId, lists)) targeted.push(lists);
  }
  const filters = [...targeted, ...broad];
  if (filters.length > 0) {
    void invalidateWithFreshRead(client, {
      queryKey: ["ws", wsId],
      predicate: query => filters.some(filter => matchQuery(filter, query)),
    }, {
      shouldRestart: query => query.getObserversCount() > 0 || targeted.some(filter => matchQuery(filter, query)),
    });
  }
}

export function resyncAfterReconnect(client: QueryClient, wsId: string): Promise<void> {
  const lists = { queryKey: workPrefixes.issues(wsId) };
  const deferred = deferIssueListInvalidation(client, wsId, lists);
  return invalidateWithFreshRead(client, {
    queryKey: ["ws", wsId],
    predicate: deferred ? query => !matchQuery(lists, query) : undefined,
  });
}
