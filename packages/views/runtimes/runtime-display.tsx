import { runtimesQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { Badge, StatusDot, type BadgeTone } from "@baton/ui";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";

const dateFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "medium" });

export function useRuntimes({ refetchInterval = 30_000 }: { refetchInterval?: number } = {}) {
  const api = useApi();
  const { id } = useWorkspace();
  return useQuery({ ...runtimesQueryOptions(api, id), refetchInterval });
}

export function runtimeStatusLabel(online: boolean) {
  return t(online ? "runtimeOnline" : "runtimeOffline");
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
  return <time dateTime={value}>{dateFormat.format(new Date(value))}</time>;
}

/** Human-facing product name for a runtime's CLI kind; unknown kinds show exactly as reported. */
export function cliKindLabel(cliKind: string): string {
  switch (cliKind) {
    case "pi": return "Pi";
    case "claude": return "Claude Code";
    case "codex": return "Codex";
    case "grok": return "Grok";
    default: return cliKind;
  }
}

/** Each known engine gets its own tint so mixed teams read at a glance; unknown kinds stay neutral. */
export function cliKindTone(cliKind: string): BadgeTone {
  switch (cliKind) {
    case "pi": return "info";
    case "claude": return "warning";
    case "codex": return "success";
    default: return "neutral";
  }
}

/**
 * Tinted engine badge, optionally followed by the reported CLI version. The styled parts are hidden from
 * assistive tech and stand in for the raw `kind version` string, so the accessible name stays the exact
 * identity the runtime reported (e.g. `pi 1.6.1`).
 */
export function RuntimeCLIBadge({ cliKind, version }: { cliKind: string; version?: string }) {
  const raw = version ? `${cliKind} ${version}` : cliKind;
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap" title={raw}>
      <span aria-hidden="true" className="inline-flex items-center gap-1.5">
        <Badge tone={cliKindTone(cliKind)}>{cliKindLabel(cliKind)}</Badge>
        {version && <span className="font-mono text-caption text-muted">{version}</span>}
      </span>
      <span className="sr-only">{raw}</span>
    </span>
  );
}
