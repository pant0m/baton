import {
  ApiError, handoffTarget, projectQueryOptions, quickActionsQueryOptions, resolveIssueWorkflow,
  useRunQuickActionMutation, workflowsQueryOptions,
  type Agent, type IssueDetail, type Member, type ProjectListItem, type ReviewDeliveryInput, type Status,
} from "@baton/core";
import { Button, Callout, CheckIcon, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { HandoffConfirm, ReviewDeliveryConfirm } from "./handoff-confirm";
import { memberName } from "./issue-display";
import type { IssueSave } from "./issue-property-field";
import { IssueQuickTriageDialog } from "./issue-quick-triage-dialog";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { useDeliveryMoveConfirmation } from "./use-delivery-move-confirmation";
import type { IssueDetailDialogMode } from "./use-issue-detail-shortcuts";
import { useWorkspaceIssueTypes } from "./use-issue-types";

export function IssueDetailQuickDialogs({
  mode,
  issue,
  statuses,
  members,
  membersTruncated,
  agents,
  projects,
  save,
  onClose,
}: {
  mode: IssueDetailDialogMode;
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects: readonly ProjectListItem[];
  save: IssueSave;
  onClose: () => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  // A guest's issues stay in one of their projects.
  const guest = useIsGuest();
  const projectQuery = useQuery({ ...projectQueryOptions(api, wsId, issue.projectId ?? ""), enabled: Boolean(issue.projectId) });
  const workflowsQuery = useQuery(workflowsQueryOptions(api, wsId));
  const issueTypesQuery = useWorkspaceIssueTypes();
  const squadsQuery = useWorkspaceSquads(mode === "status" || mode === "assignee" || mode === "quick-actions");
  const quickActionsQuery = useQuery({ ...quickActionsQueryOptions(api, wsId), enabled: mode === "quick-actions" });
  const runQuickAction = useRunQuickActionMutation(api, wsId);

  const squads = squadsQuery.data?.squads;
  const issueTypes = issueTypesQuery.data?.issueTypes;
  const resolved = resolveIssueWorkflow(
    { ...issue, issueTypeKey: issue.issueTypeKey ?? "task", project: projectQuery.data },
    workflowsQuery.data?.workflows,
    issueTypes,
  );
  const steps = resolved.steps ?? [];
  const statusName = (key: string) => {
    const found = statuses.find(item => item.key === key);
    return found ? statusLabel(found) : statusKeyLabel(key);
  };
  const statusColor = (key: string) => statuses.find(item => item.key === key)?.color;

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [handoff, setHandoff] = useState<{ status: string; member: string }>();
  const [deliveryProjectId, setDeliveryProjectId] = useState<string>();
  const [startDate, setStartDate] = useState(issue.startDate ?? "");
  const [dueDate, setDueDate] = useState(issue.dueDate ?? "");
  const reviewMove = useDeliveryMoveConfirmation(setError, onClose);
  const start = useIssueStartConfirmation(statuses, agents, squads);

  async function applyStatus(statusKey: string, delivery?: ReviewDeliveryInput, deferStart?: true) {
    setBusy(true);
    setError(undefined);
    try {
      await save({ statusKey, ...delivery, ...(deferStart && { deferStart }) });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  async function handleStatusMove(next: string) {
    if (!steps.some(step => step.statusKey === next) || next === issue.statusKey) {
      onClose();
      return;
    }
    setError(undefined);
    const confirmation = reviewMove.checkMove(issue, next, steps);
    if (confirmation && await confirmation) return;
    const memberIds = !membersTruncated ? new Set(members.map(m => m.userId)) : undefined;
    const requiresReview = steps.find(step => step.statusKey === next)?.requiresReview;
    const target = handoffTarget(issue, next, steps, { memberIds, hasScopedWorkflow: resolved.isScoped || requiresReview });
    if (target) {
      setHandoff({ status: next, member: target.id });
    } else if (!start.confirmBacklogExit([{ issue, workflow: resolved }], next, defer => { void applyStatus(next, undefined, defer); })) {
      await applyStatus(next);
    }
  }

  async function selectProject(projectId: string, delivery?: ReviewDeliveryInput) {
    if (busy) return;
    const normalized = projectId || null;
    if (normalized === (issue.projectId ?? null) && !delivery) {
      onClose();
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await save({ projectId: normalized, ...delivery });
      setDeliveryProjectId(undefined);
      onClose();
    } catch (cause) {
      if (projectId && !delivery && cause instanceof ApiError && cause.field === "review_delivery") {
        setDeliveryProjectId(projectId);
        return;
      }
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  async function submitDates(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    const nextStart = startDate || null;
    const nextDue = dueDate || null;
    const currentStart = issue.startDate ?? null;
    const currentDue = issue.dueDate ?? null;
    if (nextStart === currentStart && nextDue === currentDue) {
      onClose();
      return;
    }
    if (nextStart && nextDue && nextDue < nextStart) {
      setError(t("issueDateOrder"));
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await save({ startDate: nextStart, dueDate: nextDue });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  if (mode === "status" || mode === "assignee" || mode === "priority" || mode === "labels") {
    const statusOptions = steps.map(step => step.statusKey);
    const showingFollowUpDialog = Boolean(handoff || reviewMove.dialog || start.dialog);
    return (
      <>
        {!showingFollowUpDialog && (
          <IssueQuickTriageDialog
            mode={mode}
            issue={issue}
            statusOptions={statusOptions}
            statusName={statusName}
            statusColor={statusColor}
            statuses={statuses}
            members={members}
            membersTruncated={membersTruncated}
            agents={agents}
            closeOnMove={false}
            statusBusy={busy}
            statusError={error}
            onMove={(_item, target) => { void handleStatusMove(target.statusKey); }}
            onClose={onClose}
          />
        )}
        {reviewMove.dialog}
        {start.dialog}
        {handoff && (
          <HandoffConfirm
            member={memberName(handoff.member, members, membersTruncated)}
            status={statusName(handoff.status)}
            reviewIssueId={steps.find(step => step.statusKey === handoff.status)?.requiresReview ? issue.id : undefined}
            onClose={() => {
              setHandoff(undefined);
              onClose();
            }}
            onConfirm={delivery => {
              const target = handoff.status;
              setHandoff(undefined);
              void applyStatus(target, delivery);
            }}
          />
        )}
      </>
    );
  }

  if (mode === "project") {
    return (
      <>
        {!deliveryProjectId && (
          <Dialog title={t("issueQuickProjectTitle", { identifier: issue.identifier })} busy={busy} onClose={onClose}>
            <DialogBody>
              <div className="grid gap-1.5">
                <p className="truncate text-caption text-muted">{issue.title}</p>
                {[...(guest ? [] : [{ id: "", name: t("issueNoProject") }]), ...projects.filter(project => !project.archivedAt || project.id === issue.projectId)].map((item, idx) => {
                  const selected = (issue.projectId ?? "") === item.id;
                  return (
                    <button
                      key={item.id || "__none__"}
                      type="button"
                      autoFocus={selected || (!issue.projectId && idx === 0)}
                      disabled={busy}
                      onClick={() => { void selectProject(item.id); }}
                      className={`flex min-h-9 w-full cursor-pointer items-center justify-between gap-2 rounded-control border px-3 py-1.5 text-left text-control font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:opacity-60 ${
                        selected
                          ? "border-action/50 bg-info-surface text-info-ink"
                          : "border-divider bg-surface text-ink hover:border-border-strong hover:bg-surface-subtle"
                      }`}
                    >
                      <span className="truncate">{item.name}</span>
                      {selected && <CheckIcon />}
                    </button>
                  );
                })}
                {error && <Callout tone="warning" role="alert">{error}</Callout>}
              </div>
            </DialogBody>
            <DialogFooter>
              <Button variant="ghost" disabled={busy} onClick={onClose}>{t("close")}</Button>
            </DialogFooter>
          </Dialog>
        )}
        {deliveryProjectId && (
          <ReviewDeliveryConfirm
            issueId={issue.id}
            explanation={t("reviewProjectTransfer", {
              project: projects.find(p => p.id === deliveryProjectId)?.name ?? t("issueUnknownProject"),
            })}
            pending={busy}
            error={error}
            onClose={() => {
              setDeliveryProjectId(undefined);
              onClose();
            }}
            onConfirm={delivery => { void selectProject(deliveryProjectId, delivery); }}
          />
        )}
      </>
    );
  }

  if (mode === "dates") {
    return (
      <Dialog title={t("issueQuickDatesTitle", { identifier: issue.identifier })} busy={busy} onClose={onClose}>
        <DialogForm onSubmit={event => { void submitDates(event); }}>
          <DialogBody>
            <div className="grid gap-3">
              <Field label={t("issueStartDate")}>
                {props => (
                  <Input
                    {...props}
                    type="date"
                    autoFocus
                    disabled={busy}
                    value={startDate}
                    onChange={event => {
                      setError(undefined);
                      setStartDate(event.currentTarget.value);
                    }}
                  />
                )}
              </Field>
              <Field label={t("issueDueDate")}>
                {props => (
                  <Input
                    {...props}
                    type="date"
                    disabled={busy}
                    value={dueDate}
                    onChange={event => {
                      setError(undefined);
                      setDueDate(event.currentTarget.value);
                    }}
                  />
                )}
              </Field>
              {error && <Callout tone="warning" role="alert">{error}</Callout>}
            </div>
          </DialogBody>
          <DialogFooter>
            <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
            <Button type="submit" loading={busy}>{t("save")}</Button>
          </DialogFooter>
        </DialogForm>
      </Dialog>
    );
  }

  const quickActions = [...(quickActionsQuery.data?.quickActions ?? [])].sort((a, b) => b.useCount - a.useCount);
  return (
    <>
      <Dialog title={t("issueQuickActionsDialogTitle", { identifier: issue.identifier })} busy={runQuickAction.isPending} onClose={onClose}>
        <DialogBody>
          <div className="grid gap-2">
            {quickActions.length > 0 ? quickActions.map((action, idx) => (
              <button
                key={action.id}
                type="button"
                autoFocus={idx === 0}
                disabled={runQuickAction.isPending}
                onClick={() => {
                  const apply = () => {
                    void runQuickAction.mutateAsync({ id: action.id, issueId: issue.id }).then(onClose, cause => setError(errorMessage(cause)));
                  };
                  if (!start.confirmBacklogExit([{ issue, workflow: resolved }], action.targetStatusKey, apply, { allowDefer: false })) apply();
                }}
                className="grid min-h-9 w-full cursor-pointer gap-0.5 rounded-control border border-divider bg-surface px-3 py-2 text-left transition-colors hover:border-border-strong hover:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:opacity-60"
              >
                <span className="inline-flex items-center gap-1.5 text-control font-medium text-ink">
                  <span>{action.name}</span>
                  {action.visibility === "private" && (
                    <span className="rounded-full bg-surface-subtle px-1.5 py-0.5 text-dense font-normal text-muted ring-1 ring-divider">
                      {t("quickActionVisibilityPrivate")}
                    </span>
                  )}
                </span>
                {action.description && <span className="text-caption text-muted">{action.description}</span>}
              </button>
            )) : (
              <p className="text-caption text-muted">{t("issueQuickActionsEmpty")}</p>
            )}
            {error && <Callout tone="warning" role="alert">{error}</Callout>}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={runQuickAction.isPending} onClick={onClose}>{t("close")}</Button>
        </DialogFooter>
      </Dialog>
      {start.dialog}
    </>
  );
}
