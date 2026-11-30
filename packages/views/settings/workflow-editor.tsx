"use client";

import {
  ApiError, effectiveNext, fixedWorkflowStep, membersQueryOptions, normalizeSteps, paths, requiredWorkflowStatusKeys,
  statusesQueryOptions, useCreateWorkflowMutation, useUpdateWorkflowMutation, validateWorkflowDraft, workflowQueryOptions,
  type Agent, type Member, type Squad, type Status, type UpdateWorkflowInput, type Workflow, type WorkflowDraftError, type WorkflowStepInput,
} from "@baton/core";
import { Badge, Button, Callout, Checkbox, Field, Input, SortableList, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { t, type MessageKey } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { statusLabel } from "../shared/status-label";
import { settingsError, sortLabels } from "./settings-controls";
import { LoadFeedback } from "../shared/load-feedback";
import { workflowDisplayName } from "./workflow-display-name";
import { WorkflowOverview } from "./workflow-overview";
import { StatusRemapDialog } from "../workflows/status-remap-dialog";
import { useStatusRemap } from "../workflows/use-status-remap";
import { archivedNewHandler, HandlerText, handlerLabel, WorkflowStepFields } from "./workflow-step-fields";

type Step = Required<Omit<WorkflowStepInput,"requiresReview">> & Pick<WorkflowStepInput,"requiresReview">;
type DraftError = { message: string; field?: string; statusKey?: string };
const required = new Set<string>(requiredWorkflowStatusKeys);

function newStep(statusKey: string): Step {
  return { statusKey, handler: { type: "none", id: null }, instructions: "", nextStatusKey: null, backStatusKey: null };
}

export function WorkflowEditor({ id }: { id?: string }) {
  const workspace = useWorkspace();
  return <WorkflowEditorContent key={`${workspace.id}:${id ?? ""}`} id={id} />;
}

function WorkflowEditorContent({ id }: { id?: string }) {
  const api = useApi();
  const workspace = useWorkspace();
  const canWrite = workspace.role !== "member";
  const canRead = canWrite || id !== undefined;
  const statuses = useQuery({ ...statusesQueryOptions(api, workspace.id), enabled: canRead });
  const workflow = useQuery({
    ...workflowQueryOptions(api, workspace.id, id ?? ""),
    enabled: id !== undefined,
    refetchOnMount: "always",
  });
  const [initialized, setInitialized] = useState(false);
  // A successful mount fetch can seed the draft. Later refetch errors must leave it mounted.
  const fetched = workflow.isFetchedAfterMount && workflow.isSuccess;
  if (fetched && !initialized) setInitialized(true);
  const workflowReady = id === undefined || initialized || fetched;
  const flow = workflowReady ? workflow.data : undefined;
  const needsMembers = canRead && (id === undefined || flow?.isDefault === false);
  const members = useQuery({ ...membersQueryOptions(api, workspace.id), enabled: needsMembers });
  const agentQuery = useWorkspaceAgents(needsMembers);
  const agents = agentQuery.data?.agents;
  const squadQuery = useWorkspaceSquads(needsMembers);
  const squads = squadQuery.data?.squads;
  const library = new Map(statuses.data?.statuses.map(status => [status.key, status]));
  const memberNamesUnavailable = !canWrite && needsMembers && members.isError;
  const ready = canRead && statuses.data && (id === undefined || flow) &&
    (!needsMembers || members.data || memberNamesUnavailable);
  const queries = [statuses, ...(id === undefined ? [] : [workflow]),
    ...(needsMembers && !memberNamesUnavailable ? [members] : []),
    ...(needsMembers && agentQuery.isError ? [agentQuery] : []),
    ...(needsMembers && squadQuery.isError ? [squadQuery] : [])];

  return (
    <section className="grid gap-6">
      <header className="grid justify-items-start gap-2">
        <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.settingsWorkflows(workspace.slug)}>{t("workflowBackToList")}</NavigationLink>
        <h1 className="text-title font-semibold tracking-tight wrap-anywhere">
          {flow ? workflowDisplayName(flow) : t(id === undefined ? "workflowNew" : "workflows")}
        </h1>
      </header>
      {canRead ? <LoadFeedback queries={queries} pending={!workflowReady} /> :
        <Callout tone="warning" role="alert">{t("errorForbidden")}</Callout>}
      {ready && (canWrite ?
        <WorkflowForm workflow={flow} library={library} members={members.data?.members ?? []} membersTruncated={members.data?.truncated} agents={agents} squads={squads}
          refetchWorkflow={workflow.refetch} refreshingWorkflow={workflow.isFetching} /> :
        flow && <>
          {memberNamesUnavailable && <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
            <p role="status">{t("workflowMemberNamesUnavailable")}</p>
            <Button variant="secondary" size="sm" loading={members.isFetching} onClick={() => { void members.refetch(); }}>
              {t("retry")}
            </Button>
          </div>}
          <ReadonlyWorkflow workflow={flow} library={library} members={members.data?.members ?? []} membersTruncated={members.data?.truncated} agents={agents} squads={squads} />
        </>)}
    </section>
  );
}

function ReadonlyWorkflow({ workflow, library, members, membersTruncated, agents, squads }: {
  workflow: Workflow;
  library: ReadonlyMap<string, Status>;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
}) {
  const statusName = (key: string) => statusLabel(library.get(key) ?? key);
  return (
    <div className="grid gap-3">
      {workflow.description && <p className="whitespace-pre-wrap wrap-anywhere">{workflow.description}</p>}
      {workflow.isDefault ? (
        <>
          <p className="text-muted">{t("workflowDefaultExplanation")}</p>
          <WorkflowOverview steps={workflow.steps} library={library} />
        </>
      ) : (
        <>
          <h2 className="text-heading font-semibold">{t("workflowSteps")}</h2>
          {!workflow.steps.length && <p className="text-muted">{t("workflowStepsEmpty")}</p>}
          <ol className="divide-y divide-divider rounded-panel border border-divider bg-surface px-4">
            {[...workflow.steps].sort((a, b) => a.position - b.position).map(step => (
              <li className="grid gap-2 py-3" key={step.statusKey}>
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="font-medium">{statusName(step.statusKey)}</h3>
                  {step.requiresReview && <Badge tone="info">{t("workflowReviewGateBadge")}</Badge>}
                </div>
                <HandlerText
                  label={handlerLabel(step.handler, members, membersTruncated, agents, squads)}
                  instructions={step.instructions}
                  requiresReview={step.requiresReview}
                />
                <dl className="grid gap-1 text-caption">
                  <div className="flex flex-wrap gap-2">
                    <dt className="text-muted">{t("workflowNext")}</dt>
                    <dd>{step.effectiveNextStatusKey ? statusName(step.effectiveNextStatusKey) : t("workflowDefaultNoNext")}</dd>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <dt className="text-muted">{t("workflowBack")}</dt>
                    <dd>{step.backStatusKey ? statusName(step.backStatusKey) : t("workflowNoBack")}</dd>
                  </div>
                </dl>
              </li>
            ))}
          </ol>
        </>
      )}
    </div>
  );
}

const localLabels: Record<WorkflowDraftError["reason"], MessageKey> = {
  name: "workflowNameInvalid",
  reserved_name: "workflowNameReserved",
  name_control: "workflowNameControl",
  description: "workflowDescriptionInvalid",
  required: "workflowRequiredSteps",
  limit: "workflowStepLimit",
  target: "workflowTargetInvalid",
  instructions: "workflowInstructionsInvalid",
};

function workflowErrors(cause: unknown, steps: readonly WorkflowStepInput[], members: readonly Member[]): DraftError[] {
  if (cause instanceof ApiError && cause.code === "not_supported_yet" &&
    steps.some(step => step.handler?.type === "agent" || step.handler?.type === "squad")) {
    return [{ message: t("errorWorkflowUnsupportedHandoff") }];
  }
  const error = settingsError(cause);
  const field = error.field;
  if (!field || ["name", "description", "steps"].includes(field)) return [error];
  const listError = { message: error.message, field: "steps" };
  const formerHandler = (step: WorkflowStepInput) => {
    const handler = step.handler;
    return handler?.type === "member" && !members.some(member => member.userId === handler.id);
  };
  const formerError = (step: WorkflowStepInput) => ({
    message: t("errorWorkflowFormerHandler"), field: "handler_id", statusKey: step.statusKey,
  });
  const indexed = /^steps\[(\d+)\]\.(\w+)$/.exec(field);
  if (indexed) {
    const step = steps[Number(indexed[1])];
    if (!step) return [listError];
    return [indexed[2] === "handler_id" && formerHandler(step) ? formerError(step) :
      { message: error.message, field: indexed[2], statusKey: step.statusKey }];
  }
  if (field === "handler_id") {
    const former = steps.filter(formerHandler);
    return former.length ? former.map(formerError) : [listError];
  }
  // Bare validation fields identify the control, so attach only when there is one candidate.
  const matching = steps.filter(step => {
    switch (field) {
      case "next_status_key": return step.nextStatusKey != null;
      case "back_status_key": return step.backStatusKey != null;
      case "handler_type": return step.handler && step.handler.type !== "none";
      case "instructions": return !!step.instructions;
      default: return false;
    }
  });
  return matching.length === 1 ? [{ ...error, statusKey: matching[0]?.statusKey }] : [listError];
}

function WorkflowForm({ workflow, library, members, membersTruncated, agents, squads, refetchWorkflow, refreshingWorkflow }: {
  workflow?: Workflow;
  library: ReadonlyMap<string, Status>;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  refetchWorkflow: () => Promise<unknown>;
  refreshingWorkflow: boolean;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const navigation = useNavigation();
  const create = useCreateWorkflowMutation(api, id);
  const update = useUpdateWorkflowMutation(api, id);
  const isDefault = workflow?.isDefault === true;
  const [name, setName] = useState(workflow?.name ?? "");
  const [description, setDescription] = useState(workflow?.description ?? "");
  const [draft, setDraft] = useState<Step[]>(() => {
    const steps = [...(workflow?.steps ?? [])].sort((a, b) => a.position - b.position);
    const present = new Set(steps.map(step => step.statusKey));
    return [...steps, ...requiredWorkflowStatusKeys.filter(key => !present.has(key) && library.has(key)).map(newStep)];
  });
  const [errors, setErrors] = useState<DraftError[]>([]);
  const { remap, close: closeRemap, handleError: handleRemapError, apply: applyRemap } = useStatusRemap<UpdateWorkflowInput>();
  const [saved, setSaved] = useState(false);
  const pending = create.isPending || update.isPending;
  const categories = Object.fromEntries([...library].map(([key, status]) => [key, status.category]));
  const ordered = normalizeSteps(draft, categories);
  const persistedHandlers = new Map(workflow?.steps.map(step => [step.statusKey, step.handler]));
  const invalidHandler = (step: Pick<Step, "statusKey"> & { handler?: Step["handler"] }) => archivedNewHandler(step, persistedHandlers.get(step.statusKey), agents, squads);
  const selected = new Set(ordered.map(step => step.statusKey));
  const defaultSteps = ordered.map(step => ({ statusKey: step.statusKey, nextStatusKey: null }));
  const statusName = (key: string) => statusLabel(library.get(key) ?? key);
  const targets = ordered.map(step => ({ value: step.statusKey, label: statusName(step.statusKey) }));
  const fieldError = (field: string) => errors.filter(error => !error.statusKey && error.field === field).map(error => error.message).join(" ") || undefined;

  function editDraft(change: () => void) {
    setSaved(false);
    setErrors([]);
    change();
  }

  async function save(retryInput?: UpdateWorkflowInput) {
    if (pending || (isDefault && refreshingWorkflow)) return;
    setErrors([]);
    setSaved(false);
    const input = retryInput ?? { name: name.trim(), description, steps: isDefault ? workflow.steps : ordered };
    if (input.steps.some(invalidHandler)) return;
    const invalid = validateWorkflowDraft(input.name, input.description, input.steps, isDefault)
      .map(({ reason, ...error }) => ({
        ...error, message: t(reason === "name" && !input.name ? "workflowNameRequired" : localLabels[reason]),
      }));
    if (invalid.length) {
      setErrors(invalid);
      return;
    }
    try {
      if (workflow) {
        await update.mutateAsync({ id: workflow.id, input });
        closeRemap();
        setSaved(true);
      } else {
        await create.mutateAsync(input);
        navigation.push(paths.settingsWorkflows(slug));
      }
    } catch (cause) {
      if (!workflow || !handleRemapError(cause, input)) {
        closeRemap();
        if (isDefault && cause instanceof ApiError && cause.code === "default_workflow") {
          setErrors([{ message: t("errorDefaultWorkflowChanged") }]);
          void refetchWorkflow();
        } else {
          setErrors(workflowErrors(cause, input.steps, members));
        }
      }
    }
  }

  return (
    <>
      <form className="grid gap-5" noValidate onSubmit={event => { event.preventDefault(); void save(); }}>
        <div className="grid min-w-0 gap-5">
          {!isDefault && <Field label={t("workflowName")} error={fieldError("name")}>
            {props => <Input {...props} required disabled={pending} value={name} onChange={event => editDraft(() => setName(event.target.value))} />}
          </Field>}
          <Field label={t("workflowDescription")} error={fieldError("description")}>
            {props => <Textarea {...props} disabled={pending} value={description} onChange={event => editDraft(() => setDescription(event.target.value))} />}
          </Field>
          {isDefault ? (
            <>
              <p className="text-muted">{t("workflowDefaultExplanation")}</p>
              <WorkflowOverview steps={workflow.steps} library={library} />
            </>
          ) : (
            <>
              <fieldset disabled={pending} className="grid gap-2 rounded-panel border border-divider bg-surface px-4 py-3">
                <legend className="px-1 font-medium">{t("workflowStatuses")}</legend>
                {!library.size && <p className="text-muted">{t("statusesEmpty")}</p>}
                <div className="flex flex-wrap gap-x-5 gap-y-3">
                  {[...library].map(([key, status]) => (
                    <label key={key} className="flex items-center gap-2">
                      <Checkbox checked={selected.has(key)} disabled={required.has(key)} onChange={event =>
                        editDraft(() => setDraft(event.target.checked ? [...ordered, newStep(key)] :
                          ordered.filter(step => step.statusKey !== key)))} />
                      <span className="wrap-anywhere">{statusLabel(status)}</span>
                    </label>
                  ))}
                </div>
              </fieldset>
              <div className="grid gap-2">
                <h2 className="text-heading font-semibold">{t("workflowSteps")}</h2>
                {fieldError("steps") && <Callout tone="warning" role="alert">{fieldError("steps")}</Callout>}
                {ordered.length === 0 && <p className="text-muted">{t("workflowStepsEmpty")}</p>}
                <div className="rounded-panel border border-divider bg-surface px-4 md:px-6">
                  <SortableList items={ordered.map(step => ({
                    id: step.statusKey,
                    label: statusName(step.statusKey),
                    sortable: !fixedWorkflowStep(step.statusKey),
                    step,
                  }))} labels={sortLabels} pending={pending}
                    onReorder={keys => editDraft(() => {
                      const byKey = new Map(ordered.map(step => [step.statusKey, step]));
                      setDraft([...ordered.filter(step => fixedWorkflowStep(step.statusKey)), ...keys.map(key => byKey.get(key)!)]);
                    })}
                    renderItem={({ step, label }) => {
                      const next = effectiveNext(defaultSteps, step.statusKey, categories);
                      return (
                        <fieldset disabled={pending} className="min-w-0">
                          <WorkflowStepFields step={step} persistedHandler={persistedHandlers.get(step.statusKey)} name={label} fixed={fixedWorkflowStep(step.statusKey)} members={members} membersTruncated={membersTruncated} agents={agents} squads={squads}
                            targets={targets.filter(option => option.value !== step.statusKey)} statusName={statusName}
                            defaultNextLabel={next ? t("workflowDefaultNext", { name: statusName(next) }) :
                              t("workflowDefaultNoNext")}
                            error={Object.fromEntries(errors.filter(error => error.statusKey === step.statusKey && error.field)
                              .map(error => [error.field, error.message]))}
                            change={patch => editDraft(() => setDraft(ordered.map(item => item.statusKey === step.statusKey ?
                              { ...item, ...patch } : item)))} />
                        </fieldset>
                      );
                    }} />
                </div>
              </div>
            </>
          )}
        </div>
        {errors.filter(error => !error.field || (isDefault && !["name", "description"].includes(error.field)))
          .map(error => <Callout key={error.message} tone="warning" role="alert">{error.message}</Callout>)}
        <div className="flex flex-wrap items-center gap-3">
          <Button type="submit" loading={pending} disabled={(isDefault && refreshingWorkflow) || ordered.some(invalidHandler)}>{t("save")}</Button>
          {saved && <p role="status" className="text-muted">{t("saved")}</p>}
        </div>
      </form>
      {remap && <StatusRemapDialog statuses={remap.statuses}
        targetKeys={remap.input.steps.map(step => step.statusKey)
          .filter(key => !remap.statuses.some(status => status.statusKey === key))}
        library={library} intro={t("workflowRemapIntro")} error={remap.error} pending={pending}
        onClose={closeRemap} onSave={mapping => { void save(applyRemap(remap.input, mapping)); }} />}
    </>
  );
}
