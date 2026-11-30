import {
  ApiError, actorKeyOf, applicableSteps, decodeActorKey, handoffTarget, issueQueryOptions, paths, projectQueryOptions, workflowsQueryOptions,
  type Agent, type IssueDetail, type Member, type ProjectListItem, type ReviewDeliveryInput, type Squad, type Status, type UpdateIssueInput, type Workflow,
} from "@baton/core";
import { Button, ColorSwatch, Field, FlowchartIcon, Input, Select } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { ActorOptions, isSquadSelectable, useWorkspaceSquads } from "../shared/actor-options";
import { useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { LabelChips } from "../labels/label-chip";
import { LabelPicker } from "../labels/label-picker";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { projectPriorities, projectPriorityLabel } from "../projects/project-display";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { AttachmentList } from "./attachment-list";
import { IssueDependenciesSection } from "./issue-dependencies";
import { HandoffConfirm, ReviewDeliveryConfirm } from "./handoff-confirm";
import { actorLabel, memberName, SquadAssigneeBadge } from "./issue-display";
import { IssueUsageSection } from "./issue-usage";

type Save = (input: UpdateIssueInput | ((current: IssueDetail) => UpdateIssueInput)) => Promise<unknown>;

function useFieldSave(describeError = errorMessage) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  async function run(write: () => Promise<unknown>) {
    if (pending) return false;
    setError(undefined);
    setPending(true);
    try {
      await write();
      return true;
    } catch (cause) {
      setError(describeError(cause));
      return false;
    } finally {
      setPending(false);
    }
  }
  return { pending, error, setError, run };
}

function SelectField({ label, value, disabled, onChange, children }: {
  label: string;
  value: string;
  disabled?: boolean;
  onChange: (value: string) => Promise<unknown>;
  children: ReactNode;
}) {
  const field = useFieldSave();
  const [selected, setSelected] = useState(value);
  return <Field label={label} error={field.error} hint={field.pending ? t("saving") : undefined}>
    {props => <Select {...props} value={field.pending ? selected : value} disabled={disabled || field.pending} aria-busy={field.pending || undefined}
      onChange={event => {
        const next = event.target.value;
        if (value !== next) {
          setSelected(next);
          void field.run(() => onChange(next));
        }
      }}>{children}</Select>}
  </Field>;
}

function workflowDisplayName(workflow: Pick<Workflow, "name" | "isDefault">): string {
  return workflow.isDefault ? t("workflowDefaultName") : workflow.name;
}

function StatusField({ issue, statuses, members, membersTruncated, save, projectPending }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  save: Save;
  projectPending: boolean;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const project = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: !!issue.projectId });
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const steps = applicableSteps({ ...issue, project: project.data }, workflows.data?.workflows);
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const activeWorkflow = !workflows.data?.workflows
    ? undefined
    : issue.projectId
      ? !project.data
        ? undefined
        : project.data.usesDefault
          ? workflows.data.workflows.find(workflow => workflow.isDefault)
          : workflows.data.workflows.find(workflow => workflow.id === project.data.workflowId)
      : workflows.data.workflows.find(workflow => workflow.isDefault);
  const inheritedFromProject = Boolean(issue.projectId && project.data && !project.data.usesDefault);
  const visibleSteps = activeWorkflow
    ? [...activeWorkflow.steps]
      .sort((a, b) => a.position - b.position)
      .filter(step => step.statusKey !== "cancelled" || issue.statusKey === "cancelled")
    : [];
  const field = useFieldSave();
  const [selected, setSelected] = useState(issue.statusKey);
  const [handoff, setHandoff] = useState<{ status: string; member: string }>();
  const memberIds = members && !membersTruncated ? new Set(members.map(member => member.userId)) : undefined;
  const pendingMemberDeparted = !!handoff && memberIds?.has(handoff.member) === false;
  const apply = (statusKey: string, delivery?: ReviewDeliveryInput) => {
    if (steps?.some(step => step.statusKey === statusKey)) {
      setSelected(statusKey);
      void field.run(() => save({ statusKey, ...delivery }));
    }
  };
  useEffect(() => {
    if (handoff && pendingMemberDeparted) {
      setHandoff(undefined);
      apply(handoff.status);
    }
  }, [apply, handoff, pendingMemberDeparted]);
  return <div className="grid gap-2">
    <Field label={t("issueStatus")} error={field.error} hint={field.pending ? t("saving") : undefined}>
      {props => <Select {...props} value={handoff?.status ?? (field.pending ? selected : issue.statusKey)}
        disabled={!steps?.length || projectPending || field.pending || !!handoff}
        aria-busy={field.pending || undefined} onChange={event => {
          const next = event.target.value;
          if (!steps?.some(step => step.statusKey === next) || next === issue.statusKey) return;
          field.setError(undefined);
          const target = handoffTarget(issue, next, steps, { memberIds });
          if (target) setHandoff({ status: next, member: target.id });
          else apply(next);
        }}>
        {!steps?.some(step => step.statusKey === issue.statusKey) &&
          <option value={issue.statusKey} disabled>{status(issue.statusKey)}</option>}
        {steps?.map(step => <option key={step.statusKey} value={step.statusKey}>{status(step.statusKey)}</option>)}
      </Select>}
    </Field>
    {activeWorkflow && (
      <div className="grid gap-2 rounded-control border border-divider/80 bg-surface-subtle/50 p-2.5">
        <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="text-[11px] font-medium text-muted">{t("workflowActiveLabel")}</span>
            <NavigationLink
              variant="title"
              href={paths.settingsWorkflow(slug, activeWorkflow.id)}
              className="inline-flex min-w-0 max-w-full items-center gap-1 rounded-full! bg-surface px-2 py-0.5 text-[11.5px] leading-4 font-medium ring-1 ring-divider transition-colors hover:bg-info-surface hover:text-info-ink! hover:ring-info-ink/30"
            >
              <span aria-hidden="true" className="inline-flex shrink-0 [&_svg]:size-3"><FlowchartIcon /></span>
              <span className="truncate">{workflowDisplayName(activeWorkflow)}</span>
            </NavigationLink>
          </div>
          <span className="text-[11px] text-muted">
            {inheritedFromProject && project.data
              ? t("workflowSourceProject", { project: project.data.name })
              : t("workflowSourceDefault")}
          </span>
        </div>
        {visibleSteps.length > 0 && (
          <ol aria-label={t("workflowStageProgress")} className="flex flex-wrap items-center gap-1">
            {visibleSteps.map((step, index) => {
              const stepStatus = statuses.find(item => item.key === step.statusKey);
              const isCurrent = step.statusKey === issue.statusKey;
              const hasHandoff = step.handler.type !== "none";
              return (
                <li key={step.statusKey} aria-current={isCurrent ? "step" : undefined} className="inline-flex max-w-full items-center gap-1">
                  {index > 0 && <span aria-hidden="true" className="text-[10px] text-muted/60">›</span>}
                  <span
                    className={`inline-flex max-w-full items-center gap-1 rounded-full border px-1.5 py-0.5 text-[11px] leading-4 ${
                      isCurrent
                        ? "border-info-ink/35 bg-info-surface font-semibold text-info-ink ring-1 ring-info-ink/20"
                        : "border-divider/80 bg-surface text-muted"
                    }`}
                  >
                    {stepStatus && <ColorSwatch color={stepStatus.color} className="size-1.5! border-0!" />}
                    <span className="wrap-anywhere">{status(step.statusKey)}</span>
                    {hasHandoff && (
                      <span
                        title={t("workflowStepHandoffTitle")}
                        className="inline-flex items-center gap-0.5 rounded-full bg-accent-surface px-1 text-[10px] leading-3.5 font-medium text-accent-ink"
                      >
                        <span aria-hidden="true" className="size-1 rounded-full bg-current" />
                        {t("workflowHandoffMarker")}
                      </span>
                    )}
                  </span>
                </li>
              );
            })}
          </ol>
        )}
      </div>
    )}
    <LoadFeedback queries={issue.projectId ? [project, workflows] : [workflows]} />
    {handoff && !pendingMemberDeparted && <HandoffConfirm
      member={members ? memberName(handoff.member, members, membersTruncated) : t("issueConfiguredHandler")} status={status(handoff.status)}
      reviewIssueId={steps?.find((step) => step.statusKey === handoff.status)?.requiresReview ? issue.id : undefined}
      onClose={() => setHandoff(undefined)} onConfirm={(delivery) => {
        apply(handoff.status, delivery);
        setHandoff(undefined);
      }} />}
  </div>;
}

function ParentField({ issue, save }: { issue: IssueDetail; save: Save }) {
  const api = useApi();
  const { id } = useWorkspace();
  const cache = useQueryClient();
  const parent = useQuery({ ...issueQueryOptions(api, id, issue.parentId ?? ""), enabled: !!issue.parentId });
  const field = useFieldSave(cause =>
    cause instanceof ApiError && cause.status === 404 ? t("issueParentMissing") : errorMessage(cause));
  const [draft, setDraft] = useState<string>();
  const current = parent.data?.identifier ?? "";
  const placeholder = issue.parentId && !parent.data ? t(parent.isPending ? "loading" : "issueUnknownParent") : undefined;
  const value = draft ?? current;

  async function apply(candidate: string | null) {
    const next = candidate?.trim();
    if (candidate !== null && (!next || next === current)) {
      setDraft(undefined);
      return;
    }
    await field.run(async () => {
      const parentId = next ? (await cache.fetchQuery(issueQueryOptions(api, id, next))).id : null;
      if (parentId !== issue.parentId) await save({ parentId });
    });
    setDraft(undefined);
  }

  return <form className="grid gap-1" onSubmit={event => {
    event.preventDefault();
    if (draft !== undefined) void apply(value);
  }} onBlur={event => {
    if (!event.currentTarget.contains(event.relatedTarget) && draft !== undefined && !field.pending) void apply(value);
  }}>
    <Field label={t("issueParent")} error={field.error} hint={field.pending ? t("saving") : undefined}>
      {props => <Input {...props} value={value} placeholder={placeholder} disabled={field.pending} aria-busy={field.pending || undefined}
        onChange={event => {
          setDraft(event.target.value);
          field.setError(undefined);
        }} />}
    </Field>
    <div className="flex flex-wrap gap-1">
      {draft !== undefined && draft.trim() !== current && <Button type="submit" variant="secondary" size="sm" loading={field.pending}>{t("issueSetParent")}</Button>}
      {parent.data && <Button variant="ghost" size="sm" disabled={field.pending} onClick={() => {
        setDraft("");
        void apply(null);
      }}>{t("issueClearParent")}</Button>}
    </div>
  </form>;
}

function LabelsField({ issue, save }: { issue: IssueDetail; save: Save }) {
  const heading = useId();
  const query = useWorkspaceLabels();
  const field = useFieldSave();
  const [selected, setSelected] = useState<readonly string[]>();
  const current = selected ?? issue.labels.map(label => label.id);
  const workspaceLabels = query.data?.labels;
  // Keep labels the workspace list no longer has visible until the server drops them.
  const orphaned = issue.labels.filter(label => workspaceLabels && !workspaceLabels.some(item => item.id === label.id));
  return <div role="group" aria-labelledby={heading} className="grid gap-1.5">
    <span id={heading} className="font-medium">{t("labels")}</span>
    {workspaceLabels?.length
      ? <LabelPicker label={t("labelPicker")} labels={[...workspaceLabels, ...orphaned]} selected={current} disabled={field.pending}
        onToggle={id => {
          const next = current.includes(id) ? current.filter(item => item !== id) : [...current, id];
          setSelected(next);
          void field.run(() => save({ labelIds: next })).finally(() => setSelected(undefined));
        }} />
      : issue.labels.length
        ? <LabelChips labels={issue.labels} max={issue.labels.length} size="sm" />
        : <p className="text-caption text-muted">{t(query.isError ? "labelsUnavailable" : query.isPending ? "loading" : "labelsNoneDefined")}</p>}
    {field.pending && <p role="status" className="text-caption text-muted">{t("saving")}</p>}
    {field.error && <p role="alert" className="text-caption text-error">{field.error}</p>}
  </div>;
}

type DateName = "start" | "due";

class DateOrderError extends Error {}

function DateField({ name, issue, save }: { name: DateName; issue: IssueDetail; save: Save }) {
  const stored = (name === "start" ? issue.startDate : issue.dueDate) ?? "";
  const [draft, setDraft] = useState<string>();
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState<string>();
  const edited = useRef(false);
  const latest = useRef(0);
  const value = draft ?? pending ?? stored;

  async function commit() {
    if (!edited.current) return;
    edited.current = false;
    if (value === (pending ?? stored)) return;
    const sequence = ++latest.current;
    setError(undefined);
    setPending(value);
    let rollback = stored;
    try {
      await save(current => {
        rollback = (name === "start" ? current.startDate : current.dueDate) ?? "";
        const next = value || null;
        const start = name === "start" ? next : current.startDate;
        const due = name === "due" ? next : current.dueDate;
        if (start && due && due < start) throw new DateOrderError();
        return name === "start" ? { startDate: next } : { dueDate: next };
      });
    } catch (cause) {
      if (sequence === latest.current) {
        if (!edited.current) setDraft(previous => previous === value ? rollback : previous);
        setError(cause instanceof DateOrderError ? t("issueDateOrder") : errorMessage(cause));
      }
    } finally {
      if (sequence === latest.current) setPending(undefined);
    }
  }

  return <Field label={t(name === "start" ? "projectStartDate" : "issueDueDate")} error={error}
    hint={pending !== undefined ? t("saving") : undefined}>
    {props => <Input {...props} type="date" value={value} aria-busy={pending !== undefined || undefined}
      onFocus={() => setDraft(value)} onChange={event => {
        setDraft(event.target.value);
        setError(undefined);
        edited.current = true;
      }} onBlur={() => {
        void commit();
        setDraft(undefined);
      }} onKeyDown={event => {
        if (event.nativeEvent.isComposing) return;
        if (event.key === "Enter") {
          event.preventDefault();
          void commit();
        } else if (event.key === "Escape") {
          event.preventDefault();
          edited.current = false;
          setDraft(pending ?? stored);
          setError(undefined);
        }
      }} />}
  </Field>;
}

export function IssueSidebar({ issue, statuses, members, agents, squads: squadsProp, projects, membersReady, membersTruncated, projectsReady, lookupFeedback, apiBase, save }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  projects: readonly ProjectListItem[];
  membersReady: boolean;
  membersTruncated?: boolean;
  projectsReady: boolean;
  lookupFeedback: ReactNode;
  apiBase: string;
  save: Save;
}) {
  const heading = useId();
  const [selectedProject, setSelectedProject] = useState("");
  const [needsDelivery, setNeedsDelivery] = useState(false);
  const projectField = useFieldSave((cause) => {
    if (cause instanceof ApiError && cause.code === "review_required" &&
      (issue.statusKey === "done" || statuses.some((status) => status.key === issue.statusKey && status.category === "done"))) {
      return t("reviewFinishedTransfer");
    }
    return errorMessage(cause);
  });
  const projectPending = projectField.pending || needsDelivery;
  function changeProject(id: string, delivery?: ReviewDeliveryInput) {
    setSelectedProject(id);
    void projectField.run(async () => {
      try {
        await save({ projectId: id || null, ...delivery });
        setNeedsDelivery(false);
      } catch (cause) {
        // The server resolves the destination step and rolls back a transfer that needs delivery.
        if (id && !delivery && cause instanceof ApiError && cause.field === "review_delivery") {
          setNeedsDelivery(true);
          return;
        }
        throw cause;
      }
    });
  }
  const squadQuery = useWorkspaceSquads(squadsProp === undefined);
  const squads = squadsProp ?? squadQuery.data?.squads;
  const workload = useAgentWorkload();
  const assignee = actorKeyOf(issue.assignee);
  const selectableAssignee = issue.assignee?.type === "agent"
    ? agents?.some(agent => agent.id === issue.assignee?.id && agent.archivedAt === null)
    : issue.assignee?.type === "squad"
      ? squads?.some(squad => squad.id === issue.assignee?.id && isSquadSelectable(squad, agents))
      : issue.assignee?.type === "member" && members.some(member => member.userId === issue.assignee?.id);
  return <aside aria-labelledby={heading} className="grid min-w-0 content-start gap-4 self-start rounded-panel border border-divider/80 bg-surface p-4
    shadow-(--shadow-card) @4xl:col-start-2 @4xl:row-span-2 @4xl:row-start-1">
    <h2 id={heading} className="text-control font-semibold tracking-wide text-muted">{t("issueFields")}</h2>
    {lookupFeedback}
    <StatusField issue={issue} statuses={statuses} members={membersReady ? members : undefined} membersTruncated={membersTruncated} save={save} projectPending={projectPending} />
    <SelectField label={t("projectPriority")} value={issue.priority} onChange={async priority => {
      if (priority === "none" || priority === "urgent" || priority === "high" || priority === "medium" || priority === "low") {
        await save({ priority });
      }
    }}>
      {issue.priority === "unknown" && <option value="unknown" disabled>{projectPriorityLabel("unknown")}</option>}
      {Object.entries(projectPriorities).map(([value, label]) => <option value={value} key={value}>{t(label)}</option>)}
    </SelectField>
    <div className="grid gap-1.5">
      <SelectField label={t("issueAssignee")} value={assignee} disabled={!membersReady && !agents && !squads}
        onChange={value => save({ assignee: decodeActorKey(value) })}>
        <option value="">{t("issueUnassigned")}</option>
        {issue.assignee && !selectableAssignee && <option value={assignee} disabled>
          {actorLabel(issue.assignee, membersReady ? members : undefined, membersTruncated, agents, squads)}
        </option>}
        <ActorOptions members={members} agents={agents} squads={squads} workload={workload} />
      </SelectField>
      {issue.assignee?.type === "squad" && (
        <SquadAssigneeBadge squadId={issue.assignee.id} squads={squads} agents={agents} />
      )}
    </div>
    <Field label={t("projects")} error={needsDelivery ? undefined : projectField.error}
      hint={projectField.pending ? t("saving") : undefined}>
      {props => <Select {...props} value={projectPending ? selectedProject : (issue.projectId ?? "")}
        disabled={!projectsReady || projectPending} aria-busy={projectField.pending || undefined}
        onChange={event => changeProject(event.currentTarget.value)}>
        <option value="">{t("issueNoProject")}</option>
        {issue.projectId && !projects.some(project => project.id === issue.projectId) &&
          <option value={issue.projectId} disabled>{t("issueUnknownProject")}</option>}
        {projects.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
      </Select>}
    </Field>
    {needsDelivery && <ReviewDeliveryConfirm issueId={issue.id}
      explanation={t("reviewProjectTransfer", { project: projects.find(p => p.id === selectedProject)?.name ?? t("issueUnknownProject") })}
      pending={projectField.pending} error={projectField.error}
      onClose={() => { setNeedsDelivery(false); projectField.setError(undefined); }}
      onConfirm={delivery => changeProject(selectedProject, delivery)} />}
    <LabelsField issue={issue} save={save} />
    <ParentField issue={issue} save={save} />
    <IssueDependenciesSection issue={issue} statuses={statuses} />
    <DateField name="start" issue={issue} save={save} />
    <DateField name="due" issue={issue} save={save} />
    <AttachmentList issueId={issue.id} apiBase={apiBase} />
    <IssueUsageSection issueId={issue.id} agents={agents} />
  </aside>;
}
