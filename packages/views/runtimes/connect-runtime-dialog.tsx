"use client";

import { paths } from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, useCopy } from "@baton/ui";
import { Fragment, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { NavigationLink } from "../platform/navigation";
import {
  connectCommands, defaultServerUrl, desktopReleasesUrl, newOnlineRuntime, resolveServerUrl,
  type ConnectStep, type ConnectTarget,
} from "./connect-commands";
import { useRuntimes } from "../shared/runtime-display";

const targets = [["this", "runtimeConnectThis"], ["other", "runtimeConnectOther"]] as const;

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
  const { slug } = useWorkspace();
  const api = useApi();
  // Realtime events refresh the list right away; the faster poll covers a dropped connection.
  const runtimes = useRuntimes({ refetchInterval: 5_000 }).data?.runtimes ?? [];
  const connected = newOnlineRuntime(runtimes, knownOnline);
  const [target, setTarget] = useState<ConnectTarget>("this");
  const copy = useCopy(null);
  const [copiedIndex, setCopiedIndex] = useState<number>();
  const placeholder = t("runtimeServerUrlPlaceholder");
  const appUrl = window.location.origin;
  const serverUrl = resolveServerUrl({ appUrl, apiBaseUrl: api.baseUrl, fallback: placeholder });
  const steps = connectCommands({ target, appUrl, slug, serverUrl });

  function copyCommand(index: number, command: string) {
    setCopiedIndex(index);
    void copy.copy(command);
  }

  return (
    <Dialog title={t("runtimeConnect")} onClose={onClose} size="lg">
      <DialogBody>
        <div className="grid gap-4">
          <p className="text-muted">{t("runtimeConnectIntro")}</p>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div role="group" aria-label={t("runtimeConnectTarget")} className="flex flex-wrap gap-2">
              {targets.map(([value, label]) => (
                <Button key={value} variant={target === value ? "primary" : "ghost"} aria-pressed={target === value}
                  onClick={() => { setTarget(value); setCopiedIndex(undefined); copy.reset(); }}>{t(label)}</Button>
              ))}
            </div>
            <a
              href={desktopReleasesUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex min-h-8 items-center rounded-control border border-divider bg-surface px-2.5 py-1 text-caption font-medium text-muted transition-colors hover:border-border-strong hover:text-ink"
            >
              {t("runtimeDownloadDesktop")}
            </a>
          </div>
          <ol className="grid gap-3">
            {steps.map((step, index) => (
              <li key={step.kind} className="grid gap-1.5">
                <p>{index + 1}. <StepHint step={step} placeholder={placeholder} slug={slug} /></p>
                <div className="flex items-start gap-2">
                  <code className="min-w-0 flex-1 rounded-control border border-divider bg-canvas p-3 wrap-anywhere select-all">
                    {step.command}
                  </code>
                  <Button variant="ghost" aria-label={t("runtimeCopyCommand", { number: index + 1 })}
                    onClick={() => copyCommand(index, step.command)}>{t("runtimeCopy")}</Button>
                </div>
                {copiedIndex === index && copy.status !== "idle" && (copy.status === "copied"
                  ? <p role="status" className="text-caption text-muted">{t("runtimeCommandCopied")}</p>
                  : <Callout tone="warning" role="alert">{t("runtimeCopyFailed")}</Callout>)}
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

function StepHint({ step, placeholder, slug }: {
  step: ConnectStep; placeholder: string; slug: string;
}) {
  const hasPlaceholder = step.command.includes(placeholder);
  switch (step.kind) {
    case "install":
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
