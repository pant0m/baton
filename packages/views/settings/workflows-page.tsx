"use client";

import { paths, projectsQueryOptions, statusesQueryOptions, useDeleteWorkflowMutation, workflowsQueryOptions,
  type Workflow } from "@baton/core";
import { Button, ConfirmDialog, EmptyState, FlowchartIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { ChiefEmptyAction } from "../shared/chief-empty-action";
import { LoadFeedback } from "../shared/load-feedback";
import { workflowDisplayName } from "./workflow-display-name";
import { WorkflowOverview } from "./workflow-overview";

export function WorkflowsPage() {
  const api = useApi();
  const { id, slug, role } = useWorkspace();
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const statuses = useQuery(statusesQueryOptions(api, id));
  const projects = useQuery(projectsQueryOptions(api, id));
  const [deleting, setDeleting] = useState<Workflow>();
  const canWrite = role !== "member";
  const library = new Map(statuses.data?.statuses.map(status => [status.key, status]));
  const projectList = projects.isError ? undefined : projects.data?.projects;

  return (
    <section className="grid gap-5">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h1 className="text-title font-semibold tracking-tight">{t("workflows")}</h1>
          <p className="text-[13.5px] text-muted">{t("workflowsIntro")}</p>
        </div>
        {canWrite && <NavigationLink href={paths.settingsWorkflowNew(slug)} variant="button">{t("workflowNew")}</NavigationLink>}
      </header>
      <LoadFeedback queries={[workflows, statuses, projects]} />
      {workflows.data?.workflows.length === 0 && (
        <EmptyState
          icon={<FlowchartIcon />}
          title={t("workflowsEmpty")}
          action={<ChiefEmptyAction prompt={t("emptyAskChiefWorkflowPrompt")} />}
        />
      )}
      {workflows.data && statuses.data && workflows.data.workflows.length > 0 && (
        <ul className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          {workflows.data.workflows.map(workflow => {
            const count = projectList?.filter(project =>
              project.usesDefault ? workflow.isDefault : project.workflowId === workflow.id).length;
            return (
              <li key={workflow.id} className="grid gap-3 p-4 transition-colors hover:bg-surface-subtle/40 md:px-5">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="grid gap-1">
                    <h2 className="text-heading font-semibold">
                      <NavigationLink variant="title" href={paths.settingsWorkflow(slug, workflow.id)}>{workflowDisplayName(workflow)}</NavigationLink>
                    </h2>
                    <p className="text-caption text-muted">{count === undefined ? t("workflowProjectCountUnavailable") : t("workflowProjectCount", { count })}</p>
                  </div>
                  {canWrite && !workflow.isDefault && <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!"
                    onClick={() => setDeleting(workflow)}>
                    {t("deleteWorkflow", { name: workflow.name })}
                  </Button>}
                </div>
                {workflow.description && <p className="whitespace-pre-wrap wrap-anywhere">{workflow.description}</p>}
                <WorkflowOverview steps={workflow.steps} library={library} />
              </li>
            );
          })}
        </ul>
      )}
      {canWrite && deleting && <DeleteWorkflow workflow={deleting} onClose={() => setDeleting(undefined)} />}
    </section>
  );
}

function DeleteWorkflow({ workflow, onClose }: { workflow: Workflow; onClose: () => void }) {
  const remove = useDeleteWorkflowMutation(useApi(), useWorkspace().id);
  return <ConfirmDialog title={t("confirmDeleteWorkflow")} cancelLabel={t("cancel")} onClose={onClose}
    pending={remove.isPending} error={remove.isError ? errorMessage(remove.error) : undefined}
    onConfirm={() => remove.mutate(workflow.id, { onSuccess: onClose })}>
    <p className="font-medium wrap-anywhere">{workflow.name}</p>
    <p className="text-muted">{t("deleteWorkflowWarning")}</p>
  </ConfirmDialog>;
}
