import { issueStartOutcome, type Actor, type Agent, type Issue, type ResolvedIssueWorkflow, type Squad, type Status } from "@baton/core";
import { lazy, Suspense, useState } from "react";
import { t } from "../i18n";
import { isSquadSelectable } from "../shared/actor-options";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import type { IssueStartPrompt } from "./issue-start-dialog";
import { actorLabel } from "./issue-display";

export type StartIssue = Pick<Issue, "assignee" | "statusKey" | "projectId" | "waitingCount" | "startDeferred">;
type ApplyAssignment = (statusKey?: "backlog") => void;
type PendingStart =
  | { kind: "assignment"; assignee: Actor | null; apply: ApplyAssignment }
  | {
    kind: "backlog";
    statusKey: string;
    assignee: Actor | null;
    count: number;
    batch: boolean;
    apply: (deferStart?: true) => void;
    allowDefer: boolean;
  };

const IssueStartDialog = lazy(() => import("./issue-start-dialog"));

export function useIssueStartConfirmation(statuses: readonly Status[], agents?: readonly Agent[], squads?: readonly Squad[]) {
  const [pending, setPending] = useState<PendingStart>();
  const statusCategory = (key: string) => statuses.find(status => status.key === key)?.category;
  const nameOf = (assignee: Actor | null) => actorLabel(assignee, undefined, false, agents, squads);
  const statusOf = (key: string) => {
    const matched = statuses.find(item => item.key === key);
    return matched ? statusLabel(matched) : statusKeyLabel(key);
  };

  function confirmAssignment(issues: readonly StartIssue[], assignee: Actor | null, apply: ApplyAssignment) {
    if (issues.some(issue => issueStartOutcome({
      ...issue,
      before: issue,
      assignee,
      statusCategory: statusCategory(issue.statusKey),
    }) === "start")) {
      setPending({ kind: "assignment", assignee, apply });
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
    setPending({
      kind: "backlog",
      statusKey,
      assignee: first.issue.assignee,
      count: starting.length,
      batch,
      apply,
      allowDefer,
    });
    return true;
  }

  const prompt: IssueStartPrompt | undefined = pending && (pending.kind === "assignment"
    ? { kind: "assignment", name: nameOf(pending.assignee), apply: pending.apply }
    : {
      kind: "backlog",
      description: pending.batch
        ? t("issueBacklogStartsBatch", { count: pending.count, status: statusOf(pending.statusKey) })
        : t("issueBacklogStartsAssignee", { name: nameOf(pending.assignee), status: statusOf(pending.statusKey) }),
      apply: pending.apply,
      allowDefer: pending.allowDefer,
    });

  const dialog = prompt && <Suspense fallback={null}>
    <IssueStartDialog prompt={prompt} onClose={() => setPending(undefined)} />
  </Suspense>;
  return { confirmAssignment, confirmBacklogExit, dialog };
}
