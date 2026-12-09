import {
  ApiError, actorKeyOf, applicableSteps, issueStartOutcome, decodeActorKey, encodeActorKey, handoffTarget, issueQueryOptions,
  resolveIssueWorkflow, statusesQueryOptions, useCreateIssueMutation,
  type MessageDraft, type ChatIssueFields, type CreateIssueInput, type Issue, type Member, type ProjectListItem, type Status, type Workflow,
} from "@baton/core";
import {
  ArrowUpIcon, Avatar, Button, CalendarIcon, Callout, ChecklistIcon, CircleDashedIcon, CloseIcon,
  Dialog, DialogBody, DialogFooter, DialogForm, Field, FlowchartIcon, FolderIcon, IconButton, Input,
  MaximizeIcon, MinimizeIcon, MoreHorizontalIcon, PropertyChip, Select, SignalIcon, SwitchModeIcon,
  TagIcon, Textarea, UserIcon, type PropertyOption,
} from "@baton/ui";
import { useQueries, useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import { LoadFeedback } from "../shared/load-feedback";
import { isSquadSelectable, useAssignable, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { RecentAssigneeChips } from "../shared/recent-assignee-chips";
import { useAgentWorkload, workloadOptionLabel } from "../shared/agent-workload";
import { findById, findMember } from "../shared/actor-directory";
import { imProviderLabel } from "../shared/im-provider-label";
import { errorMessage } from "../shared/error-message";
import { formatCalendarDate, t } from "../i18n";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { LabelDot } from "../labels/label-chip";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";
import { actorLabel, memberName } from "./issue-display";
import { useWorkspaceAssigneePicks } from "../shared/issue-view-provider";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const AgentCreateIssuePanel = lazy(() => import("./agent-create-issue-panel"));

const MAX_RECENT_ACTOR_OPTIONS = 5;

function priorityIconTone(priority?: CreateIssueInput["priority"]): string {
  switch (priority) {
    case "urgent": return "text-danger-ink";
    case "high": return "text-warning-ink";
    case "medium": return "text-info-ink";
    default: return "text-muted";
  }
}

function StatusSwatch({ status }: { status?: Status }) {
  if (!status?.color) return <CircleDashedIcon className="size-3.5 shrink-0 text-muted" />;
  return (
    <span
      aria-hidden="true"
      className="inline-block size-2.5 shrink-0 rounded-full ring-1 ring-divider"
      style={{ backgroundColor: status.color }}
    />
  );
}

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
  const titleId = useId();
  const titleErrorId = useId();
  const descId = useId();
  const continueId = useId();
  const titleInputRef = useRef<HTMLInputElement>(null);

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
  const [debouncedParent, setDebouncedParent] = useState(parent.trim());
  useEffect(() => {
    const trimmed = parent.trim();
    if (!trimmed) {
      setDebouncedParent("");
      return;
    }
    const timer = setTimeout(() => setDebouncedParent(trimmed), 250);
    return () => clearTimeout(timer);
  }, [parent]);
  const [startDate, setStartDate] = useState("");
  const [dueDate, setDueDate] = useState("");
  const [description, setDescription] = useState(messageDraft?.description ?? fields?.description ?? chatDraft?.description ?? initialDescription ?? "");
  const [expanded, setExpanded] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const [createMore, setCreateMore] = useState(false);
  const [createdNotice, setCreatedNotice] = useState<string>();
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
  const parentQuery = useQuery({
    ...issueQueryOptions(api, workspace.id, debouncedParent),
    enabled: Boolean(debouncedParent) && creationMode === "manual",
    retry: false,
  });
  const parentIssue = debouncedParent ? parentQuery.data : undefined;

  const effectiveStatusKey = statusKey || steps?.[0]?.statusKey || "todo";
  const assignment = {
    assignee: assignee ?? null,
    statusKey: statusKey || "todo",
    statusCategory: statuses?.find(status => status.key === (statusKey || "todo"))?.category,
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

  function handleSelectAssignee(nextValue: string) {
    const picked = decodeActorKey(nextValue);
    if (picked) recordPick(picked);
    setAssigneeTouched(true);
    setAssigneeValue(nextValue);
    chatDraft?.onEdit({ assignee: nextValue });
  }

  function copyParentFields(source: Issue) {
    const patch: ChatIssueFields = {};
    if (!initialProjectId) {
      const nextProjectId = source.projectId ?? (guest ? projectId : "none");
      setProjectId(nextProjectId);
      setStatusKey("");
      patch.projectId = nextProjectId;
      patch.statusKey = "";
    }
    if (source.priority !== "unknown") {
      setPriority(source.priority);
      patch.priority = source.priority;
    }

    const nextLabelIds = source.labels.map(item => item.id);
    setLabelIds(nextLabelIds);
    patch.labelIds = nextLabelIds;

    if (source.assignee && source.assignee.type !== "unknown" && (!guest || source.assignee.type === "member")) {
      const nextKey = actorKeyOf(source.assignee);
      if (nextKey) {
        recordPick({ type: source.assignee.type, id: source.assignee.id });
        setAssigneeTouched(true);
        setAssigneeValue(nextKey);
        patch.assignee = nextKey;
      }
    }
    chatDraft?.onEdit(patch);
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
    setCreatedNotice(undefined);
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
      if (messageDraft) {
        await messageDraft.onProcessed();
      } else if (createMore && !chatDraft) {
        setTitle("");
        setDescription("");
        setDependencies("");
        setCustomFieldValues({});
        setCustomFieldErrors({});
        setAcceptanceCriteria(selectedType?.acceptanceTemplate ?? "");
        setAcceptanceTouched(false);
        setCreatedNotice(t("issueCreateCreatedAnother", { identifier: issue.identifier }));
        requestAnimationFrame(() => titleInputRef.current?.focus());
      } else {
        onClose();
      }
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

  function handleFormKeyDown(event: KeyboardEvent<HTMLFormElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
      event.preventDefault();
      event.currentTarget.requestSubmit();
    }
  }

  const statusOptions: PropertyOption[] = useMemo(() => [
    { id: "", label: t("issueStatusDefault"), icon: <CircleDashedIcon /> },
    ...(steps?.map((step, index) => {
      const status = statuses?.find(item => item.key === step.statusKey);
      return {
        id: step.statusKey,
        label: statusName(step.statusKey),
        icon: <StatusSwatch status={status} />,
        separatorBefore: index === 0,
      };
    }) ?? []),
  ], [statusName, statuses, steps]);

  const priorityOptions: PropertyOption[] = useMemo(() => [
    { id: "", label: t("issuePriorityUnset"), icon: <SignalIcon className="size-3.5 shrink-0 text-muted" /> },
    ...priorities.map((value, index) => ({
      id: value,
      label: issuePriorityLabel(value),
      icon: <SignalIcon className={`size-3.5 shrink-0 ${priorityIconTone(value)}`} />,
      separatorBefore: index === 0,
    })),
  ], []);

  const assigneeOptions: PropertyOption[] = useMemo(() => {
    const activeAgents = guest ? [] : (agents?.filter(agent => agent.archivedAt === null) ?? []);
    const activeSquads = guest ? [] : (squads?.filter(squad => isSquadSelectable(squad, agents)) ?? []);
    const items: PropertyOption[] = [];
    if (!guest) items.push({ id: "", label: t("issueDefaultAssignee"), icon: <UserIcon /> });
    items.push({ id: "none", label: t("issueCreateNoAssignee"), icon: <UserIcon /> });
    if (unavailableAssignee && assignee) {
      items.push({
        id: assigneeValue,
        label: actorLabel(assignee, members, membersTruncated, agents, squads),
        disabled: true,
      });
    }

    const recentKeys = new Set<string>();
    const recentItems: PropertyOption[] = [];
    if (recentPicks.length > 0) {
      for (const pick of recentPicks) {
        if (recentItems.length >= MAX_RECENT_ACTOR_OPTIONS) break;
        const key = encodeActorKey(pick.type, pick.id);
        if (recentKeys.has(key)) continue;
        if (pick.type === "member") {
          const member = findMember(members, pick.id);
          if (!member) continue;
          recentKeys.add(key);
          recentItems.push({
            id: key,
            label: member.name,
            group: t("actorGroupRecent"),
            icon: <Avatar name={member.name} size="xs" kind="member" avatar={member.avatar} seed={member.userId} />,
          });
        } else if (pick.type === "agent" && !guest) {
          const agent = findById(agents, pick.id);
          if (!agent || agent.archivedAt !== null) continue;
          recentKeys.add(key);
          recentItems.push({
            id: key,
            label: workloadOptionLabel(agent.name, workload.get(agent.id)),
            group: t("actorGroupRecent"),
            icon: <Avatar name={agent.name} size="xs" kind="agent" avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff} />,
          });
        } else if (pick.type === "squad" && !guest) {
          const squad = findById(squads, pick.id);
          if (!squad || !isSquadSelectable(squad, agents)) continue;
          recentKeys.add(key);
          recentItems.push({
            id: key,
            label: t("squadOptionLabel", { name: squad.name }),
            group: t("actorGroupRecent"),
            icon: <Avatar name={squad.name} size="xs" kind="squad" seed={squad.id} />,
          });
        }
      }
    }
    items.push(...recentItems);

    for (const member of members ?? []) {
      const key = encodeActorKey("member", member.userId);
      if (recentKeys.has(key)) continue;
      items.push({
        id: key,
        label: member.name,
        group: t("actorMembers"),
        icon: <Avatar name={member.name} size="xs" kind="member" avatar={member.avatar} seed={member.userId} />,
      });
    }
    for (const agent of activeAgents) {
      const key = encodeActorKey("agent", agent.id);
      if (recentKeys.has(key)) continue;
      items.push({
        id: key,
        label: workloadOptionLabel(agent.name, workload.get(agent.id)),
        group: t("agents"),
        icon: <Avatar name={agent.name} size="xs" kind="agent" avatar={agent.avatar} seed={agent.id} isChiefOfStaff={agent.isChiefOfStaff} />,
      });
    }
    for (const squad of activeSquads) {
      const key = encodeActorKey("squad", squad.id);
      if (recentKeys.has(key)) continue;
      items.push({
        id: key,
        label: t("squadOptionLabel", { name: squad.name }),
        group: t("actorSquads"),
        icon: <Avatar name={squad.name} size="xs" kind="squad" seed={squad.id} />,
      });
    }
    return items;
  }, [agents, assignee, assigneeValue, guest, members, membersTruncated, recentPicks, squads, unavailableAssignee, workload]);

  const projectOptions: PropertyOption[] = useMemo(() => {
    if (initialProjectId) {
      return [{ id: initialProjectId, label: fixedProject?.name ?? t("loading"), icon: <FolderIcon className="size-3.5 shrink-0" /> }];
    }
    const items: PropertyOption[] = [];
    if (!guest) {
      items.push({ id: "", label: t("issueProjectUnset"), icon: <FolderIcon className="size-3.5 shrink-0" /> });
      items.push({ id: "none", label: t("issueCreateNoProject"), icon: <FolderIcon className="size-3.5 shrink-0" /> });
    }
    if (defaultProjectId && !defaultProject?.archivedAt && !openProjects.some(item => item.id === defaultProjectId)) {
      items.push({ id: defaultProjectId, label: defaultProject?.name ?? t("loading"), icon: <FolderIcon className="size-3.5 shrink-0" />, separatorBefore: items.length > 0 });
    }
    openProjects.forEach((item, index) => {
      items.push({
        id: item.id,
        label: item.name,
        icon: <FolderIcon className="size-3.5 shrink-0" />,
        separatorBefore: index === 0 && items.length > 0,
      });
    });
    return items;
  }, [defaultProject, defaultProjectId, fixedProject, guest, initialProjectId, openProjects]);

  const labelOptions: PropertyOption[] = useMemo(() => (
    labels?.map(item => ({
      id: item.id,
      label: item.name,
      icon: <LabelDot color={item.color} />,
    })) ?? []
  ), [labels]);

  const typeOptions: PropertyOption[] = useMemo(() => (
    issueTypes?.length
      ? issueTypes.map(item => ({ id: item.key, label: item.name }))
      : [{ id: "task", label: t("issueTypeCfgFallbackTask") }]
  ), [issueTypes]);

  const currentStatusObj = statuses?.find(item => item.key === effectiveStatusKey);
  const statusDisplay = statusKey
    ? statusName(statusKey)
    : steps?.[0]
      ? statusName(steps[0].statusKey)
      : t("issueCreateStatusPlaceholder");
  const priorityDisplay = priority ? issuePriorityLabel(priority) : t("issuePriorityNone");
  const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
  const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
  const assigneeDisplay = assignee
    ? actorLabel(assignee, members, membersTruncated, agents, squads)
    : assigneeValue === "none"
      ? t("issueCreateNoAssignee")
      : t("issueCreateAssigneePlaceholder");
  const assigneeDecoration = assignee ? (
    <Avatar
      name={assigneeDisplay}
      size="xs"
      kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
      avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
      seed={assignee.id}
      isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
    />
  ) : <span aria-hidden="true" className="inline-flex text-muted [&_svg]:size-3.5"><UserIcon /></span>;

  const selectedLabels = labels?.filter(item => labelIds.includes(item.id)) ?? [];
  const labelDisplay = selectedLabels.length === 0
    ? t("issueCreateAddLabel")
    : selectedLabels.length === 1
      ? selectedLabels[0]!.name
      : t("issueCreateLabelCount", { count: selectedLabels.length });
  const labelDecoration = selectedLabels.length > 0 ? (
    <span className="inline-flex items-center gap-0.5">
      {selectedLabels.slice(0, 3).map(item => <LabelDot key={item.id} color={item.color} />)}
    </span>
  ) : <span className="inline-flex text-muted [&_svg]:size-3.5"><TagIcon /></span>;

  const projectDisplay = project?.name ?? (projectId === "none" ? t("issueNoProject") : t("issueCreateProjectPlaceholder"));
  const showMoreFields = moreOpen || Boolean(errors.parent || errors.dependencies || errors.dueDate);
  const trimmedParent = parent.trim();
  const dateRangeDisplay = startDate || dueDate
    ? [startDate ? formatCalendarDate(startDate) : "…", dueDate ? formatCalendarDate(dueDate) : "…"].join(" → ")
    : "";

  const canSwitchMode = !messageDraft && !chatDraft && !guest;
  const showContinueToggle = !messageDraft && !chatDraft;
  const searchCopy = { label: t("issueCreateSearchOptions"), empty: t("issueCreateSearchEmpty") };

  return (
    <Dialog
      title={t("issueNew")}
      size={expanded ? "xl" : "lg"}
      closeLabel={t("close")}
      busy={busy || delegating}
      onClose={onClose}
      header={
        <div className="flex min-w-0 items-center gap-1.5 text-caption text-muted">
          <span className="truncate font-medium text-ink/85">{workspace.name}</span>
          <span aria-hidden="true" className="text-muted/60">›</span>
          <span className="truncate">{creationMode === "agent" ? t("issueCreateWithAgent") : t("issueCreateManually")}</span>
        </div>
      }
      headerActions={
        <>
          {creationMode === "manual" && parentIssue && (
            <Button
              variant="ghost"
              size="sm"
              disabled={busy}
              onClick={() => copyParentFields(parentIssue)}
            >
              {t("issueCreateCopyParentFields")}
            </Button>
          )}
          <IconButton
            size="sm"
            aria-label={t(expanded ? "issueCreateCollapse" : "issueCreateExpand")}
            title={t(expanded ? "issueCreateCollapse" : "issueCreateExpand")}
            disabled={busy || delegating}
            onClick={() => setExpanded(current => !current)}
          >
            {expanded ? <MinimizeIcon /> : <MaximizeIcon />}
          </IconButton>
        </>
      }
    >
      {creationMode === "agent" ? (
        <Suspense fallback={<p role="status" className="text-control text-muted">{t("loading")}</p>}>
          <AgentCreateIssuePanel
            agents={agents}
            workload={workload}
            projects={projects}
            fixedProject={fixedProject}
            initialProjectId={chosenProject ?? undefined}
            feedback={<LoadFeedback queries={[agentQuery]} />}
            onClose={onClose}
            onPendingChange={setDelegating}
            onSwitchToManual={canSwitchMode ? () => setCreationMode("manual") : undefined}
          />
        </Suspense>
      ) : (
        <DialogForm noValidate onSubmit={submit} onKeyDown={handleFormKeyDown}>
          <DialogBody>
            <fieldset disabled={busy} className="flex min-h-full min-w-0 flex-col gap-2">
              {messageDraft && <p className="text-caption text-muted">{t("messageDraftSource", { provider: imProviderLabel(messageDraft.provider) })}</p>}
              {chatDraft && <p className="text-caption text-muted">{t("chatIssuePublishNotice")}</p>}
              {attachmentNames && (
                <p className="wrap-anywhere text-caption text-muted">
                  {t("chatIssuePublishAttachments", { names: attachmentNames })}
                </p>
              )}
              <div className="grid gap-1">
                <input
                  ref={titleInputRef}
                  id={titleId}
                  type="text"
                  autoFocus
                  required
                  aria-label={t("issueTitle")}
                  aria-invalid={errors.title ? true : undefined}
                  aria-describedby={errors.title ? titleErrorId : undefined}
                  placeholder={t("issueCreateTitlePlaceholder")}
                  value={title}
                  onChange={event => {
                    setTitle(event.currentTarget.value);
                    chatDraft?.onEdit({ title: event.currentTarget.value });
                    setErrors(previous => ({ ...previous, title: undefined }));
                  }}
                  className="w-full min-w-0 bg-transparent px-0.5 py-1 text-heading font-semibold tracking-tight text-ink placeholder:text-muted/65 focus:outline-none"
                />
                {errors.title && (
                  <p id={titleErrorId} role="alert" className="px-0.5 text-caption text-error">{errors.title}</p>
                )}
              </div>

              <textarea
                id={descId}
                aria-label={t("issueDescription")}
                placeholder={t("issueCreateDescriptionPlaceholder")}
                rows={expanded ? 14 : 7}
                value={description}
                onChange={event => {
                  setDescription(event.currentTarget.value);
                  chatDraft?.onEdit({ description: event.currentTarget.value });
                }}
                className="min-h-36 w-full min-w-0 flex-1 resize-y bg-transparent px-0.5 py-1 text-body leading-relaxed text-ink placeholder:text-muted/60 focus:outline-none"
              />

              {!!selectedType?.fields.length && (
                <div className="mt-1 grid gap-3 border-t border-divider pt-3">
                  <p className="text-caption font-semibold text-muted">{t("issueCustomFieldsHeading")}</p>
                  <div className="grid gap-3 sm:grid-cols-2">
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
                        <div key={customField.key} className={customField.kind === "textarea" ? "sm:col-span-2" : ""}>
                          <Field label={customField.name} error={fieldError}>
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
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}

              {(Boolean(selectedType?.acceptanceTemplate) || acceptanceCriteria !== "" || selectedTypeKey !== "task") && (
                <div className="mt-1 border-t border-divider pt-3">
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
                </div>
              )}

              {showMoreFields && (
                <div
                  data-composer-more-fields=""
                  className="mt-1 grid gap-3 rounded-control bg-surface-subtle/50 p-3 sm:grid-cols-2"
                >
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
                  <Field label={t("issueParent")} error={errors.parent}>
                    {props => (
                      <Input
                        {...props}
                        value={parent}
                        onChange={event => {
                          setParent(event.currentTarget.value);
                          chatDraft?.onEdit({ parent: event.currentTarget.value });
                          setErrors(previous => ({ ...previous, parent: undefined }));
                        }}
                      />
                    )}
                  </Field>
                  <Field label={t("issueDependencyCreate")} hint={t("issueDependencyCreateHint")} error={errors.dependencies}>
                    {props => (
                      <Input
                        {...props}
                        value={dependencies}
                        onChange={event => {
                          setDependencies(event.currentTarget.value);
                          chatDraft?.onEdit({ dependencies: event.currentTarget.value });
                          setErrors(previous => ({ ...previous, dependencies: undefined }));
                        }}
                      />
                    )}
                  </Field>
                </div>
              )}

              {lookupFeedback}
              {(agentQuery.isError || squadQuery.isError) && <LoadFeedback queries={[agentQuery, squadQuery]} />}
            </fieldset>
          </DialogBody>

          <div className="grid shrink-0 gap-2 pt-1">
            <div aria-live="polite" className="grid gap-1 empty:hidden">
              {handler && (
                <p className="text-caption text-muted">
                  {t("issueHandoffCreate", { member: members ? memberName(handler.id, members, membersTruncated) : t("issueConfiguredHandler") })}
                </p>
              )}
              {assignmentHint && (
                <p className="flex items-center gap-1.5 text-caption text-muted">
                  {assignee && assigneeDecoration}
                  <span>{assignmentHint}</span>
                </p>
              )}
              {createdNotice && <p className="text-caption text-success-ink">{createdNotice}</p>}
            </div>

            {!guest && recentPicks.length > 0 && (
              <RecentAssigneeChips
                recentPicks={recentPicks}
                selectedValue={assigneeValue}
                members={members}
                agents={agents}
                squads={squads}
                disabled={busy}
                onSelect={actorKey => handleSelectAssignee(actorKey)}
              />
            )}

            <div className="flex flex-wrap items-center gap-1.5">
              <PropertyChip
                label={t("issueStatus")}
                value={statusKey}
                display={statusDisplay}
                decoration={<StatusSwatch status={statusKey ? currentStatusObj : undefined} />}
                options={statusOptions}
                disabled={busy || !steps?.length}
                onSelect={next => {
                  setStatusKey(next);
                  chatDraft?.onEdit({ statusKey: next });
                }}
              />
              <PropertyChip
                label={t("issuePriority")}
                value={priority ?? ""}
                display={priorityDisplay}
                decoration={<SignalIcon className={`size-3.5 shrink-0 ${priorityIconTone(priority)}`} />}
                options={priorityOptions}
                disabled={busy}
                onSelect={next => {
                  const nextPriority = priorities.find(value => value === next);
                  setPriority(nextPriority);
                  chatDraft?.onEdit({ priority: nextPriority });
                }}
              />
              <PropertyChip
                label={t("issueAssignee")}
                value={assigneeValue}
                display={assigneeDisplay}
                decoration={assigneeDecoration}
                options={assigneeOptions}
                search={searchCopy}
                disabled={busy}
                onSelect={handleSelectAssignee}
              />
              {!!labels?.length && (
                <PropertyChip
                  label={t("labels")}
                  value={labelIds}
                  display={labelDisplay}
                  decoration={labelDecoration}
                  options={labelOptions}
                  search={searchCopy}
                  disabled={busy}
                  onSelect={id => {
                    const selected = labelIds.includes(id) ? labelIds.filter(item => item !== id) : [...labelIds, id];
                    setLabelIds(selected);
                    chatDraft?.onEdit({ labelIds: selected });
                  }}
                />
              )}
              <PropertyChip
                label={t("projects")}
                value={projectId}
                display={projectDisplay}
                decoration={<FolderIcon className="size-3.5 shrink-0 text-muted" />}
                options={projectOptions}
                search={initialProjectId ? undefined : searchCopy}
                disabled={busy || !!initialProjectId}
                onSelect={next => {
                  setProjectId(next);
                  setStatusKey("");
                  chatDraft?.onEdit({ projectId: next, statusKey: "" });
                }}
              />
              {(issueTypes?.length ?? 0) > 1 && (
                <PropertyChip
                  label={t("issueTypeFieldLabel")}
                  value={selectedTypeKey}
                  display={selectedType?.name ?? t("issueTypeCfgFallbackTask")}
                  decoration={<span className="inline-flex [&_svg]:size-3.5 text-muted"><ChecklistIcon /></span>}
                  options={typeOptions}
                  disabled={busy}
                  onSelect={handleTypeChange}
                />
              )}
              {trimmedParent && (
                <span className="inline-flex min-h-7 max-w-full items-center gap-1 rounded-control border border-divider bg-surface px-2 py-0.5 text-caption text-ink shadow-xs">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => setMoreOpen(true)}
                    className="inline-flex min-w-0 cursor-pointer items-center gap-1 text-ink hover:text-action disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    <ArrowUpIcon />
                    <span className="truncate">{t("issueCreateSubtaskOf", { identifier: trimmedParent.toUpperCase() })}</span>
                  </button>
                  <button
                    type="button"
                    disabled={busy}
                    aria-label={t("issueCreateClearParent")}
                    title={t("issueCreateClearParent")}
                    onClick={() => {
                      setParent("");
                      chatDraft?.onEdit({ parent: "" });
                      setErrors(prev => ({ ...prev, parent: undefined }));
                    }}
                    className="inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded text-muted hover:bg-surface-subtle hover:text-ink disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-3"
                  >
                    <CloseIcon />
                  </button>
                </span>
              )}
              {dateRangeDisplay && (
                <span className="inline-flex min-h-7 max-w-full items-center gap-1 rounded-control border border-divider bg-surface px-2 py-0.5 text-caption text-ink shadow-xs">
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => setMoreOpen(true)}
                    className="inline-flex min-w-0 cursor-pointer items-center gap-1 font-mono text-dense tabular-nums text-ink hover:text-action disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    <CalendarIcon />
                    <span className="truncate">{dateRangeDisplay}</span>
                  </button>
                  <button
                    type="button"
                    disabled={busy}
                    aria-label={t("issueCreateClearDates")}
                    title={t("issueCreateClearDates")}
                    onClick={() => {
                      setStartDate("");
                      setDueDate("");
                      setErrors(prev => ({ ...prev, dueDate: undefined }));
                    }}
                    className="inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded text-muted hover:bg-surface-subtle hover:text-ink disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-3"
                  >
                    <CloseIcon />
                  </button>
                </span>
              )}
              {dependsOn.length > 0 && (
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => setMoreOpen(true)}
                  className="inline-flex min-h-7 cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-0.5 text-caption text-ink shadow-xs hover:border-border-strong hover:bg-surface-subtle disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-3.5"
                >
                  <FlowchartIcon />
                  <span>{t("issueCreateDepsBadge", { count: dependsOn.length })}</span>
                </button>
              )}
              <button
                type="button"
                disabled={busy}
                aria-label={t("issueCreateMoreFields")}
                title={t("issueCreateMoreFields")}
                aria-expanded={showMoreFields}
                aria-pressed={showMoreFields}
                onClick={() => setMoreOpen(open => !open)}
                className={`inline-flex min-h-7 cursor-pointer items-center justify-center rounded-control border px-2 py-0.5 text-caption shadow-xs transition-colors disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-3.5 ${
                  showMoreFields
                    ? "border-border-strong bg-surface-subtle text-ink"
                    : "border-divider bg-surface text-muted hover:border-border-strong hover:bg-surface-subtle hover:text-ink"
                }`}
              >
                <MoreHorizontalIcon />
              </button>
            </div>
          </div>

          {errors.submit && <Callout role="alert" tone="warning">{errors.submit}</Callout>}

          <DialogFooter>
            <div className="flex w-full flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                {messageDraft && (
                  <Button variant="ghost" size="sm" loading={pendingAction === "discard"} disabled={busy} onClick={() => void discardDraft()}>
                    {t("messageDraftDiscard")}
                  </Button>
                )}
                <Button variant="ghost" size="sm" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
              </div>
              <div className="flex flex-wrap items-center gap-2.5">
                {canSwitchMode && (
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={busy || delegating}
                    onClick={() => setCreationMode("agent")}
                  >
                    <SwitchModeIcon />
                    {t("issueCreateSwitchToAgent")}
                  </Button>
                )}
                {showContinueToggle && (
                  <label
                    htmlFor={continueId}
                    className="inline-flex cursor-pointer items-center gap-1.5 text-caption text-muted select-none hover:text-ink"
                  >
                    <input
                      id={continueId}
                      type="checkbox"
                      role="switch"
                      aria-checked={createMore}
                      checked={createMore}
                      disabled={busy}
                      onChange={event => setCreateMore(event.currentTarget.checked)}
                      className="sr-only peer"
                    />
                    <span
                      aria-hidden="true"
                      className="relative inline-flex h-4.5 w-8 shrink-0 items-center rounded-full border border-divider bg-surface-subtle transition-colors peer-checked:border-action peer-checked:bg-action peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-action"
                    >
                      <span className={`inline-block size-3.5 rounded-full bg-surface shadow-xs transition-transform motion-reduce:transition-none ${createMore ? "translate-x-3.5" : "translate-x-0.5"}`} />
                    </span>
                    <span>{t("issueCreateContinue")}</span>
                  </label>
                )}
                <Button type="submit" disabled={busy || unavailableAssignee} loading={pendingAction === "create"}>
                  <span>{t("issueCreate")}</span>
                  <kbd
                    aria-hidden="true"
                    className="ms-1 hidden rounded border border-on-action/25 px-1 text-dense font-sans font-normal opacity-80 sm:inline"
                  >
                    ⌘↵
                  </kbd>
                </Button>
              </div>
            </div>
          </DialogFooter>
        </DialogForm>
      )}
    </Dialog>
  );
}

export interface ChatIssueDraft {
  replaceDeletedIssueId?: string;
  onDeleted: (issueId: string) => void;
  fields?: ChatIssueFields;
  onEdit: (patch: ChatIssueFields) => void;
  chatId: string;
  messageId: string;
  title: string;
  description: string;
  attachmentNames?: readonly string[];
  onReceipt: (issueId: string) => void;
}

export type MessageDraftDialogInput = MessageDraft & { onProcessed: () => Promise<void> };
