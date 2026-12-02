import {
  cliKindLabel, cliKindTone as coreCliKindTone, runtimesQueryOptions,
  type CliKindProfileInfo, type Runtime,
} from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { Badge, StatusDot, type BadgeTone } from "@baton/ui";
import { formatDateTime, t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { CLILogo } from "./cli-logo";

export function useRuntimes({ refetchInterval = 30_000 }: { refetchInterval?: number } = {}) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...runtimesQueryOptions(api, id), refetchInterval });
}

export function runtimeStatusLabel(online: boolean) {
  return t(online ? "runtimeOnline" : "runtimeOffline");
}

export function runtimeOptionLabel(runtime: Pick<Runtime, "machineName" | "cliKind">) {
  return `${runtime.machineName} · ${cliKindLabel(runtime.cliKind)}`;
}

export function sortMachineRuntimes(items: readonly Runtime[]): Runtime[] {
  return [...items].sort((a, b) => {
    if (a.online !== b.online) return a.online ? -1 : 1;
    return cliKindLabel(a.cliKind).localeCompare(cliKindLabel(b.cliKind));
  });
}

export function resolveMachineName(runtimes: readonly Runtime[], machineId: string | undefined): string | undefined {
  if (!machineId) return undefined;
  const matching = sortMachineRuntimes(runtimes.filter((runtime) => runtime.machineId === machineId));
  const name = matching.find((runtime) => runtime.machineName.trim().length > 0)?.machineName.trim();
  return name || undefined;
}

export function RuntimeStatus({ online }: { online: boolean }) {
  return (
    <Badge tone={online ? "success" : "neutral"}>
      <StatusDot tone={online ? "online" : "offline"} />
      {runtimeStatusLabel(online)}
    </Badge>
  );
}

export function RuntimeTimestamp({ value }: { value: string }) {
  return <time dateTime={value}>{formatDateTime(value)}</time>;
}

/** Badge tint for a runtime's CLI kind, from the shared `CLI_KINDS` registry; unknown kinds stay neutral. */
export function cliKindTone(cliKind: string, profiles?: readonly CliKindProfileInfo[]): BadgeTone;
export function cliKindTone(cliKind: string, index: number, array: readonly string[]): BadgeTone;
export function cliKindTone(cliKind: string, profiles?: readonly CliKindProfileInfo[] | number): BadgeTone {
  return Array.isArray(profiles) ? coreCliKindTone(cliKind, profiles) : coreCliKindTone(cliKind);
}

/**
 * Tinted engine badge, optionally followed by the reported CLI version. The styled parts are hidden from
 * assistive tech and stand in for the raw `kind version` string, so the accessible name stays the exact
 * identity the runtime reported (e.g. `pi 1.6.1`).
 */
export function RuntimeCLIBadge({
  cliKind, version, profiles,
}: {
  cliKind: string;
  version?: string;
  profiles?: readonly CliKindProfileInfo[];
}) {
  const raw = version ? `${cliKind} ${version}` : cliKind;
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap" title={raw}>
      <span aria-hidden="true" className="inline-flex items-center gap-1.5">
        <Badge tone={cliKindTone(cliKind, profiles)}>
          <CLILogo cli={cliKind} size="xs" />
          {cliKindLabel(cliKind, profiles)}
        </Badge>
        {version && <span className="font-mono text-caption text-muted">{version}</span>}
      </span>
      <span className="sr-only">{raw}</span>
    </span>
  );
}
