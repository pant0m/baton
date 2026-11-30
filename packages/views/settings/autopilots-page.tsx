"use client";

import {
  autopilotRunsQueryOptions,
  autopilotsQueryOptions,
  decodeActorKey,
  fetchCronPreview,
  paths,
  projectsQueryOptions,
  useCreateAutopilotMutation,
  useDeleteAutopilotMutation,
  useTriggerAutopilotMutation,
  useUpdateAutopilotMutation,
  type Agent,
  type Autopilot,
  type AutopilotRun,
  type Project,
  type Squad,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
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
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { ActorOptions, agentName, squadName, useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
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

function webhookOrigin(): string {
  return typeof window === "undefined" ? "" : window.location.origin;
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

function runSourceLabel(source: string): string {
  if (source === "schedule") return t("autopilotRunSourceSchedule");
  if (source === "webhook") return t("autopilotRunSourceWebhook");
  return t("autopilotRunSourceManual");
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
  const canManage = workspace.role !== "member";

  const autopilotsQuery = useQuery(autopilotsQueryOptions(api, workspace.id));
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();
  const squadsQuery = useWorkspaceSquads();

  const updateAutopilot = useUpdateAutopilotMutation(api, workspace.id);
  const deleteAutopilot = useDeleteAutopilotMutation(api, workspace.id);
  const triggerAutopilot = useTriggerAutopilotMutation(api, workspace.id);

  const [createOpen, setCreateOpen] = useState(false);
  const [deleting, setDeleting] = useState<Autopilot>();
  const [expandedRunsId, setExpandedRunsId] = useState<string>();
  const [togglingId, setTogglingId] = useState<string>();
  const [triggeringId, setTriggeringId] = useState<string>();
  const [triggerFeedback, setTriggerFeedback] = useState<{ id: string; message: string }>();
  const [rowError, setRowError] = useState<{ id: string; message: string }>();

  const autopilots = autopilotsQuery.data?.autopilots ?? [];
  const projects = projectsQuery.data?.projects ?? [];
  const agents = agentsQuery.data?.agents;
  const squads = squadsQuery.data?.squads;
  const origin = webhookOrigin();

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
          <p className="text-[13.5px] text-muted">{t("autopilotsIntro")}</p>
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
            const isWebhook = autopilot.triggerKind === "webhook";
            const project = findById(projects, autopilot.projectId);
            const assignee = assigneeLabel(autopilot, agents, squads);
            const runsExpanded = expandedRunsId === autopilot.id;
            const fullWebhookUrl = autopilot.webhookToken
              ? `${origin}/api/webhooks/autopilots/${autopilot.webhookToken}`
              : "";
            const maskedWebhookUrl = autopilot.webhookToken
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
                        <Badge tone={isWebhook ? "info" : "neutral"}>
                          {t(isWebhook ? "autopilotTriggerWebhook" : "autopilotTriggerSchedule")}
                        </Badge>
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
                      {!isWebhook && autopilot.cronExpression && (
                        <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
                          <code className="rounded-control bg-surface-subtle px-2 py-0.5 font-mono text-dense text-ink">
                            {autopilot.cronExpression}
                          </code>
                          <span>{autopilot.timezone}</span>
                        </div>
                      )}
                      {isWebhook && maskedWebhookUrl && (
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
                        {!isWebhook && autopilot.nextRunAt && (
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
        <CreateAutopilotDialog
          projects={projects}
          agents={agents}
          squads={squads}
          onClose={() => setCreateOpen(false)}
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
            return (
              <li key={run.id} className="flex flex-wrap items-center justify-between gap-2 py-2 first:pt-0 last:pb-0 text-caption">
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <Badge tone={status.tone}>{t(status.labelKey)}</Badge>
                  <Badge tone="neutral">{runSourceLabel(run.source)}</Badge>
                  {run.issueIdentifier && (
                    <NavigationLink href={paths.issue(slug, run.issueIdentifier)}>
                      {run.issueIdentifier}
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

function CreateAutopilotDialog({
  projects,
  agents,
  squads,
  onClose,
}: {
  projects: readonly Pick<Project, "id" | "name" | "icon">[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createAutopilot = useCreateAutopilotMutation(api, workspace.id);

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [triggerKind, setTriggerKind] = useState<"schedule" | "webhook">("schedule");
  const [cronExpression, setCronExpression] = useState("0 9 * * *");
  const [debouncedCron, setDebouncedCron] = useState("0 9 * * *");
  const [timezone, setTimezone] = useState(defaultTimezone);
  const [payloadFilterPath, setPayloadFilterPath] = useState("");
  const [payloadFilterValue, setPayloadFilterValue] = useState("");
  const [projectId, setProjectId] = useState("");
  const [assigneeKey, setAssigneeKey] = useState("");
  const [issueTitleTemplate, setIssueTitleTemplate] = useState("");
  const [issueDescriptionTemplate, setIssueDescriptionTemplate] = useState("");
  const [errors, setErrors] = useState<{ name?: string; cron?: string; title?: string; general?: string }>({});

  useEffect(() => {
    const trimmed = cronExpression.trim();
    if (CRON_PRESETS.some(preset => preset.expr === trimmed)) {
      setDebouncedCron(trimmed);
      return;
    }
    const timer = window.setTimeout(() => setDebouncedCron(trimmed), 150);
    return () => window.clearTimeout(timer);
  }, [cronExpression]);

  const cronPreviewQuery = useQuery({
    queryKey: ["autopilots", "cron-preview", workspace.id, debouncedCron, timezone],
    queryFn: ({ signal }) => fetchCronPreview(api, debouncedCron, timezone, { workspaceId: workspace.id, signal }),
    enabled: triggerKind === "schedule" && debouncedCron.length > 0,
    retry: false,
  });

  const timezoneOptions = COMMON_TIMEZONES.includes(timezone as typeof COMMON_TIMEZONES[number])
    ? COMMON_TIMEZONES
    : [timezone, ...COMMON_TIMEZONES];

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (createAutopilot.isPending) return;

    const trimmedName = name.trim();
    const trimmedCron = cronExpression.trim();
    const trimmedTitle = issueTitleTemplate.trim();
    const nextErrors: typeof errors = {};

    if (!trimmedName) nextErrors.name = t("autopilotNameRequired");
    if (triggerKind === "schedule" && !trimmedCron) nextErrors.cron = t("autopilotCronRequired");
    if (!trimmedTitle) nextErrors.title = t("autopilotTitleTemplateRequired");
    if (nextErrors.name || nextErrors.cron || nextErrors.title) {
      setErrors(nextErrors);
      return;
    }

    const decodedAssignee = decodeActorKey(assigneeKey);
    setErrors({});
    try {
      await createAutopilot.mutateAsync({
        name: trimmedName,
        description: description.trim() || undefined,
        triggerKind,
        enabled: true,
        ...(triggerKind === "schedule"
          ? { cronExpression: trimmedCron, timezone }
          : {
            payloadFilterPath: payloadFilterPath.trim() || undefined,
            payloadFilterValue: payloadFilterValue.trim() || undefined,
          }),
        projectId: projectId || null,
        assigneeType: decodedAssignee ? decodedAssignee.type : "",
        assigneeId: decodedAssignee ? decodedAssignee.id : null,
        issueTitleTemplate: trimmedTitle,
        issueDescriptionTemplate: issueDescriptionTemplate.trim() || undefined,
      });
      onClose();
    } catch (cause) {
      setErrors({ general: errorMessage(cause) });
    }
  }

  return (
    <Dialog title={t("autopilotDialogTitle")} busy={createAutopilot.isPending} size="lg" onClose={onClose}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <div className="grid min-w-0 gap-4">
            {errors.general && <Callout tone="warning" role="alert">{errors.general}</Callout>}

            <div className="grid gap-1.5">
              <span className="text-control font-medium text-ink">{t("autopilotTriggerKindLabel")}</span>
              <SegmentedControl
                label={t("autopilotTriggerKindLabel")}
                size="sm"
                value={triggerKind}
                onChange={next => {
                  setTriggerKind(next);
                  setErrors(prev => ({ ...prev, cron: undefined, general: undefined }));
                }}
                options={[
                  { value: "schedule", label: t("autopilotTriggerKindSchedule") },
                  { value: "webhook", label: t("autopilotTriggerKindWebhook") },
                ]}
              />
            </div>

            <Field label={t("autopilotNameLabel")} error={errors.name}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  required
                  disabled={createAutopilot.isPending}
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
                  disabled={createAutopilot.isPending}
                  value={description}
                  onChange={event => setDescription(event.currentTarget.value)}
                />
              )}
            </Field>

            {triggerKind === "schedule" ? (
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
                        disabled={createAutopilot.isPending}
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
                        disabled={createAutopilot.isPending}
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
                        disabled={createAutopilot.isPending}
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
            ) : (
              <div className="grid gap-3 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                <p className="text-caption text-muted">{t("autopilotWebhookHint")}</p>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t("autopilotFilterPathLabel")}>
                    {props => (
                      <Input
                        {...props}
                        spellCheck={false}
                        disabled={createAutopilot.isPending}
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
                        disabled={createAutopilot.isPending}
                        placeholder={t("autopilotFilterValuePlaceholder")}
                        value={payloadFilterValue}
                        onChange={event => setPayloadFilterValue(event.currentTarget.value)}
                      />
                    )}
                  </Field>
                </div>
              </div>
            )}

            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("autopilotProjectLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={createAutopilot.isPending}
                    value={projectId}
                    onChange={event => setProjectId(event.currentTarget.value)}
                  >
                    <option value="">{t("autopilotProjectNone")}</option>
                    {projects.map(project => (
                      <option key={project.id} value={project.id}>{project.name}</option>
                    ))}
                  </Select>
                )}
              </Field>
              <Field label={t("autopilotAssigneeLabel")}>
                {props => (
                  <Select
                    {...props}
                    disabled={createAutopilot.isPending}
                    value={assigneeKey}
                    onChange={event => setAssigneeKey(event.currentTarget.value)}
                  >
                    <option value="">{t("autopilotAssigneeNone")}</option>
                    <ActorOptions agents={agents} squads={squads} />
                  </Select>
                )}
              </Field>
            </div>

            <Field label={t("autopilotTitleTemplateLabel")} error={errors.title}>
              {props => (
                <Input
                  {...props}
                  required
                  disabled={createAutopilot.isPending}
                  placeholder={t("autopilotTitleTemplatePlaceholder")}
                  value={issueTitleTemplate}
                  onChange={event => {
                    setIssueTitleTemplate(event.currentTarget.value);
                    setErrors(prev => ({ ...prev, title: undefined, general: undefined }));
                  }}
                />
              )}
            </Field>

            <Field label={t("autopilotDescTemplateLabel")} hint={t("autopilotDescTemplateHint")}>
              {props => (
                <Textarea
                  {...props}
                  rows={4}
                  disabled={createAutopilot.isPending}
                  value={issueDescriptionTemplate}
                  onChange={event => setIssueDescriptionTemplate(event.currentTarget.value)}
                />
              )}
            </Field>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={createAutopilot.isPending}>{t("autopilotCreateSubmit")}</Button>
          <Button variant="ghost" disabled={createAutopilot.isPending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
