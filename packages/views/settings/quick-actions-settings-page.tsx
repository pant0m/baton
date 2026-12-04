"use client";

import {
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

const FENCED_CODE_RE = /```[\s\S]*?```/gu;
const INLINE_CODE_RE = /`[^`\r\n]+`/gu;
const TEMPLATE_VAR_RE = /\{\{[^{}\r\n]+\}\}/u;
const MENTION_URI_RE = /mention:\/\/(?:agent|squad|member|all)\//iu;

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

type QuickActionDialogState =
  | { type: "create" }
  | { type: "edit"; action: QuickAction }
  | { type: "delete"; action: QuickAction };

export function QuickActionsSettingsPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = workspace.role !== "member";

  const actionsQuery = useQuery(quickActionsQueryOptions(api, workspace.id));
  const statusesQuery = useQuery(statusesQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();
  const squadsQuery = useWorkspaceSquads();
  const deleteAction = useDeleteQuickActionMutation(api, workspace.id);

  const [dialog, setDialog] = useState<QuickActionDialogState>();

  const quickActions = actionsQuery.data?.quickActions ?? [];
  const orderedStatuses = useMemo(() => sortStatuses(statusesQuery.data?.statuses), [statusesQuery.data?.statuses]);
  const statusByKey = useMemo(() => new Map(orderedStatuses.map(status => [status.key, status])), [orderedStatuses]);
  const agents = agentsQuery.data?.agents;
  const squads = squadsQuery.data?.squads;

  const close = () => setDialog(undefined);

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1.5">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsQuickActions")}</h1>
          <p className="text-[13.5px] text-muted">{t("quickActionsIntro")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setDialog({ type: "create" })}>
            {t("quickActionCreateButton")}
          </Button>
        )}
      </header>

      {!canManage && <Callout tone="info">{t("quickActionsReadOnly")}</Callout>}
      <LoadFeedback queries={[actionsQuery]} />

      {actionsQuery.data && quickActions.length === 0 && (
        <EmptyState
          icon={<BoltIcon />}
          title={t("quickActionsEmpty")}
          description={t("quickActionsEmptyHint")}
          action={canManage ? (
            <Button onClick={() => setDialog({ type: "create" })}>{t("quickActionCreateButton")}</Button>
          ) : undefined}
        />
      )}

      {quickActions.length > 0 && (
        <ul
          aria-label={t("settingsQuickActions")}
          className="divide-y divide-divider overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)"
        >
          {quickActions.map(action => {
            const targetActorLabel = action.targetAgentId
              ? agentName(action.targetAgentId, agents)
              : action.targetSquadId
                ? squadName(action.targetSquadId, squads, agents)
                : null;
            const targetStatus = action.targetStatusKey
              ? statusLabel(statusByKey.get(action.targetStatusKey) ?? action.targetStatusKey)
              : null;
            const missingTarget = isTargetMissing(action, agents, squads);

            return (
              <li key={action.id} className="grid gap-2.5 p-4 transition-colors hover:bg-surface-subtle/40 md:px-5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="grid min-w-0 flex-1 gap-1.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <strong className="text-body font-semibold text-ink wrap-anywhere">{action.name}</strong>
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
                  {canManage && (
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
      )}

      {canManage && (dialog?.type === "create" || dialog?.type === "edit") && (
        <QuickActionFormDialog
          action={dialog.type === "edit" ? dialog.action : undefined}
          agents={agents}
          squads={squads}
          statuses={orderedStatuses}
          onClose={close}
        />
      )}

      {canManage && dialog?.type === "delete" && (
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
            deleteAction.mutate(dialog.action.id, { onSuccess: close });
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
  agents,
  squads,
  statuses,
  onClose,
}: {
  action?: QuickAction;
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
  const [actorKey, setActorKey] = useState(() => initialActorKey(action));
  const [targetStatusKey, setTargetStatusKey] = useState(action?.targetStatusKey ?? "");
  const [errors, setErrors] = useState<{ name?: string; prompt?: string; general?: string }>({});

  const hasMatchingStatus = !targetStatusKey || statuses.some(status => status.key === targetStatusKey);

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
          },
        });
      } else {
        await createAction.mutateAsync({
          name: trimmedName,
          description: description.trim() || undefined,
          prompt: trimmedPrompt,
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
                    <ActorOptions agents={agents} squads={squads} />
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
