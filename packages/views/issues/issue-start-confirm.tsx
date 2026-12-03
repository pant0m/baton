import { issueStartOutcome, type Actor, type Agent, type Issue, type ResolvedIssueWorkflow, type Squad, type Status } from "@baton/core";
import { Button, Dialog, DialogBody, DialogFooter } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { isSquadSelectable } from "../shared/actor-options";
import { actorLabel } from "./issue-display";

type StartIssue = Pick<Issue, "assignee" | "statusKey" | "projectId" | "waitingCount">;
type ApplyAssignment = (statusKey?: "backlog") => void;

type StartPrompt =
  | { kind: "assignment"; name: string; apply: ApplyAssignment }
  | { kind: "backlog"; description: string; apply: () => void };

export function useIssueStartConfirmation(statuses: readonly Status[], agents?: readonly Agent[], squads?: readonly Squad[]) {
  const [pending, setPending] = useState<StartPrompt>();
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
    apply: () => void,
    batch = false,
  ): boolean {
    const starting = moves.filter(({ issue, workflow }) => {
      const agent = issue.assignee?.type === "agent" ? agents?.find(item => item.id === issue.assignee?.id) : undefined;
      const squad = issue.assignee?.type === "squad" ? squads?.find(item => item.id === issue.assignee?.id) : undefined;
      return issueStartOutcome({
        ...issue,
        before: issue,
        change: "status",
        statusKey,
        statusCategory: statusCategory(statusKey),
        workflow,
        assigneeAvailable: (!agent || !agent.archivedAt) && (!squad || isSquadSelectable(squad, agents)),
      }) === "start";
    });
    const first = starting[0];
    if (!first) return false;
    const description = batch
      ? t("issueBacklogStartsBatch", { count: starting.length })
      : t("issueBacklogStartsAssignee", { name: nameOf(first.issue.assignee) });
    setPending({ kind: "backlog", description, apply });
    return true;
  }

  function choose(statusKey?: "backlog") {
    setPending(undefined);
    if (pending?.kind === "assignment") pending.apply(statusKey);
    else pending?.apply();
  }

  const assigning = pending?.kind === "assignment";
  const dialog = pending && <Dialog
    title={pending.kind === "assignment" ? t("issueAssignStarts", { name: pending.name }) : t("issueBacklogStartTitle")}
    onClose={() => setPending(undefined)}
  >
    <DialogBody>
      <p className="text-muted">{pending.kind === "assignment" ? t("issueAssignBacklogExplanation") : pending.description}</p>
    </DialogBody>
    <DialogFooter>
      <Button variant="ghost" onClick={() => setPending(undefined)}>{t("cancel")}</Button>
      {assigning && <Button variant="secondary" onClick={() => choose("backlog")}>{t("issueAssignWithoutStart")}</Button>}
      <Button onClick={() => choose()}>{t(assigning ? "issueAssignAndStart" : "issueBacklogStart")}</Button>
    </DialogFooter>
  </Dialog>;
  return { confirmAssignment, confirmBacklogExit, dialog };
}
