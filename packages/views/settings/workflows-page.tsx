"use client";

import {
  paths, projectsQueryOptions, statusesQueryOptions, useDeleteWorkflowMutation, useSetDefaultWorkflowMutation,
  workflowsQueryOptions, workspaceCodeSettingsQueryOptions, type Workflow,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog, EmptyState, FlowchartIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { ChiefEmptyAction } from "../shared/chief-empty-action";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { StatusLibraryPanel } from "./status-library-panel";
import { workflowDisplayName } from "./workflow-display-name";
import { WorkflowOverview } from "./workflow-overview";

const MAX_PROJECT_CHIPS = 6;

export function WorkflowsPage() {
  const api = useApi();
  const { id, slug, role } = useWorkspace();
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const statuses = useQuery(statusesQueryOptions(api, id));
  const projects = useQuery(projectsQueryOptions(api, id));
  // Load code settings only after statuses succeed so failure/retry lists stay focused on core queries.
  const codeSettings = useQuery({
    ...workspaceCodeSettingsQueryOptions(api, id),
    enabled: Boolean(statuses.data),
  });
  const setDefault = useSetDefaultWorkflowMutation(api, id);
  const [deleting, setDeleting] = useState<Workflow>();
  const [settingDefaultId, setSettingDefaultId] = useState<string>();
  const [defaultError, setDefaultError] = useState<string>();
  const canWrite = role !== "member";
  const library = new Map(statuses.data?.statuses.map(status => [status.key, status]));
  const projectList = projects.isError ? undefined : projects.data?.projects;

  async function handleSetDefault(workflow: Workflow) {
    if (!canWrite || setDefault.isPending) return;
    setDefaultError(undefined);
    setSettingDefaultId(workflow.id);
    try {
      await setDefault.mutateAsync(workflow.id);
    } catch (cause) {
      setDefaultError(errorMessage(cause));
    } finally {
      setSettingDefaultId(undefined);
    }
  }

  return (
    <section className="grid gap-6">
      <div className="grid gap-5">
        <header className="flex flex-wrap items-start justify-between gap-3">
          <div className="grid gap-1">
            <h1 className="text-title font-semibold tracking-tight">{t("workflows")}</h1>
            <p className="text-[13.5px] text-muted">{t("workflowsIntro")}</p>
          </div>
          {canWrite && (
            <NavigationLink href={paths.settingsWorkflowNew(slug)} variant="button">
              {t("workflowNew")}
            </NavigationLink>
          )}
        </header>
        <LoadFeedback queries={[workflows, statuses, projects]} />
        {defaultError && <Callout tone="warning" role="alert">{defaultError}</Callout>}
        {workflows.data?.workflows.length === 0 && (
          <EmptyState
            icon={<FlowchartIcon />}
            title={t("workflowsEmpty")}
            action={canWrite ? <ChiefEmptyAction prompt={t("emptyAskChiefWorkflowPrompt")} /> : undefined}
          />
        )}
        {workflows.data && statuses.data && workflows.data.workflows.length > 0 && (
          <ul className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
            {workflows.data.workflows.map(workflow => {
              const usedByProjects = projectList?.filter(project =>
                project.usesDefault ? workflow.isDefault : project.workflowId === workflow.id);
              const count = usedByProjects?.length;
              return (
                <li key={workflow.id} className="grid gap-3 p-4 transition-colors hover:bg-surface-subtle/40 md:px-5">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="grid min-w-0 gap-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <h2 className="text-heading font-semibold">
                          <NavigationLink variant="title" href={paths.settingsWorkflow(slug, workflow.id)}>
                            {workflowDisplayName(workflow)}
                          </NavigationLink>
                        </h2>
                        {workflow.isDefault && <Badge tone="info">{t("workflowDefault")}</Badge>}
                      </div>
                      {usedByProjects && (
                        usedByProjects.length > 0 ? (
                          <ul aria-label={t("workflowBoundProjectsLabel")} className="flex flex-wrap items-center gap-1.5">
                            {usedByProjects.slice(0, MAX_PROJECT_CHIPS).map(project => (
                              <li key={project.id}>
                                <NavigationLink
                                  variant="title"
                                  href={paths.project(slug, project.id)}
                                  className="inline-flex max-w-full items-center gap-1 rounded-full! bg-surface-subtle px-2.5 py-0.5 text-caption font-medium ring-1 ring-divider transition-colors hover:bg-info-surface hover:text-info-ink! hover:ring-info-ink/30"
                                >
                                  {project.icon && <span aria-hidden="true" className="shrink-0">{project.icon}</span>}
                                  <span className="truncate">{project.name}</span>
                                </NavigationLink>
                              </li>
                            ))}
                            {usedByProjects.length > MAX_PROJECT_CHIPS && (
                              <li>
                                <Badge tone="neutral">{t("workflowProjectsOverflow", { count: usedByProjects.length - MAX_PROJECT_CHIPS })}</Badge>
                              </li>
                            )}
                          </ul>
                        ) : (
                          <p className="text-caption text-muted">{t("workflowNoBoundProjectsHint")}</p>
                        )
                      )}
                    </div>
                    <div className="flex shrink-0 flex-wrap items-center gap-2.5">
                      <p className="flex flex-wrap items-center gap-1 text-caption text-muted">
                        <span>{count === undefined ? t("workflowProjectCountUnavailable") : t("workflowProjectCount", { count })}</span>
                        {count !== undefined && workflow.isDefault && (
                          <span>{t("workflowDefaultUnassignedSuffix")}</span>
                        )}
                      </p>
                      {canWrite && !workflow.isDefault && (
                        <>
                          <Button
                            variant="secondary"
                            size="sm"
                            aria-label={t("workflowSetDefaultNamed", { name: workflow.name })}
                            loading={settingDefaultId === workflow.id && setDefault.isPending}
                            disabled={setDefault.isPending}
                            onClick={() => { void handleSetDefault(workflow); }}
                          >
                            {t("workflowSetDefault")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            className="text-danger-ink! hover:bg-danger-surface!"
                            onClick={() => setDeleting(workflow)}
                          >
                            {t("deleteWorkflow", { name: workflow.name })}
                          </Button>
                        </>
                      )}
                      <span aria-hidden="true" className="text-muted/70">›</span>
                    </div>
                  </div>
                  {workflow.description && <p className="text-control whitespace-pre-wrap wrap-anywhere text-muted">{workflow.description}</p>}
                  <WorkflowOverview steps={workflow.steps} library={library} />
                </li>
              );
            })}
          </ul>
        )}
      </div>

      {statuses.data && (
        <div className="grid gap-4 border-t border-divider pt-6">
          <header className="grid gap-1">
            <h2 className="text-heading font-semibold tracking-tight">{t("statuses")}</h2>
            <p className="text-caption text-muted">{t("statusesIntro")}</p>
          </header>
          <StatusLibraryPanel
            statuses={statuses.data.statuses}
            canWrite={canWrite}
            onPrMergedStatusKey={codeSettings.data?.onPrMergedStatusKey}
            headingLevel="h3"
          />
        </div>
      )}

      {canWrite && deleting && <DeleteWorkflow workflow={deleting} onClose={() => setDeleting(undefined)} />}
    </section>
  );
}

function DeleteWorkflow({ workflow, onClose }: { workflow: Workflow; onClose: () => void }) {
  const remove = useDeleteWorkflowMutation(useApi(), useWorkspace().id);
  return (
    <ConfirmDialog
      title={t("confirmDeleteWorkflow")}
      cancelLabel={t("cancel")}
      onClose={onClose}
      pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined}
      onConfirm={() => remove.mutate(workflow.id, { onSuccess: onClose })}
    >
      <p className="font-medium wrap-anywhere">{workflow.name}</p>
      <p className="text-muted">{t("deleteWorkflowWarning")}</p>
    </ConfirmDialog>
  );
}
