import {
  autopilotRunsQueryOptions,
  paths,
  type Agent,
  type Autopilot,
  type AutopilotRun,
  type ProjectListItem,
  type Squad,
  type Status,
} from "@baton/core";
import { Badge, Button, Callout, CopyButton } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { LoadFeedback } from "../shared/load-feedback";
import {
  assigneeLabel,
  executionModeMeta,
  formatStatusName,
  maskWebhookToken,
  runStatusMeta,
  runTriggerSourceMeta,
  triggerKindMeta,
} from "./autopilot-meta";
import { ToggleSwitch } from "./settings-controls";

export function AutopilotCard({
  autopilot,
  slug,
  origin,
  projects,
  statusByKey,
  agents,
  squads,
  canManage,
  runsExpanded,
  toggleDisabled,
  triggerLoading,
  triggerDisabled,
  triggerFeedback,
  rowError,
  onToggle,
  onTrigger,
  onToggleRuns,
  onEdit,
  onDelete,
}: {
  autopilot: Autopilot;
  slug: string;
  origin?: string | null;
  projects: readonly ProjectListItem[];
  statusByKey: ReadonlyMap<string, Status>;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  canManage: boolean;
  runsExpanded: boolean;
  toggleDisabled: boolean;
  triggerLoading: boolean;
  triggerDisabled: boolean;
  triggerFeedback?: string;
  rowError?: string;
  onToggle: (checked: boolean) => void;
  onTrigger: () => void;
  onToggleRuns: () => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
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
  const fullWebhookUrl = origin && autopilot.webhookToken
    ? `${origin}/api/webhooks/autopilots/${autopilot.webhookToken}`
    : "";
  const maskedWebhookUrl = origin && autopilot.webhookToken
    ? `${origin}/api/webhooks/autopilots/${maskWebhookToken(autopilot.webhookToken)}`
    : "";

  return (
    <li className="overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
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
                  failedLabel={t("copyError")}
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
              disabled={toggleDisabled}
              onChange={onToggle}
            />
            {canManage && (
              <Button
                variant="secondary"
                size="sm"
                aria-label={t("autopilotRunNowNamed", { name: autopilot.name })}
                loading={triggerLoading}
                disabled={triggerDisabled}
                onClick={onTrigger}
              >
                {t("autopilotRunNow")}
              </Button>
            )}
            <Button
              variant="ghost"
              size="sm"
              aria-expanded={runsExpanded}
              aria-label={t("autopilotRunsNamed", { name: autopilot.name })}
              onClick={onToggleRuns}
            >
              {t("autopilotRunsButton")}
            </Button>
            {canManage && (
              <Button
                variant="ghost"
                size="sm"
                aria-label={t("autopilotEditNamed", { name: autopilot.name })}
                onClick={onEdit}
              >
                {t("edit")}
              </Button>
            )}
            {canManage && (
              <Button
                variant="ghost"
                size="sm"
                aria-label={t("autopilotDeleteNamed", { name: autopilot.name })}
                className="text-danger-ink! hover:bg-danger-surface!"
                onClick={onDelete}
              >
                {t("delete")}
              </Button>
            )}
          </div>
        </div>

        {triggerFeedback && (
          <Callout tone="success" role="status">{triggerFeedback}</Callout>
        )}
        {rowError && (
          <Callout tone="warning" role="alert">{rowError}</Callout>
        )}
      </div>

      {runsExpanded && (
        <AutopilotRunsDrawer autopilotId={autopilot.id} slug={slug} />
      )}
    </li>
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
