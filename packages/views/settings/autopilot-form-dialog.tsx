import {
  encodeActorKey,
  fetchCronPreview,
  useCreateAutopilotMutation,
  useUpdateAutopilotMutation,
  type Agent,
  type Autopilot,
  type AutopilotExecutionMode,
  type AutopilotTriggerKind,
  type Project,
  type Squad,
  type Status,
} from "@baton/core";
import {
  Button,
  Callout,
  Checkbox,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  Field,
  Input,
  SegmentedControl,
  Select,
  Textarea,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState, type FormEvent } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import {
  buildAutopilotPayload,
  COMMON_TIMEZONES,
  CRON_PRESETS,
  defaultTimezone,
  FALLBACK_STATUS_KEYS,
  type AutopilotFormErrors,
} from "./autopilot-meta";

export function AutopilotFormDialog({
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
  const [errors, setErrors] = useState<AutopilotFormErrors>({});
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

    const result = buildAutopilotPayload(
      {
        name,
        description,
        executionMode,
        triggerKind,
        cronExpression,
        timezone,
        payloadFilterPath,
        payloadFilterValue,
        fromStatusKey,
        toStatusKey,
        commentPhrase,
        multiSchedule,
        multiWebhook,
        multiStatus,
        multiComment,
        projectId,
        assigneeKey,
        issueTitleTemplate,
        issueDescriptionTemplate,
      },
      autopilot,
    );
    if ("errors" in result) {
      setErrors(result.errors);
      return;
    }

    setErrors({});
    try {
      if (autopilot) {
        await updateAutopilot.mutateAsync({ id: autopilot.id, input: result.payload });
      } else {
        await createAutopilot.mutateAsync(result.payload);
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
