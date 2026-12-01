"use client";

import {
  useIssueEnvironmentLogs, type IssueEnvironment, type IssueEnvironmentState,
} from "@baton/core";
import {
  Badge, Button, Callout, CopyButton, Dialog, DialogBody, DialogFooter, StatusDot,
} from "@baton/ui";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export function EnvironmentStateBadge({ state }: { state: IssueEnvironmentState }) {
  switch (state) {
    case "running":
      return (
        <Badge tone="success">
          <StatusDot tone="online" />
          {t("issueEnvStateRunning")}
        </Badge>
      );
    case "starting":
      return (
        <Badge tone="warning">
          <span aria-hidden="true" className="size-2 shrink-0 animate-pulse rounded-full bg-amber-500" />
          {t("issueEnvStateStarting")}
        </Badge>
      );
    case "exited":
      return (
        <Badge tone="danger">
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-danger-ink" />
          {t("issueEnvStateExited")}
        </Badge>
      );
    case "stopped":
      return (
        <Badge tone="neutral">
          <StatusDot tone="offline" />
          {t("issueEnvStateStopped")}
        </Badge>
      );
  }
}

export function EnvironmentLogDialog({
  issueId,
  environment,
  onClose,
}: {
  issueId: string;
  environment: IssueEnvironment;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const displayName = environment.label || environment.name;
  const isLive = environment.state === "running" || environment.state === "starting";

  const logsQuery = useIssueEnvironmentLogs(api, workspace.id, issueId, environment.id, {
    refetchInterval: isLive ? 4_000 : false,
  });

  const logsContent = logsQuery.data?.logs ?? environment.logExcerpt ?? "";
  const isTruncated = Boolean(logsQuery.data?.truncated);

  return (
    <Dialog
      title={t("issueEnvLogDialogTitle", { name: displayName })}
      size="lg"
      onClose={onClose}
    >
      <DialogBody>
        <div className="grid min-w-0 gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <EnvironmentStateBadge state={environment.state} />
              <code className="rounded-control border border-divider bg-surface-subtle px-1.5 py-0.5 font-mono text-dense text-ink">
                {environment.name}
              </code>
              {isTruncated && (
                <span className="text-caption text-muted">{t("issueEnvLogTruncated")}</span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="secondary"
                size="sm"
                loading={logsQuery.isFetching}
                onClick={() => { void logsQuery.refetch(); }}
              >
                {t("issueEnvLogRefresh")}
              </Button>
              <CopyButton
                variant="secondary"
                size="sm"
                value={logsContent}
                copyLabel={t("issueEnvLogCopy")}
                copiedLabel={t("issueEnvLogCopied")}
                failedLabel={t("issueEnvLogCopyFailed")}
              />
            </div>
          </div>

          {logsQuery.isError && (
            <Callout tone="warning" role="alert">{errorMessage(logsQuery.error)}</Callout>
          )}

          {logsQuery.isPending && !logsContent ? (
            <div
              role="status"
              className="flex min-h-48 items-center justify-center rounded-panel border border-zinc-800 bg-zinc-950 p-4 font-mono text-caption text-zinc-400"
            >
              {t("loading")}
            </div>
          ) : logsContent ? (
            <pre className="max-h-96 min-h-48 overflow-auto rounded-panel border border-zinc-800 bg-zinc-950 p-3.5 font-mono text-caption leading-relaxed whitespace-pre-wrap wrap-anywhere text-zinc-100">
              {logsContent}
            </pre>
          ) : (
            <div className="flex min-h-40 items-center justify-center rounded-panel border border-zinc-800 bg-zinc-950 p-4 font-mono text-caption text-zinc-400">
              {t("issueEnvLogEmpty")}
            </div>
          )}
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost" onClick={onClose}>{t("close")}</Button>
      </DialogFooter>
    </Dialog>
  );
}
