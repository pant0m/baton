import {
  ApiError, applicableSteps, handoffTarget, useCreateIssueMutation, type CreateIssueInput, type Member, type ProjectListItem, type Workflow,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select, Textarea } from "@baton/ui";
import { useState, type FormEvent, type ReactNode } from "react";
import { LoadFeedback } from "../settings/settings-controls";
import { actorOption, ActorOptions, isSquadSelectable, selectableActor, useWorkspaceAgents, useWorkspaceSquads } from "../agents/actor-options";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { LabelPicker } from "../labels/label-picker";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { issuePriorityLabel, priorities } from "./issue-priority";
import { actorLabel, memberName } from "./issue-display";

export function CreateIssueDialog({
  initialProjectId, fixedProject, initialAssignee, projects, workflows, members, membersTruncated, statusName, lookupFeedback, onClose,
}: {
  initialProjectId?: string;
  fixedProject?: ProjectListItem;
  initialAssignee?: NonNullable<CreateIssueInput["assignee"]>;
  projects: readonly ProjectListItem[];
  workflows?: readonly Workflow[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  statusName: (key: string) => string;
  lookupFeedback?: ReactNode;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const create = useCreateIssueMutation(api, workspace.id);
  const [title, setTitle] = useState("");
  const [projectId, setProjectId] = useState(initialProjectId ?? "");
  const [statusKey, setStatusKey] = useState("");
  const [priority, setPriority] = useState<CreateIssueInput["priority"]>();
  const agentQuery = useWorkspaceAgents();
  const squadQuery = useWorkspaceSquads();
  const agents = agentQuery.data?.agents;
  const squads = squadQuery.data?.squads;
  const [assigneeValue, setAssigneeValue] = useState(() => actorOption(initialAssignee ?? null));
  const labelQuery = useWorkspaceLabels();
  const labels = labelQuery.data?.labels;
  const [labelIds, setLabelIds] = useState<readonly string[]>([]);
  const [parent, setParent] = useState("");
  const [description, setDescription] = useState("");
  const [busy, setBusy] = useState(false);
  const [errors, setErrors] = useState<{ title?: string; parent?: string; submit?: string }>({});

  const project = fixedProject ?? projects.find(item => item.id === projectId);
  const chosenProject = projectId === "none" ? null : projectId || undefined;
  const assignee = assigneeValue ? selectableActor(assigneeValue) : undefined;
  const unavailableAssignee = (assignee?.type === "agent" &&
    !agents?.some(agent => agent.id === assignee.id && agent.archivedAt === null)) ||
    (assignee?.type === "squad" && !squads?.some(squad => squad.id === assignee.id && isSquadSelectable(squad, agents)));
  const subject = { projectId: chosenProject ?? null, project };
  const steps = applicableSteps(subject, workflows);
  const memberIds = members && !membersTruncated ? new Set(members.map(item => item.userId)) : undefined;
  const handler = handoffTarget({ ...subject, statusKey: "" }, statusKey || "todo", steps, {
    memberIds, setsAssignee: assigneeValue !== "",
  });

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || unavailableAssignee) return;
    if (!title.trim()) {
      setErrors({ title: t("issueTitleRequired") });
      return;
    }
    setErrors({});
    setBusy(true);
    try {
      let parentId: string | undefined;
      if (parent.trim()) {
        try {
          parentId = (await api.getIssue(parent.trim())).id;
        } catch (cause) {
          setErrors({ parent: cause instanceof ApiError && cause.status === 404 ? t("issueParentMissing") : errorMessage(cause) });
          return;
        }
      }
      await create.mutateAsync({
        title: title.trim(), description: description || undefined, projectId: chosenProject,
        statusKey: statusKey || undefined, priority, assignee, parentId,
        labelIds: labelIds.length ? labelIds : undefined,
      });
      onClose();
    } catch (cause) {
      if (cause instanceof ApiError && cause.code === "validation" && cause.field === "parent_id") {
        setErrors({ parent: errorMessage(cause) });
      } else if (cause instanceof ApiError && cause.code === "validation" && cause.field === "title") {
        setErrors({ title: errorMessage(cause) });
      } else {
        setErrors({ submit: errorMessage(cause) });
      }
    } finally {
      setBusy(false);
    }
  }

  return <Dialog title={t("issueNew")} busy={busy} onClose={onClose}>
    <DialogForm noValidate onSubmit={submit}>
      <DialogBody><fieldset disabled={busy} className="grid min-w-0 gap-3">
        <Field label={t("issueTitle")} error={errors.title}>{props => <Input {...props} autoFocus required
          value={title} onChange={event => {
            setTitle(event.currentTarget.value);
            setErrors(previous => ({ ...previous, title: undefined }));
          }} />}</Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("projects")}>{props => <Select {...props} value={projectId} disabled={!!initialProjectId}
            onChange={event => { setProjectId(event.currentTarget.value); setStatusKey(""); }}>
            {initialProjectId
              ? <option value={initialProjectId}>{fixedProject?.name ?? t("loading")}</option>
              : <>
                <option value="">{t("issueProjectUnset")}</option>
                <option value="none">{t("issueCreateNoProject")}</option>
                {projects.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
              </>}
          </Select>}</Field>
          <Field label={t("issueStatus")}>{props => <Select {...props} value={statusKey} disabled={!steps?.length}
            onChange={event => setStatusKey(event.currentTarget.value)}>
            <option value="">{t("issueStatusDefault")}</option>
            {steps?.map(step => <option key={step.statusKey} value={step.statusKey}>{statusName(step.statusKey)}</option>)}
          </Select>}</Field>
          <Field label={t("issuePriority")}>{props => <Select {...props} value={priority ?? ""}
            onChange={event => setPriority(priorities.find(value => value === event.currentTarget.value))}>
            <option value="">{t("issuePriorityUnset")}</option>
            {priorities.map(value => <option key={value} value={value}>{issuePriorityLabel(value)}</option>)}
          </Select>}</Field>
          <Field label={t("issueAssignee")}>{props => <Select {...props} value={assigneeValue} onChange={event => setAssigneeValue(event.currentTarget.value)}>
            <option value="">{t("issueDefaultAssignee")}</option>
            <option value="none">{t("issueCreateNoAssignee")}</option>
            {unavailableAssignee && <option value={assigneeValue} disabled>{actorLabel(assignee ?? null, members, membersTruncated, agents, squads)}</option>}
            <ActorOptions members={members} agents={agents} squads={squads} />
          </Select>}</Field>
        </div>
        {!!labels?.length && <div className="grid gap-1.5">
          <span className="font-medium">{t("labels")}</span>
          <LabelPicker label={t("labelPicker")} labels={labels} selected={labelIds} onToggle={id => setLabelIds(previous =>
            previous.includes(id) ? previous.filter(item => item !== id) : [...previous, id])} />
        </div>}
        {lookupFeedback}
        {(agentQuery.isError || squadQuery.isError) && <LoadFeedback queries={[agentQuery, squadQuery]} />}
        <div aria-live="polite">
          {handler && <p className="text-caption text-muted">{format(t("issueHandoffCreate"), { member: members ? memberName(handler.id, members, membersTruncated) : t("issueConfiguredHandler") })}</p>}
        </div>
        <Field label={t("issueParent")} error={errors.parent}>{props => <Input {...props} value={parent}
          onChange={event => {
            setParent(event.currentTarget.value);
            setErrors(previous => ({ ...previous, parent: undefined }));
          }} />}</Field>
        <Field label={t("issueDescription")}>{props => <Textarea {...props} value={description}
          onChange={event => setDescription(event.currentTarget.value)} />}</Field>
      </fieldset></DialogBody>
      {errors.submit && <Callout role="alert" tone="warning">{errors.submit}</Callout>}
      <DialogFooter>
        <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
        <Button type="submit" disabled={unavailableAssignee} loading={busy}>{t("issueCreate")}</Button>
      </DialogFooter>
    </DialogForm>
  </Dialog>;
}
