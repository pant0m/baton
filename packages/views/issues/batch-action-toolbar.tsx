"use client";

import {
  decodeActorKey,
  useBatchIssuesMutation,
  type Agent,
  type BatchIssuesInput,
  type BatchIssuesResult,
  type BatchSkippedIssue,
  type Issue,
  type Member,
  type ProjectListItem,
  type ResolvedIssueWorkflow,
  type Status,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog, floatingBarEnterClassName, Select } from "@baton/ui";
import { lazy, Suspense, useState } from "react";
import { t, type MessageKey } from "../i18n";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";
import { localDateOnly } from "../shared/local-date";

const BatchDateDialog = lazy(() => import("./batch-edit-dialogs").then(module => ({ default: module.BatchDateDialog })));
const BatchParentDialog = lazy(() => import("./batch-edit-dialogs").then(module => ({ default: module.BatchParentDialog })));

const DATE_PRESETS = [
  { offset: 0, label: "issueActionDateToday" },
  { offset: 1, label: "issueActionDateTomorrow" },
  { offset: 7, label: "issueActionDateNextWeek" },
] as const;

export interface BatchOutcomeBanner {
  tone: "info" | "warning";
  message: string;
}

const BATCH_SKIP_FIELDS: Readonly<Record<string, MessageKey>> = {
  due_date: "batchSkipDateOrder",
  start_date: "batchSkipDateOrder",
  parent_id: "batchSkipParentSelf",
};

const BATCH_SKIP_CODES: Readonly<Record<string, MessageKey>> = {
  parent_cycle: "batchSkipParentCycle",
  project_archived: "batchSkipProjectArchived",
  status_not_in_workflow: "batchSkipStatus",
  review_required: "batchSkipReview",
  not_found: "batchSkipMissing",
  forbidden: "batchSkipForbidden",
  issue_has_active_run: "batchSkipActiveRun",
};

function batchSkipReason(item: BatchSkippedIssue): string {
  const key = (item.code === "validation" && Object.hasOwn(BATCH_SKIP_FIELDS, item.field) ? BATCH_SKIP_FIELDS[item.field] : undefined)
    ?? (Object.hasOwn(BATCH_SKIP_CODES, item.code) ? BATCH_SKIP_CODES[item.code] : undefined);
  return t(key ?? "batchSkipOther");
}

export function formatBatchOutcome(
  action: "update" | "delete",
  result: BatchIssuesResult,
): BatchOutcomeBanner {
  const applied = action === "delete" ? result.deletedIds.length : result.updatedIds.length;
  if (result.skipped.length > 0) {
    const details = result.skipped
      .map(item => t("batchSkipItem", { identifier: item.identifier, reason: batchSkipReason(item) }))
      .join(t("batchSkipSeparator"));
    return {
      tone: "warning",
      message: t("batchResultSkippedSummary", {
        applied,
        skipped: result.skipped.length,
        details,
      }),
    };
  }
  return {
    tone: "info",
    message: action === "delete"
      ? t("batchResultDeleted", { count: applied })
      : t("batchResultUpdated", { count: applied }),
  };
}

export function BatchActionToolbar({
  selectedIds,
  findIssueById,
  resolveWorkflow,
  statuses,
  statusName,
  members,
  agents,
  projects,
  placement = "fixed",
  onClearSelection,
  onCompleted,
}: {
  selectedIds: readonly string[];
  findIssueById: (id: string) => Issue | undefined;
  resolveWorkflow: (issue: Issue) => ResolvedIssueWorkflow;
  statuses: readonly Status[];
  statusName: (key: string) => string;
  members: readonly Member[];
  agents?: readonly Agent[];
  projects: readonly ProjectListItem[];
  placement?: "fixed" | "inline";
  onClearSelection: () => void;
  onCompleted: (result: BatchIssuesResult, banner: BatchOutcomeBanner) => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const batch = useBatchIssuesMutation(api, wsId);
  const labelsQuery = useWorkspaceLabels();
  const labels = labelsQuery.data?.labels ?? [];
  const squadsQuery = useWorkspaceSquads();
  const squads = squadsQuery.data?.squads;
  const start = useIssueStartConfirmation(statuses, agents, squads);

  const [confirmDelete, setConfirmDelete] = useState(false);
  const [actionError, setActionError] = useState<string>();
  const [dialog, setDialog] = useState<{ kind: "date"; field: "start" | "due" } | { kind: "parent" }>();

  if (selectedIds.length === 0) return null;

  const selectedIssues = () => selectedIds.map(findIssueById).filter(row => row !== undefined);

  function changeStatus(statusKey: string) {
    const apply = (deferStart?: true) => { void runBatch({ action: "update", statusKey, deferStart }); };
    const moves = selectedIssues()
      .filter(issue => issue.statusKey === "backlog")
      .map(issue => ({ issue, workflow: resolveWorkflow(issue) }));
    if (!start.confirmBacklogExit(moves, statusKey, apply, { batch: true })) apply();
  }

  /** Resolves to the error message when the request fails. */
  async function runBatch(patch: Omit<BatchIssuesInput, "issueIds">): Promise<string | undefined> {
    if (batch.isPending) return;
    setActionError(undefined);
    try {
      const result = await batch.mutateAsync({
        issueIds: selectedIds,
        ...patch,
      });
      const banner = formatBatchOutcome(patch.action, result);
      onCompleted(result, banner);
      setConfirmDelete(false);
      return undefined;
    } catch (cause) {
      const message = errorMessage(cause);
      setActionError(message);
      return message;
    }
  }

  function setDate(field: "start" | "due", date: string) {
    return runBatch({ action: "update", ...(field === "start" ? { startDate: date } : { dueDate: date }) });
  }

  function dateSelect(field: "start" | "due") {
    const label = t(field === "start" ? "batchActionStartDate" : "batchActionDueDate");
    return (
      <Select
        aria-label={label}
        className="h-7 w-auto! max-w-28 px-2! text-caption"
        value=""
        disabled={batch.isPending}
        onChange={event => {
          const raw = event.currentTarget.value;
          if (raw === "__pick__") setDialog({ kind: "date", field });
          else if (raw === "__clear__") void runBatch({ action: "update", ...(field === "start" ? { clearStartDate: true } : { clearDueDate: true }) });
          else if (raw) void setDate(field, localDateOnly(Number(raw)));
        }}
      >
        <option value="">{label}</option>
        {DATE_PRESETS.map(preset => <option key={preset.offset} value={preset.offset}>{t(preset.label)}</option>)}
        <option value="__pick__">{t("batchActionDatePick")}</option>
        <option value="__clear__">{t("issueActionDateClear")}</option>
      </Select>
    );
  }

  return (
    <>
      <div
        role="toolbar"
        aria-label={t("batchToolbarLabel")}
        data-batch-toolbar=""
        className={placement === "inline"
          ? "grid w-full gap-2 rounded-control border border-divider bg-surface-subtle/60 px-3 py-2"
          : `fixed right-0 bottom-[calc(1.25rem+var(--shell-bottom-inset,0px)+var(--shell-launcher-inset,0px))] left-[var(--shell-left-inset,0px)] z-30 mx-auto grid w-fit max-w-[calc(100vw-var(--shell-left-inset,0px)-2rem)] gap-2 rounded-panel border border-divider bg-surface px-3 py-2 shadow-(--shadow-popover) ${floatingBarEnterClassName}`}
      >
        {actionError && !confirmDelete && !dialog && (
          <Callout tone="warning" role="alert">
            {actionError}
          </Callout>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone="info">{t("batchSelectedCount", { count: selectedIds.length })}</Badge>

          <Select
            aria-label={t("batchActionStatus")}
            className="h-7 w-auto! max-w-28 px-2! text-caption"
            value=""
            disabled={batch.isPending}
            onChange={event => {
              const statusKey = event.currentTarget.value;
              if (statusKey) changeStatus(statusKey);
            }}
          >
            <option value="">{t("batchActionStatus")}</option>
            {statuses.map(status => (
              <option key={status.key} value={status.key}>
                {statusName(status.key)}
              </option>
            ))}
          </Select>

          <Select
            aria-label={t("batchActionAssignee")}
            className="h-7 w-auto! max-w-32 px-2! text-caption"
            value=""
            disabled={batch.isPending}
            onChange={event => {
              const raw = event.currentTarget.value;
              if (!raw) return;
              if (raw === "__clear__") {
                void runBatch({ action: "update", clearAssignee: true });
                return;
              }
              const actor = decodeActorKey(raw);
              if (actor) {
                start.confirmAssignment(selectedIssues(), actor, statusKey => {
                  void runBatch({
                    action: "update",
                    assigneeType: actor.type,
                    assigneeId: actor.id,
                    ...(statusKey && { statusKey }),
                  });
                });
              }
            }}
          >
            <option value="">{t("batchActionAssignee")}</option>
            <option value="__clear__">{t("issueUnassigned")}</option>
            <ActorOptions members={members} agents={agents} squads={squads} />
          </Select>

          <Select
            aria-label={t("batchActionOwner")}
            className="h-7 w-auto! max-w-32 px-2! text-caption"
            value=""
            disabled={batch.isPending}
            onChange={event => {
              const raw = event.currentTarget.value;
              if (!raw) return;
              if (raw === "__clear__") {
                void runBatch({ action: "update", clearOwner: true });
              } else {
                void runBatch({ action: "update", ownerId: raw });
              }
            }}
          >
            <option value="">{t("batchActionOwner")}</option>
            <option value="__clear__">{t("issueOwnerUnset")}</option>
            {members.map(member => (
              <option key={member.userId} value={member.userId}>
                {member.name}
              </option>
            ))}
          </Select>

          <Select
            aria-label={t("batchActionPriority")}
            className="h-7 w-auto! max-w-28 px-2! text-caption"
            value=""
            disabled={batch.isPending}
            onChange={event => {
              const priority = priorities.find(item => item === event.currentTarget.value);
              if (priority) void runBatch({ action: "update", priority });
            }}
          >
            <option value="">{t("batchActionPriority")}</option>
            {priorities.map(value => (
              <option key={value} value={value}>
                {issuePriorityLabel(value)}
              </option>
            ))}
          </Select>

          {labels.length > 0 && (
            <Select
              aria-label={t("batchActionAddLabel")}
              className="h-7 w-auto! max-w-28 px-2! text-caption"
              value=""
              disabled={batch.isPending}
              onChange={event => {
                const labelId = event.currentTarget.value;
                if (labelId) void runBatch({ action: "update", addLabelIds: [labelId] });
              }}
            >
              <option value="">{t("batchActionAddLabel")}</option>
              {labels.map(label => (
                <option key={label.id} value={label.id}>
                  {label.name}
                </option>
              ))}
            </Select>
          )}

          {labels.length > 0 && (
            <Select
              aria-label={t("batchActionRemoveLabel")}
              className="h-7 w-auto! max-w-28 px-2! text-caption"
              value=""
              disabled={batch.isPending}
              onChange={event => {
                const raw = event.currentTarget.value;
                if (raw === "__clear__") void runBatch({ action: "update", clearLabels: true });
                else if (raw) void runBatch({ action: "update", removeLabelIds: [raw] });
              }}
            >
              <option value="">{t("batchActionRemoveLabel")}</option>
              <option value="__clear__">{t("batchActionClearLabels")}</option>
              {labels.map(label => (
                <option key={label.id} value={label.id}>
                  {label.name}
                </option>
              ))}
            </Select>
          )}

          {dateSelect("start")}
          {dateSelect("due")}

          <Select
            aria-label={t("batchActionParent")}
            className="h-7 w-auto! max-w-28 px-2! text-caption"
            value=""
            disabled={batch.isPending}
            onChange={event => {
              const raw = event.currentTarget.value;
              if (raw === "__set__") setDialog({ kind: "parent" });
              else if (raw === "__clear__") void runBatch({ action: "update", clearParent: true });
            }}
          >
            <option value="">{t("batchActionParent")}</option>
            <option value="__set__">{t("batchActionSetParent")}</option>
            <option value="__clear__">{t("issueClearParent")}</option>
          </Select>

          {projects.length > 0 && (
            <Select
              aria-label={t("batchActionProject")}
              className="h-7 w-auto! max-w-32 px-2! text-caption"
              value=""
              disabled={batch.isPending}
              onChange={event => {
                const raw = event.currentTarget.value;
                if (!raw) return;
                if (raw === "__clear__") {
                  void runBatch({ action: "update", clearProject: true });
                } else {
                  void runBatch({ action: "update", projectId: raw });
                }
              }}
            >
              <option value="">{t("batchActionProject")}</option>
              <option value="__clear__">{t("issueNoProject")}</option>
              {projects.filter(project => !project.archivedAt).map(project => (
                <option key={project.id} value={project.id}>
                  {project.name}
                </option>
              ))}
            </Select>
          )}

          <span aria-hidden="true" className="mx-0.5 h-4 w-px bg-divider" />

          <Button
            variant="ghost"
            size="sm"
            disabled={batch.isPending}
            className="text-danger-ink! hover:bg-danger-surface!"
            onClick={() => {
              setActionError(undefined);
              setConfirmDelete(true);
            }}
          >
            {t("batchActionDelete")}
          </Button>

          <Button
            variant="ghost"
            size="sm"
            disabled={batch.isPending}
            onClick={onClearSelection}
          >
            {t("batchClearSelection")}
          </Button>
        </div>
      </div>

      {start.dialog}
      {dialog && (
        <Suspense fallback={null}>
          {dialog.kind === "date"
            ? <BatchDateDialog field={dialog.field} onSubmit={date => setDate(dialog.field, date)} onClose={() => setDialog(undefined)} />
            : <BatchParentDialog onSubmit={parentId => runBatch({ action: "update", parentId })} onClose={() => setDialog(undefined)} />}
        </Suspense>
      )}
      {confirmDelete && (
        <ConfirmDialog
          title={t("batchDeleteConfirmTitle")}
          confirmLabel={t("batchActionDelete")}
          cancelLabel={t("cancel")}
          danger
          pending={batch.isPending}
          error={actionError}
          onClose={() => setConfirmDelete(false)}
          onConfirm={() => {
            void runBatch({ action: "delete" });
          }}
        >
          <p className="text-muted">
            {t("batchDeleteConfirmBody", { count: selectedIds.length })}
          </p>
        </ConfirmDialog>
      )}
    </>
  );
}
