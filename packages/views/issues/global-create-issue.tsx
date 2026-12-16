"use client";

import {
  membersQueryOptions, paths, projectQueryOptions, projectsQueryOptions, statusesQueryOptions, workflowsQueryOptions,
  type CreateIssueInput, type Project,
} from "@baton/core";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CreateIssueDialog, type ChatIssueDraft, type MessageDraftDialogInput } from "./create-issue-dialog";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import type { InitialIssueDraft } from "../shared/create-issue-context";
import { statusLabel } from "../shared/status-label";
import { useWorkspace } from "../platform/workspace-guard";

function projectRouteId(slug: string, pathname: string): string | undefined {
  const root = paths.projects(slug);
  const path = pathname.replace(/\/+$/u, "");
  const rest = path.startsWith(`${root}/`) ? path.slice(root.length + 1) : "";
  if (!rest || rest.includes("/")) return undefined;
  try {
    return decodeURIComponent(rest);
  } catch {
    return undefined;
  }
}

/** Workspace-wide issue creation; mounted only while open so lookups load on demand. */
export function GlobalCreateIssue({ onClose, chatDraft, messageDraft, initialAssignee, initialDraft }: {
  onClose: () => void;
  chatDraft?: ChatIssueDraft;
  messageDraft?: MessageDraftDialogInput;
  initialAssignee?: NonNullable<CreateIssueInput["assignee"]>;
  initialDraft?: InitialIssueDraft;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const { pathname } = useNavigation();
  const client = useQueryClient();
  const defaultProjectId = initialDraft?.defaultProjectId ?? projectRouteId(slug, pathname);
  const cachedProject = defaultProjectId
    ? client.getQueryData<Project>(projectQueryOptions(api, id, defaultProjectId).queryKey)
    : undefined;
  const projects = useQuery(projectsQueryOptions(api, id));
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const statuses = useQuery(statusesQueryOptions(api, id));
  const members = useQuery(membersQueryOptions(api, id));
  return <CreateIssueDialog
    chatDraft={chatDraft}
    messageDraft={messageDraft}
    defaultProjectId={defaultProjectId}
    defaultProject={cachedProject}
    initialAssignee={initialAssignee}
    initialTitle={initialDraft?.title}
    initialDescription={initialDraft?.description}
    fromPrivateDoc={initialDraft?.fromPrivateDoc}
    projects={projects.data?.projects ?? []} workflows={workflows.data?.workflows}
    members={members.data?.members} membersTruncated={members.data?.truncated}
    statusName={key => statusLabel(statuses.data?.statuses.find(status => status.key === key) ?? key)}
    lookupFeedback={<LoadFeedback queries={[projects, workflows, statuses, members]} />}
    onClose={onClose} />;
}
