"use client";

import {
  membersQueryOptions, projectsQueryOptions, statusesQueryOptions, workflowsQueryOptions,
  type CreateIssueInput,
} from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { CreateIssueDialog, type ChatIssueDraft } from "./create-issue-dialog";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { useWorkspace } from "../platform/workspace-guard";

/** Workspace-wide issue creation; mounted only while open so lookups load on demand. */
export function GlobalCreateIssue({ onClose, chatDraft, initialAssignee }: {
  onClose: () => void;
  chatDraft?: ChatIssueDraft;
  initialAssignee?: NonNullable<CreateIssueInput["assignee"]>;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const projects = useQuery(projectsQueryOptions(api, id));
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const statuses = useQuery(statusesQueryOptions(api, id));
  const members = useQuery(membersQueryOptions(api, id));
  return <CreateIssueDialog
    chatDraft={chatDraft}
    initialAssignee={initialAssignee}
    projects={projects.data?.projects ?? []} workflows={workflows.data?.workflows}
    members={members.data?.members} membersTruncated={members.data?.truncated}
    statusName={key => statusLabel(statuses.data?.statuses.find(status => status.key === key) ?? key)}
    lookupFeedback={<LoadFeedback queries={[projects, workflows, statuses, members]} />}
    onClose={onClose} />;
}
