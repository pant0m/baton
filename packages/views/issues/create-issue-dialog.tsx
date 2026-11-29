import {
  ApiError, actorKeyOf, applicableSteps, decodeActorKey, handoffTarget, useCreateIssueMutation, type ChatIssueFields, type CreateIssueInput, type Member, type ProjectListItem, type Workflow,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select, Textarea } from "@baton/ui";
import { useState, type FormEvent, type ReactNode } from "react";
import { LoadFeedback } from "../shared/load-feedback";
import { ActorOptions, isSquadSelectable, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { LabelPicker } from "../labels/label-picker";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { issuePriorityLabel, priorities } from "./issue-priority";
import { actorLabel, memberName } from "./issue-display";

export function CreateIssueDialog({
  initialProjectId, fixedProject, initialAssignee, initialTitle, initialDescription, projects, workflows, members, membersTruncated, statusName, lookupFeedback, onClose, chatDraft,
}: {
  chatDraft?: ChatIssueDraft;
  initialProjectId?: string;
  fixedProject?: ProjectListItem;
  initialAssignee?: NonNullable<CreateIssueInput["assignee"]>;
  initialTitle?: string;
  initialDescription?: string;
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
  const create = useCreateIssueMutation(api, workspace.id, chatDraft);
  const fields = chatDraft?.fields;
  const [title, setTitle] = useState(fields?.title ?? chatDraft?.title ?? initialTitle ?? "");
  const [projectId, setProjectId] = useState(fields?.projectId ?? initialProjectId ?? "");
  const [statusKey, setStatusKey] = useState(fields?.statusKey ?? "");
  const [priority, setPriority] = useState<CreateIssueInput["priority"]>(fields?.priority);
  const agentQuery = useWorkspaceAgents();
  const squadQuery = useWorkspaceSquads();
  const agents = agentQuery.data?.agents;
  const squads = squadQuery.data?.squads;
  const workload = useAgentWorkload();
  const [assigneeValue, setAssigneeValue] = useState(() => fields?.assignee ?? actorKeyOf(initialAssignee ?? null));
  const labelQuery = useWorkspaceLabels();
  const labels = labelQuery.data?.labels;
  const [labelIds, setLabelIds] = useState<readonly string[]>(fields?.labelIds ?? []);
  const [dependencies, setDependencies] = useState(fields?.dependencies ?? "");
  const [parent, setParent] = useState(fields?.parent ?? "");
  const [description, setDescription] = useState(fields?.description ?? chatDraft?.description ?? initialDescription ?? "");
  const [busy, setBusy] = useState(false);
  const [errors, setErrors] = useState<{ title?: string; parent?: string; dependencies?: string; submit?: string }>({});

  const project = fixedProject ?? projects.find(item => item.id === projectId);
  const chosenProject = projectId === "none" ? null : projectId || undefined;
  const assignee = assigneeValue ? decodeActorKey(assigneeValue) : undefined;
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
      const dependsOn = dependencies.trim().split(/[\s,，、]+/u).filter(Boolean);
      const issue = await create.mutateAsync({
        title: title.trim(), description: description || undefined, projectId: chosenProject,
        statusKey: statusKey || undefined, priority, assignee, parentId,
        dependsOn: dependsOn.length ? dependsOn : undefined,
        labelIds: labelIds.length ? labelIds : undefined,
      });
      chatDraft?.onReceipt(issue.id);
      onClose();
    } catch (cause) {
      if (chatDraft && (!(cause instanceof ApiError) || cause.status === 0 || cause.status >= 500 || cause.code === "chat_issue_deleted")) {
        try {
          const receipt = await api.getChatIssueReceipt(chatDraft.chatId, chatDraft.messageId);
          if (receipt.issueId) { chatDraft.onReceipt(receipt.issueId); onClose(); return; }
          if (receipt.deletedIssueId && receipt.deletedIssueId !== chatDraft.replaceDeletedIssueId) {
            chatDraft.onDeleted(receipt.deletedIssueId);
            onClose();
            return;
          }
          setErrors({ submit: t("chatIssueNotCreated") });
        } catch { setErrors({ submit: t("chatIssueUnconfirmed") }); }
      } else if (cause instanceof ApiError && (cause.field === "depends_on" || cause.code === "dependency_cycle" || cause.code === "dependency_exists")) {
        setErrors({ dependencies: errorMessage(cause) });
      } else if (cause instanceof ApiError && cause.code === "validation" && cause.field === "parent_id") {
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
        {chatDraft && <p className="text-caption text-muted">{t("chatIssuePublishNotice")}</p>}
        <Field label={t("issueTitle")} error={errors.title}>{props => <Input {...props} autoFocus required
          value={title} onChange={event => {
            setTitle(event.currentTarget.value);
            chatDraft?.onEdit({title:event.currentTarget.value});
            setErrors(previous => ({ ...previous, title: undefined }));
          }} />}</Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("projects")}>{props => <Select {...props} value={projectId} disabled={!!initialProjectId}
            onChange={event => { setProjectId(event.currentTarget.value); setStatusKey(""); chatDraft?.onEdit({projectId:event.currentTarget.value,statusKey:""}); }}>
            {initialProjectId
              ? <option value={initialProjectId}>{fixedProject?.name ?? t("loading")}</option>
              : <>
                <option value="">{t("issueProjectUnset")}</option>
                <option value="none">{t("issueCreateNoProject")}</option>
                {projects.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
              </>}
          </Select>}</Field>
          <Field label={t("issueStatus")}>{props => <Select {...props} value={statusKey} disabled={!steps?.length}
            onChange={event => {setStatusKey(event.currentTarget.value);chatDraft?.onEdit({statusKey:event.currentTarget.value});}}>
            <option value="">{t("issueStatusDefault")}</option>
            {steps?.map(step => <option key={step.statusKey} value={step.statusKey}>{statusName(step.statusKey)}</option>)}
          </Select>}</Field>
          <Field label={t("issuePriority")}>{props => <Select {...props} value={priority ?? ""}
            onChange={event => {const priority=priorities.find(value=>value===event.currentTarget.value);setPriority(priority);chatDraft?.onEdit({priority});}}>
            <option value="">{t("issuePriorityUnset")}</option>
            {priorities.map(value => <option key={value} value={value}>{issuePriorityLabel(value)}</option>)}
          </Select>}</Field>
          <Field label={t("issueAssignee")}>{props => <Select {...props} value={assigneeValue} onChange={event => {setAssigneeValue(event.currentTarget.value);chatDraft?.onEdit({assignee:event.currentTarget.value});}}>
            <option value="">{t("issueDefaultAssignee")}</option>
            <option value="none">{t("issueCreateNoAssignee")}</option>
            {unavailableAssignee && <option value={assigneeValue} disabled>{actorLabel(assignee ?? null, members, membersTruncated, agents, squads)}</option>}
            <ActorOptions members={members} agents={agents} squads={squads} workload={workload} />
          </Select>}</Field>
        </div>
        {!!labels?.length && <div className="grid gap-1.5">
          <span className="font-medium">{t("labels")}</span>
          <LabelPicker label={t("labelPicker")} labels={labels} selected={labelIds} onToggle={id => {
            const selected=labelIds.includes(id) ? labelIds.filter(item=>item!==id) : [...labelIds,id];
            setLabelIds(selected);chatDraft?.onEdit({labelIds:selected});
          }} />
        </div>}
        {lookupFeedback}
        {(agentQuery.isError || squadQuery.isError) && <LoadFeedback queries={[agentQuery, squadQuery]} />}
        <div aria-live="polite">
          {handler && <p className="text-caption text-muted">{t("issueHandoffCreate", { member: members ? memberName(handler.id, members, membersTruncated) : t("issueConfiguredHandler") })}</p>}
        </div>
        <Field label={t("issueParent")} error={errors.parent}>{props => <Input {...props} value={parent}
          onChange={event => {
            setParent(event.currentTarget.value);
            chatDraft?.onEdit({parent:event.currentTarget.value});
            setErrors(previous => ({ ...previous, parent: undefined }));
          }} />}</Field>
        <Field label={t("issueDependencyCreate")} hint={t("issueDependencyCreateHint")} error={errors.dependencies}>
          {props => <Input {...props} value={dependencies} onChange={event => {
            setDependencies(event.target.value);
            chatDraft?.onEdit({ dependencies: event.target.value });
            setErrors(previous => ({ ...previous, dependencies: undefined }));
          }} />}
        </Field>
        <Field label={t("issueDescription")}>{props => <Textarea {...props} value={description}
          onChange={event => {setDescription(event.currentTarget.value);chatDraft?.onEdit({description:event.currentTarget.value});}} />}</Field>
      </fieldset></DialogBody>
      {errors.submit && <Callout role="alert" tone="warning">{errors.submit}</Callout>}
      <DialogFooter>
        <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
        <Button type="submit" disabled={unavailableAssignee} loading={busy}>{t("issueCreate")}</Button>
      </DialogFooter>
    </DialogForm>
  </Dialog>;
}

export interface ChatIssueDraft {
  replaceDeletedIssueId?: string;
  onDeleted: (issueId: string) => void;
  fields?: ChatIssueFields;
  onEdit: (patch:ChatIssueFields)=>void;
  chatId: string;
  messageId: string;
  title: string;
  description: string;
  onReceipt: (issueId: string) => void;
}
