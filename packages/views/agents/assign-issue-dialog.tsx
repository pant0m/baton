import { membersQueryOptions, projectsQueryOptions, statusesQueryOptions, workflowsQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { CreateIssueDialog } from "../issues/create-issue-dialog";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";

export function AssignIssueDialog({ agentId, onClose }: { agentId: string; onClose: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const projects = useQuery(projectsQueryOptions(api, id));
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const statuses = useQuery(statusesQueryOptions(api, id));
  const members = useQuery(membersQueryOptions(api, id));
  return <CreateIssueDialog initialAssignee={{ type: "agent", id: agentId }}
    projects={projects.data?.projects ?? []} workflows={workflows.data?.workflows}
    members={members.data?.members} membersTruncated={members.data?.truncated}
    statusName={key => statusLabel(statuses.data?.statuses.find(status => status.key === key) ?? key)}
    lookupFeedback={<LoadFeedback queries={[projects, workflows, statuses, members]} />}
    onClose={onClose} />;
}
