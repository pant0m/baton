import {
  ApiError, applicableSteps, handoffTarget, issueQueryOptions, projectQueryOptions, workflowsQueryOptions,
  type IssueDetail, type Member, type Project, type Status, type UpdateIssueInput,
} from "@baton/core";
import { Button, Field, Input, Select } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState, type ReactNode } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { projectPriorities, projectPriorityLabel } from "../projects/project-display";
import { LoadFeedback } from "../settings/settings-controls";
import { statusLabel } from "../status-label";
import { AttachmentList } from "./attachment-list";
import { HandoffConfirm } from "./handoff-confirm";
import { memberName } from "./issue-card";
import { actorLabel } from "./issue-display";

type Save = (input: UpdateIssueInput) => Promise<unknown>;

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
  return <Field label={label} error={field.error} hint={field.pending ? t("saving") : undefined}>
    {props => <Select {...props} value={value} disabled={disabled || field.pending} aria-busy={field.pending || undefined}
      onChange={event => {
        const next = event.target.value;
        if (value !== next) void field.run(() => onChange(next));
      }}>{children}</Select>}
  </Field>;
}

function StatusField({ issue, statuses, members, save, projectPending }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members?: readonly Member[];
  save: Save;
  projectPending: boolean;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const project = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: !!issue.projectId });
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const steps = applicableSteps({ ...issue, project: project.data }, workflows.data?.workflows);
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const field = useFieldSave();
  const [handoff, setHandoff] = useState<{ status: string; member: string }>();
  const memberIds = members && new Set(members.map(member => member.userId));
  const pendingMemberDeparted = !!handoff && memberIds?.has(handoff.member) === false;
  useEffect(() => {
    if (pendingMemberDeparted) setHandoff(undefined);
  }, [pendingMemberDeparted]);
  const apply = (statusKey: string) => {
    if (steps?.some(step => step.statusKey === statusKey)) void field.run(() => save({ statusKey }));
  };
  return <>
    <Field label={t("issueStatus")} error={field.error} hint={field.pending ? t("saving") : undefined}>
      {props => <Select {...props} value={handoff?.status ?? issue.statusKey}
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
    <LoadFeedback queries={issue.projectId ? [project, workflows] : [workflows]} />
    {handoff && !pendingMemberDeparted && <HandoffConfirm
      member={members ? memberName(handoff.member, members) : t("issueConfiguredHandler")} status={status(handoff.status)}
      onClose={() => setHandoff(undefined)} onConfirm={() => {
        apply(handoff.status);
        setHandoff(undefined);
      }} />}
  </>;
}

function ParentField({ issue, save }: { issue: IssueDetail; save: Save }) {
  const api = useApi();
  const { id } = useWorkspace();
  const cache = useQueryClient();
  const parent = useQuery({ ...issueQueryOptions(api, id, issue.parentId ?? ""), enabled: !!issue.parentId });
  const field = useFieldSave(cause =>
    cause instanceof ApiError && cause.status === 404 ? t("issueParentMissing") : errorMessage(cause));
  const [draft, setDraft] = useState<string>();
  const current = parent.data?.identifier ?? issue.parentId ?? "";
  const value = draft ?? current;

  async function apply(candidate: string) {
    const next = candidate.trim();
    if (next === current) {
      setDraft(undefined);
      return;
    }
    const saved = await field.run(async () => {
      const parentId = next ? (await cache.fetchQuery(issueQueryOptions(api, id, next))).id : null;
      if (parentId !== issue.parentId) await save({ parentId });
    });
    if (saved) setDraft(undefined);
  }

  return <form className="grid gap-1" onSubmit={event => {
    event.preventDefault();
    void apply(value);
  }} onBlur={event => {
    if (!event.currentTarget.contains(event.relatedTarget) && draft !== undefined && !field.pending) void apply(value);
  }}>
    <Field label={t("issueParent")} error={field.error} hint={field.pending ? t("saving") : undefined}>
      {props => <Input {...props} value={value} disabled={field.pending} aria-busy={field.pending || undefined}
        onChange={event => {
          setDraft(event.target.value);
          field.setError(undefined);
        }} />}
    </Field>
    <div className="flex flex-wrap gap-1">
      {draft !== undefined && draft.trim() !== current && <Button type="submit" variant="ghost" loading={field.pending}>{t("issueSetParent")}</Button>}
      {issue.parentId && <Button variant="ghost" disabled={field.pending} onClick={() => {
        setDraft("");
        void apply("");
      }}>{t("issueClearParent")}</Button>}
    </div>
  </form>;
}

type DateName = "start" | "due";

function DateField({ name, issue, save, busy, setBusy }: {
  name: DateName; issue: IssueDetail; save: Save;
  busy: boolean; setBusy: (busy: boolean) => void;
}) {
  const field = useFieldSave();
  const value = (name === "start" ? issue.startDate : issue.dueDate) ?? "";
  return <Field label={t(name === "start" ? "projectStartDate" : "issueDueDate")} error={field.error}
    hint={field.pending ? t("saving") : undefined}>
    {props => <Input {...props} type="date" value={value} disabled={busy} aria-busy={field.pending || undefined}
      onChange={event => {
        const next = event.target.value || null;
        const start = name === "start" ? next : issue.startDate;
        const due = name === "due" ? next : issue.dueDate;
        if (start && due && due < start) {
          field.setError(t("issueDateOrder"));
          return;
        }
        setBusy(true);
        void field.run(() => save(name === "start" ? { startDate: next } : { dueDate: next }))
          .finally(() => setBusy(false));
      }} />}
  </Field>;
}

export function IssueSidebar({ issue, statuses, members, projects, membersReady, projectsReady, lookupFeedback, apiBase, save }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  projects: readonly Project[];
  membersReady: boolean;
  projectsReady: boolean;
  lookupFeedback: ReactNode;
  apiBase: string;
  save: Save;
}) {
  const heading = useId();
  const [datesBusy, setDatesBusy] = useState(false);
  const [projectPending, setProjectPending] = useState(false);
  const assignee = issue.assignee ? `${issue.assignee.type}:${issue.assignee.id}` : "";
  const knownAssignee = issue.assignee?.type === "member" && members.some(member => member.userId === issue.assignee?.id);
  return <aside aria-labelledby={heading} className="grid min-w-0 content-start gap-4 border-t border-divider pt-5">
    <h2 id={heading} className="text-heading font-semibold">{t("issueFields")}</h2>
    {lookupFeedback}
    <StatusField issue={issue} statuses={statuses} members={membersReady ? members : undefined} save={save} projectPending={projectPending} />
    <SelectField label={t("projectPriority")} value={issue.priority} onChange={async priority => {
      if (priority === "none" || priority === "urgent" || priority === "high" || priority === "medium" || priority === "low") {
        await save({ priority });
      }
    }}>
      {issue.priority === "unknown" && <option value="unknown" disabled>{projectPriorityLabel("unknown")}</option>}
      {Object.entries(projectPriorities).map(([value, label]) => <option value={value} key={value}>{t(label)}</option>)}
    </SelectField>
    <SelectField label={t("issueAssignee")} value={assignee} disabled={!membersReady}
      onChange={value => save({ assignee: value ? { type: "member", id: value.slice("member:".length) } : null })}>
      <option value="">{t("issueUnassigned")}</option>
      {issue.assignee && !knownAssignee && <option value={assignee} disabled>{issue.assignee.type === "member" && !membersReady ? memberName(issue.assignee.id, undefined) : actorLabel(issue.assignee, members)}</option>}
      {members.map(member => <option key={member.userId} value={`member:${member.userId}`}>{member.name}</option>)}
    </SelectField>
    <SelectField label={t("projects")} value={issue.projectId ?? ""} disabled={!projectsReady}
      onChange={async value => {
        setProjectPending(true);
        try {
          await save({ projectId: value || null });
        } finally {
          setProjectPending(false);
        }
      }}>
      <option value="">{t("issueNoProject")}</option>
      {issue.projectId && !projects.some(project => project.id === issue.projectId) &&
        <option value={issue.projectId} disabled>{t("issueUnknownProject")}</option>}
      {projects.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
    </SelectField>
    <ParentField issue={issue} save={save} />
    <DateField name="start" issue={issue} save={save} busy={datesBusy} setBusy={setDatesBusy} />
    <DateField name="due" issue={issue} save={save} busy={datesBusy} setBusy={setDatesBusy} />
    <AttachmentList issueId={issue.id} apiBase={apiBase} />
  </aside>;
}
