"use client";

import {
  useControlIssueEnvironment, useIssueEnvironments,
  type ControlIssueEnvironmentInput, type DeclaredEnvironmentSpec, type IssueEnvironment,
} from "@baton/core";
import { Badge, Button, Callout } from "@baton/ui";
import { useId, useMemo, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { isHttpUrl } from "../runs/run-display";
import { errorMessage } from "../shared/error-message";
import { EnvironmentLogDialog, EnvironmentStateBadge } from "./environment-log-dialog";

function matchSpecForEnvironment(
  env: IssueEnvironment,
  specs: readonly DeclaredEnvironmentSpec[],
): DeclaredEnvironmentSpec | undefined {
  return (
    specs.find(spec => spec.name === env.name && (!spec.runtimeId || !env.runtimeId || spec.runtimeId === env.runtimeId))
    ?? specs.find(spec => spec.name === env.name)
  );
}

export function IssueEnvironmentsSection({
  issueId,
  projectId,
}: {
  issueId: string;
  projectId?: string | null;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const headingId = useId();
  const envQuery = useIssueEnvironments(api, workspaceId, issueId);
  const controlEnv = useControlIssueEnvironment(api, workspaceId);

  const [activeLogEnvId, setActiveLogEnvId] = useState<string>();
  const [discoverExpanded, setDiscoverExpanded] = useState(false);
  const [pendingKey, setPendingKey] = useState<string>();

  const environments = useMemo(() => envQuery.data?.environments ?? [], [envQuery.data?.environments]);
  const specs = useMemo(() => envQuery.data?.specs ?? [], [envQuery.data?.specs]);

  const unstartedSpecs = useMemo(
    () => specs.filter(spec => !environments.some(
      env => env.name === spec.name && (!spec.runtimeId || !env.runtimeId || env.runtimeId === spec.runtimeId),
    )),
    [environments, specs],
  );

  const activeLogEnv = useMemo(
    () => environments.find(env => env.id === activeLogEnvId),
    [activeLogEnvId, environments],
  );

  const hasItems = environments.length > 0 || unstartedSpecs.length > 0;
  const showDiscovery = envQuery.isSuccess && !hasItems && Boolean(projectId);

  if (!hasItems && !showDiscovery) return null;

  async function runControl(key: string, input: ControlIssueEnvironmentInput) {
    if (controlEnv.isPending) return;
    controlEnv.reset();
    setPendingKey(key);
    try {
      await controlEnv.mutateAsync({ issueId, input });
    } catch {
      // Surfaced via controlEnv.error alert below.
    } finally {
      setPendingKey(undefined);
    }
  }

  return (
    <section aria-labelledby={headingId} className="grid gap-2 border-t border-divider pt-3">
      <div className="flex items-center justify-between gap-2">
        <h3 id={headingId} className="text-control font-medium text-ink">
          {t("issueEnvHeading")}
        </h3>
        {showDiscovery && (
          <Button
            variant="ghost"
            size="sm"
            aria-expanded={discoverExpanded}
            className="min-h-7 px-2 text-caption"
            onClick={() => setDiscoverExpanded(open => !open)}
          >
            {t("issueEnvDiscoverToggle")}
          </Button>
        )}
      </div>

      {showDiscovery && discoverExpanded && (
        <div className="grid gap-1.5 rounded-control border border-dashed border-divider bg-surface-subtle/40 p-2.5 text-caption text-muted">
          <p>{t("issueEnvDiscoverHint")}</p>
          <code className="rounded-control border border-divider bg-surface px-2 py-1 font-mono text-dense text-ink">
            .baton/environments.toml
          </code>
        </div>
      )}

      {hasItems && (
        <ul className="grid gap-2">
          {environments.map(env => {
            const matchedSpec = matchSpecForEnvironment(env, specs);
            const displayName = env.label || matchedSpec?.label || env.name;
            const commandText = matchedSpec?.command || "";
            const canControl = env.controllable || Boolean(matchedSpec);
            const isRunning = env.state === "running";
            const isStarting = env.state === "starting";
            const isStoppedOrExited = env.state === "stopped" || env.state === "exited";
            const effectivePort = env.port > 0 ? env.port : (matchedSpec?.port ?? 0);

            return (
              <li
                key={env.id}
                className="grid gap-2 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 text-caption"
              >
                <div className="flex min-w-0 flex-wrap items-start justify-between gap-1.5">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <span className="font-medium text-ink wrap-anywhere">{displayName}</span>
                    {displayName !== env.name && (
                      <code className="font-mono text-dense text-muted">{env.name}</code>
                    )}
                    {effectivePort > 0 && (
                      <Badge tone="neutral">{t("issueEnvPortBadge", { port: effectivePort })}</Badge>
                    )}
                  </div>
                  <EnvironmentStateBadge state={env.state} />
                </div>

                {isRunning && env.url && isHttpUrl(env.url) && (
                  <a
                    href={env.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="min-w-0 font-mono text-dense font-medium text-action transition-colors hover:underline wrap-anywhere"
                  >
                    {env.url}
                  </a>
                )}

                {isStoppedOrExited && commandText && (
                  <code
                    title={t("issueEnvCommandTitle", { command: commandText })}
                    className="rounded-control border border-divider bg-surface px-2 py-1 font-mono text-dense text-muted wrap-anywhere"
                  >
                    {commandText}
                  </code>
                )}

                {env.detail && (
                  <p className="text-muted wrap-anywhere">{env.detail}</p>
                )}

                {env.state === "exited" && env.logExcerpt && (
                  <div className="grid gap-1">
                    <span className="text-dense font-medium text-danger-ink">
                      {t("issueEnvCrashExcerptLabel")}
                    </span>
                    <pre className="max-h-28 overflow-auto rounded-control border border-danger-ink/25 bg-danger-surface p-2 font-mono text-dense whitespace-pre-wrap wrap-anywhere text-danger-ink">
                      {env.logExcerpt}
                    </pre>
                  </div>
                )}

                <div className="flex flex-wrap items-center gap-1.5">
                  {canControl && isStoppedOrExited && (
                    <Button
                      variant="secondary"
                      size="sm"
                      title={commandText ? t("issueEnvCommandTitle", { command: commandText }) : undefined}
                      aria-label={t("issueEnvActionStartNamed", { name: displayName })}
                      loading={controlEnv.isPending && pendingKey === `start:${env.id}`}
                      disabled={controlEnv.isPending}
                      onClick={() => {
                        void runControl(`start:${env.id}`, {
                          action: "start",
                          name: env.name,
                          environmentId: env.id,
                          runtimeId: env.runtimeId ?? matchedSpec?.runtimeId ?? undefined,
                        });
                      }}
                    >
                      {t("issueEnvActionStart")}
                    </Button>
                  )}

                  {canControl && isRunning && (
                    <Button
                      variant="secondary"
                      size="sm"
                      aria-label={t("issueEnvActionRestartNamed", { name: displayName })}
                      loading={controlEnv.isPending && pendingKey === `restart:${env.id}`}
                      disabled={controlEnv.isPending}
                      onClick={() => {
                        void runControl(`restart:${env.id}`, {
                          action: "restart",
                          name: env.name,
                          environmentId: env.id,
                          runtimeId: env.runtimeId ?? undefined,
                        });
                      }}
                    >
                      {t("issueEnvActionRestart")}
                    </Button>
                  )}

                  {canControl && (isRunning || isStarting) && (
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={t("issueEnvActionStopNamed", { name: displayName })}
                      loading={controlEnv.isPending && pendingKey === `stop:${env.id}`}
                      disabled={controlEnv.isPending}
                      onClick={() => {
                        void runControl(`stop:${env.id}`, {
                          action: "stop",
                          name: env.name,
                          environmentId: env.id,
                          runtimeId: env.runtimeId ?? undefined,
                        });
                      }}
                    >
                      {t("issueEnvActionStop")}
                    </Button>
                  )}

                  <Button
                    variant="ghost"
                    size="sm"
                    aria-label={t("issueEnvActionLogsNamed", { name: displayName })}
                    onClick={() => setActiveLogEnvId(env.id)}
                  >
                    {t("issueEnvActionLogs")}
                  </Button>
                </div>
              </li>
            );
          })}

          {unstartedSpecs.map(spec => {
            const displayName = spec.label || spec.name;
            const specKey = `${spec.runtimeId}:${spec.name}`;
            return (
              <li
                key={specKey}
                className="grid gap-2 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 text-caption"
              >
                <div className="flex min-w-0 flex-wrap items-start justify-between gap-1.5">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <span className="font-medium text-ink wrap-anywhere">{displayName}</span>
                    {displayName !== spec.name && (
                      <code className="font-mono text-dense text-muted">{spec.name}</code>
                    )}
                    {spec.port !== undefined && spec.port > 0 && (
                      <Badge tone="neutral">{t("issueEnvPortBadge", { port: spec.port })}</Badge>
                    )}
                    {spec.machineName && (
                      <span className="text-dense text-muted">{spec.machineName}</span>
                    )}
                  </div>
                  <EnvironmentStateBadge state="stopped" />
                </div>

                {spec.command && (
                  <code
                    title={t("issueEnvCommandTitle", { command: spec.command })}
                    className="rounded-control border border-divider bg-surface px-2 py-1 font-mono text-dense text-muted wrap-anywhere"
                  >
                    {spec.command}
                  </code>
                )}

                <div className="flex flex-wrap items-center gap-1.5">
                  <Button
                    variant="secondary"
                    size="sm"
                    title={spec.command ? t("issueEnvCommandTitle", { command: spec.command }) : undefined}
                    aria-label={t("issueEnvActionStartNamed", { name: displayName })}
                    loading={controlEnv.isPending && pendingKey === `start-spec:${specKey}`}
                    disabled={controlEnv.isPending}
                    onClick={() => {
                      void runControl(`start-spec:${specKey}`, {
                        action: "start",
                        name: spec.name,
                        runtimeId: spec.runtimeId || undefined,
                      });
                    }}
                  >
                    {t("issueEnvActionStart")}
                  </Button>
                </div>
              </li>
            );
          })}
        </ul>
      )}

      {controlEnv.isError && (
        <Callout tone="warning" role="alert">{errorMessage(controlEnv.error)}</Callout>
      )}

      {activeLogEnv && (
        <EnvironmentLogDialog
          issueId={issueId}
          environment={activeLogEnv}
          onClose={() => setActiveLogEnvId(undefined)}
        />
      )}
    </section>
  );
}
