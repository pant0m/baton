import {
  ApiError, actorKeyOf, decodeActorKey, handoffTarget, issuePullRequestsQueryOptions, issueQueryOptions,
  paths, projectQueryOptions, quickActionsQueryOptions, resolveIssueWorkflow, useLinkIssuePullRequestMutation,
  useRunQuickActionMutation, useUnlinkIssuePullRequestMutation, workflowsQueryOptions, workspaceCodeSettingsQueryOptions,
  type Agent, type IssueDetail, type IssuePullRequest, type IssueType, type IssueTypeField, type Member, type ProjectListItem, type PullRequestProvider,
  type PullRequestState, type ReviewDeliveryInput, type Squad, type Status, type UpdateIssueInput,
} from "@baton/core";
import {
  Badge, Button, Callout, CloseIcon, ColorSwatch, Dialog, DialogBody, DialogFooter, DialogForm, Field,
  FlowchartIcon, Input, PlusIcon, Select, type BadgeTone,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { ActorOptions, isSquadSelectable, useWorkspaceSquads } from "../shared/actor-options";
import { RecentAssigneeChips } from "../shared/recent-assignee-chips";
import { AgentDispatchHealthHint, useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { t, type MessageKey } from "../i18n";
import { LabelChips } from "../labels/label-chip";
import { LabelPicker } from "../labels/label-picker";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { projectPriorities, projectPriorityLabel } from "../projects/project-display";
import { isHttpUrl } from "../runs/run-display";
import { LoadFeedback } from "../shared/load-feedback";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { AttachmentList } from "./attachment-list";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { IssueDependenciesSection } from "./issue-dependencies";
import { IssueEnvironmentsSection } from "./issue-environments-section";
import { useDeliveryMoveConfirmation } from "./use-delivery-move-confirmation";
import { HandoffConfirm, ReviewDeliveryConfirm } from "./handoff-confirm";
import { actorLabel, memberName, SquadAssigneeBadge } from "./issue-display";
import { useWorkspaceAssigneePicks } from "../shared/issue-view-provider";
import { IssueUsageSection } from "./issue-usage";
import { IssuePeerAsksSection } from "./issue-peer-asks-section";
import { IssueSubscriptionSection, IssueWakeupsSection } from "./issue-wakeups-section";
import { CustomFieldControl, useWorkspaceIssueTypes } from "./use-issue-types";

const IssueRunList = lazy(() => import("./issue-run-list"));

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

function SelectField({ label, hint, value, disabled, onChange, children }: {
  label: string;
  hint?: string;
  value: string;
  disabled?: boolean;
  onChange: (value: string) => Promise<unknown>;
  children: ReactNode;
}) {
  const field = useFieldSave();
  const [selected, setSelected] = useState(value);
  return <Field label={label} error={field.error} hint={field.pending ? t("saving") : hint}>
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

function StatusField({ issue, issueTypes, statuses, agents, squads, members, membersTruncated, save, projectPending }: {
  issue: IssueDetail;
  issueTypes?: readonly IssueType[];
  statuses: readonly Status[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  save: Save;
  projectPending: boolean;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const project = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: !!issue.projectId });
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const issueTypeKey = issue.issueTypeKey ?? "task";
  const resolved = resolveIssueWorkflow({ ...issue, issueTypeKey, project: project.data }, workflows.data?.workflows, issueTypes);
  const steps = resolved.steps;
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const activeIssueType = issueTypes?.find(type => type.key === issueTypeKey);
  const activeWorkflow = resolved.workflowId
    ? workflows.data?.workflows.find(workflow => workflow.id === resolved.workflowId)
    : undefined;
  const typeWorkflow = activeWorkflow && activeIssueType?.workflowId === activeWorkflow.id ? activeWorkflow : undefined;
  const inheritedFromProject = issue.projectId && project.data && project.data.workflowId === activeWorkflow?.id;
  const visibleSteps = activeWorkflow
    ? [...activeWorkflow.steps]
      .sort((a, b) => a.position - b.position)
      .filter(step => step.statusKey !== "cancelled" || issue.statusKey === "cancelled")
    : [];
  const field = useFieldSave();
  const reviewMove = useDeliveryMoveConfirmation(field.setError);
  const start = useIssueStartConfirmation(statuses, agents, squads);
  const [selected, setSelected] = useState(issue.statusKey);
  const [handoff, setHandoff] = useState<{ status: string; member: string }>();
  const memberIds = members && !membersTruncated ? new Set(members.map(member => member.userId)) : undefined;
  const pendingMemberDeparted = !!handoff && memberIds?.has(handoff.member) === false;
  const apply = (statusKey: string, delivery?: ReviewDeliveryInput, deferStart?: true) => {
    if (steps?.some(step => step.statusKey === statusKey)) {
      setSelected(statusKey);
      void field.run(() => save({ statusKey, ...delivery, ...(deferStart && { deferStart }) }));
    }
  };
  useEffect(() => {
    if (handoff && pendingMemberDeparted) {
      setHandoff(undefined);
      apply(handoff.status);
    }
  }, [apply, handoff, pendingMemberDeparted]);
  return <div className="grid gap-2">
    {reviewMove.dialog}
    {start.dialog}
    <Field label={t("issueStatus")} error={field.error} hint={field.pending ? t("saving") : undefined}>
      {props => <Select {...props} value={handoff?.status ?? (field.pending ? selected : issue.statusKey)}
        disabled={!steps?.length || projectPending || field.pending || !!handoff}
        aria-busy={field.pending || undefined} onChange={async event => {
          const next = event.target.value;
          if (!steps?.some(step => step.statusKey === next) || next === issue.statusKey) return;
          field.setError(undefined);
          const confirmation = reviewMove.checkMove(issue, next, steps);
          if (confirmation && await confirmation) return;
          const requiresReview = steps.find(step => step.statusKey === next)?.requiresReview;
          const target = handoffTarget(issue, next, steps, { memberIds, hasScopedWorkflow: resolved.isScoped || requiresReview });
          if (target) {
            setHandoff({ status: next, member: target.id });
          } else if (!start.confirmBacklogExit([{ issue, workflow: resolved }], next, defer => apply(next, undefined, defer))) {
            apply(next);
          }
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
              <span className="truncate">{activeWorkflow.name}</span>
            </NavigationLink>
          </div>
          <span className="text-[11px] text-muted">
            {typeWorkflow && activeIssueType ? t("workflowSourceIssueType", { name: activeIssueType.name })
              : inheritedFromProject ? t("workflowSourceProject", { project: project.data.name })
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

function issueFieldValue(field: IssueTypeField, value: string | undefined) {
  if (field.kind === "select" && value && !field.options.includes(value)) return "";
  return value ?? "";
}

function CustomIssueField({ field, fields, value, save }: {
  field: IssueTypeField;
  fields: readonly IssueTypeField[];
  value: string;
  save: Save;
}) {
  const state = useFieldSave();
  const [draft, setDraft] = useState<string>();
  const commit = (next: string) => {
    if (field.required && !next.trim()) {
      state.setError(t("issueTypeCfgRequiredField", { name: field.name }));
      return;
    }
    if (next === value) {
      setDraft(undefined);
      return;
    }
    const allowedKeys = new Set(fields.map(item => item.key));
    void state.run(() => save(current => {
      const retained = Object.fromEntries(
        Object.entries(current.customFields ?? {}).filter(([key]) => allowedKeys.has(key)),
      );
      return { customFields: { ...retained, [field.key]: next } };
    })).then(saved => { if (saved || field.kind === "select") setDraft(undefined); });
  };
  return <CustomFieldControl field={field} required={field.required} value={draft ?? value} saving={state.pending} error={state.error}
    onChange={next => {
      state.setError(undefined);
      setDraft(next);
      if (field.kind === "select") commit(next);
    }} onBlur={() => { if (draft !== undefined && !state.pending) commit(draft); }} />;
}

function IssueTypeFields({ issue, issueTypes, save }: { issue: IssueDetail; issueTypes: readonly IssueType[]; save: Save }) {
  const key = issue.issueTypeKey ?? "task";
  const type = issueTypes.find(item => item.key === key);
  const [transition, setTransition] = useState<IssueType>();
  const [requiredValues, setRequiredValues] = useState<Record<string, string>>({});
  const transitionSave = useFieldSave();
  const requiredFields = transition?.fields.filter(field => field.required) ?? [];
  async function changeType(nextKey: string) {
    const next = issueTypes.find(item => item.key === nextKey);
    if (!next) return;
    const required = next.fields.filter(field => field.required);
    if (required.some(field => !issueFieldValue(field, issue.customFields?.[field.key]).trim())) {
      transitionSave.setError(undefined);
      setRequiredValues(Object.fromEntries(required.map(field => [field.key, issueFieldValue(field, issue.customFields?.[field.key])])));
      setTransition(next);
      return;
    }
    await save(current => {
      const nextKeys = new Set(next.fields.map(field => field.key));
      const hasRetiredKey = Object.keys(current.customFields ?? {}).some(existingKey => !nextKeys.has(existingKey));
      const hasInvalidValue = next.fields.some(field => (current.customFields?.[field.key] ?? "") !== issueFieldValue(field, current.customFields?.[field.key]));
      if (!hasRetiredKey && !hasInvalidValue) return { issueTypeKey: nextKey };
      const entries = next.fields
        .filter(field => Object.hasOwn(current.customFields ?? {}, field.key))
        .map(field => [field.key, issueFieldValue(field, current.customFields?.[field.key])]);
      return { issueTypeKey: nextKey, customFields: Object.fromEntries(entries) };
    });
  }
  return <>
    <SelectField label={t("issueTypeFieldLabel")} value={key} onChange={changeType}>
      {!type && <option value={key} disabled>{key}</option>}
      {issueTypes.map(item => <option key={item.key} value={item.key}>{item.name}</option>)}
    </SelectField>
    {type && type.fields.length > 0 && <div className="grid gap-2 border-t border-divider pt-3">
      <h3 className="text-control font-medium">{t("issueCustomFieldsHeading")}</h3>
      {type.fields.map(field => <CustomIssueField key={`${key}:${field.key}`} field={field} fields={type.fields} value={issue.customFields?.[field.key] ?? ""} save={save} />)}
    </div>}
    {transition && <Dialog title={t("issueTypeFieldChangeHeading", { name: transition.name })}
      onClose={() => setTransition(undefined)} busy={transitionSave.pending}>
      <DialogForm onSubmit={event => {
        event.preventDefault();
        if (requiredFields.some(field => !requiredValues[field.key]?.trim())) return;
        void transitionSave.run(() => save(current => ({
          issueTypeKey: transition.key,
          customFields: Object.fromEntries(transition.fields.map(field =>
            [field.key, requiredValues[field.key] ?? issueFieldValue(field, current.customFields?.[field.key])])),
        }))).then(saved => { if (saved) setTransition(undefined); });
      }}>
        <DialogBody>
          <div className="grid gap-3">
            {requiredFields.map(field => <CustomFieldControl key={field.key} field={field} required
              value={requiredValues[field.key] ?? ""} saving={transitionSave.pending}
              onChange={value => setRequiredValues(current => ({ ...current, [field.key]: value }))} />)}
            {transitionSave.error && <Callout tone="warning" role="alert">{transitionSave.error}</Callout>}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={transitionSave.pending}
            disabled={requiredFields.some(field => !requiredValues[field.key]?.trim())}>{t("save")}</Button>
          <Button variant="secondary" disabled={transitionSave.pending} onClick={() => setTransition(undefined)}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>}
  </>;
}

function ParentField({ issue, save }: { issue: IssueDetail; save: Save }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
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

  return <form className="grid gap-1.5" onSubmit={event => {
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
    {parent.data && (
      <NavigationLink
        variant="title"
        href={paths.issue(slug, parent.data.identifier)}
        title={t("issueParentOpen", { identifier: parent.data.identifier })}
        className="inline-flex min-w-0 items-center gap-1.5 rounded-control border border-divider/80 bg-surface-subtle/50 px-2 py-1 text-caption transition-colors hover:border-border-strong hover:bg-surface-subtle"
      >
        <span className="shrink-0 font-mono text-dense text-muted tabular-nums">{parent.data.identifier}</span>{" "}
        <span className="truncate text-ink">{parent.data.title}</span>
      </NavigationLink>
    )}
    <div className="flex flex-wrap gap-1">
      {draft !== undefined && draft.trim() !== current && <Button type="submit" variant="secondary" size="sm" loading={field.pending}>{t("issueSetParent")}</Button>}
      {parent.data && <Button variant="ghost" size="sm" disabled={field.pending} onClick={() => {
        setDraft("");
        void apply(null);
      }}>{t("issueClearParent")}</Button>}
    </div>
  </form>;
}

const prProviderLabels: Record<PullRequestProvider, MessageKey> = {
  github: "issuePrProviderGithub",
  gitlab: "issuePrProviderGitlab",
  gitea: "issuePrProviderGitea",
  unknown: "issuePrProviderUnknown",
};

const prStateMeta: Record<PullRequestState, { label: MessageKey; tone: BadgeTone }> = {
  open: { label: "issuePrStateOpen", tone: "info" },
  draft: { label: "issuePrStateDraft", tone: "neutral" },
  merged: { label: "issuePrStateMerged", tone: "success" },
  closed: { label: "issuePrStateClosed", tone: "danger" },
  unknown: { label: "issuePrStateUnknown", tone: "neutral" },
};

function ciStatusMeta(status: string): { label: string; tone: BadgeTone } | null {
  const normalized = status.trim().toLowerCase();
  if (!normalized || normalized === "unknown") return null;
  if (normalized === "passed" || normalized === "success") return { label: t("issuePrCiPassed"), tone: "success" };
  if (normalized === "failed" || normalized === "failure" || normalized === "error") {
    return { label: t("issuePrCiFailed"), tone: "danger" };
  }
  if (normalized === "pending" || normalized === "running" || normalized === "queued" || normalized === "in_progress") {
    return { label: t("issuePrCiPending"), tone: "warning" };
  }
  return { label: status, tone: "neutral" };
}

function PullRequestRow({ pr, unlinking, onUnlink }: {
  pr: IssuePullRequest;
  unlinking: boolean;
  onUnlink: () => void;
}) {
  const state = prStateMeta[pr.state] ?? prStateMeta.unknown;
  const ci = ciStatusMeta(pr.ciStatus);
  const hasStats = pr.additions > 0 || pr.deletions > 0;
  const labelText = pr.number > 0 ? `#${pr.number}` : t(prProviderLabels[pr.provider]);
  const fullLabel = pr.title ? `${labelText} ${pr.title}` : (pr.repoFullName || pr.url);

  return (
    <li className="group grid gap-1.5 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 text-caption">
      <div className="flex min-w-0 items-start justify-between gap-1.5">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <Badge tone="neutral">{t(prProviderLabels[pr.provider])}</Badge>
          <Badge tone={state.tone}>{t(state.label)}</Badge>
        </div>
        <button
          type="button"
          disabled={unlinking}
          aria-label={t("issuePrUnlinkNamed", { title: fullLabel })}
          title={t("issuePrUnlink")}
          onClick={onUnlink}
          className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted opacity-70 transition-colors hover:bg-danger-surface hover:text-danger-ink hover:opacity-100 focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:opacity-40 [&_svg]:size-3"
        >
          <CloseIcon />
        </button>
      </div>
      {isHttpUrl(pr.url) ? (
        <a
          href={pr.url}
          target="_blank"
          rel="noreferrer"
          className="min-w-0 font-medium text-ink transition-colors hover:text-action hover:underline wrap-anywhere"
        >
          {pr.number > 0 && <span className="me-1 font-mono text-muted">#{pr.number}</span>}
          <span>{pr.title || pr.repoFullName || pr.url}</span>
        </a>
      ) : (
        <span className="min-w-0 font-medium text-ink wrap-anywhere">{fullLabel}</span>
      )}
      {(hasStats || ci) && (
        <div className="flex flex-wrap items-center gap-1.5 tabular-nums">
          {hasStats && (
            <span className="inline-flex items-center gap-1 font-mono text-dense">
              <span className="text-success-ink">+{pr.additions}</span>
              <span className="text-danger-ink">-{pr.deletions}</span>
            </span>
          )}
          {ci && <Badge tone={ci.tone}>{ci.label}</Badge>}
        </div>
      )}
    </li>
  );
}

function IssuePullRequestsSection({ issueId }: { issueId: string }) {
  const api = useApi();
  const { id } = useWorkspace();
  const heading = useId();
  const codeSettings = useQuery(workspaceCodeSettingsQueryOptions(api, id));
  const enabled = codeSettings.data?.prSidebarEnabled !== false;
  const prsQuery = useQuery({ ...issuePullRequestsQueryOptions(api, id, issueId), enabled });
  const linkPr = useLinkIssuePullRequestMutation(api, id);
  const unlinkPr = useUnlinkIssuePullRequestMutation(api, id);
  const [adding, setAdding] = useState(false);
  const [urlDraft, setUrlDraft] = useState("");
  const [urlError, setUrlError] = useState<string>();

  if (!enabled) return null;

  const pullRequests = prsQuery.data?.pullRequests ?? [];

  async function handleLink(event: React.FormEvent) {
    event.preventDefault();
    const trimmed = urlDraft.trim();
    if (!isHttpUrl(trimmed)) {
      setUrlError(t("issuePrUrlInvalid"));
      return;
    }
    setUrlError(undefined);
    try {
      await linkPr.mutateAsync({ issueId, input: { url: trimmed } });
      setUrlDraft("");
      setAdding(false);
    } catch (cause) {
      setUrlError(errorMessage(cause));
    }
  }

  return (
    <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-3">
      <div className="flex items-center justify-between gap-2">
        <h3 id={heading} className="text-control font-medium text-ink">{t("issuePrHeading")}</h3>
        {!adding && (
          <Button
            variant="ghost"
            size="sm"
            className="min-h-7 gap-1 px-2 text-caption"
            onClick={() => {
              linkPr.reset();
              setUrlError(undefined);
              setAdding(true);
            }}
          >
            <span aria-hidden="true" className="[&_svg]:size-3"><PlusIcon /></span>
            <span>{t("issuePrLinkButton")}</span>
          </Button>
        )}
      </div>

      {pullRequests.length > 0 ? (
        <ul className="grid gap-2">
          {pullRequests.map(pr => (
            <PullRequestRow
              key={pr.id}
              pr={pr}
              unlinking={unlinkPr.isPending && unlinkPr.variables?.prId === pr.id}
              onUnlink={() => {
                unlinkPr.reset();
                unlinkPr.mutate({ issueId, prId: pr.id });
              }}
            />
          ))}
        </ul>
      ) : (
        prsQuery.isSuccess && !adding && (
          <p className="text-caption text-muted">{t("issuePrEmpty")}</p>
        )
      )}

      {unlinkPr.isError && (
        <Callout tone="warning" role="alert">{errorMessage(unlinkPr.error)}</Callout>
      )}

      {adding && (
        <form className="grid gap-2" noValidate onSubmit={event => { void handleLink(event); }}>
          <Field label={t("issuePrUrlLabel")} error={urlError}>
            {props => (
              <Input
                {...props}
                type="url"
                autoFocus
                spellCheck={false}
                placeholder={t("issuePrUrlPlaceholder")}
                disabled={linkPr.isPending}
                value={urlDraft}
                onChange={event => {
                  setUrlDraft(event.target.value);
                  setUrlError(undefined);
                }}
              />
            )}
          </Field>
          <div className="flex flex-wrap gap-1.5">
            <Button type="submit" size="sm" loading={linkPr.isPending}>{t("issuePrLinkSubmit")}</Button>
            <Button
              variant="ghost"
              size="sm"
              disabled={linkPr.isPending}
              onClick={() => {
                setAdding(false);
                setUrlDraft("");
                setUrlError(undefined);
                linkPr.reset();
              }}
            >
              {t("cancel")}
            </Button>
          </div>
        </form>
      )}
    </section>
  );
}

function IssueQuickActionsSection({ issue, issueTypes, statuses, agents, squads }: {
  issue: IssueDetail;
  issueTypes?: readonly IssueType[];
  statuses: readonly Status[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const heading = useId();
  const query = useQuery(quickActionsQueryOptions(api, id));
  const runAction = useRunQuickActionMutation(api, id);
  const start = useIssueStartConfirmation(statuses, agents, squads);
  const backlog = issue.statusKey === "backlog";
  const { data: project } = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: backlog && !!issue.projectId });
  const { data: workflows } = useQuery({ ...workflowsQueryOptions(api, id), enabled: backlog });
  const workflow = resolveIssueWorkflow({ ...issue, project }, workflows?.workflows, issueTypes);
  const [feedback, setFeedback] = useState<string>();

  const actions = query.data?.quickActions ?? [];
  if (!actions.length) return null;

  const topActions = [...actions]
    .sort((a, b) => b.useCount - a.useCount)
    .slice(0, 5);

  const statusName = (key: string) => {
    const found = statuses.find(item => item.key === key);
    return found ? statusLabel(found) : statusKeyLabel(key);
  };

  async function trigger(action: (typeof topActions)[number]) {
    if (runAction.isPending) return;
    setFeedback(undefined);
    runAction.reset();
    try {
      const result = await runAction.mutateAsync({ id: action.id, issueId: issue.id });
      setFeedback(
        result.movedStatusKey
          ? t("issueQuickActionsMoved", { name: action.name, status: statusName(result.movedStatusKey) })
          : t("issueQuickActionsRan", { name: action.name }),
      );
    } catch {
      // Error surfaced via runAction.error below.
    }
  }

  return (
    <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-3">
      {start.dialog}
      <h3 id={heading} className="text-control font-medium text-ink">{t("issueQuickActionsHeading")}</h3>
      <div className="flex flex-wrap gap-1.5">
        {topActions.map(action => (
          <Button
            key={action.id}
            variant="secondary"
            size="sm"
            title={action.description || action.prompt}
            loading={runAction.isPending && runAction.variables?.id === action.id}
            disabled={runAction.isPending}
            onClick={() => {
              const apply = () => { void trigger(action); };
              if (!start.confirmBacklogExit([{ issue, workflow }], action.targetStatusKey, apply, { allowDefer: false })) apply();
            }}
          >
            {action.name}
          </Button>
        ))}
      </div>
      {feedback && (
        <p role="status" className="text-caption text-success-ink">{feedback}</p>
      )}
      {runAction.isError && (
        <Callout tone="warning" role="alert">{errorMessage(runAction.error)}</Callout>
      )}
    </section>
  );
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
  const { recentPicks, recordPick } = useWorkspaceAssigneePicks();
  const assigneeField = useFieldSave();
  const assignment = useIssueStartConfirmation(statuses, agents, squads);
  const [selectedAssignee, setSelectedAssignee] = useState(actorKeyOf(issue.assignee));
  const issueTypesQuery = useWorkspaceIssueTypes();
  const issueTypes = issueTypesQuery.data?.issueTypes;
  const assigneeHealth = issue.assignee?.type === "agent" ? workload.get(issue.assignee.id) : undefined;
  const assignee = actorKeyOf(issue.assignee);
  const displayedAssignee = assigneeField.pending ? selectedAssignee : assignee;
  const assigneeDisabled = (!membersReady && !agents && !squads) || assigneeField.pending;
  function changeAssignee(nextValue: string) {
    if (assignee === nextValue) return;
    const decoded = decodeActorKey(nextValue);
    assignment.confirmAssignment([issue], decoded, statusKey => {
      if (decoded) recordPick(decoded);
      setSelectedAssignee(nextValue);
      void assigneeField.run(() => save({ assignee: decoded, ...(statusKey && { statusKey }) }));
    });
  }
  const selectableAssignee = issue.assignee?.type === "agent"
    ? agents?.some(agent => agent.id === issue.assignee?.id && agent.archivedAt === null)
    : issue.assignee?.type === "squad"
      ? squads?.some(squad => squad.id === issue.assignee?.id && isSquadSelectable(squad, agents))
      : issue.assignee?.type === "member" && members.some(member => member.userId === issue.assignee?.id);
  return <aside aria-labelledby={heading} className="grid min-w-0 content-start gap-4 self-start rounded-panel border border-divider/80 bg-surface p-4
    shadow-(--shadow-card) @4xl:col-start-2 @4xl:row-span-2 @4xl:row-start-1">
    <h2 id={heading} className="text-control font-semibold tracking-wide text-muted">{t("issueFields")}</h2>
    {lookupFeedback}
    <IssueSubscriptionSection issue={issue} />
    {issue.subscribedByAgent && <p className="text-caption text-muted">{t("issueSubscribedByAgent")}</p>}
    <StatusField issue={issue} issueTypes={issueTypes} statuses={statuses} agents={agents} squads={squads} members={membersReady ? members : undefined} membersTruncated={membersTruncated} save={save} projectPending={projectPending} />
    <SelectField label={t("projectPriority")} value={issue.priority} onChange={async priority => {
      if (priority === "none" || priority === "urgent" || priority === "high" || priority === "medium" || priority === "low") {
        await save({ priority });
      }
    }}>
      {issue.priority === "unknown" && <option value="unknown" disabled>{projectPriorityLabel("unknown")}</option>}
      {Object.entries(projectPriorities).map(([value, label]) => <option value={value} key={value}>{t(label)}</option>)}
    </SelectField>
    {!!issueTypes?.length && <IssueTypeFields issue={issue} issueTypes={issueTypes} save={save} />}
    <SelectField label={t("issueOwnerLabel")} hint={t("issueOwnerHint")} value={issue.ownerId ?? ""} disabled={!membersReady}
      onChange={value => save({ ownerId: value || null })}>
      <option value="">{t("issueOwnerUnset")}</option>
      {issue.ownerId && !members.some(member => member.userId === issue.ownerId) && <option value={issue.ownerId} disabled>
        {memberName(issue.ownerId, membersReady ? members : undefined, membersTruncated)}
      </option>}
      {members.map(member => <option key={member.userId} value={member.userId}>{member.name} · {member.email}</option>)}
    </SelectField>
    <div className="grid gap-1.5">
      <Field label={t("issueAssignee")} error={assigneeField.error} hint={assigneeField.pending ? t("saving") : undefined}>
        {props => <Select {...props} value={displayedAssignee} disabled={assigneeDisabled} aria-busy={assigneeField.pending || undefined}
          onChange={event => changeAssignee(event.target.value)}>
          <option value="">{t("issueUnassigned")}</option>
          {issue.assignee && !selectableAssignee && <option value={assignee} disabled>
            {actorLabel(issue.assignee, membersReady ? members : undefined, membersTruncated, agents, squads)}
          </option>}
          <ActorOptions members={members} agents={agents} squads={squads} workload={workload} recentPicks={recentPicks} />
        </Select>}
      </Field>
      <RecentAssigneeChips
        recentPicks={recentPicks}
        selectedValue={displayedAssignee}
        members={membersReady ? members : undefined}
        agents={agents}
        squads={squads}
        disabled={assigneeDisabled}
        onSelect={actorKey => changeAssignee(actorKey)}
      />
      {assigneeHealth && (assigneeHealth.machineName || assigneeHealth.cliKind || assigneeHealth.configuredModel ||
        assigneeHealth.lastRunStatus) && <AgentDispatchHealthHint workload={assigneeHealth} showRunLink />}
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
    <IssueQuickActionsSection issue={issue} issueTypes={issueTypes} statuses={statuses} agents={agents} squads={squads} />
    <IssueEnvironmentsSection issueId={issue.id} projectId={issue.projectId} />
    <IssuePullRequestsSection issueId={issue.id} />
    <LabelsField issue={issue} save={save} />
    <ParentField issue={issue} save={save} />
    <IssueDependenciesSection issue={issue} statuses={statuses} />
    <DateField name="start" issue={issue} save={save} />
    <DateField name="due" issue={issue} save={save} />
    <IssuePeerAsksSection issueId={issue.id} agents={agents} />
    <IssueWakeupsSection issue={issue} agents={agents} members={members} squads={squads} statuses={statuses} />
    <AttachmentList issueId={issue.id} apiBase={apiBase} />
    <IssueUsageSection issueId={issue.id} agents={agents} />
    <Suspense fallback={null}><IssueRunList issueId={issue.id} /></Suspense>
    {assignment.dialog}
  </aside>;
}
