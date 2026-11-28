"use client";

import { membersQueryOptions, projectsQueryOptions, statusesQueryOptions, workflowsQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { CreateIssueDialog } from "../issues/create-issue-dialog";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { statusLabel } from "../status-label";
import { useWorkspace } from "./workspace-guard";

/** Workspace-wide issue creation; mounted only while open so lookups load on demand. */
export function GlobalCreateIssue({ onClose }: { onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const projects = useQuery(projectsQueryOptions(api, id));
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const statuses = useQuery(statusesQueryOptions(api, id));
  const members = useQuery(membersQueryOptions(api, id));
  return <CreateIssueDialog
    projects={projects.data?.projects ?? []} workflows={workflows.data?.workflows}
    members={members.data?.members} membersTruncated={members.data?.truncated}
    statusName={key => statusLabel(statuses.data?.statuses.find(status => status.key === key) ?? key)}
    lookupFeedback={<LoadFeedback queries={[projects, workflows, statuses, members]} />}
    onClose={onClose} />;
}
