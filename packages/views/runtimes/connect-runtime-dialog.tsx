"use client";

import { paths } from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, useCopy } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { NavigationLink } from "../platform/navigation";
import {
  connectCommands, defaultServerUrl, newOnlineRuntime, type ConnectStep, type ConnectTarget,
} from "./connect-commands";
import { useRuntimes } from "../shared/runtime-display";

const targets = [["this", "runtimeConnectThis"], ["other", "runtimeConnectOther"]] as const;

export function ConnectRuntimeDialog({ knownOnline, onClose }: {
  /** Runtime IDs that were already online when the dialog opened. */
  knownOnline: ReadonlySet<string>;
  onClose: () => void;
}) {
  const { slug } = useWorkspace();
  // Realtime events refresh the list right away; the faster poll covers a dropped connection.
  const runtimes = useRuntimes({ refetchInterval: 5_000 }).data?.runtimes ?? [];
  const connected = newOnlineRuntime(runtimes, knownOnline);
  const [target, setTarget] = useState<ConnectTarget>("this");
  const copy = useCopy(null);
  const [copiedIndex, setCopiedIndex] = useState<number>();
  const placeholder = t("runtimeServerUrlPlaceholder");
  const steps = connectCommands({ target, appUrl: window.location.origin, slug, serverUrl: placeholder });

  function copyCommand(index: number, command: string) {
    setCopiedIndex(index);
    void copy.copy(command);
  }

  return (
    <Dialog title={t("runtimeConnect")} onClose={onClose} size="lg">
      <DialogBody>
        <div className="grid gap-4">
          <p className="text-muted">{t("runtimeConnectIntro")}</p>
          <div role="group" aria-label={t("runtimeConnectTarget")} className="flex flex-wrap gap-2">
            {targets.map(([value, label]) => (
              <Button key={value} variant={target === value ? "primary" : "ghost"} aria-pressed={target === value}
                onClick={() => { setTarget(value); copy.reset(); }}>{t(label)}</Button>
            ))}
          </div>
          <ol className="grid gap-3">
            {steps.map((step, index) => (
              <li key={step.kind} className="grid gap-1.5">
                <p>{index + 1}. <StepHint step={step} target={target} placeholder={placeholder} slug={slug} /></p>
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

function StepHint({ step, target, placeholder, slug }: {
  step: ConnectStep; target: ConnectTarget; placeholder: string; slug: string;
}) {
  switch (step.kind) {
    case "appUrl": return t("runtimeStepAppUrl");
    case "serverUrl": return t(target === "other" ? "runtimeStepServerUrlOther" : "runtimeStepServerUrl", { placeholder, default: defaultServerUrl });
    case "login": return t("runtimeStepLogin");
    case "loginToken": return <>
      {t("runtimeStepLoginToken")} <NavigationLink href={paths.settingsTokens(slug)}>{t("runtimeStepLoginTokenLink")}</NavigationLink>
    </>;
    case "workspace": return t("runtimeStepWorkspace");
    case "daemon": return t("runtimeStepDaemon");
  }
}
