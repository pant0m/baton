import { matchQuery, type QueryClient, type QueryKey } from "@tanstack/react-query";
import { z } from "zod";
import { refreshIssueAttachments } from "../attachments/cache";
import { CommentSchema } from "../comments/schema";
import { invalidateWithFreshRead, issueDetailFilter, issueRefs, listFilters } from "../issues/cache";
import { deferIssueListInvalidation, invalidateAfterMoves } from "../issues/move";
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
  if (event.workspace_id !== wsId) return;
  const { type, payload } = event;
  const invalidate = (queryKey: QueryKey, exact = true) =>
    void invalidateWithFreshRead(client, { queryKey, exact });
  const invalidateLists = () => invalidateAfterMoves(client, wsId, { queryKey: workPrefixes.issues(wsId) });
  const invalidateChildren = () => invalidate(workPrefixes.issueChildren(wsId), false);
  const invalidateProjects = () => {
    invalidate(workKeys.projects(wsId));
    invalidate(workPrefixes.projects(wsId), false);
  };
  const invalidateWorkflows = () => {
    invalidate(workKeys.workflows(wsId));
    invalidate(workPrefixes.workflows(wsId), false);
  };

  switch (type) {
    case "issue:created":
    case "issue:updated": {
      const issue = IssueDetailSchema.safeParse(payload);
      if (issue.success) {
        for (const ref of new Set(issueRefs(issue.data))) invalidate(workKeys.issue(wsId, ref));
        invalidate(workKeys.activities(wsId, issue.data.id));
        if (issue.data.parentId !== null) {
          void invalidateWithFreshRead(client, issueDetailFilter(client, wsId, issue.data.parentId));
        }
      } else {
        invalidate(workPrefixes.issue(wsId), false);
        invalidate(workPrefixes.activities(wsId), false);
      }
      invalidateLists();
      invalidateChildren();
      invalidateProjects();
      invalidate(workKeys.pins(wsId));
      break;
    }
    case "issue:deleted": {
      const parsed = deleteSchema.safeParse(payload);
      if (parsed.success) client.removeQueries(issueDetailFilter(client, wsId, parsed.data.id));
      else invalidate(workPrefixes.issue(wsId), false);
      invalidateLists();
      invalidateChildren();
      invalidate(workKeys.pins(wsId));
      invalidateProjects();
      break;
    }
    case "issue_positions:changed": {
      const parsed = positionChangeSchema.safeParse(payload);
      if (!parsed.success) {
        invalidateLists();
        break;
      }
      invalidateAfterMoves(client, wsId, {
        queryKey: workPrefixes.issues(wsId),
        predicate: ({ queryKey }) => {
          const statuses = listFilters(queryKey)?.statusKey;
          return !statuses?.length || statuses.includes(parsed.data.status_key);
        },
      });
      break;
    }
    case "comment:created":
    case "comment:updated":
    case "comment:deleted": {
      const issueId = type === "comment:deleted"
        ? commentDeleteSchema.safeParse(payload).data?.issue_id
        : CommentSchema.safeParse(payload).data?.issueId;
      if (issueId !== undefined) {
        invalidate(workKeys.comments(wsId, issueId));
        invalidate(workKeys.issueAttachments(wsId, issueId));
      } else {
        invalidate(workPrefixes.comments(wsId), false);
        invalidate(workPrefixes.issueAttachments(wsId), false);
      }
      break;
    }
    case "activity:created": {
      const parsed = issueRefSchema.safeParse(payload);
      if (parsed.success) invalidate(workKeys.activities(wsId, parsed.data.issue_id));
      else invalidate(workPrefixes.activities(wsId), false);
      break;
    }
    case "issue_attachments:changed": {
      const parsed = issueRefSchema.safeParse(payload);
      if (parsed.success) {
        void refreshIssueAttachments(client, wsId, parsed.data.issue_id);
      } else {
        invalidate(workPrefixes.issue(wsId), false);
        invalidate(workPrefixes.issueAttachments(wsId), false);
        invalidate(workPrefixes.comments(wsId), false);
      }
      break;
    }
    case "project:created":
    case "project:updated": {
      const parsed = ProjectSchema.safeParse(payload);
      if (parsed.success) invalidate(workKeys.project(wsId, parsed.data.id));
      else invalidate(workPrefixes.projects(wsId), false);
      invalidate(workKeys.projects(wsId));
      invalidate(workKeys.pins(wsId));
      break;
    }
    case "project:deleted": {
      const parsed = deleteSchema.safeParse(payload);
      if (parsed.success) client.removeQueries({ queryKey: workKeys.project(wsId, parsed.data.id), exact: true });
      else invalidate(workPrefixes.projects(wsId), false);
      invalidate(workKeys.projects(wsId));
      invalidateLists();
      invalidate(workKeys.pins(wsId));
      break;
    }
    case "project_resource:changed": {
      const parsed = projectRefSchema.safeParse(payload);
      if (parsed.success) invalidate(workKeys.projectResources(wsId, parsed.data.project_id));
      else invalidate(workPrefixes.projectResources(wsId), false);
      break;
    }
    case "issue_status:changed":
      invalidate(workKeys.statuses(wsId));
      invalidateWorkflows();
      break;
    case "issue_workflow:changed":
      invalidateWorkflows();
      invalidateProjects();
      break;
    case "pin:changed":
      invalidate(workKeys.pins(wsId));
      break;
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
