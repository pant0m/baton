"use client";

import {
  autopilotsQueryOptions,
  canAdministerWorkspace,
  projectsQueryOptions,
  statusesQueryOptions,
  useDeleteAutopilotMutation,
  useTriggerAutopilotMutation,
  useUpdateAutopilotMutation,
  type Autopilot,
} from "@baton/core";
import { Button, Callout, ConfirmDialog, EmptyState, Icon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { AutopilotCard } from "./autopilot-card";
import { AutopilotFormDialog } from "./autopilot-form-dialog";

function ClockIcon() {
  return (
    <Icon>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 2" />
    </Icon>
  );
}

export function AutopilotsPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = canAdministerWorkspace(workspace.role);

  const autopilotsQuery = useQuery(autopilotsQueryOptions(api, workspace.id));
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const statusesQuery = useQuery({ ...statusesQueryOptions(api, workspace.id), retry: false });
  const agentsQuery = useWorkspaceAgents();
  const squadsQuery = useWorkspaceSquads();

  const updateAutopilot = useUpdateAutopilotMutation(api, workspace.id);
  const deleteAutopilot = useDeleteAutopilotMutation(api, workspace.id);
  const triggerAutopilot = useTriggerAutopilotMutation(api, workspace.id);

  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState<Autopilot>();
  const [deleting, setDeleting] = useState<Autopilot>();
  const [expandedRunsId, setExpandedRunsId] = useState<string>();
  const [togglingId, setTogglingId] = useState<string>();
  const [triggeringId, setTriggeringId] = useState<string>();
  const [triggerFeedback, setTriggerFeedback] = useState<{ id: string; message: string }>();
  const [rowError, setRowError] = useState<{ id: string; message: string }>();

  const autopilots = autopilotsQuery.data?.autopilots ?? [];
  const projects = projectsQuery.data?.projects ?? [];
  const statuses = statusesQuery.data?.statuses;
  const statusByKey = new Map((statuses ?? []).map(status => [status.key, status]));
  const agents = agentsQuery.data?.agents;
  const squads = squadsQuery.data?.squads;
  const origin = usePublicServerUrl();

  async function handleToggle(autopilot: Autopilot, enabled: boolean) {
    if (!canManage || updateAutopilot.isPending) return;
    setRowError(undefined);
    setTogglingId(autopilot.id);
    try {
      await updateAutopilot.mutateAsync({ id: autopilot.id, input: { enabled } });
    } catch (cause) {
      setRowError({ id: autopilot.id, message: errorMessage(cause) });
    } finally {
      setTogglingId(undefined);
    }
  }

  async function handleTrigger(autopilot: Autopilot) {
    if (!canManage || triggerAutopilot.isPending) return;
    setRowError(undefined);
    setTriggerFeedback(undefined);
    setTriggeringId(autopilot.id);
    try {
      const run = await triggerAutopilot.mutateAsync(autopilot.id);
      setTriggerFeedback({
        id: autopilot.id,
        message: run.issueIdentifier
          ? t("autopilotTriggeredIssue", { identifier: run.issueIdentifier })
          : run.chatId
            ? t("autopilotTriggeredChat")
            : t("autopilotTriggeredOk"),
      });
    } catch (cause) {
      setRowError({ id: autopilot.id, message: errorMessage(cause) });
    } finally {
      setTriggeringId(undefined);
    }
  }

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1.5">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsAutopilots")}</h1>
          <p className="text-[13.5px] text-muted">{t("autopilotsScopeHint")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setCreateOpen(true)}>
            {t("autopilotCreateButton")}
          </Button>
        )}
      </header>

      {!canManage && <Callout tone="info">{t("autopilotsReadOnly")}</Callout>}
      <LoadFeedback queries={[autopilotsQuery]} />

      {autopilotsQuery.data && autopilots.length === 0 && (
        <EmptyState
          icon={<ClockIcon />}
          title={t("autopilotsEmpty")}
          description={t("autopilotsEmptyHint")}
          action={canManage ? (
            <Button onClick={() => setCreateOpen(true)}>{t("autopilotCreateButton")}</Button>
          ) : undefined}
        />
      )}

      {autopilots.length > 0 && (
        <ul aria-label={t("settingsAutopilots")} className="grid gap-3">
          {autopilots.map(autopilot => (
            <AutopilotCard
              key={autopilot.id}
              autopilot={autopilot}
              slug={workspace.slug}
              origin={origin}
              projects={projects}
              statusByKey={statusByKey}
              agents={agents}
              squads={squads}
              canManage={canManage}
              runsExpanded={expandedRunsId === autopilot.id}
              toggleDisabled={!canManage || togglingId === autopilot.id || updateAutopilot.isPending}
              triggerLoading={triggeringId === autopilot.id && triggerAutopilot.isPending}
              triggerDisabled={triggerAutopilot.isPending}
              triggerFeedback={triggerFeedback?.id === autopilot.id ? triggerFeedback.message : undefined}
              rowError={rowError?.id === autopilot.id ? rowError.message : undefined}
              onToggle={checked => { void handleToggle(autopilot, checked); }}
              onTrigger={() => { void handleTrigger(autopilot); }}
              onToggleRuns={() => setExpandedRunsId(current => current === autopilot.id ? undefined : autopilot.id)}
              onEdit={() => setEditing(autopilot)}
              onDelete={() => {
                deleteAutopilot.reset();
                setDeleting(autopilot);
              }}
            />
          ))}
        </ul>
      )}

      {canManage && createOpen && (
        <AutopilotFormDialog
          projects={projects}
          statuses={statuses}
          agents={agents}
          squads={squads}
          onClose={() => setCreateOpen(false)}
        />
      )}

      {canManage && editing && (
        <AutopilotFormDialog
          key={editing.id}
          autopilot={editing}
          projects={projects}
          statuses={statuses}
          agents={agents}
          squads={squads}
          onClose={() => setEditing(undefined)}
        />
      )}

      {canManage && deleting && (
        <ConfirmDialog
          title={t("autopilotConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deleteAutopilot.isPending}
          error={deleteAutopilot.isError ? errorMessage(deleteAutopilot.error) : undefined}
          onClose={() => {
            deleteAutopilot.reset();
            setDeleting(undefined);
          }}
          onConfirm={() => {
            deleteAutopilot.mutate(deleting.id, {
              onSuccess: () => setDeleting(undefined),
            });
          }}
        >
          <p className="text-muted">{t("autopilotDeleteWarning", { name: deleting.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}
