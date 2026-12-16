"use client";

import {
  ApiError,
  actorKeyOf,
  encodeActorKey,
  issueQueryOptions,
  paths,
  pinsQueryOptions,
  quickActionsQueryOptions,
  useCreatePinMutation,
  useDeletePinMutation,
  useIssueDependencyMutation,
  useMarkIssueDuplicateMutation,
  useSnoozeIssueMutation,
  useUnsnoozeIssueMutation,
  useUpdateIssueMutation,
  type ActorInput,
  type Agent,
  type Issue,
  type Member,
  type QuickAction,
  type Squad,
  type UpdateIssueInput,
  type WorkflowStep,
} from "@baton/core";
import {
  ArrowUpIcon,
  Button,
  CalendarIcon,
  CircleDashedIcon,
  ClockIcon,
  CopyIcon,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  EditIcon,
  ExternalLinkIcon,
  Field,
  FlowchartIcon,
  Input,
  LinkIcon,
  Menu,
  PinIcon,
  PlusIcon,
  SignalIcon,
  SlidersIcon,
  TrashIcon,
  UserIcon,
  type MenuItem,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { formatCalendarDate, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { isSquadSelectable, useAssignable } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import type { MoveTarget } from "./issue-card";
import type { IssueMenuRequest } from "./issue-context-menu-trigger";
import { actorLabel } from "./issue-display";
import { issuePriorityLabel } from "../shared/issue-priority";
import { localDateOnly } from "../shared/local-date";
import { SnoozeDialog, snoozeMenuItems } from "../shared/snooze-dialog";
import { quickActionMenuItems } from "./use-quick-action-runner";

export type IssueMenuDialog =
  | { kind: "rename"; issue: Issue }
  | { kind: "parent"; issue: Issue }
  | { kind: "wait"; issue: Issue }
  | { kind: "block"; issue: Issue }
  | { kind: "duplicate"; issue: Issue }
  | { kind: "snooze"; issue: Issue };

export type IssueContextMenuHostProps = {
  request: (IssueMenuRequest & { seq: number }) | null;
  issue?: Issue;
  dialog: IssueMenuDialog | null;
  steps: readonly WorkflowStep[] | null;
  destinations: readonly string[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  statusName: (key: string) => string;
  onDismissMenu: () => void;
  onOpenDialog: (dialog: IssueMenuDialog) => void;
  onCloseDialog: () => void;
  onCreateSubtask: (issue: Issue) => void;
  onMove: (issue: Issue, target: MoveTarget) => void;
  onUpdateField: (issue: Issue, input: UpdateIssueInput) => void;
  onAssign: (issue: Issue, assignee: ActorInput | null) => void;
  onCopyLink: (issue: Issue, withTitle?: boolean) => void;
  onDelete: (issue: Issue) => void;
  onRefusal: (message: string) => void;
  onRunQuickAction: (issue: Issue, action: QuickAction) => void;
};

const MENU_PRIORITIES = ["urgent", "high", "medium", "low", "none"] as const;


function IssueContextMenuPanel({
  request,
  issue,
  steps,
  destinations,
  members,
  membersTruncated,
  agents,
  squads,
  statusName,
  onDismissMenu,
  onOpenDialog,
  onCreateSubtask,
  onMove,
  onUpdateField,
  onAssign,
  onCopyLink,
  onDelete,
  onRefusal,
  onRunQuickAction,
}: Omit<IssueContextMenuHostProps, "dialog" | "onCloseDialog" | "request" | "issue"> & {
  request: IssueMenuRequest & { seq: number };
  issue: Issue;
}) {
  const api = useApi();
  const { id: wsId, slug, role } = useWorkspace();
  const { me } = useAuth();
  const publicUrl = usePublicServerUrl();
  const pins = useQuery(pinsQueryOptions(api, wsId));
  const createPin = useCreatePinMutation(api, wsId);
  const deletePin = useDeletePinMutation(api, wsId);
  const snooze = useSnoozeIssueMutation(api, wsId);
  const unsnooze = useUnsnoozeIssueMutation(api, wsId);

  const isPinned = Boolean(pins.data?.pins.some(pin => pin.itemType === "issue" && pin.itemId === issue.id));
  const pinPending = createPin.isPending || deletePin.isPending;
  // Deleting issues and linking dependencies or duplicates are for members.
  const guest = useIsGuest();
  // Quick actions start agent work, which a guest never does.
  const quickActions = useQuery({ ...quickActionsQueryOptions(api, wsId), enabled: !guest }).data?.quickActions ?? [];
  const canDelete = role === "owner" || role === "admin" ||
    (!guest && issue.creator.type === "member" && issue.creator.id === me.user.id);

  const allowedStatusSet = new Set([issue.statusKey, ...destinations]);
  const workflowOrder = steps?.map(step => step.statusKey) ?? [];
  const statusOptions = [...new Set([...workflowOrder.filter(key => allowedStatusSet.has(key)), ...allowedStatusSet])];

  const currentAssigneeKey = actorKeyOf(issue.assignee);
  const assigneeDisplay = actorLabel(issue.assignee, members, membersTruncated, agents, squads);
  const assignableAgents = useAssignable(agents);
  const assignableSquads = useAssignable(squads);
  const assigneeItems = [
    {
      id: "assignee:none",
      label: t("issueUnassigned"),
      selected: !issue.assignee,
      onSelect: () => {
        if (issue.assignee) onAssign(issue, null);
      },
    },
    ...(members ?? []).map(member => {
      const key = encodeActorKey("member", member.userId);
      return {
        id: `assignee:${key}`,
        group: t("actorMembers"),
        label: member.name,
        selected: currentAssigneeKey === key,
        onSelect: () => {
          if (currentAssigneeKey !== key) onAssign(issue, { type: "member", id: member.userId });
        },
      };
    }),
    ...(assignableAgents ?? []).filter(agent => agent.archivedAt === null).map(agent => {
      const key = encodeActorKey("agent", agent.id);
      return {
        id: `assignee:${key}`,
        group: t("agents"),
        label: agent.name,
        selected: currentAssigneeKey === key,
        onSelect: () => {
          if (currentAssigneeKey !== key) onAssign(issue, { type: "agent", id: agent.id });
        },
      };
    }),
    ...(assignableSquads ?? []).filter(squad => isSquadSelectable(squad, agents)).map(squad => {
      const key = encodeActorKey("squad", squad.id);
      return {
        id: `assignee:${key}`,
        group: t("actorSquads"),
        label: t("squadOptionLabel", { name: squad.name }),
        selected: currentAssigneeKey === key,
        onSelect: () => {
          if (currentAssigneeKey !== key) onAssign(issue, { type: "squad", id: squad.id });
        },
      };
    }),
  ];

  function updateStartDate(next: string | null) {
    if (next && issue.dueDate && issue.dueDate < next) {
      onRefusal(t("issueDateOrder"));
      return;
    }
    onUpdateField(issue, { startDate: next });
  }

  function updateDueDate(next: string | null) {
    if (next && issue.startDate && next < issue.startDate) {
      onRefusal(t("issueDateOrder"));
      return;
    }
    onUpdateField(issue, { dueDate: next });
  }

  function openInNewTab() {
    const issuePath = paths.issue(slug, issue.identifier);
    const base = publicUrl || (typeof window !== "undefined" ? window.location.origin : "");
    window.open(base ? `${base}${issuePath}` : issuePath, "_blank", "noopener,noreferrer");
  }

  function togglePin() {
    const mutation = isPinned ? deletePin : createPin;
    void mutation.mutateAsync({ itemType: "issue", itemId: issue.id })
      .catch(cause => onRefusal(errorMessage(cause)));
  }

  const allowsCancelled = issue.statusKey === "cancelled" || destinations.includes("cancelled");
  const relationItems = [
    {
      id: "relation:parent",
      label: t("issueSetParent"),
      onSelect: () => onOpenDialog({ kind: "parent", issue }),
    },
    ...(issue.parentId ? [{
      id: "relation:clear-parent",
      label: t("issueClearParent"),
      onSelect: () => onUpdateField(issue, { parentId: null }),
    }] : []),
    ...(guest ? [] : [{
      id: "relation:wait",
      label: t("issueRelationWait"),
      onSelect: () => onOpenDialog({ kind: "wait", issue }),
    }, {
      id: "relation:block",
      label: t("issueRelationBlock"),
      onSelect: () => onOpenDialog({ kind: "block", issue }),
    }]),
    ...(allowsCancelled && !guest ? [{
      id: "relation:duplicate",
      label: t("issueRelationDuplicate"),
      disabled: Boolean(issue.duplicateOfId),
      onSelect: () => onOpenDialog({ kind: "duplicate", issue }),
    }] : []),
  ];

  const moveItems = [
    ...(request.reorderable ? [
      {
        id: "moveUp",
        label: t("moveUp", { name: issue.identifier }),
        disabled: !request.previous,
        onSelect: (menuTrigger: HTMLButtonElement) => {
          if (request.previous) {
            onMove(issue, { statusKey: issue.statusKey, slot: { kind: "card", id: request.previous }, menuTrigger });
          }
        },
      },
      {
        id: "moveDown",
        label: t("moveDown", { name: issue.identifier }),
        disabled: !request.next,
        onSelect: (menuTrigger: HTMLButtonElement) => {
          if (request.next) {
            onMove(issue, { statusKey: issue.statusKey, slot: { kind: "card", id: request.next }, menuTrigger });
          }
        },
      },
    ] : []),
    ...destinations.map((statusKey, index) => ({
      id: `move:${statusKey}`,
      label: t("issueMoveToTop", { status: statusName(statusKey) }),
      separatorBefore: Boolean(request.reorderable && index === 0),
      onSelect: (menuTrigger: HTMLButtonElement) => onMove(issue, { statusKey, slot: { kind: "top" }, menuTrigger }),
    })),
  ];

  const items: MenuItem[] = [
    {
      id: "rename",
      label: t("issueActionRename"),
      icon: <EditIcon />,
      onSelect: () => onOpenDialog({ kind: "rename", issue }),
    },
    {
      id: "subtask",
      label: t("issueActionCreateSubtask"),
      icon: <PlusIcon />,
      onSelect: () => onCreateSubtask(issue),
    },
    {
      id: "status",
      label: t("issueStatus"),
      value: statusName(issue.statusKey),
      icon: <CircleDashedIcon />,
      separatorBefore: true,
      submenu: statusOptions.map(statusKey => ({
        id: `status:${statusKey}`,
        label: statusName(statusKey),
        selected: statusKey === issue.statusKey,
        onSelect: menuTrigger => {
          if (statusKey !== issue.statusKey) {
            onMove(issue, { statusKey, slot: { kind: "top" }, menuTrigger });
          }
        },
      })),
    },
    {
      id: "priority",
      label: t("issuePriority"),
      value: issuePriorityLabel(issue.priority),
      icon: <SignalIcon />,
      submenu: MENU_PRIORITIES.map(priority => ({
        id: `priority:${priority}`,
        label: issuePriorityLabel(priority),
        selected: issue.priority === priority,
        onSelect: () => {
          if (issue.priority !== priority) onUpdateField(issue, { priority });
        },
      })),
    },
    {
      id: "assignee",
      label: t("issueAssignee"),
      value: assigneeDisplay,
      icon: <UserIcon />,
      submenu: assigneeItems,
    },
    {
      id: "start-date",
      label: t("cardPropStartDate"),
      value: issue.startDate ? formatCalendarDate(issue.startDate) : undefined,
      icon: <CalendarIcon />,
      submenu: [
        { id: "start:today", label: t("issueActionDateToday"), onSelect: () => updateStartDate(localDateOnly(0)) },
        { id: "start:tomorrow", label: t("issueActionDateTomorrow"), onSelect: () => updateStartDate(localDateOnly(1)) },
        { id: "start:next-week", label: t("issueActionDateNextWeek"), onSelect: () => updateStartDate(localDateOnly(7)) },
        ...(issue.startDate ? [{
          id: "start:clear",
          label: t("issueActionDateClear"),
          separatorBefore: true,
          onSelect: () => updateStartDate(null),
        }] : []),
      ],
    },
    {
      id: "due-date",
      label: t("cardPropDueDate"),
      value: issue.dueDate ? formatCalendarDate(issue.dueDate) : undefined,
      icon: <CalendarIcon />,
      submenu: [
        { id: "due:today", label: t("issueActionDateToday"), onSelect: () => updateDueDate(localDateOnly(0)) },
        { id: "due:tomorrow", label: t("issueActionDateTomorrow"), onSelect: () => updateDueDate(localDateOnly(1)) },
        { id: "due:next-week", label: t("issueActionDateNextWeek"), onSelect: () => updateDueDate(localDateOnly(7)) },
        ...(issue.dueDate ? [{
          id: "due:clear",
          label: t("issueActionDateClear"),
          separatorBefore: true,
          onSelect: () => updateDueDate(null),
        }] : []),
      ],
    },
    ...(quickActions.length > 0 ? [{
      id: "quick-actions",
      label: t("issueQuickActionsHeading"),
      icon: <SlidersIcon />,
      submenu: quickActionMenuItems(quickActions, action => onRunQuickAction(issue, action)),
    }] : []),
    {
      id: "open-new-tab",
      label: t("openInNewTab"),
      icon: <ExternalLinkIcon />,
      separatorBefore: true,
      onSelect: openInNewTab,
    },
    {
      id: "pin",
      label: t(isPinned ? "issueActionUnpinFromSidebar" : "issueActionPinToSidebar"),
      icon: <PinIcon filled={isPinned} />,
      disabled: !pins.data || pinPending,
      onSelect: togglePin,
    },
    {
      id: "snooze",
      label: t("inboxSnooze"),
      icon: <ClockIcon />,
      submenu: snoozeMenuItems(
        {
          busy: snooze.isPending || unsnooze.isPending,
          onSnooze: (until) => {
            void snooze
              .mutateAsync({ issueRef: issue.identifier, snoozedUntil: until })
              .catch((cause) => onRefusal(errorMessage(cause)));
          },
          onPickSnooze: () => onOpenDialog({ kind: "snooze", issue }),
          onUnsnooze: () => {
            void unsnooze
              .mutateAsync(issue.identifier)
              .catch((cause) => onRefusal(errorMessage(cause)));
          },
        },
        "snooze:",
      ),
    },
    {
      id: "copy-link",
      label: t("issueActionCopyLink"),
      icon: <LinkIcon />,
      onSelect: () => onCopyLink(issue, false),
    },
    {
      id: "copy-title-link",
      label: t("issueActionCopyTitleLink"),
      icon: <CopyIcon />,
      onSelect: () => onCopyLink(issue, true),
    },
    {
      id: "relations",
      label: t("issueActionRelations"),
      icon: <FlowchartIcon />,
      separatorBefore: true,
      submenu: relationItems,
    },
    ...(moveItems.length > 0 ? [{
      id: "move",
      label: t("issueActionMove"),
      icon: <ArrowUpIcon />,
      submenu: moveItems,
    }] : []),
    ...(canDelete ? [{
      id: "delete",
      label: t("issueDelete"),
      icon: <TrashIcon />,
      danger: true,
      separatorBefore: true,
      onSelect: () => onDelete(issue),
    }] : []),
  ];

  return (
    <Menu
      key={request.seq}
      label={t("issueContextMenu", { name: issue.identifier })}
      anchor={request.anchor}
      initialFocus={request.initialFocus}
      align="end"
      panelClassName="w-60 max-h-[min(32rem,80dvh)]!"
      items={items}
      onDismiss={onDismissMenu}
    />
  );
}

function RenameIssueDialog({ issue, onClose }: { issue: Issue; onClose: () => void }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const update = useUpdateIssueMutation(api, wsId);
  const [draft, setDraft] = useState(issue.title);
  const [error, setError] = useState<string>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    const title = draft.trim();
    if (!title || [...title].length > 200) {
      setError(t(!title ? "issueTitleRequired" : "issueTitleTooLong"));
      return;
    }
    if (title === issue.title) {
      onClose();
      return;
    }
    setError(undefined);
    try {
      await update.mutateAsync({ id: issue.id, input: { title, titleRevision: issue.titleRevision } });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    }
  }

  return (
    <Dialog title={t("issueActionRename")} onClose={onClose} busy={update.isPending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={update.isPending} className="grid min-w-0 gap-3">
            <Field label={t("issueTitle")} error={error}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  required
                  maxLength={200}
                  value={draft}
                  onChange={event => {
                    setDraft(event.currentTarget.value);
                    setError(undefined);
                  }}
                />
              )}
            </Field>
          </fieldset>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={update.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={update.isPending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function SetParentDialog({ issue, onClose }: { issue: Issue; onClose: () => void }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const cache = useQueryClient();
  const update = useUpdateIssueMutation(api, wsId);
  const [draft, setDraft] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    const ref = draft.trim().replace(/^#+/u, "").trim();
    if (!ref || pending) return;
    setPending(true);
    setError(undefined);
    try {
      const parent = await cache.fetchQuery(issueQueryOptions(api, wsId, ref));
      if (parent.id !== issue.parentId) {
        await update.mutateAsync({ id: issue.id, input: { parentId: parent.id } });
      }
      onClose();
    } catch (cause) {
      setError(cause instanceof ApiError && cause.status === 404 ? t("issueParentMissing") : errorMessage(cause));
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog title={t("issueSetParent")} onClose={onClose} busy={pending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={pending} className="grid min-w-0 gap-3">
            <Field label={t("issueParent")} error={error}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  value={draft}
                  onChange={event => {
                    setDraft(event.currentTarget.value);
                    setError(undefined);
                  }}
                />
              )}
            </Field>
          </fieldset>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" disabled={!draft.trim()} loading={pending}>{t("issueSetParent")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function DependencyRelationDialog({ issue, outgoing, onClose }: { issue: Issue; outgoing: boolean; onClose: () => void }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const change = useIssueDependencyMutation(api, wsId, issue.id);
  const [draft, setDraft] = useState("");
  const target = draft.trim().replace(/^#+/u, "").trim();

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!target || change.isPending) return;
    try {
      await change.mutateAsync(outgoing ? { blocks: target } : { blocker: target });
      onClose();
    } catch {
      // Mutation error state surfaces in the field error below.
    }
  }

  return (
    <Dialog title={t(outgoing ? "issueRelationBlock" : "issueRelationWait")} onClose={onClose} busy={change.isPending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={change.isPending} className="grid min-w-0 gap-3">
            <Field
              label={t(outgoing ? "issueBlockingIdentifier" : "issueDependencyIdentifier")}
              error={change.isError ? errorMessage(change.error) : undefined}
            >
              {props => (
                <Input
                  {...props}
                  autoFocus
                  value={draft}
                  onChange={event => {
                    setDraft(event.currentTarget.value);
                    if (change.isError) change.reset();
                  }}
                />
              )}
            </Field>
          </fieldset>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={change.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" disabled={!target} loading={change.isPending}>
            {t(outgoing ? "issueBlockingAdd" : "issueDependencyAdd")}
          </Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function MarkDuplicateDialog({ issue, onClose }: { issue: Issue; onClose: () => void }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const change = useMarkIssueDuplicateMutation(api, wsId);
  const [draft, setDraft] = useState("");
  const target = draft.trim().replace(/^#+/u, "").trim();

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!target || change.isPending) return;
    try {
      await change.mutateAsync({ id: issue.id, duplicateOf: target });
      onClose();
    } catch {
      // Mutation error state surfaces in the field error below.
    }
  }

  return (
    <Dialog title={t("issueRelationDuplicate")} onClose={onClose} busy={change.isPending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={change.isPending} className="grid min-w-0 gap-3">
            <Field
              label={t("issueDuplicateInputLabel")}
              error={change.isError ? errorMessage(change.error) : undefined}
            >
              {props => (
                <Input
                  {...props}
                  autoFocus
                  placeholder={t("issueDuplicateInputPlaceholder")}
                  value={draft}
                  onChange={event => {
                    setDraft(event.currentTarget.value);
                    if (change.isError) change.reset();
                  }}
                />
              )}
            </Field>
          </fieldset>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={change.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" disabled={!target} loading={change.isPending}>{t("issueDuplicateConfirm")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function SnoozeIssueDialog({ issue, onClose }: { issue: Issue; onClose: () => void }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const snooze = useSnoozeIssueMutation(api, wsId);

  return (
    <SnoozeDialog
      busy={snooze.isPending}
      error={snooze.isError ? errorMessage(snooze.error) : undefined}
      onClose={onClose}
      onSnooze={(until) => {
        void snooze
          .mutateAsync({ issueRef: issue.identifier, snoozedUntil: until })
          .then(() => onClose())
          .catch(() => undefined);
      }}
    />
  );
}

export function IssueContextMenuHost(props: IssueContextMenuHostProps) {
  const { request, issue, dialog, onCloseDialog } = props;
  return (
    <>
      {request && issue && (
        <IssueContextMenuPanel
          {...props}
          request={request}
          issue={issue}
        />
      )}
      {dialog?.kind === "rename" && <RenameIssueDialog key={dialog.issue.id} issue={dialog.issue} onClose={onCloseDialog} />}
      {dialog?.kind === "parent" && <SetParentDialog key={dialog.issue.id} issue={dialog.issue} onClose={onCloseDialog} />}
      {(dialog?.kind === "wait" || dialog?.kind === "block") && (
        <DependencyRelationDialog
          key={`${dialog.kind}:${dialog.issue.id}`}
          issue={dialog.issue}
          outgoing={dialog.kind === "block"}
          onClose={onCloseDialog}
        />
      )}
      {dialog?.kind === "duplicate" && <MarkDuplicateDialog key={dialog.issue.id} issue={dialog.issue} onClose={onCloseDialog} />}
      {dialog?.kind === "snooze" && <SnoozeIssueDialog key={dialog.issue.id} issue={dialog.issue} onClose={onCloseDialog} />}
    </>
  );
}
