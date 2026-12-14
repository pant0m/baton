"use client";

import { paths, useCreateDaemonSetupTokenMutation } from "@baton/core";
import { Badge, Button, Callout, CopyButton, Dialog, DialogBody, DialogFooter, useCopy } from "@baton/ui";
import { Fragment, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useDesktopBridge, useDesktopState } from "../platform/desktop-bridge";
import { useWorkspace } from "../platform/workspace-guard";
import { NavigationLink } from "../platform/navigation";
import { errorMessage } from "../shared/error-message";
import {
  connectCommands, defaultServerUrl, desktopReleasesUrl, detectConnectOS, newOnlineRuntime, resolveAppUrl, resolveServerUrl,
  type ConnectOS, type ConnectStep, type ConnectTarget,
} from "./connect-commands";
import { useRuntimes } from "../shared/runtime-display";

const targets = [["this", "runtimeConnectThis"], ["other", "runtimeConnectOther"]] as const;
const osOptions = [["unix", "runtimeConnectOsUnix"], ["windows", "runtimeConnectOsWindows"]] as const;

const opsCommands = [
  ["baton daemon status", "runtimeOpsStatus"],
  ["baton daemon logs -f", "runtimeOpsLogs"],
  ["baton daemon autostart enable", "runtimeOpsAutostart"],
  ["baton daemon stop", "runtimeOpsStop"],
] as const;

export function ConnectRuntimeDialog({ knownOnline, onClose }: {
  /** Runtime IDs that were already online when the dialog opened. */
  knownOnline: ReadonlySet<string>;
  onClose: () => void;
}) {
  const { id: wsId, slug } = useWorkspace();
  const api = useApi();
  const desktopBridge = useDesktopBridge();
  const desktopState = useDesktopState(desktopBridge);
  const inDesktop = desktopBridge !== null;
  const desktopDaemonStatus = desktopState?.daemon.status;
  const createSetupToken = useCreateDaemonSetupTokenMutation(api, wsId);
  // Realtime events refresh the list right away; the faster poll covers a dropped connection.
  const runtimes = useRuntimes({ refetchInterval: 5_000 }).data?.runtimes ?? [];
  const connected = newOnlineRuntime(runtimes, knownOnline);
  const [targetOverride, setTargetOverride] = useState<ConnectTarget>();
  const target: ConnectTarget = targetOverride ?? (inDesktop && desktopDaemonStatus === "running" ? "other" : "this");
  const [osOverride, setOsOverride] = useState<ConnectOS>();
  const os = osOverride ?? detectConnectOS(desktopState?.platform);
  const copy = useCopy(null);
  const [copiedIndex, setCopiedIndex] = useState<number>();
  const placeholder = t("runtimeServerUrlPlaceholder");
  const desktopServerUrl = desktopState?.serverUrl;
  const appUrl = resolveAppUrl({ windowOrigin: window.location.origin, desktopServerUrl });
  const serverUrl = resolveServerUrl({ appUrl, apiBaseUrl: api.baseUrl, desktopServerUrl, target, fallback: placeholder });
  const steps = inDesktop && !desktopState ? [] : connectCommands({ target, appUrl, slug, serverUrl, os });

  function copyCommand(index: number, command: string) {
    setCopiedIndex(index);
    void copy.copy(command);
  }

  return (
    <Dialog title={t("runtimeConnect")} onClose={onClose} size="lg">
      <DialogBody>
        <div className="grid gap-4">
          {inDesktop && (
            <Callout tone={desktopDaemonStatus === "error" ? "warning" : "info"}>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span>{t("runtimeDesktopBuiltInNotice")}</span>
                  {desktopDaemonStatus && (
                    <Badge tone={desktopDaemonStatus === "running" ? "success" : desktopDaemonStatus === "error" ? "danger" : "neutral"}>
                      {t(
                        desktopDaemonStatus === "running"
                          ? "desktopDaemonRunning"
                          : desktopDaemonStatus === "starting"
                            ? "desktopDaemonStarting"
                            : desktopDaemonStatus === "waiting_auth"
                              ? "desktopDaemonWaitingAuth"
                              : desktopDaemonStatus === "error"
                                ? "desktopDaemonError"
                                : "desktopDaemonStopped",
                      )}
                    </Badge>
                  )}
                </div>
                <NavigationLink href={paths.settingsDesktop(slug)} onClick={onClose}>
                  {t("runtimeDesktopOpenSettings")}
                </NavigationLink>
              </div>
            </Callout>
          )}
          <details className="rounded-panel border border-action/30 bg-info-surface/40 px-3.5 py-2.5">
            <summary className="cursor-pointer select-none">
              <span className="inline-flex flex-wrap items-baseline gap-x-2 gap-y-0.5 align-middle">
                <span className="font-semibold text-ink">{t("runtimeAiSetupTitle")}</span>
                <span className="text-caption text-muted">{t("runtimeAiSetupSubtitle")}</span>
              </span>
            </summary>
            <div className="mt-3 grid gap-3 border-t border-divider/80 pt-3">
              <p className="text-caption leading-relaxed text-muted">{t("runtimeAiSetupDesc")}</p>
              {createSetupToken.isError && (
                <Callout tone="warning" role="alert">{errorMessage(createSetupToken.error)}</Callout>
              )}
              {createSetupToken.data ? (
                <div className="grid gap-2.5">
                  <p className="text-caption text-muted">
                    {t("runtimeAiSetupMeta", {
                      prefix: createSetupToken.data.tokenPrefix,
                      expires: formatDateTimeShort(createSetupToken.data.expiresAt),
                    })}
                  </p>
                  <pre className="max-h-48 overflow-auto rounded-control border border-divider bg-surface p-3 font-mono text-caption whitespace-pre-wrap wrap-anywhere text-ink select-all">
                    {createSetupToken.data.prompt}
                  </pre>
                  <div className="flex flex-wrap items-center gap-2">
                    <CopyButton
                      variant="primary"
                      size="sm"
                      value={createSetupToken.data.prompt}
                      copyLabel={t("runtimeAiSetupCopy")}
                      copiedLabel={t("runtimeAiSetupCopied")}
                      failedLabel={t("runtimeAiSetupCopyFailed")}
                    />
                    <Button
                      variant="secondary"
                      size="sm"
                      loading={createSetupToken.isPending}
                      onClick={() => createSetupToken.mutate()}
                    >
                      {t("runtimeAiSetupRegenerate")}
                    </Button>
                  </div>
                </div>
              ) : (
                <div>
                  <Button
                    size="sm"
                    loading={createSetupToken.isPending}
                    onClick={() => createSetupToken.mutate()}
                  >
                    {t("runtimeAiSetupGenerate")}
                  </Button>
                </div>
              )}
            </div>
          </details>
          <p className="text-muted">{t("runtimeConnectIntro")}</p>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <div role="group" aria-label={t("runtimeConnectTarget")} className="flex flex-wrap gap-1.5">
                {targets.map(([value, label]) => (
                  <Button key={value} variant={target === value ? "primary" : "ghost"} aria-pressed={target === value}
                    onClick={() => { setTargetOverride(value); setCopiedIndex(undefined); copy.reset(); }}>{t(label)}</Button>
                ))}
              </div>
              <div role="group" aria-label={t("runtimeConnectOs")} className="flex flex-wrap gap-1 rounded-control border border-divider bg-canvas p-0.5">
                {osOptions.map(([value, label]) => (
                  <Button key={value} size="sm" variant={os === value ? "secondary" : "ghost"} aria-pressed={os === value}
                    onClick={() => { setOsOverride(value); setCopiedIndex(undefined); copy.reset(); }}>{t(label)}</Button>
                ))}
              </div>
            </div>
            {!inDesktop && (
              <a
                href={desktopReleasesUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex min-h-8 items-center rounded-control border border-divider bg-surface px-2.5 py-1 text-caption font-medium text-muted transition-colors hover:border-border-strong hover:text-ink"
              >
                {t("runtimeDownloadDesktop")}
              </a>
            )}
          </div>
          <ol className="grid gap-3">
            {steps.map((step, index) => (
              <li key={step.kind} className="grid gap-1.5">
                <p>{index + 1}. <StepHint step={step} os={os} placeholder={placeholder} slug={slug} /></p>
                <div className="flex items-start gap-2">
                  <code className="min-w-0 flex-1 rounded-control border border-divider bg-canvas p-3 wrap-anywhere select-all">
                    {step.command}
                  </code>
                  <Button variant="secondary" size="sm" aria-label={t("runtimeCopyCommand", { number: index + 1 })}
                    onClick={() => copyCommand(index, step.command)}>
                    <span role={copiedIndex === index && copy.status === "copied" ? "status" : undefined}>
                      {copiedIndex === index && copy.status === "copied" ? t("runtimeCommandCopied") : t("copy")}
                    </span>
                  </Button>
                </div>
                {copiedIndex === index && copy.status === "failed" && (
                  <Callout tone="warning" role="alert">{t("runtimeCopyFailed")}</Callout>
                )}
              </li>
            ))}
          </ol>
          <details className="rounded-control border border-divider bg-canvas px-3.5 py-2.5 text-caption">
            <summary className="cursor-pointer font-medium text-ink">{t("runtimeOpsTitle")}</summary>
            <dl className="mt-2.5 grid gap-x-4 gap-y-2 border-t border-divider pt-2.5 sm:grid-cols-[max-content_minmax(0,1fr)] sm:items-baseline">
              {opsCommands.map(([command, label]) => (
                <Fragment key={command}>
                  <dt><code className="rounded-control border border-divider bg-surface px-1.5 py-0.5 text-ink select-all">{command}</code></dt>
                  <dd className="text-muted">{t(label)}</dd>
                </Fragment>
              ))}
            </dl>
          </details>
        </div>
      </DialogBody>
      <div className="my-3 shrink-0">
        {connected
          ? <Callout tone="success" role="status">{t("runtimeConnectSuccess", { name: connected.machineName })}</Callout>
          : <p role="status" className="text-muted">{t("runtimeConnectWaiting")}</p>}
      </div>
      <DialogFooter>
        <Button variant={connected ? "primary" : "ghost"} onClick={onClose}>{t("close")}</Button>
      </DialogFooter>
    </Dialog>
  );
}

function StepHint({ step, os, placeholder, slug }: {
  step: ConnectStep; os: ConnectOS; placeholder: string; slug: string;
}) {
  const hasPlaceholder = step.command.includes(placeholder);
  switch (step.kind) {
    case "install":
      if (os === "windows") {
        return hasPlaceholder ? t("runtimeStepInstallWindowsPlaceholder", { placeholder }) : t("runtimeStepInstallWindows");
      }
      return hasPlaceholder ? t("runtimeStepInstallPlaceholder", { placeholder }) : t("runtimeStepInstall");
    case "setup":
      return hasPlaceholder
        ? t("runtimeStepSetupServerUrl", { placeholder, default: defaultServerUrl })
        : t("runtimeStepSetup");
    case "setupToken":
      return <>
        {hasPlaceholder ? t("runtimeStepSetupToken", { placeholder }) : t("runtimeStepSetupTokenReady")}{" "}
        <NavigationLink href={paths.settingsTokens(slug)}>{t("runtimeStepLoginTokenLink")}</NavigationLink>
      </>;
  }
}
