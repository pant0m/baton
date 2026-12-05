"use client";

import {
  canAdministerWorkspace,
  autopilotRunsQueryOptions,
  autopilotsQueryOptions,
  decodeActorKey,
  encodeActorKey,
  fetchCronPreview,
  paths,
  projectsQueryOptions,
  statusesQueryOptions,
  useCreateAutopilotMutation,
  useDeleteAutopilotMutation,
  useTriggerAutopilotMutation,
  useUpdateAutopilotMutation,
  type Agent,
  type Autopilot,
  type AutopilotConditionsInput,
  type AutopilotExecutionMode,
  type AutopilotRun,
  type AutopilotTriggerKind,
  type CreateAutopilotInput,
  type Project,
  type Squad,
  type Status,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  Checkbox,
  ConfirmDialog,
  CopyButton,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  EmptyState,
  Field,
  Icon,
  Input,
  SegmentedControl,
  Select,
  Textarea,
  type BadgeTone,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState, type FormEvent } from "react";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { ActorOptions, agentName, squadName, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { ToggleSwitch } from "./settings-controls";

function ClockIcon() {
  return (
    <Icon>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 2" />
    </Icon>
  );
}

const CRON_PRESETS: readonly { expr: string; labelKey: MessageKey }[] = [
  { expr: "0 9 * * *", labelKey: "autopilotPresetDaily9" },
  { expr: "0 9 * * 1-5", labelKey: "autopilotPresetWeekday9" },
  { expr: "0 9 * * 1", labelKey: "autopilotPresetMonday9" },
  { expr: "0 * * * *", labelKey: "autopilotPresetHourly" },
];

const COMMON_TIMEZONES = [
  "Asia/Shanghai",
  "UTC",
  "Asia/Tokyo",
  "America/New_York",
  "America/Los_Angeles",
  "Europe/London",
] as const;

const FALLBACK_STATUS_KEYS = [
  "backlog",
  "todo",
  "in_progress",
  "in_review",
  "blocked",
  "done",
  "cancelled",
] as const;

function defaultTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "Asia/Shanghai";
  } catch {
    return "Asia/Shanghai";
  }
}

function maskWebhookToken(token: string): string {
  if (!token) return "****";
  if (token.length <= 8) return `${token.slice(0, 2)}••••`;
  return `${token.slice(0, 6)}••••${token.slice(-4)}`;
}

function executionModeMeta(mode: AutopilotExecutionMode): { labelKey: MessageKey; tone: BadgeTone } {
  if (mode === "run_only") {
    return { labelKey: "autopilotExecutionModeRunOnly", tone: "info" };
  }
  return { labelKey: "autopilotExecutionModeCreateIssue", tone: "neutral" };
}

function triggerKindMeta(kind: AutopilotTriggerKind): { labelKey: MessageKey; tone: BadgeTone } {
  switch (kind) {
    case "webhook":
      return { labelKey: "autopilotTriggerWebhook", tone: "info" };
    case "issue_status":
      return { labelKey: "autopilotTriggerIssueStatus", tone: "warning" };
    case "comment_phrase":
      return { labelKey: "autopilotTriggerCommentPhrase", tone: "info" };
    case "multi":
      return { labelKey: "autopilotTriggerMulti", tone: "info" };
    case "schedule":
    default:
      return { labelKey: "autopilotTriggerSchedule", tone: "neutral" };
  }
}

function runStatusMeta(status: string): { labelKey: MessageKey; tone: BadgeTone } {
  if (status === "completed" || status === "succeeded") {
    return { labelKey: "autopilotRunStatusCompleted", tone: "success" };
  }
  if (status === "failed") {
    return { labelKey: "autopilotRunStatusFailed", tone: "danger" };
  }
  return { labelKey: "autopilotRunStatusSkipped", tone: "neutral" };
}

function runTriggerSourceMeta(source: string): { label: string; tone: BadgeTone } {
  switch (source) {
    case "schedule":
      return { label: t("autopilotRunSourceSchedule"), tone: "neutral" };
    case "webhook":
      return { label: t("autopilotRunSourceWebhook"), tone: "info" };
    case "status_change":
      return { label: t("autopilotRunSourceStatusChange"), tone: "warning" };
    case "comment_phrase":
      return { label: t("autopilotRunSourceCommentPhrase"), tone: "info" };
    case "manual":
    default:
      return { label: t("autopilotRunSourceManual"), tone: "neutral" };
  }
}

function formatStatusName(key: string, statusByKey: ReadonlyMap<string, Status>): string {
  if (!key) return t("autopilotStatusFromAny");
  const found = statusByKey.get(key);
  return found ? statusLabel(found) : statusKeyLabel(key);
}

function assigneeLabel(autopilot: Autopilot, agents?: readonly Agent[], squads?: readonly Squad[]): string | null {
  if (!autopilot.assigneeId) return null;
  if (autopilot.assigneeType === "agent") return agentName(autopilot.assigneeId, agents);
  if (autopilot.assigneeType === "squad") return squadName(autopilot.assigneeId, squads, agents);
  return null;
}

export function AutopilotsPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const canManage = canAdministerWorkspace(workspace.role);

  const autopilotsQuery = useQuery(autopilotsQueryOptions(api, workspace.id));
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const statusesQuery = useQuery({ ...statusesQueryOptions(api, workspace.id), retry: false });
  const agentsQuery = useWorkspaceAgents();
  const squadsQuery = useWorkspaceSquads();

  const updateAutopilot = useUpdateAutopilotMutation(api, workspace.id);
  const deleteAutopilot = useDeleteAutopilotMutation(api, workspace.id);
  const triggerAutopilot = useTriggerAutopilotMutation(api, workspace.id);

  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState<Autopilot>();
  const [deleting, setDeleting] = useState<Autopilot>();
  const [expandedRunsId, setExpandedRunsId] = useState<string>();
  const [togglingId, setTogglingId] = useState<string>();
  const [triggeringId, setTriggeringId] = useState<string>();
  const [triggerFeedback, setTriggerFeedback] = useState<{ id: string; message: string }>();
  const [rowError, setRowError] = useState<{ id: string; message: string }>();

  const autopilots = autopilotsQuery.data?.autopilots ?? [];
  const projects = projectsQuery.data?.projects ?? [];
  const statuses = statusesQuery.data?.statuses;
  const statusByKey = new Map((statuses ?? []).map(status => [status.key, status]));
  const agents = agentsQuery.data?.agents;
  const squads = squadsQuery.data?.squads;
  const origin = usePublicServerUrl();

  async function handleToggle(autopilot: Autopilot, enabled: boolean) {
    if (!canManage || updateAutopilot.isPending) return;
    setRowError(undefined);
    setTogglingId(autopilot.id);
    try {
      await updateAutopilot.mutateAsync({ id: autopilot.id, input: { enabled } });
    } catch (cause) {
      setRowError({ id: autopilot.id, message: errorMessage(cause) });
    } finally {
      setTogglingId(undefined);
    }
  }

  async function handleTrigger(autopilot: Autopilot) {
    if (!canManage || triggerAutopilot.isPending) return;
    setRowError(undefined);
    setTriggerFeedback(undefined);
    setTriggeringId(autopilot.id);
    try {
      const run = await triggerAutopilot.mutateAsync(autopilot.id);
      setTriggerFeedback({
        id: autopilot.id,
        message: run.issueIdentifier
          ? t("autopilotTriggeredIssue", { identifier: run.issueIdentifier })
          : run.chatId
            ? t("autopilotTriggeredChat")
            : t("autopilotTriggeredOk"),
      });
    } catch (cause) {
      setRowError({ id: autopilot.id, message: errorMessage(cause) });
    } finally {
      setTriggeringId(undefined);
    }
  }

  return (
    <section className="grid gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1.5">
          <h1 className="text-title font-semibold tracking-tight">{t("settingsAutopilots")}</h1>
          <p className="text-[13.5px] text-muted">{t("autopilotsScopeHint")}</p>
        </div>
        {canManage && (
          <Button onClick={() => setCreateOpen(true)}>
            {t("autopilotCreateButton")}
          </Button>
        )}
      </header>

      {!canManage && <Callout tone="info">{t("autopilotsReadOnly")}</Callout>}
      <LoadFeedback queries={[autopilotsQuery]} />

      {autopilotsQuery.data && autopilots.length === 0 && (
        <EmptyState
          icon={<ClockIcon />}
          title={t("autopilotsEmpty")}
          description={t("autopilotsEmptyHint")}
          action={canManage ? (
            <Button onClick={() => setCreateOpen(true)}>{t("autopilotCreateButton")}</Button>
          ) : undefined}
        />
      )}

      {autopilots.length > 0 && (
        <ul aria-label={t("settingsAutopilots")} className="grid gap-3">
          {autopilots.map(autopilot => {
            const kindMeta = triggerKindMeta(autopilot.triggerKind);
            const modeMeta = executionModeMeta(autopilot.executionMode);
            const hasSchedule = autopilot.triggerKind === "schedule"
              || (autopilot.triggerKind === "multi" && Boolean(autopilot.conditions?.enableSchedule));
            const hasWebhook = autopilot.triggerKind === "webhook"
              || (autopilot.triggerKind === "multi" && Boolean(autopilot.conditions?.enableWebhook));
            const statusTrigger = autopilot.conditions?.statusTrigger;
            const commentTrigger = autopilot.conditions?.commentTrigger;
            const project = findById(projects, autopilot.projectId);
            const assignee = assigneeLabel(autopilot, agents, squads);
            const runsExpanded = expandedRunsId === autopilot.id;
            const fullWebhookUrl = origin && autopilot.webhookToken
              ? `${origin}/api/webhooks/autopilots/${autopilot.webhookToken}`
              : "";
            const maskedWebhookUrl = origin && autopilot.webhookToken
              ? `${origin}/api/webhooks/autopilots/${maskWebhookToken(autopilot.webhookToken)}`
              : "";

            return (
              <li
                key={autopilot.id}
                className="overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)"
              >
                <div className="grid gap-3 p-4 md:px-5">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="grid min-w-0 flex-1 gap-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <strong className="text-body font-semibold text-ink wrap-anywhere">{autopilot.name}</strong>
                        <Badge tone={modeMeta.tone}>{t(modeMeta.labelKey)}</Badge>
                        <Badge tone={kindMeta.tone}>{t(kindMeta.labelKey)}</Badge>
                        {statusTrigger?.enabled && statusTrigger.toStatusKey && (
                          <Badge tone="neutral">
                            {t("autopilotStatusTransitionBadge", {
                              from: formatStatusName(statusTrigger.fromStatusKey, statusByKey),
                              to: formatStatusName(statusTrigger.toStatusKey, statusByKey),
                            })}
                          </Badge>
                        )}
                        {commentTrigger?.enabled && commentTrigger.phrase && (
                          <Badge tone="neutral">
                            {t("autopilotCommentPhraseBadge", { phrase: commentTrigger.phrase })}
                          </Badge>
                        )}
                        {project && (
                          <Badge tone="neutral">
                            {project.icon ? `${project.icon} ${project.name}` : project.name}
                          </Badge>
                        )}
                        {assignee && <Badge tone="info">{assignee}</Badge>}
                      </div>
                      {autopilot.description && (
                        <p className="text-caption text-muted wrap-anywhere">{autopilot.description}</p>
                      )}
                      {hasSchedule && autopilot.cronExpression && (
                        <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
                          <code className="rounded-control bg-surface-subtle px-2 py-0.5 font-mono text-dense text-ink">
                            {autopilot.cronExpression}
                          </code>
                          <span>{autopilot.timezone}</span>
                        </div>
                      )}
                      {hasWebhook && maskedWebhookUrl && (
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-caption text-muted">{t("autopilotWebhookUrlLabel")}</span>
                          <code className="rounded-control border border-divider bg-canvas px-2 py-0.5 font-mono text-dense text-ink wrap-anywhere">
                            {maskedWebhookUrl}
                          </code>
                          <CopyButton
                            variant="secondary"
                            size="sm"
                            value={fullWebhookUrl}
                            copyLabel={t("autopilotCopyWebhookUrl")}
                            copiedLabel={t("autopilotWebhookUrlCopied")}
                            failedLabel={t("autopilotWebhookUrlCopyFailed")}
                          />
                          {autopilot.payloadFilterPath && (
                            <Badge tone="neutral">
                              {t("autopilotFilterBadge", {
                                path: autopilot.payloadFilterPath,
                                value: autopilot.payloadFilterValue || "*",
                              })}
                            </Badge>
                          )}
                        </div>
                      )}
                      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-caption tabular-nums text-muted">
                        <span>{t("autopilotRunCount", { count: autopilot.runCount })}</span>
                        <span>
                          {autopilot.lastRunAt
                            ? t("autopilotLastRun", { time: formatDateTimeShort(autopilot.lastRunAt) })
                            : t("autopilotNeverRun")}
                        </span>
                        {hasSchedule && autopilot.nextRunAt && (
                          <span>{t("autopilotNextRun", { time: formatDateTimeShort(autopilot.nextRunAt) })}</span>
                        )}
                      </div>
                    </div>

                    <div className="flex shrink-0 flex-wrap items-center gap-2">
                      <ToggleSwitch
                        label={t("autopilotToggleEnabledNamed", { name: autopilot.name })}
                        checked={autopilot.enabled}
                        disabled={!canManage || togglingId === autopilot.id || updateAutopilot.isPending}
                        onChange={checked => { void handleToggle(autopilot, checked); }}
                      />
                      {canManage && (
                        <Button
                          variant="secondary"
                          size="sm"
                          aria-label={t("autopilotRunNowNamed", { name: autopilot.name })}
                          loading={triggeringId === autopilot.id && triggerAutopilot.isPending}
                          disabled={triggerAutopilot.isPending}
                          onClick={() => { void handleTrigger(autopilot); }}
                        >
                          {t("autopilotRunNow")}
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        size="sm"
                        aria-expanded={runsExpanded}
                        aria-label={t("autopilotRunsNamed", { name: autopilot.name })}
                        onClick={() => setExpandedRunsId(current => current === autopilot.id ? undefined : autopilot.id)}
                      >
                        {t("autopilotRunsButton")}
                      </Button>
                      {canManage && (
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={t("autopilotEditNamed", { name: autopilot.name })}
                          onClick={() => setEditing(autopilot)}
                        >
                          {t("autopilotEdit")}
                        </Button>
                      )}
                      {canManage && (
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={t("autopilotDeleteNamed", { name: autopilot.name })}
                          className="text-danger-ink! hover:bg-danger-surface!"
                          onClick={() => {
                            deleteAutopilot.reset();
                            setDeleting(autopilot);
                          }}
                        >
                          {t("autopilotDelete")}
                        </Button>
                      )}
                    </div>
                  </div>

                  {triggerFeedback?.id === autopilot.id && (
                    <Callout tone="success" role="status">{triggerFeedback.message}</Callout>
                  )}
                  {rowError?.id === autopilot.id && (
                    <Callout tone="warning" role="alert">{rowError.message}</Callout>
                  )}
                </div>

                {runsExpanded && (
                  <AutopilotRunsDrawer autopilotId={autopilot.id} slug={workspace.slug} />
                )}
              </li>
            );
          })}
        </ul>
      )}

      {canManage && createOpen && (
        <AutopilotFormDialog
          projects={projects}
          statuses={statuses}
          agents={agents}
          squads={squads}
          onClose={() => setCreateOpen(false)}
        />
      )}

      {canManage && editing && (
        <AutopilotFormDialog
          key={editing.id}
          autopilot={editing}
          projects={projects}
          statuses={statuses}
          agents={agents}
          squads={squads}
          onClose={() => setEditing(undefined)}
        />
      )}

      {canManage && deleting && (
        <ConfirmDialog
          title={t("autopilotConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deleteAutopilot.isPending}
          error={deleteAutopilot.isError ? errorMessage(deleteAutopilot.error) : undefined}
          onClose={() => {
            deleteAutopilot.reset();
            setDeleting(undefined);
          }}
          onConfirm={() => {
            deleteAutopilot.mutate(deleting.id, {
              onSuccess: () => setDeleting(undefined),
            });
          }}
        >
          <p className="text-muted">{t("autopilotDeleteWarning", { name: deleting.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

function AutopilotRunsDrawer({ autopilotId, slug }: { autopilotId: string; slug: string }) {
  const api = useApi();
  const workspace = useWorkspace();
  const runsQuery = useQuery(autopilotRunsQueryOptions(api, workspace.id, autopilotId));
  const runs = runsQuery.data?.runs ?? [];

  return (
    <div className="border-t border-divider bg-surface-subtle/40 px-4 py-3 md:px-5">
      <LoadFeedback queries={[runsQuery]} />
      {runsQuery.data && runs.length === 0 && (
        <p className="text-caption text-muted">{t("autopilotRunsEmpty")}</p>
      )}
      {runs.length > 0 && (
        <ul aria-label={t("autopilotRunsButton")} className="divide-y divide-divider">
          {runs.map((run: AutopilotRun) => {
            const status = runStatusMeta(run.status);
            const sourceMeta = runTriggerSourceMeta(run.triggerSource || run.source);
            return (
              <li key={run.id} className="flex flex-wrap items-center justify-between gap-2 py-2 first:pt-0 last:pb-0 text-caption">
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <Badge tone={status.tone}>{t(status.labelKey)}</Badge>
                  <Badge tone={sourceMeta.tone}>{sourceMeta.label}</Badge>
                  {run.issueIdentifier && (
                    <NavigationLink href={paths.issue(slug, run.issueIdentifier)}>
                      {run.issueIdentifier}
                    </NavigationLink>
                  )}
                  {!run.issueIdentifier && run.chatId && (
                    <NavigationLink href={paths.chat(slug, run.chatId)}>
                      {t("autopilotRunOpenChat")}
                    </NavigationLink>
                  )}
                  {run.errorMessage && (
                    <span className="text-danger-ink wrap-anywhere">{run.errorMessage}</span>
                  )}
                </div>
                <time dateTime={run.createdAt} className="tabular-nums text-muted">
                  {formatDateTimeShort(run.createdAt)}
                </time>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

function AutopilotFormDialog({
  autopilot,
  projects,
  statuses,
  agents,
  squads,
  onClose,
}: {
  autopilot?: Autopilot;
  projects: readonly Pick<Project, "id" | "name" | "icon" | "archivedAt">[];
  statuses?: readonly Status[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createAutopilot = useCreateAutopilotMutation(api, workspace.id);
  const updateAutopilot = useUpdateAutopilotMutation(api, workspace.id);
  const isEdit = Boolean(autopilot);
  const pending = createAutopilot.isPending || updateAutopilot.isPending;

  const initialAssigneeKey = autopilot?.assigneeId && (autopilot.assigneeType === "agent" || autopilot.assigneeType === "squad")
    ? encodeActorKey(autopilot.assigneeType, autopilot.assigneeId)
    : "";

  const [name, setName] = useState(autopilot?.name ?? "");
  const [description, setDescription] = useState(autopilot?.description ?? "");
  const [executionMode, setExecutionMode] = useState<AutopilotExecutionMode>(autopilot?.executionMode ?? "create_issue");
  const [triggerKind, setTriggerKind] = useState<AutopilotTriggerKind>(autopilot?.triggerKind ?? "schedule");
  const [cronExpression, setCronExpression] = useState(autopilot?.cronExpression || "0 9 * * *");
  const [debouncedCron, setDebouncedCron] = useState(autopilot?.cronExpression || "0 9 * * *");
  const [timezone, setTimezone] = useState(autopilot?.timezone || defaultTimezone);
  const [payloadFilterPath, setPayloadFilterPath] = useState(autopilot?.payloadFilterPath ?? "");
  const [payloadFilterValue, setPayloadFilterValue] = useState(autopilot?.payloadFilterValue ?? "");

  const [fromStatusKey, setFromStatusKey] = useState(autopilot?.conditions?.statusTrigger?.fromStatusKey ?? "");
  const [toStatusKey, setToStatusKey] = useState(autopilot?.conditions?.statusTrigger?.toStatusKey ?? "in_review");
  const [commentPhrase, setCommentPhrase] = useState(autopilot?.conditions?.commentTrigger?.phrase ?? "");

  const [multiSchedule, setMultiSchedule] = useState(Boolean(autopilot?.conditions?.enableSchedule));
  const [multiWebhook, setMultiWebhook] = useState(Boolean(autopilot?.conditions?.enableWebhook));
  const [multiStatus, setMultiStatus] = useState(
    autopilot?.conditions ? Boolean(autopilot.conditions.statusTrigger?.enabled) : true,
  );
  const [multiComment, setMultiComment] = useState(
    autopilot?.conditions ? Boolean(autopilot.conditions.commentTrigger?.enabled) : true,
  );

  const [projectId, setProjectId] = useState(autopilot?.projectId ?? "");
  const [assigneeKey, setAssigneeKey] = useState(initialAssigneeKey);
  const [issueTitleTemplate, setIssueTitleTemplate] = useState(autopilot?.issueTitleTemplate ?? "");
  const [issueDescriptionTemplate, setIssueDescriptionTemplate] = useState(autopilot?.issueDescriptionTemplate ?? "");
  const [errors, setErrors] = useState<{
    name?: string;
    cron?: string;
    statusTo?: string;
    phrase?: string;
    assignee?: string;
    title?: string;
    prompt?: string;
    general?: string;
  }>({});
  const isRunOnly = executionMode === "run_only";
  const workspaceAgents = agents?.filter(agent => agent.visibility === "workspace");

  useEffect(() => {
    const trimmed = cronExpression.trim();
    if (CRON_PRESETS.some(preset => preset.expr === trimmed)) {
      setDebouncedCron(trimmed);
      return;
    }
    const timer = window.setTimeout(() => setDebouncedCron(trimmed), 150);
    return () => window.clearTimeout(timer);
  }, [cronExpression]);

  const scheduleActive = triggerKind === "schedule" || (triggerKind === "multi" && multiSchedule);
  const webhookActive = triggerKind === "webhook" || (triggerKind === "multi" && multiWebhook);
  const statusActive = triggerKind === "issue_status" || (triggerKind === "multi" && multiStatus);
  const commentActive = triggerKind === "comment_phrase" || (triggerKind === "multi" && multiComment);

  const cronPreviewQuery = useQuery({
    queryKey: ["autopilots", "cron-preview", workspace.id, debouncedCron, timezone],
    queryFn: ({ signal }) => fetchCronPreview(api, debouncedCron, timezone, { workspaceId: workspace.id, signal }),
    enabled: scheduleActive && debouncedCron.length > 0,
    retry: false,
  });

  const timezoneOptions = COMMON_TIMEZONES.includes(timezone as typeof COMMON_TIMEZONES[number])
    ? COMMON_TIMEZONES
    : [timezone, ...COMMON_TIMEZONES];

  const statusOptions = statuses && statuses.length > 0
    ? statuses.map(status => ({ key: status.key, label: statusLabel(status) }))
    : FALLBACK_STATUS_KEYS.map(key => ({ key, label: statusKeyLabel(key) }));

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;

    const trimmedName = name.trim();
    const trimmedCron = cronExpression.trim();
    const trimmedTitle = issueTitleTemplate.trim();
    const trimmedDesc = issueDescriptionTemplate.trim();
    const trimmedPhrase = commentPhrase.trim();
    const decodedAssignee = decodeActorKey(assigneeKey);
    const nextErrors: typeof errors = {};

    if (!trimmedName) nextErrors.name = t("autopilotNameRequired");
    if (triggerKind === "multi" && !multiSchedule && !multiWebhook && !multiStatus && !multiComment) {
      nextErrors.general = t("autopilotMultiAtLeastOneRequired");
    }
    if (scheduleActive && !trimmedCron) nextErrors.cron = t("autopilotCronRequired");
    if (statusActive && !toStatusKey) nextErrors.statusTo = t("autopilotStatusToRequired");
    if (commentActive && Array.from(trimmedPhrase).length < 3) {
      nextErrors.phrase = t("autopilotCommentPhraseTooShort");
    }
    if (isRunOnly) {
      if (!decodedAssignee || decodedAssignee.type !== "agent") {
        nextErrors.assignee = t("autopilotRunOnlyAgentRequired");
      }
      if (!trimmedDesc) {
        nextErrors.prompt = t("autopilotPromptRequired");
      }
    } else if (!trimmedTitle) {
      nextErrors.title = t("autopilotTitleTemplateRequired");
    }

    if (
      nextErrors.name
      || nextErrors.cron
      || nextErrors.statusTo
      || nextErrors.phrase
      || nextErrors.assignee
      || nextErrors.title
      || nextErrors.prompt
      || nextErrors.general
    ) {
      setErrors(nextErrors);
      return;
    }

    let conditions: AutopilotConditionsInput | null | undefined;
    if (triggerKind === "issue_status") {
      conditions = {
        status_trigger: {
          enabled: true,
          ...(fromStatusKey ? { from_status_key: fromStatusKey } : {}),
          to_status_key: toStatusKey,
        },
      };
    } else if (triggerKind === "comment_phrase") {
      conditions = {
        comment_trigger: {
          enabled: true,
          phrase: trimmedPhrase,
        },
      };
    } else if (triggerKind === "multi") {
      conditions = {
        enable_schedule: multiSchedule,
        enable_webhook: multiWebhook,
        status_trigger: multiStatus
          ? {
              enabled: true,
              ...(fromStatusKey ? { from_status_key: fromStatusKey } : {}),
              to_status_key: toStatusKey,
            }
          : null,
        comment_trigger: multiComment
          ? {
              enabled: true,
              phrase: trimmedPhrase,
            }
          : null,
      };
    } else if (autopilot?.conditions) {
      conditions = null;
    }

    const payload: CreateAutopilotInput = {
      name: trimmedName,
      description: description.trim() || undefined,
      executionMode,
      triggerKind,
      enabled: autopilot ? autopilot.enabled : true,
      ...(scheduleActive ? { cronExpression: trimmedCron, timezone } : {}),
      ...(webhookActive
        ? {
            payloadFilterPath: payloadFilterPath.trim() || undefined,
            payloadFilterValue: payloadFilterValue.trim() || undefined,
          }
        : {}),
      ...(conditions !== undefined ? { conditions } : {}),
      projectId: projectId || null,
      assigneeType: decodedAssignee ? decodedAssignee.type : "",
      assigneeId: decodedAssignee ? decodedAssignee.id : null,
      ...(!isRunOnly ? { issueTitleTemplate: trimmedTitle } : {}),
      issueDescriptionTemplate: trimmedDesc || undefined,
    };

    setErrors({});
    try {
      if (autopilot) {
        await updateAutopilot.mutateAsync({ id: autopilot.id, input: payload });
      } else {
        await createAutopilot.mutateAsync(payload);
      }
      onClose();
    } catch (cause) {
      setErrors({ general: errorMessage(cause) });
    }
  }

  return (
    <Dialog
      title={t(isEdit ? "autopilotEditDialogTitle" : "autopilotDialogTitle")}
      busy={pending}
      size="lg"
      onClose={onClose}
    >
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}

            <div className="grid gap-1.5">
              <span className="text-control font-medium text-ink">{t("autopilotExecutionModeLabel")}</span>
              <SegmentedControl
                label={t("autopilotExecutionModeLabel")}
                size="sm"
                value={executionMode}
                onChange={next => {
                  setExecutionMode(next);
                  if (next === "run_only" && assigneeKey.startsWith("squad:")) {
                    setAssigneeKey("");
                  }
                  setErrors(prev => ({
                    ...prev,
                    assignee: undefined,
                    title: undefined,
                    prompt: undefined,
                    general: undefined,
                  }));
                }}
                options={[
                  { value: "create_issue", label: t("autopilotExecutionModeCreateIssue") },
                  { value: "run_only", label: t("autopilotExecutionModeRunOnly") },
                ]}
              />
              {isRunOnly && (
                <p className="text-caption text-muted">{t("autopilotExecutionModeRunOnlyHint")}</p>
              )}
            </div>

            <div className="grid gap-1.5">
              <span className="text-control font-medium text-ink">{t("autopilotTriggerKindLabel")}</span>
              <SegmentedControl
                label={t("autopilotTriggerKindLabel")}
                size="sm"
                value={triggerKind}
                onChange={next => {
                  setTriggerKind(next);
                  setErrors(prev => ({
                    ...prev,
                    cron: undefined,
                    statusTo: undefined,
                    phrase: undefined,
                    general: undefined,
                  }));
                }}
                options={[
                  { value: "schedule", label: t("autopilotTriggerKindSchedule") },
                  { value: "webhook", label: t("autopilotTriggerKindWebhook") },
                  { value: "issue_status", label: t("autopilotTriggerKindIssueStatus") },
                  { value: "comment_phrase", label: t("autopilotTriggerKindCommentPhrase") },
                  { value: "multi", label: t("autopilotTriggerKindMulti") },
                ]}
              />
            </div>

            <Field label={t("autopilotNameLabel")} error={errors.name}>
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

            <Field label={t("autopilotDescLabel")}>
              {props => (
                <Input
                  {...props}
                  disabled={pending}
                  value={description}
                  onChange={event => setDescription(event.currentTarget.value)}
                />
              )}
            </Field>

            {triggerKind === "multi" && (
              <div className="grid gap-2 rounded-control border border-divider bg-surface-subtle/40 p-3.5 sm:grid-cols-2">
                <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
                  <Checkbox
                    checked={multiSchedule}
                    disabled={pending}
                    onChange={event => {
                      setMultiSchedule(event.currentTarget.checked);
                      setErrors(prev => ({ ...prev, general: undefined }));
                    }}
                  />
                  <span>{t("autopilotMultiEnableSchedule")}</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
                  <Checkbox
                    checked={multiWebhook}
                    disabled={pending}
                    onChange={event => {
                      setMultiWebhook(event.currentTarget.checked);
                      setErrors(prev => ({ ...prev, general: undefined }));
                    }}
                  />
                  <span>{t("autopilotMultiEnableWebhook")}</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
                  <Checkbox
                    checked={multiStatus}
                    disabled={pending}
                    onChange={event => {
                      setMultiStatus(event.currentTarget.checked);
                      setErrors(prev => ({ ...prev, general: undefined }));
                    }}
                  />
                  <span>{t("autopilotMultiEnableStatus")}</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2 text-control text-ink">
                  <Checkbox
                    checked={multiComment}
                    disabled={pending}
                    onChange={event => {
                      setMultiComment(event.currentTarget.checked);
                      setErrors(prev => ({ ...prev, general: undefined }));
                    }}
                  />
                  <span>{t("autopilotMultiEnableComment")}</span>
                </label>
              </div>
            )}

            {scheduleActive && (
              <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                <div className="grid gap-1.5">
                  <span className="text-caption font-medium text-muted">{t("autopilotCronPresetsLabel")}</span>
                  <div className="flex flex-wrap gap-1.5">
                    {CRON_PRESETS.map(preset => (
                      <Button
                        key={preset.expr}
                        type="button"
                        size="sm"
                        variant={cronExpression.trim() === preset.expr ? "primary" : "secondary"}
                        disabled={pending}
                        onClick={() => {
                          setCronExpression(preset.expr);
                          setDebouncedCron(preset.expr);
                          setErrors(prev => ({ ...prev, cron: undefined }));
                        }}
                      >
                        {t(preset.labelKey)}
                      </Button>
                    ))}
                  </div>
                </div>

                <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_12rem]">
                  <Field label={t("autopilotCronLabel")} error={errors.cron}>
                    {props => (
                      <Input
                        {...props}
                        required
                        spellCheck={false}
                        disabled={pending}
                        value={cronExpression}
                        onChange={event => {
                          setCronExpression(event.currentTarget.value);
                          setErrors(prev => ({ ...prev, cron: undefined, general: undefined }));
                        }}
                      />
                    )}
                  </Field>
                  <Field label={t("autopilotTimezoneLabel")}>
                    {props => (
                      <Select
                        {...props}
                        disabled={pending}
                        value={timezone}
                        onChange={event => setTimezone(event.currentTarget.value)}
                      >
                        {timezoneOptions.map(tz => (
                          <option key={tz} value={tz}>{tz}</option>
                        ))}
                      </Select>
                    )}
                  </Field>
                </div>

                <div className="grid gap-1 rounded-control border border-divider bg-canvas px-3 py-2 text-caption">
                  {cronPreviewQuery.isFetching && (
                    <span className="text-muted">{t("autopilotCronPreviewLoading")}</span>
                  )}
                  {cronPreviewQuery.data && (
                    cronPreviewQuery.data.valid ? (
                      <>
                        <span className="font-medium text-ink">{t("autopilotCronPreviewTitle")}</span>
                        <ol className="grid gap-0.5 tabular-nums text-muted">
                          {cronPreviewQuery.data.nextRuns.slice(0, 3).map(ts => (
                            <li key={ts}>
                              <time dateTime={ts}>{formatDateTimeShort(ts)}</time>
                            </li>
                          ))}
                        </ol>
                      </>
                    ) : (
                      <span role="alert" className="text-danger-ink">
                        {t("autopilotCronPreviewInvalid", { error: cronPreviewQuery.data.error || t("autopilotCronRequired") })}
                      </span>
                    )
                  )}
                </div>
              </div>
            )}

            {webhookActive && (
              <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                <p className="text-caption text-muted">{t("autopilotWebhookHint")}</p>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t("autopilotFilterPathLabel")}>
                    {props => (
                      <Input
                        {...props}
                        spellCheck={false}
                        disabled={pending}
                        placeholder={t("autopilotFilterPathPlaceholder")}
                        value={payloadFilterPath}
                        onChange={event => setPayloadFilterPath(event.currentTarget.value)}
                      />
                    )}
                  </Field>
                  <Field label={t("autopilotFilterValueLabel")}>
                    {props => (
                      <Input
                        {...props}
                        spellCheck={false}
                        disabled={pending}
                        placeholder={t("autopilotFilterValuePlaceholder")}
                        value={payloadFilterValue}
                        onChange={event => setPayloadFilterValue(event.currentTarget.value)}
                      />
                    )}
                  </Field>
                </div>
              </div>
            )}

            {statusActive && (
              <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/40 p-3.5 sm:grid-cols-2">
                <Field label={t("autopilotStatusFromLabel")}>
                  {props => (
                    <Select
                      {...props}
                      disabled={pending}
                      value={fromStatusKey}
                      onChange={event => setFromStatusKey(event.currentTarget.value)}
                    >
                      <option value="">{t("autopilotStatusFromAny")}</option>
                      {statusOptions.map(option => (
                        <option key={option.key} value={option.key}>{option.label}</option>
                      ))}
                    </Select>
                  )}
                </Field>
                <Field label={t("autopilotStatusToLabel")} error={errors.statusTo}>
                  {props => (
                    <Select
                      {...props}
                      disabled={pending}
                      value={toStatusKey}
                      onChange={event => {
                        setToStatusKey(event.currentTarget.value);
                        setErrors(prev => ({ ...prev, statusTo: undefined, general: undefined }));
                      }}
                    >
                      {statusOptions.map(option => (
                        <option key={option.key} value={option.key}>{option.label}</option>
                      ))}
                    </Select>
                  )}
                </Field>
              </div>
            )}

            {commentActive && (
              <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                <Field label={t("autopilotCommentPhraseLabel")} error={errors.phrase}>
                  {props => (
                    <Input
                      {...props}
                      spellCheck={false}
                      disabled={pending}
                      placeholder={t("autopilotCommentPhrasePlaceholder")}
                      value={commentPhrase}
                      onChange={event => {
                        setCommentPhrase(event.currentTarget.value);
                        setErrors(prev => ({ ...prev, phrase: undefined, general: undefined }));
                      }}
                    />
                  )}
                </Field>
              </div>
            )}

            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("autopilotProjectLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={pending}
                    value={projectId}
                    onChange={event => setProjectId(event.currentTarget.value)}
                  >
                    <option value="">{t("autopilotProjectNone")}</option>
                    {projects.filter(project => !project.archivedAt || project.id === projectId).map(project => (
                      <option key={project.id} value={project.id}>{project.name}</option>
                    ))}
                  </Select>
                )}
              </Field>
              <Field
                label={t(isRunOnly ? "autopilotRunOnlyAgentLabel" : "autopilotAssigneeLabel")}
                error={errors.assignee}
              >
                {props => (
                  <Select
                    {...props}
                    required={isRunOnly}
                    disabled={pending}
                    value={assigneeKey}
                    onChange={event => {
                      setAssigneeKey(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, assignee: undefined, general: undefined }));
                    }}
                  >
                    <option value="">{t(isRunOnly ? "autopilotRunOnlyAgentPlaceholder" : "autopilotAssigneeNone")}</option>
                    <ActorOptions agents={workspaceAgents} squads={isRunOnly ? undefined : squads} />
                  </Select>
                )}
              </Field>
            </div>

            {!isRunOnly && (
              <Field label={t("autopilotTitleTemplateLabel")} error={errors.title}>
                {props => (
                  <Input
                    {...props}
                    required
                    disabled={pending}
                    placeholder={t("autopilotTitleTemplatePlaceholder")}
                    value={issueTitleTemplate}
                    onChange={event => {
                      setIssueTitleTemplate(event.currentTarget.value);
                      setErrors(prev => ({ ...prev, title: undefined, general: undefined }));
                    }}
                  />
                )}
              </Field>
            )}

            <Field
              label={t(isRunOnly ? "autopilotPromptTemplateLabel" : "autopilotDescTemplateLabel")}
              hint={t("autopilotDescTemplateHint")}
              error={errors.prompt}
            >
              {props => (
                <Textarea
                  {...props}
                  rows={4}
                  required={isRunOnly}
                  disabled={pending}
                  value={issueDescriptionTemplate}
                  onChange={event => {
                    setIssueDescriptionTemplate(event.currentTarget.value);
                    setErrors(prev => ({ ...prev, prompt: undefined, general: undefined }));
                  }}
                />
              )}
            </Field>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={pending}>
            {t(isEdit ? "save" : "autopilotCreateSubmit")}
          </Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
