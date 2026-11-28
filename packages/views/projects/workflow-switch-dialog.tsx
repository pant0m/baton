import { statusesQueryOptions, useUpdateProjectWorkflowMutation, workflowsQueryOptions,
  type Project, type UpdateProjectWorkflowInput, type Workflow } from "@baton/core";
import { Field, Select } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { StatusRemapDialog } from "../workflows/status-remap-dialog";
import { useStatusRemap } from "../workflows/use-status-remap";

function workflowValue(workflow: Workflow) {
  return workflow.isDefault ? "" : workflow.id;
}

export function ProjectWorkflowSwitch({ project }: { project: Project }) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const workflowsQuery = useQuery(workflowsQueryOptions(api, workspaceId));
  const statuses = useQuery(statusesQueryOptions(api, workspaceId));
  const update = useUpdateProjectWorkflowMutation(api, workspaceId);
  const remapping = useStatusRemap<UpdateProjectWorkflowInput>();
  const [selected, setSelected] = useState<Workflow>();
  const [previewing, setPreviewing] = useState(false);
  const [error, setError] = useState<string>();
  const workflows = workflowsQuery.data?.workflows;
  const pending = previewing || update.isPending;
  const current = project.usesDefault ? "" : project.workflowId;

  function reset() {
    remapping.close();
    setSelected(undefined);
  }

  async function save(input: UpdateProjectWorkflowInput) {
    try {
      await update.mutateAsync({ id: project.id, input });
      reset();
    } catch (cause) {
      if (remapping.handleError(cause, input)) return;
      setError(errorMessage(cause));
      reset();
    }
  }

  async function preview(workflow: Workflow) {
    const input = { workflowId: workflow.isDefault ? null : workflow.id, remap: {} };
    setSelected(workflow);
    setPreviewing(true);
    setError(undefined);
    try {
      const { missing } = await api.previewProjectWorkflow(project.id, input.workflowId);
      if (missing.length) remapping.open(missing, input);
      else await save(input);
    } catch (cause) {
      setError(errorMessage(cause));
      reset();
    } finally {
      setPreviewing(false);
    }
  }

  const { remap } = remapping;
  const ordered = workflows && [...workflows].sort((a, b) => Number(b.isDefault) - Number(a.isDefault));
  return (
    <div className="grid max-w-sm gap-2">
      <LoadFeedback queries={[workflowsQuery, statuses]} />
      {ordered && statuses.data && (
        <Field label={t("workflows")} error={error}>
          {control => (
            <Select {...control} value={selected ? workflowValue(selected) : current} disabled={pending || !!remap || !ordered.length}
              aria-busy={pending || undefined} onChange={event => {
                const target = ordered.find(workflow => workflowValue(workflow) === event.target.value);
                if (target && workflowValue(target) !== current && !pending && !remap) void preview(target);
              }}>
              {ordered.map(workflow => <option key={workflow.id} value={workflowValue(workflow)}>
                {workflow.isDefault ? t("workflowDefault") : workflow.name}
              </option>)}
              {!ordered.some(workflow => workflowValue(workflow) === current) &&
                <option value={current} disabled>{t("projectWorkflowMissing")}</option>}
            </Select>
          )}
        </Field>
      )}
      {pending && !remap && <p role="status" className="text-caption text-muted">{t("projectWorkflowSwitching")}</p>}
      {remap && selected && <StatusRemapDialog statuses={remap.statuses}
        targetKeys={selected.steps.map(step => step.statusKey)}
        library={new Map(statuses.data?.statuses.map(status => [status.key, status]))}
        intro={t("projectWorkflowRemapIntro")} error={remap.error} pending={pending}
        onClose={reset} onSave={mapping => { void save(remapping.apply(remap.input, mapping)); }} />}
    </div>
  );
}
