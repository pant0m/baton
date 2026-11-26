import { normalizeIssueFilters, type IssueListFilters } from "../issues/schema";

const work = <const T extends string>(wsId: string, resource: T) => ["ws", wsId, resource] as const;

export const workPrefixes = {
  comments: (wsId: string) => work(wsId, "comments"),
  activities: (wsId: string) => work(wsId, "activities"),
  issueAttachments: (wsId: string) => work(wsId, "issue-attachments"),
  projectResources: (wsId: string) => work(wsId, "project-resources"),
  workflows: (wsId: string) => work(wsId, "workflow"),
  projects: (wsId: string) => work(wsId, "project"),
  projectWorkflowPreviews: (wsId: string) => work(wsId, "project-workflow-preview"),
  issues: (wsId: string) => work(wsId, "issues"),
  issue: (wsId: string) => work(wsId, "issue"),
  issueChildren: (wsId: string) => work(wsId, "issue-children"),
};

export const workKeys = {
  members: (wsId: string) => work(wsId, "members"),
  statuses: (wsId: string) => work(wsId, "statuses"),
  workflows: (wsId: string) => work(wsId, "workflows"),
  workflow: (wsId: string, id: string) => [...workPrefixes.workflows(wsId), id] as const,
  projects: (wsId: string) => work(wsId, "projects"),
  project: (wsId: string, id: string) => [...workPrefixes.projects(wsId), id] as const,
  projectResources: (wsId: string, projectId: string) => [...workPrefixes.projectResources(wsId), projectId] as const,
  projectWorkflowPreview: (wsId: string, projectId: string, workflowId: string | null) =>
    [...workPrefixes.projectWorkflowPreviews(wsId), projectId, workflowId] as const,
  issues: (wsId: string, filters: IssueListFilters) => [...workPrefixes.issues(wsId), normalizeIssueFilters(filters)] as const,
  issue: (wsId: string, idOrIdentifier: string) => [...workPrefixes.issue(wsId), idOrIdentifier] as const,
  comments: (wsId: string, issueId: string) => [...workPrefixes.comments(wsId), issueId] as const,
  activities: (wsId: string, issueId: string) => [...workPrefixes.activities(wsId), issueId] as const,
  issueAttachments: (wsId: string, issueId: string) => [...workPrefixes.issueAttachments(wsId), issueId] as const,
  pins: (wsId: string) => work(wsId, "pins"),
  issueChildren: (wsId: string, issueId: string) => [...workPrefixes.issueChildren(wsId), issueId] as const,
};
