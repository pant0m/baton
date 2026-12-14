"use client";

import { cliKindLabel, useUpdateAgentMutation, type Runtime } from "@baton/core";
import { Button, Callout, CheckIcon, popoverEnterClassName, StatusDot } from "@baton/ui";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { CLILogo } from "../shared/cli-logo";
import { errorMessage } from "../shared/error-message";

function groupRuntimes(runtimes: readonly Runtime[]) {
  const grouped = new Map<string, Runtime[]>();
  for (const runtime of runtimes) {
    const group = grouped.get(runtime.machineName) ?? [];
    group.push(runtime);
    grouped.set(runtime.machineName, group);
  }
  return Array.from(grouped, ([name, entries]) => ({
    name,
    online: entries.filter(entry => entry.online).length,
    entries: entries.sort((a, b) => cliKindLabel(a.cliKind).localeCompare(cliKindLabel(b.cliKind))
      || a.cliVersion.localeCompare(b.cliVersion) || a.id.localeCompare(b.id)),
  })).sort((a, b) => Number(b.online > 0) - Number(a.online > 0) || a.name.localeCompare(b.name));
}

export function AgentRuntimeValue({ runtime }: { runtime: Runtime }) {
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <CLILogo cli={runtime.cliKind} size="xs" />
      <span className="flex min-w-0 items-baseline gap-1"
        title={`${cliKindLabel(runtime.cliKind)} ${runtime.cliVersion} · ${runtime.machineName}`.replace(/\s+/gu, " ")}>
        <span className="shrink-0">{cliKindLabel(runtime.cliKind)}</span>
        <span aria-hidden="true" className="text-muted">·</span>
        <span className="truncate text-muted">{runtime.machineName}</span>
      </span>
      <StatusDot tone={runtime.online ? "online" : "offline"} label={t(runtime.online ? "runtimeOnline" : "runtimeOffline")} />
    </span>
  );
}

export function AgentRuntimePopover({ agentId, runtimeId, runtime, runtimes }: {
  agentId: string;
  runtimeId?: string | null;
  runtime?: Runtime;
  runtimes: readonly Runtime[];
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const updateAgent = useUpdateAgentMutation(api, workspaceId);
  const dialogId = useId();
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [machineName, setMachineName] = useState<string>();
  const machines = groupRuntimes(runtimes);
  const machine = machines.find(entry => entry.name === machineName) ?? (machines.length === 1 ? machines[0] : undefined);

  useLayoutEffect(() => {
    if (open) panel.current?.focus();
  }, [open, machine?.name]);

  useEffect(() => {
    if (!open) return;
    function closeOutside(event: PointerEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false);
    }
    document.addEventListener("pointerdown", closeOutside);
    return () => document.removeEventListener("pointerdown", closeOutside);
  }, [open]);

  function close() {
    setOpen(false);
    trigger.current?.focus();
  }

  function selectRuntime(next: Runtime) {
    if (updateAgent.isPending) return;
    if (next.id === runtimeId) {
      close();
      return;
    }
    void updateAgent.mutateAsync({
      id: agentId,
      input: { runtimeId: next.id, ...(next.cliKind !== runtime?.cliKind ? { model: "" } : {}) },
    }).then(() => {
      if (root.current?.contains(document.activeElement)) close();
      else setOpen(false);
    }).catch(() => undefined);
  }

  return (
    <div ref={root} className="relative min-w-0"
      onBlur={event => {
        if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setOpen(false);
      }}
      onKeyDown={event => {
        if (open && event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          close();
        }
      }}>
      <Button ref={trigger} data-testid="agent-harness-switcher" type="button" size="sm" variant="ghost"
        className="w-full justify-start px-1.5 text-ink"
        aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? dialogId : undefined}
        onClick={() => {
          if (open) {
            close();
            return;
          }
          if (!updateAgent.isPending) updateAgent.reset();
          setMachineName(runtime?.machineName);
          setOpen(true);
        }}>
        {runtime ? <AgentRuntimeValue runtime={runtime} /> : t("agentChooseRuntime")}
      </Button>
      {open && (
        <div ref={panel} id={dialogId} role="dialog" tabIndex={-1} aria-label={t("agentChooseRuntime")}
          aria-busy={updateAgent.isPending || undefined}
          className={`absolute end-0 top-full z-30 mt-1 grid w-72 max-w-[calc(100vw-2rem)] overflow-hidden rounded-panel border border-divider bg-surface shadow-(--shadow-popover) focus:outline-none ${popoverEnterClassName({ origin: "origin-top-right" })}`}>
          {machine && (
            <div className="flex min-w-0 items-center justify-between gap-2 border-b border-divider px-2 py-1.5">
              {machines.length > 1 ? (
                <Button size="sm" variant="ghost" className="min-w-0 flex-1 justify-start px-1.5 text-ink"
                  onClick={() => setMachineName(undefined)}>
                  <span aria-hidden="true">‹</span>
                  <span className="truncate" title={machine.name}>{machine.name}</span>
                </Button>
              ) : <span className="min-w-0 flex-1 truncate px-1.5 text-control font-medium" title={machine.name}>{machine.name}</span>}
              <span className="shrink-0 text-caption text-muted tabular-nums">
                {t("agentHarnessOnlineCount", { online: machine.online, total: machine.entries.length })}
              </span>
            </div>
          )}
          <div className="grid max-h-[min(20rem,50dvh)] gap-px overflow-y-auto p-1">
            {machine ? machine.entries.map(entry => {
              const sameKind = machine.entries.filter(item => item.cliKind === entry.cliKind);
              const label = cliKindLabel(entry.cliKind);
              const versionIsUnique = entry.cliVersion && sameKind.filter(item => item.cliVersion === entry.cliVersion).length === 1;
              const identifier = versionIsUnique ? entry.cliVersion : [entry.cliVersion, entry.id].filter(Boolean).join(" · ");
              const selected = entry.id === runtimeId;
              return (
                <Button key={entry.id} variant="ghost" size="sm" aria-pressed={selected} aria-disabled={updateAgent.isPending || undefined}
                  className="min-w-0 justify-start text-left text-control text-ink aria-disabled:opacity-60" onClick={() => selectRuntime(entry)}>
                  <CLILogo cli={entry.cliKind} size="xs" />
                  <span className="min-w-0 flex-1 wrap-anywhere">
                    {label}
                    {sameKind.length > 1 && <span className="ms-1 text-caption text-muted">· {identifier}</span>}
                  </span>
                  <StatusDot tone={entry.online ? "online" : "offline"} label={t(entry.online ? "runtimeOnline" : "runtimeOffline")} />
                  <span className="grid w-3.5 shrink-0 place-items-center text-muted">{selected && <CheckIcon />}</span>
                </Button>
              );
            }) : machines.map(entry => (
              <Button key={entry.name} size="sm" variant="ghost" className="min-w-0 justify-start text-left text-ink"
                onClick={() => setMachineName(entry.name)}>
                <span className="min-w-0 flex-1 truncate" title={entry.name}>{entry.name}</span>
                <span className="shrink-0 text-caption text-muted tabular-nums">
                  {t("agentHarnessOnlineCount", { online: entry.online, total: entry.entries.length })}
                </span>
                <span aria-hidden="true" className="text-muted">›</span>
              </Button>
            ))}
            {machines.length === 0 && <p className="px-2.5 py-1.5 text-caption text-muted">{t("agentHarnessEmpty")}</p>}
          </div>
          {updateAgent.isError && (
            <div className="m-1"><Callout tone="warning" role="alert">{errorMessage(updateAgent.error)}</Callout></div>
          )}
        </div>
      )}
    </div>
  );
}
