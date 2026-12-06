import {
  ApiError, actorKeyOf, applicableSteps, issueStartOutcome, decodeActorKey, handoffTarget, issueQueryOptions,
  resolveIssueWorkflow, statusesQueryOptions, useCreateIssueMutation,
  type MessageDraft, type ChatIssueFields, type CreateIssueInput, type Member, type ProjectListItem, type Workflow,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, SegmentedControl, Select, Textarea } from "@baton/ui";
import { useQueries, useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { LoadFeedback } from "../shared/load-feedback";
import { ActorOptions, isSquadSelectable, useAssignable, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { RecentAssigneeChips } from "../shared/recent-assignee-chips";
import { useAgentWorkload } from "../shared/agent-workload";
import { imProviderLabel } from "../shared/im-provider-label";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { LabelPicker } from "../labels/label-picker";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";
import { actorLabel, memberName } from "./issue-display";
import { useWorkspaceAssigneePicks } from "../shared/issue-view-provider";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const AgentCreateIssuePanel = lazy(() => import("./agent-create-issue-panel"));

export function CreateIssueDialog({
  initialProjectId, defaultProjectId, fixedProject, defaultProject, initialStatusKey, initialPriority, initialParent, initialAssignee, initialTitle, initialDescription, projects, workflows, members, membersTruncated, statusName, lookupFeedback, onClose, chatDraft, messageDraft,
}: {
  chatDraft?: ChatIssueDraft;
  messageDraft?: MessageDraftDialogInput;
  initialProjectId?: string;
  defaultProjectId?: string;
  fixedProject?: ProjectListItem;
  defaultProject?: ProjectListItem;
  initialStatusKey?: string;
  initialPriority?: CreateIssueInput["priority"];
  initialParent?: string;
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
  const guest = useIsGuest();
  const create = useCreateIssueMutation(api, workspace.id, messageDraft?.id ?? chatDraft);
  const fields = chatDraft?.fields;
  const attachmentNames = chatDraft?.attachmentNames?.join("、");
  const [title, setTitle] = useState(messageDraft?.title ?? fields?.title ?? chatDraft?.title ?? initialTitle ?? "");
  const [projectChoice, setProjectId] = useState(fields?.projectId ?? initialProjectId ?? defaultProjectId ?? "");
  const openProjects = projects.filter(item => !item.archivedAt);
  // A guest's issues belong to one of their projects, so the first one is the default.
  const projectId = projectChoice || (guest ? openProjects[0]?.id ?? "" : "");
  const [statusKey, setStatusKey] = useState(fields?.statusKey ?? initialStatusKey ?? "");
  const [priority, setPriority] = useState<CreateIssueInput["priority"]>(fields?.priority ?? initialPriority);
  const issueTypesQuery = useWorkspaceIssueTypes();
  const issueTypes = issueTypesQuery.data?.issueTypes;
  const [selectedTypeKey, setSelectedTypeKey] = useState("task");
  const agentQuery = useWorkspaceAgents();
  const squadQuery = useWorkspaceSquads();
  const agents = useAssignable(agentQuery.data?.agents);
  const squads = useAssignable(squadQuery.data?.squads);
  const workload = useAgentWorkload();
  const { recentPicks, recordPick } = useWorkspaceAssigneePicks();
  // A guest leaves new issues unassigned unless they pick a person, so no type default hands it to an agent.
  const [assigneeValue, setAssigneeValue] = useState(() => fields?.assignee ?? (actorKeyOf(initialAssignee ?? null) || (guest ? "none" : "")));
  const [assigneeTouched, setAssigneeTouched] = useState(() => Boolean(fields?.assignee || initialAssignee));
  const [customFieldValues, setCustomFieldValues] = useState<Record<string, string>>({});
  const [customFieldErrors, setCustomFieldErrors] = useState<Record<string, string>>({});
  const [acceptanceCriteria, setAcceptanceCriteria] = useState("");
  const [acceptanceTouched, setAcceptanceTouched] = useState(false);
  const labelQuery = useWorkspaceLabels();
  const labels = labelQuery.data?.labels;
  const [labelIds, setLabelIds] = useState<readonly string[]>(fields?.labelIds ?? []);
  const [dependencies, setDependencies] = useState(fields?.dependencies ?? "");
  const [debouncedDependencies, setDebouncedDependencies] = useState(dependencies);
  useEffect(() => {
    const timer = setTimeout(() => setDebouncedDependencies(dependencies), 350);
    return () => clearTimeout(timer);
  }, [dependencies]);
  const [parent, setParent] = useState(fields?.parent ?? initialParent ?? "");
  const [startDate, setStartDate] = useState("");
  const [dueDate, setDueDate] = useState("");
  const [description, setDescription] = useState(messageDraft?.description ?? fields?.description ?? chatDraft?.description ?? initialDescription ?? "");
  const [pendingAction, setPendingAction] = useState<"create" | "discard" | null>(null);
  const busy = pendingAction !== null;
  const [creationMode, setCreationMode] = useState<"manual" | "agent">("manual");
  const [delegating, setDelegating] = useState(false);
  const [errors, setErrors] = useState<{ title?: string; parent?: string; dependencies?: string; dueDate?: string; submit?: string }>({});

  const selectedType = issueTypes?.find(item => item.key === selectedTypeKey);
  const project = fixedProject ?? projects.find(item => item.id === projectId) ??
    (projectId && defaultProject?.id === projectId ? defaultProject : undefined);
  const chosenProject = projectId === "none" ? null : projectId || undefined;
  const assignee = assigneeValue ? decodeActorKey(assigneeValue) : undefined;
  const unavailableAssignee = (assignee?.type === "agent" &&
    !agents?.some(agent => agent.id === assignee.id && agent.archivedAt === null)) ||
    (assignee?.type === "squad" && !squads?.some(squad => squad.id === assignee.id && isSquadSelectable(squad, agents)));
  const subject = { projectId: chosenProject ?? null, project, issueTypeKey: selectedTypeKey || "task" };
  const resolved = resolveIssueWorkflow(subject, workflows, issueTypes);
  const steps = resolved.steps;
  const memberIds = members && !membersTruncated ? new Set(members.map(item => item.userId)) : undefined;
  const handler = handoffTarget({ ...subject, statusKey: "" }, statusKey || "todo", steps, {
    memberIds, setsAssignee: assigneeValue !== "", hasScopedWorkflow: resolved.isScoped,
  });

  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const statuses = statusesQuery.data?.statuses;
  const effectiveStatusKey = statusKey || "todo";
  const assignment = {
    assignee: assignee ?? null,
    statusKey: effectiveStatusKey,
    statusCategory: statuses?.find(status => status.key === effectiveStatusKey)?.category,
  };
  const initialOutcome = issueStartOutcome(assignment);
  const dependsOn = dependencies.trim().split(/[\s,，、]+/u).filter(Boolean);
  const checkingPrerequisites = !unavailableAssignee && initialOutcome === "start" && dependsOn.length > 0;
  const dependencyRefs = checkingPrerequisites && dependencies === debouncedDependencies && dependsOn.length <= 50
    ? [...new Set(dependsOn)] : [];
  const prerequisiteQueries = useQueries({
    queries: dependencyRefs.map(ref => ({
      ...issueQueryOptions(api, workspace.id, ref),
      retry: false,
    })),
  });
  let assignmentHint: string | undefined;
  if (!unavailableAssignee && initialOutcome !== "none") {
    const name = actorLabel(assignment.assignee, members, membersTruncated, agents, squads);
    if (initialOutcome === "backlog") {
      assignmentHint = t("issueCreateStartBacklog", { name });
    } else if (initialOutcome === "closed") {
      assignmentHint = t("issueCreateStartClosed", { name });
    } else if (!checkingPrerequisites) {
      assignmentHint = t("issueCreateStarts", { name });
    } else if (prerequisiteQueries.length > 0 && statuses && prerequisiteQueries.every(query => query.data)) {
      const waitingCount = prerequisiteQueries.filter(query =>
        statuses.find(status => status.key === query.data?.statusKey)?.category !== "done").length;
      assignmentHint = issueStartOutcome({ ...assignment, waitingCount }) === "prerequisites"
        ? t("issueCreateStartsAfterPrerequisites", { name })
        : t("issueCreateStarts", { name });
    }
  }

  function handleTypeChange(nextKey: string) {
    setSelectedTypeKey(nextKey);
    setCustomFieldErrors({});
    const nextType = issueTypes?.find(item => item.key === nextKey);
    const nextSteps = applicableSteps({ projectId: chosenProject ?? null, project, issueTypeKey: nextKey || "task" }, workflows, issueTypes);
    if (statusKey && nextSteps && !nextSteps.some(step => step.statusKey === statusKey)) {
      setStatusKey("");
      chatDraft?.onEdit({ statusKey: "" });
    }
    if (!assigneeTouched && !guest) {
      const nextAssignee = nextType?.defaultAssignee ? actorKeyOf(nextType.defaultAssignee) : "";
      setAssigneeValue(nextAssignee);
      chatDraft?.onEdit({ assignee: nextAssignee });
    }
    if (!acceptanceTouched) {
      setAcceptanceCriteria(nextType?.acceptanceTemplate ?? "");
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || unavailableAssignee) return;
    const missingTitle = !title.trim();
    const nextFieldErrors: Record<string, string> = {};
    for (const customField of selectedType?.fields ?? []) {
      if (customField.required && !(customFieldValues[customField.key] ?? "").trim()) {
        nextFieldErrors[customField.key] = t("issueTypeCfgRequiredField", { name: customField.name });
      }
    }
    const invalidDateOrder = Boolean(startDate && dueDate && dueDate < startDate);
    if (missingTitle || invalidDateOrder || Object.keys(nextFieldErrors).length > 0) {
      setErrors({
        ...(missingTitle ? { title: t("issueTitleRequired") } : {}),
        ...(invalidDateOrder ? { dueDate: t("issueDateOrder") } : {}),
      });
      setCustomFieldErrors(nextFieldErrors);
      return;
    }
    setErrors({});
    setCustomFieldErrors({});
    setPendingAction("create");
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
      const nonEmptyCustomFields: Record<string, string> = {};
      for (const customField of selectedType?.fields ?? []) {
        const raw = customFieldValues[customField.key] ?? "";
        if (raw.trim() !== "") {
          nonEmptyCustomFields[customField.key] = raw;
        }
      }
      const issue = await create.mutateAsync({
        title: title.trim(), description: description || undefined, projectId: chosenProject,
        statusKey: statusKey || undefined, priority, assignee, parentId,
        startDate: startDate || undefined,
        dueDate: dueDate || undefined,
        dependsOn: dependsOn.length ? dependsOn : undefined,
        labelIds: labelIds.length ? labelIds : undefined,
        issueTypeKey: selectedTypeKey && selectedTypeKey !== "task" ? selectedTypeKey : undefined,
        customFields: Object.keys(nonEmptyCustomFields).length > 0 ? nonEmptyCustomFields : undefined,
        acceptanceCriteria: acceptanceCriteria.trim() ? acceptanceCriteria.trim() : undefined,
      });
      chatDraft?.onReceipt(issue.id);
      if (messageDraft) await messageDraft.onProcessed();
      else onClose();
    } catch (cause) {
      if (messageDraft && cause instanceof ApiError && cause.code === "draft_processed") {
        await messageDraft.onProcessed();
        return;
      }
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
      } else if (cause instanceof ApiError && cause.code === "validation" && cause.field?.startsWith("custom_fields.")) {
        const fieldKey = cause.field.slice("custom_fields.".length);
        setCustomFieldErrors({ [fieldKey]: errorMessage(cause) });
      } else {
        setErrors({ submit: errorMessage(cause) });
      }
    } finally {
      setPendingAction(null);
    }
  }

  async function discardDraft() {
    if (!messageDraft || busy) return;
    setPendingAction("discard");
    try {
      await api.discardMessageDraft(messageDraft.id, { workspaceId: workspace.id });
      await messageDraft.onProcessed();
    } catch (cause) {
      if (cause instanceof ApiError && cause.code === "draft_processed") await messageDraft.onProcessed();
      else setErrors({ submit: errorMessage(cause) });
    } finally {
      setPendingAction(null);
    }
  }

  return <Dialog title={t("issueNew")} busy={busy || delegating} onClose={onClose}>
    {!messageDraft && !chatDraft && !guest && <SegmentedControl label={t("issueCreationMode")} mode="radiogroup" value={creationMode}
      className="mb-3 self-start" onChange={setCreationMode} options={[
        { value: "manual", label: t("issueCreateManually"), disabled: busy || delegating },
        { value: "agent", label: t("issueCreateWithAgent"), disabled: busy || delegating },
      ]} />}
    {creationMode === "agent" ? <Suspense fallback={<p role="status" className="text-control text-muted">{t("loading")}</p>}>
      <AgentCreateIssuePanel agents={agents} workload={workload} projects={projects} fixedProject={fixedProject}
        initialProjectId={chosenProject ?? undefined} feedback={<LoadFeedback queries={[agentQuery]} />}
        onClose={onClose} onPendingChange={setDelegating} />
    </Suspense> : <DialogForm noValidate onSubmit={submit}>
      <DialogBody><fieldset disabled={busy} className="grid min-w-0 gap-3">
        {messageDraft && <p className="text-caption text-muted">{t("messageDraftSource", { provider: imProviderLabel(messageDraft.provider) })}</p>}
        {chatDraft && <p className="text-caption text-muted">{t("chatIssuePublishNotice")}</p>}
        {attachmentNames && <p className="wrap-anywhere text-caption text-muted">
          {t("chatIssuePublishAttachments", { names: attachmentNames })}
        </p>}
        <Field label={t("issueTitle")} error={errors.title}>{props => <Input {...props} autoFocus required
          value={title} onChange={event => {
            setTitle(event.currentTarget.value);
            chatDraft?.onEdit({title:event.currentTarget.value});
            setErrors(previous => ({ ...previous, title: undefined }));
          }} />}</Field>
        <Field label={t("issueTypeFieldLabel")}>{props => <Select {...props} value={selectedTypeKey}
          onChange={event => handleTypeChange(event.currentTarget.value)}>
          {issueTypes?.length
            ? issueTypes.map(item => <option key={item.key} value={item.key}>{item.name}</option>)
            : <option value="task">{t("issueTypeCfgFallbackTask")}</option>}
        </Select>}</Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("projects")}>{props => <Select {...props} value={projectId} disabled={!!initialProjectId}
            onChange={event => { setProjectId(event.currentTarget.value); setStatusKey(""); chatDraft?.onEdit({projectId:event.currentTarget.value,statusKey:""}); }}>
            {initialProjectId
              ? <option value={initialProjectId}>{fixedProject?.name ?? t("loading")}</option>
              : <>
                {!guest && <option value="">{t("issueProjectUnset")}</option>}
                {!guest && <option value="none">{t("issueCreateNoProject")}</option>}
                {defaultProjectId && !defaultProject?.archivedAt && !projects.some(item => item.id === defaultProjectId && !item.archivedAt) && (
                  <option value={defaultProjectId}>{defaultProject?.name ?? t("loading")}</option>
                )}
                {projects.filter(item => !item.archivedAt).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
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
          <div className="grid content-start gap-1.5">
            <Field label={t("issueAssignee")}>{props => <Select {...props} value={assigneeValue} onChange={event => {
              const nextValue = event.currentTarget.value;
              const picked = decodeActorKey(nextValue);
              if (picked) recordPick(picked);
              setAssigneeTouched(true);
              setAssigneeValue(nextValue);
              chatDraft?.onEdit({assignee:nextValue});
            }}>
              {!guest && <option value="">{t("issueDefaultAssignee")}</option>}
              <option value="none">{t("issueCreateNoAssignee")}</option>
              {unavailableAssignee && <option value={assigneeValue} disabled>{actorLabel(assignee ?? null, members, membersTruncated, agents, squads)}</option>}
              <ActorOptions members={members} agents={agents} squads={squads} workload={workload} recentPicks={recentPicks} />
            </Select>}</Field>
              <RecentAssigneeChips
              recentPicks={recentPicks}
              selectedValue={assigneeValue}
              members={members}
              agents={agents}
              squads={squads}
              disabled={busy}
              onSelect={(actorKey, pick) => {
                recordPick(pick);
                setAssigneeTouched(true);
                setAssigneeValue(actorKey);
                chatDraft?.onEdit({ assignee: actorKey });
              }}
            />
          </div>
          <Field label={t("issueStartDate")}>
            {props => (
              <Input
                {...props}
                type="date"
                value={startDate}
                onChange={event => {
                  setStartDate(event.currentTarget.value);
                  setErrors(prev => ({ ...prev, dueDate: undefined }));
                }}
              />
            )}
          </Field>
          <Field label={t("issueDueDate")} error={errors.dueDate}>
            {props => (
              <Input
                {...props}
                type="date"
                value={dueDate}
                onChange={event => {
                  setDueDate(event.currentTarget.value);
                  setErrors(prev => ({ ...prev, dueDate: undefined }));
                }}
              />
            )}
          </Field>
        </div>
        {!!selectedType?.fields.length && (
          <div className="grid gap-3 rounded-control border border-divider/80 bg-surface-subtle/35 p-3">
            <p className="text-caption font-semibold text-muted">{t("issueCustomFieldsHeading")}</p>
            {selectedType.fields.map(customField => {
              const fieldValue = customFieldValues[customField.key] ?? "";
              const fieldError = customFieldErrors[customField.key];
              const updateValue = (nextValue: string) => {
                setCustomFieldValues(previous => ({ ...previous, [customField.key]: nextValue }));
                setCustomFieldErrors(previous => {
                  if (!previous[customField.key]) return previous;
                  const copy = { ...previous };
                  delete copy[customField.key];
                  return copy;
                });
              };
              return (
                <Field key={customField.key} label={customField.name} error={fieldError}>
                  {props => {
                    if (customField.kind === "textarea") {
                      return (
                        <Textarea
                          {...props}
                          rows={2}
                          required={customField.required}
                          placeholder={customField.placeholder || undefined}
                          value={fieldValue}
                          onChange={event => updateValue(event.currentTarget.value)}
                        />
                      );
                    }
                    if (customField.kind === "select") {
                      return (
                        <Select
                          {...props}
                          required={customField.required}
                          value={fieldValue}
                          onChange={event => updateValue(event.currentTarget.value)}
                        >
                          <option value="">{customField.placeholder || t("issueTypeCfgSelectPlaceholder")}</option>
                          {customField.options.map(option => (
                            <option key={option} value={option}>{option}</option>
                          ))}
                        </Select>
                      );
                    }
                    return (
                      <Input
                        {...props}
                        required={customField.required}
                        placeholder={customField.placeholder || undefined}
                        value={fieldValue}
                        onChange={event => updateValue(event.currentTarget.value)}
                      />
                    );
                  }}
                </Field>
              );
            })}
          </div>
        )}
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
          {assignmentHint && <p className="text-caption text-muted">{assignmentHint}</p>}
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
        {(Boolean(selectedType?.acceptanceTemplate) || acceptanceCriteria !== "" || selectedTypeKey !== "task") && (
          <Field label={t("issueTypeCfgAcceptanceLabel")}>
            {props => (
              <Textarea
                {...props}
                rows={3}
                placeholder={t("issueTypeCfgAcceptancePlaceholder")}
                value={acceptanceCriteria}
                onChange={event => {
                  setAcceptanceTouched(true);
                  setAcceptanceCriteria(event.currentTarget.value);
                }}
              />
            )}
          </Field>
        )}
        <Field label={t("issueDescription")}>{props => <Textarea {...props} value={description}
          onChange={event => {setDescription(event.currentTarget.value);chatDraft?.onEdit({description:event.currentTarget.value});}} />}</Field>
      </fieldset></DialogBody>
      {errors.submit && <Callout role="alert" tone="warning">{errors.submit}</Callout>}
      <DialogFooter>
        {messageDraft && <Button variant="ghost" loading={pendingAction === "discard"} disabled={busy} onClick={() => void discardDraft()}>{t("messageDraftDiscard")}</Button>}
        <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
        <Button type="submit" disabled={busy || unavailableAssignee} loading={pendingAction === "create"}>{t("issueCreate")}</Button>
      </DialogFooter>
    </DialogForm>}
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
  attachmentNames?: readonly string[];
  onReceipt: (issueId: string) => void;
}

export type MessageDraftDialogInput = MessageDraft & { onProcessed: () => Promise<void> };
