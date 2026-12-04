import { handoffTarget, projectQueryOptions, resolveIssueWorkflow, workflowsQueryOptions,
  type Agent, type IssueDetail, type IssueType, type Member, type ReviewDeliveryInput, type Squad, type Status,
} from "@baton/core";
import { ColorSwatch } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { HandoffConfirm } from "./handoff-confirm";
import { memberName } from "./issue-display";
import { IssueProperty, IssuePropertyChip, useFieldSave, type IssueSave } from "./issue-property-field";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { useDeliveryMoveConfirmation } from "./use-delivery-move-confirmation";

export function IssueStatusProperty({ issue, issueTypes, statuses, agents, squads, members, membersTruncated, save, projectPending, variant = "row", align }: {
  issue: IssueDetail;
  issueTypes?: readonly IssueType[];
  statuses: readonly Status[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  save: IssueSave;
  projectPending: boolean;
  variant?: "row" | "chip";
  align?: "start" | "end";
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const project = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: !!issue.projectId });
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const issueTypeKey = issue.issueTypeKey ?? "task";
  const resolved = resolveIssueWorkflow({ ...issue, issueTypeKey, project: project.data }, workflows.data?.workflows, issueTypes);
  const steps = resolved.steps;
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const field = useFieldSave();
  const reviewMove = useDeliveryMoveConfirmation(field.setError);
  const start = useIssueStartConfirmation(statuses, agents, squads);
  const [selected, setSelected] = useState(issue.statusKey);
  const [handoff, setHandoff] = useState<{ status: string; member: string }>();
  const memberIds = members && !membersTruncated ? new Set(members.map(member => member.userId)) : undefined;
  const pendingMemberDeparted = !!handoff && memberIds?.has(handoff.member) === false;
  const apply = (statusKey: string, delivery?: ReviewDeliveryInput, deferStart?: true) => {
    if (steps?.some(step => step.statusKey === statusKey)) {
      setSelected(statusKey);
      void field.run(() => save({ statusKey, ...delivery, ...(deferStart && { deferStart }) }));
    }
  };
  useEffect(() => {
    if (handoff && pendingMemberDeparted) {
      setHandoff(undefined);
      apply(handoff.status);
    }
  }, [apply, handoff, pendingMemberDeparted]);
  const value = handoff?.status ?? (field.pending ? selected : issue.statusKey);
  const color = statuses.find(item => item.key === value)?.color;
  const decoration = color && <ColorSwatch color={color} className="size-2! shrink-0 border-0!" />;
  const disabled = !steps?.length || projectPending || !!handoff;
  const options = (steps ?? []).map(step => ({ id: step.statusKey, label: status(step.statusKey) }));
  async function handleSelect(next: string) {
    if (!steps?.some(step => step.statusKey === next) || next === issue.statusKey) return;
    field.setError(undefined);
    const confirmation = reviewMove.checkMove(issue, next, steps);
    if (confirmation && await confirmation) return;
    const requiresReview = steps.find(step => step.statusKey === next)?.requiresReview;
    const target = handoffTarget(issue, next, steps, { memberIds, hasScopedWorkflow: resolved.isScoped || requiresReview });
    if (target) {
      setHandoff({ status: next, member: target.id });
    } else if (!start.confirmBacklogExit([{ issue, workflow: resolved }], next, defer => apply(next, undefined, defer))) {
      apply(next);
    }
  }
  const picker = variant === "chip" ? (
    <IssuePropertyChip
      label={t("issueStatus")}
      value={value}
      display={status(value)}
      decoration={decoration}
      disabled={disabled}
      loading={field.pending}
      align={align}
      options={options}
      onSelect={next => { void handleSelect(next); }}
    />
  ) : (
    <IssueProperty
      label={t("issueStatus")}
      value={value}
      display={status(value)}
      error={field.error}
      decoration={decoration}
      disabled={disabled}
      loading={field.pending}
      options={options}
      onSelect={next => { void handleSelect(next); }}
    />
  );
  return <div className={variant === "chip" ? "inline-flex items-center" : "grid gap-2"}>
    {reviewMove.dialog}
    {start.dialog}
    {picker}
    {variant === "row" && <LoadFeedback queries={issue.projectId ? [project, workflows] : [workflows]} />}
    {handoff && !pendingMemberDeparted && <HandoffConfirm
      member={members ? memberName(handoff.member, members, membersTruncated) : t("issueConfiguredHandler")} status={status(handoff.status)}
      reviewIssueId={steps?.find((step) => step.statusKey === handoff.status)?.requiresReview ? issue.id : undefined}
      onClose={() => setHandoff(undefined)} onConfirm={(delivery) => {
        apply(handoff.status, delivery);
        setHandoff(undefined);
      }} />}
  </div>;
}
