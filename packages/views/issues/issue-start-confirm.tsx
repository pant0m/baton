import { issueStartOutcome, type Actor, type Agent, type Issue, type ResolvedIssueWorkflow, type Squad, type Status } from "@baton/core";
import { lazy, Suspense, useState } from "react";
import { t } from "../i18n";
import { isSquadSelectable } from "../shared/actor-options";
import { statusLabel } from "../shared/status-label";
import type { IssueStartPrompt } from "./issue-start-dialog";
import { actorLabel } from "./issue-display";

type StartIssue = Pick<Issue, "assignee" | "statusKey" | "projectId" | "waitingCount" | "startDeferred">;
type ApplyAssignment = (statusKey?: "backlog") => void;

const IssueStartDialog = lazy(() => import("./issue-start-dialog"));

export function useIssueStartConfirmation(statuses: readonly Status[], agents?: readonly Agent[], squads?: readonly Squad[]) {
  const [pending, setPending] = useState<IssueStartPrompt>();
  const statusCategory = (key: string) => statuses.find(status => status.key === key)?.category;
  const nameOf = (assignee: Actor | null) => actorLabel(assignee, undefined, false, agents, squads);

  function confirmAssignment(issues: readonly StartIssue[], assignee: Actor | null, apply: ApplyAssignment) {
    if (issues.some(issue => issueStartOutcome({
      ...issue,
      before: issue,
      assignee,
      statusCategory: statusCategory(issue.statusKey),
    }) === "start")) {
      setPending({ kind: "assignment", name: nameOf(assignee), apply });
    } else {
      apply();
    }
  }

  function confirmBacklogExit(
    moves: readonly { issue: StartIssue; workflow: ResolvedIssueWorkflow }[],
    statusKey: string,
    apply: (deferStart?: true) => void,
    { batch = false, allowDefer = true }: { batch?: boolean; allowDefer?: boolean } = {},
  ): boolean {
    const starting = moves.filter(({ issue, workflow }) => {
      const agent = issue.assignee?.type === "agent" ? agents?.find(item => item.id === issue.assignee?.id) : undefined;
      const squad = issue.assignee?.type === "squad" ? squads?.find(item => item.id === issue.assignee?.id) : undefined;
      return issueStartOutcome({
        ...issue,
        before: issue,
        change: "status",
        deferStart: true,
        statusKey,
        statusCategory: statusCategory(statusKey),
        workflow,
        assigneeAvailable: (!agent || !agent.archivedAt) && (!squad || isSquadSelectable(squad, agents)),
      }) === "deferred";
    });
    const first = starting[0];
    if (!first) return false;
    const status = statusLabel(statuses.find(item => item.key === statusKey) ?? statusKey);
    const description = batch
      ? t("issueBacklogStartsBatch", { count: starting.length, status })
      : t("issueBacklogStartsAssignee", { name: nameOf(first.issue.assignee), status });
    setPending({ kind: "backlog", description, apply, allowDefer });
    return true;
  }

  const dialog = pending && <Suspense fallback={null}>
    <IssueStartDialog prompt={pending} onClose={() => setPending(undefined)} />
  </Suspense>;
  return { confirmAssignment, confirmBacklogExit, dialog };
}
