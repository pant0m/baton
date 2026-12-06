"use client";

import {
  decodeActorKey,
  useBatchIssuesMutation,
  type Agent,
  type BatchIssuesInput,
  type BatchIssuesResult,
  type Issue,
  type Member,
  type ProjectListItem,
  type ResolvedIssueWorkflow,
  type Status,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog, Select } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";

export interface BatchOutcomeBanner {
  tone: "info" | "warning";
  message: string;
}

export function formatBatchOutcome(
  action: "update" | "delete",
  result: BatchIssuesResult,
): BatchOutcomeBanner {
  const applied = action === "delete" ? result.deletedIds.length : result.updatedIds.length;
  if (result.skipped.length > 0) {
    const details = result.skipped
      .map(item => `#${item.identifier} (${item.reason})`)
      .join(", ");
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

  if (selectedIds.length === 0) return null;

  const selectedIssues = () => selectedIds.map(findIssueById).filter(row => row !== undefined);

  function changeStatus(statusKey: string) {
    const apply = (deferStart?: true) => { void runBatch({ action: "update", statusKey, deferStart }); };
    const moves = selectedIssues()
      .filter(issue => issue.statusKey === "backlog")
      .map(issue => ({ issue, workflow: resolveWorkflow(issue) }));
    if (!start.confirmBacklogExit(moves, statusKey, apply, { batch: true })) apply();
  }

  async function runBatch(patch: Omit<BatchIssuesInput, "issueIds">) {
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
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  return (
    <>
      <div
        role="toolbar"
        aria-label={t("batchToolbarLabel")}
        data-batch-toolbar=""
        className={placement === "inline"
          ? "grid w-full gap-2 rounded-control border border-divider bg-surface-subtle/60 px-3 py-2"
          : "fixed inset-x-0 bottom-5 z-30 mx-auto grid w-fit max-w-[calc(100vw-2rem)] gap-2 rounded-panel border border-divider bg-surface px-3.5 py-2.5 shadow-(--shadow-popover)"}
      >
        {actionError && !confirmDelete && (
          <Callout tone="warning" role="alert">
            {actionError}
          </Callout>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone="info">{t("batchSelectedCount", { count: selectedIds.length })}</Badge>

          <Select
            aria-label={t("batchActionStatus")}
            className="h-8 w-auto! min-w-28 text-caption"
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
            className="h-8 w-auto! min-w-32 text-caption"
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
            className="h-8 w-auto! min-w-32 text-caption"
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
            className="h-8 w-auto! min-w-28 text-caption"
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
              className="h-8 w-auto! min-w-28 text-caption"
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

          {projects.length > 0 && (
            <Select
              aria-label={t("batchActionProject")}
              className="h-8 w-auto! min-w-28 text-caption"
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
      {confirmDelete && (
        <ConfirmDialog
          title={t("batchDeleteConfirmTitle")}
          confirmLabel={t("batchActionDelete")}
          cancelLabel={t("cancel")}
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
