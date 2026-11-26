"use client";

import { paths, projectsQueryOptions, statusesQueryOptions, useDeleteWorkflowMutation, workflowsQueryOptions,
  type Workflow } from "@baton/core";
import { Badge, Button, ConfirmDialog } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { LoadFeedback } from "./settings-controls";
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
  const pending = workflows.isPending || statuses.isPending || projects.isPending;
  const failed = [workflows, statuses, projects].filter(query => query.isError);

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-2">
          <h1 className="text-title font-semibold tracking-tight">{t("workflows")}</h1>
          <p className="text-muted">{t("workflowsIntro")}</p>
        </div>
        {canWrite && <NavigationLink href={paths.settingsWorkflowNew(slug)}>{t("workflowNew")}</NavigationLink>}
      </header>
      {pending && <p role="status" className="text-muted">{t("loading")}</p>}
      {failed.map((query, i) => <LoadFeedback key={i} query={query} />)}
      {workflows.data?.workflows.length === 0 && <p className="text-muted">{t("workflowsEmpty")}</p>}
      {workflows.data && statuses.data && projects.data && workflows.data.workflows.length > 0 && (
        <ul className="divide-y divide-divider rounded-panel border border-divider bg-surface">
          {workflows.data.workflows.map(workflow => {
            const count = projects.data.projects.filter(project =>
              project.usesDefault ? workflow.isDefault : project.workflowId === workflow.id).length;
            return (
              <li key={workflow.id} className="grid gap-3 p-4 md:p-6">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="grid gap-1">
                    <h2 className="flex flex-wrap items-center gap-2 text-heading font-semibold">
                      <NavigationLink href={paths.settingsWorkflow(slug, workflow.id)}>{workflow.name}</NavigationLink>
                      {workflow.isDefault && <Badge>{t("workflowDefault")}</Badge>}
                    </h2>
                    <p className="text-caption text-muted">{format(t("workflowProjectCount"), { count })}</p>
                  </div>
                  {canWrite && !workflow.isDefault && <Button variant="ghost" onClick={() => setDeleting(workflow)}>
                    {format(t("deleteWorkflow"), { name: workflow.name })}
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
