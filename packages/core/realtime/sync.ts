import { hashKey, matchQuery, type QueryClient, type QueryFilters, type QueryKey } from "@tanstack/react-query";
import { z } from "zod";
import { CommentSchema } from "../comments/schema";
import { invalidateWithFreshRead, issueDetailFilter, issueRefs, listFilters } from "../issues/cache";
import { deferIssueListInvalidation } from "../issues/move";
import { IssueDetailSchema } from "../issues/schema";
import { ProjectSchema } from "../projects/schema";
import { workKeys, workPrefixes } from "../workspace/work-keys";
import type { RealtimeEvent } from "./socket";

const deleteSchema = z.object({ id: z.string() });
const issueRefSchema = z.object({ issue_id: z.string() });
const commentDeleteSchema = issueRefSchema.extend({ id: z.string(), placeholder: z.boolean() });
const projectRefSchema = z.object({ project_id: z.string() });
const positionChangeSchema = z.object({ status_key: z.string() });

export function applyRealtimeEvent(client: QueryClient, wsId: string, event: RealtimeEvent): void {
  applyRealtimeEvents(client, wsId, [event]);
}

export function applyRealtimeEvents(client: QueryClient, wsId: string, events: readonly RealtimeEvent[]): void {
  const byKey = new Map<string, QueryFilters>();
  const detailIds = new Set<string>();
  const positionStatuses = new Set<string>();
  let allLists = false;

  const include = (queryKey: QueryKey, exact = true) => {
    byKey.set(hashKey([queryKey, exact]), { queryKey, exact });
  };
  const includeChildren = () => include(workPrefixes.issueChildren(wsId), false);
  const includeProjects = () => {
    include(workKeys.projects(wsId));
    include(workPrefixes.projects(wsId), false);
  };
  const includeWorkflows = () => {
    include(workKeys.workflows(wsId));
    include(workPrefixes.workflows(wsId), false);
  };

  for (const { type, payload, workspace_id } of events) {
    if (workspace_id !== wsId) continue;
    switch (type) {
      case "issue:created":
      case "issue:updated": {
        const issue = IssueDetailSchema.safeParse(payload);
        if (issue.success) {
          for (const ref of issueRefs(issue.data)) include(workKeys.issue(wsId, ref));
          include(workKeys.activities(wsId, issue.data.id));
          if (issue.data.parentId !== null) {
            detailIds.add(issue.data.parentId);
          }
        } else {
          include(workPrefixes.issue(wsId), false);
          include(workPrefixes.activities(wsId), false);
        }
        allLists = true;
        includeChildren();
        includeProjects();
        include(workKeys.pins(wsId));
        break;
      }
      case "issue:deleted": {
        const parsed = deleteSchema.safeParse(payload);
        if (parsed.success) client.removeQueries(issueDetailFilter(client, wsId, parsed.data.id));
        else include(workPrefixes.issue(wsId), false);
        allLists = true;
        includeChildren();
        include(workKeys.pins(wsId));
        includeProjects();
        break;
      }
      case "issue_positions:changed": {
        const parsed = positionChangeSchema.safeParse(payload);
        if (parsed.success) positionStatuses.add(parsed.data.status_key);
        else allLists = true;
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
          detailIds.add(issueId);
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
        if (parsed.success) client.removeQueries({ queryKey: workKeys.project(wsId, parsed.data.id), exact: true });
        else include(workPrefixes.projects(wsId), false);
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
        includeWorkflows();
        includeProjects();
        break;
      case "pin:changed":
        include(workKeys.pins(wsId));
        break;
    }
  }

  const filters = [...byKey.values(), ...Array.from(detailIds, id => issueDetailFilter(client, wsId, id))];
  if (allLists || positionStatuses.size > 0) {
    const lists: QueryFilters = {
      queryKey: workPrefixes.issues(wsId),
      predicate: allLists ? undefined : ({ queryKey }) => {
        const statuses = listFilters(queryKey)?.statusKey;
        return !statuses?.length || statuses.some(status => positionStatuses.has(status));
      },
    };
    if (!deferIssueListInvalidation(client, wsId, lists)) filters.push(lists);
  }
  if (filters.length > 0) {
    void invalidateWithFreshRead(client, {
      queryKey: ["ws", wsId],
      predicate: query => filters.some(filter => matchQuery(filter, query)),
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
