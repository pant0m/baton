"use client";

import {
  canAdministerWorkspace,
  decodeActorKey,
  encodeActorKey,
  quickActionsQueryOptions,
  statusesQueryOptions,
  useCreateQuickActionMutation,
  useDeleteQuickActionMutation,
  useUpdateQuickActionMutation,
  type Agent,
  type QuickAction,
  type Squad,
  type Status,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  ConfirmDialog,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  EmptyState,
  Field,
  Icon,
  Input,
  Select,
  Textarea,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions, agentName, squadName, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage, validationField } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";

function BoltIcon() {
  return (
    <Icon>
      <path d="M13 2 4.5 13.5h6.5L10 22l9.5-12H13l0-8Z" />
    </Icon>
  );
}

function LockIcon() {
  return (
    <Icon className="size-3 shrink-0">
      <rect x="5" y="11" width="14" height="10" rx="2" />
      <path d="M8 11V7a4 4 0 0 1 8 0v4" />
    </Icon>
  );
}

const FENCED_CODE_RE = /```[\s\S]*?```/gu;
const INLINE_CODE_RE = /`[^`\r\n]+`/gu;
const TEMPLATE_VAR_RE = /\{\{[^{}\r\n]+\}\}/u;
const MENTION_URI_RE = /mention:\/\/(?:(?:agent|squad|member)\/|all(?:[^a-z0-9_-]|$))/iu;

function validateQuickActionPromptText(prompt: string): string | undefined {
  if (MENTION_URI_RE.test(prompt)) return t("quickActionPromptMentionUnsupported");
  const stripped = prompt.replace(FENCED_CODE_RE, "").replace(INLINE_CODE_RE, "");
  if (TEMPLATE_VAR_RE.test(stripped)) return t("quickActionPromptTemplateUnsupported");
  return undefined;
}

function isTargetMissing(action: QuickAction, agents?: readonly Agent[], squads?: readonly Squad[]): boolean {
  if (action.targetAgentId) {
    if (!agents) return false;
    const found = agents.find(agent => agent.id === action.targetAgentId);
    return !found || found.archivedAt !== null;
  }
  if (action.targetSquadId) {
    if (!squads) return false;
    const found = squads.find(squad => squad.id === action.targetSquadId);
    return !found || found.archivedAt !== null;
  }
  return false;
}

const statusCategoryOrder: Record<string, number> = {
  unstarted: 0,
  started: 1,
  done: 2,
  closed: 3,
  unknown: 4,
};

function sortStatuses(list: readonly Status[] | undefined): Status[] {
  if (!list) return [];
  return [...list].sort((a, b) => {
    const diff = (statusCategoryOrder[a.category] ?? 99) - (statusCategoryOrder[b.category] ?? 99);
    return diff !== 0 ? diff : a.position - b.position;
  });
}

type EditableVisibility = "workspace" | "private";

type QuickActionDialogState =
  | { type: "create" }
  | { type: "edit"; action: QuickAction }
  | { type: "delete"; action: QuickAction };

export function QuickActionsSettingsPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const canManageWorkspace = canAdministerWorkspace(workspace.role);

  const actionsQuery = useQuery(quickActionsQueryOptions(api, workspace.id));
  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();
  const squadsQuery = useWorkspaceSquads();
  const deleteAction = useDeleteQuickActionMutation(api, workspace.id);

  const [dialog, setDialog] = useState<QuickActionDialogState>();

  const quickActions = actionsQuery.data?.quickActions ?? [];
  const mineActions = useMemo(() => quickActions.filter(action => action.visibility === "private"), [quickActions]);
  const workspaceActions = useMemo(() => quickActions.filter(action => action.visibility !== "private"), [quickActions]);
  const orderedStatuses = useMemo(() => sortStatuses(statusesQuery.data?.statuses), [statusesQuery.data?.statuses]);
  const statusByKey = useMemo(() => new Map(orderedStatuses.map(status => [status.key, status])), [orderedStatuses]);
  const agents = agentsQuery.data?.agents;
  const squads = squadsQuery.data?.squads;

  const canEditAction = (action: QuickAction) =>
    action.visibility === "private" ? action.createdBy === me.user.id : canManageWorkspace;

  const close = () => setDialog(undefined);

  function renderActionList(label: string, items: readonly QuickAction[], emptyMessage: string) {
    if (items.length === 0) {
      return <p className="text-caption text-muted">{emptyMessage}</p>;
    }
    return (
      <ul
        aria-label={label}
        className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)"
      >
        {items.map(action => {
          const targetActorLabel = action.targetAgentId
            ? agentName(action.targetAgentId, agents)
            : action.targetSquadId
              ? squadName(action.targetSquadId, squads, agents)
              : null;
          const targetStatus = action.targetStatusKey
            ? statusLabel(statusByKey.get(action.targetStatusKey) ?? action.targetStatusKey)
            : null;
          const missingTarget = isTargetMissing(action, agents, squads);
          const editable = canEditAction(action);

          return (
            <li key={action.id} className="grid gap-2.5 p-4 transition-colors hover:bg-surface-subtle/40 md:px-5">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="grid min-w-0 flex-1 gap-1.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="text-body font-semibold text-ink wrap-anywhere">{action.name}</strong>
                    {action.visibility === "private" && (
                      <Badge tone="neutral">
                        <LockIcon />
                        <span>{t("quickActionVisibilityPrivate")}</span>
                      </Badge>
                    )}
                    {targetActorLabel && <Badge tone="info">{targetActorLabel}</Badge>}
                    {missingTarget && <Badge tone="warning">{t("quickActionMissingTarget")}</Badge>}
                    {targetStatus && (
                      <Badge tone="neutral">{t("quickActionTargetStatusBadge", { status: targetStatus })}</Badge>
                    )}
                    <span className="text-caption tabular-nums text-muted">
                      {t("quickActionUseCount", { count: action.useCount })}
                    </span>
                  </div>
                  {action.description && (
                    <p className="text-caption text-muted wrap-anywhere">{action.description}</p>
                  )}
                  <p className="line-clamp-2 rounded-control border border-divider/80 bg-canvas px-3 py-2 font-mono text-caption text-ink/90 whitespace-pre-wrap wrap-anywhere">
                    {action.prompt}
                  </p>
                </div>
                {editable && (
                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    <Button
                      variant="secondary"
                      size="sm"
                      aria-label={t("quickActionEditNamed", { name: action.name })}
                      onClick={() => setDialog({ type: "edit", action })}
                    >
                      {t("quickActionEdit")}
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={t("quickActionDeleteNamed", { name: action.name })}
                      className="text-danger-ink! hover:bg-danger-surface!"
                      onClick={() => {
                        deleteAction.reset();
                        setDialog({ type: "delete", action });
                      }}
                    >
                      {t("quickActionDelete")}
                    </Button>
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ul>
    );
  }

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1.5">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsQuickActions")}</h1>
          <p className="text-[13.5px] text-muted">{t("quickActionsIntro")}</p>
        </div>
        <Button onClick={() => setDialog({ type: "create" })}>
          {t("quickActionCreateButton")}
        </Button>
      </header>

      <LoadFeedback queries={[actionsQuery]} />

      {actionsQuery.data && quickActions.length === 0 && (
        <EmptyState
          icon={<BoltIcon />}
          title={t("quickActionsEmpty")}
          description={t("quickActionsEmptyHint")}
          action={(
            <Button onClick={() => setDialog({ type: "create" })}>{t("quickActionCreateButton")}</Button>
          )}
        />
      )}

      {quickActions.length > 0 && (
        <div className="grid gap-6">
          <section className="grid gap-2.5">
            <div className="flex items-center gap-2">
              <h2 className="text-heading font-semibold text-ink">{t("quickActionsSectionMine")}</h2>
              <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense font-medium tabular-nums text-muted ring-1 ring-divider">
                {mineActions.length}
              </span>
            </div>
            {renderActionList(t("quickActionsSectionMine"), mineActions, t("quickActionsMineEmpty"))}
          </section>

          <section className="grid gap-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <h2 className="text-heading font-semibold text-ink">{t("quickActionsSectionWorkspace")}</h2>
                <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense font-medium tabular-nums text-muted ring-1 ring-divider">
                  {workspaceActions.length}
                </span>
              </div>
              {!canManageWorkspace && (
                <p className="text-caption text-muted">{t("quickActionsReadOnly")}</p>
              )}
            </div>
            {renderActionList(t("quickActionsSectionWorkspace"), workspaceActions, t("quickActionsWorkspaceEmpty"))}
          </section>
        </div>
      )}

      {(dialog?.type === "create" || (dialog?.type === "edit" && canEditAction(dialog.action))) && (
        <QuickActionFormDialog
          action={dialog.type === "edit" ? dialog.action : undefined}
          canManageWorkspace={canManageWorkspace}
          agents={agents}
          squads={squads}
          statuses={orderedStatuses}
          onClose={close}
        />
      )}

      {dialog?.type === "delete" && canEditAction(dialog.action) && (
        <ConfirmDialog
          title={t("quickActionConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deleteAction.isPending}
          error={deleteAction.isError ? errorMessage(deleteAction.error) : undefined}
          onClose={() => {
            deleteAction.reset();
            close();
          }}
          onConfirm={() => {
            void deleteAction.mutateAsync(dialog.action.id).then(close, () => {});
          }}
        >
          <p className="text-muted">{t("quickActionDeleteWarning", { name: dialog.action.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

function initialActorKey(action?: QuickAction): string {
  if (!action) return "";
  if (action.targetAgentId) return encodeActorKey("agent", action.targetAgentId);
  if (action.targetSquadId) return encodeActorKey("squad", action.targetSquadId);
  return "";
}

function QuickActionFormDialog({
  action,
  canManageWorkspace,
  agents,
  squads,
  statuses,
  onClose,
}: {
  action?: QuickAction;
  canManageWorkspace: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  statuses: readonly Status[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createAction = useCreateQuickActionMutation(api, workspace.id);
  const updateAction = useUpdateQuickActionMutation(api, workspace.id);
  const pending = createAction.isPending || updateAction.isPending;

  const [name, setName] = useState(action?.name ?? "");
  const [description, setDescription] = useState(action?.description ?? "");
  const [prompt, setPrompt] = useState(action?.prompt ?? "");
  const [visibility, setVisibility] = useState<EditableVisibility>(() => {
    if (action) return action.visibility === "private" ? "private" : "workspace";
    return canManageWorkspace ? "workspace" : "private";
  });
  const [actorKey, setActorKey] = useState(() => initialActorKey(action));
  const [targetStatusKey, setTargetStatusKey] = useState(action?.targetStatusKey ?? "");
  const [errors, setErrors] = useState<{ name?: string; prompt?: string; general?: string }>({});

  const selectableAgents = useMemo(
    () => (visibility === "workspace" ? agents?.filter(agent => agent.visibility === "workspace") : agents),
    [agents, visibility],
  );
  const hasMatchingStatus = !targetStatusKey || statuses.some(status => status.key === targetStatusKey);

  function handleVisibilityChange(next: EditableVisibility) {
    setVisibility(next);
    if (next === "workspace") {
      const decoded = decodeActorKey(actorKey);
      if (decoded?.type === "agent") {
        const selected = agents?.find(agent => agent.id === decoded.id);
        if (selected?.visibility === "private") {
          setActorKey("");
        }
      }
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;

    const trimmedName = name.trim();
    const trimmedPrompt = prompt.trim();
    const nextErrors: typeof errors = {};
    if (!trimmedName) nextErrors.name = t("quickActionNameRequired");
    if (!trimmedPrompt) {
      nextErrors.prompt = t("quickActionPromptRequired");
    } else {
      const promptIssue = validateQuickActionPromptText(trimmedPrompt);
      if (promptIssue) nextErrors.prompt = promptIssue;
    }
    if (nextErrors.name || nextErrors.prompt) {
      setErrors(nextErrors);
      return;
    }

    const decoded = decodeActorKey(actorKey);
    const targetAgentId = decoded?.type === "agent" ? decoded.id : null;
    const targetSquadId = decoded?.type === "squad" ? decoded.id : null;

    setErrors({});
    try {
      if (action) {
        await updateAction.mutateAsync({
          id: action.id,
          input: {
            name: trimmedName,
            description: description.trim(),
            prompt: trimmedPrompt,
            targetAgentId,
            targetSquadId,
            targetStatusKey,
            visibility,
          },
        });
      } else {
        await createAction.mutateAsync({
          name: trimmedName,
          description: description.trim() || undefined,
          prompt: trimmedPrompt,
          visibility,
          ...(targetAgentId ? { targetAgentId } : {}),
          ...(targetSquadId ? { targetSquadId } : {}),
          ...(targetStatusKey ? { targetStatusKey } : {}),
        });
      }
      onClose();
    } catch (cause) {
      const field = validationField(cause);
      if (field === "name") setErrors({ name: errorMessage(cause) });
      else if (field === "prompt") setErrors({ prompt: errorMessage(cause) });
      else setErrors({ general: errorMessage(cause) });
    }
  }

  return (
    <Dialog
      title={t(action ? "quickActionDialogEditTitle" : "quickActionDialogCreateTitle")}
      busy={pending}
      size="lg"
      onClose={onClose}
    >
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}
            <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_12rem]">
              <Field label={t("quickActionNameLabel")} error={errors.name}>
                {props => (
                  <Input
                    {...props}
                    autoFocus
                    required
                    disabled={pending}
                    value={name}
                    onChange={event => {
                      setName(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, name: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>
              <Field label={t("quickActionVisibilityLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={pending || !canManageWorkspace}
                    value={visibility}
                    onChange={event => handleVisibilityChange(event.currentTarget.value === "private" ? "private" : "workspace")}
                  >
                    <option value="private">{t("quickActionVisibilityPrivate")}</option>
                    <option value="workspace" disabled={!canManageWorkspace}>{t("quickActionVisibilityWorkspace")}</option>
                  </Select>
                )}
              </Field>
            </div>
            <Field label={t("quickActionDescLabel")}>
              {props => (
                <Input
                  {...props}
                  disabled={pending}
                  value={description}
                  onChange={event => setDescription(event.currentTarget.value)}
                />
              )}
            </Field>
            <Field label={t("quickActionPromptLabel")} error={errors.prompt}>
              {props => (
                <Textarea
                  {...props}
                  required
                  rows={5}
                  disabled={pending}
                  placeholder={t("quickActionPromptPlaceholder")}
                  value={prompt}
                  onChange={event => {
                    setPrompt(event.currentTarget.value);
                    setErrors(prev => ({ ...prev, prompt: undefined, general: undefined }));
                  }}
                />
              )}
            </Field>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("quickActionTargetActorLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={pending}
                    value={actorKey}
                    onChange={event => setActorKey(event.currentTarget.value)}
                  >
                    <option value="">{t("quickActionTargetActorNone")}</option>
                    <ActorOptions agents={selectableAgents} squads={squads} />
                  </Select>
                )}
              </Field>
              <Field label={t("quickActionTargetStatusLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={pending}
                    value={targetStatusKey}
                    onChange={event => setTargetStatusKey(event.currentTarget.value)}
                  >
                    <option value="">{t("quickActionTargetStatusNone")}</option>
                    {statuses.map(status => (
                      <option key={status.key} value={status.key}>{statusLabel(status)}</option>
                    ))}
                    {!hasMatchingStatus && (
                      <option value={targetStatusKey}>{targetStatusKey}</option>
                    )}
                  </Select>
                )}
              </Field>
            </div>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={pending}>{t("save")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
