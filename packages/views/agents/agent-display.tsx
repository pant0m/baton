import type { Agent, Runtime, ThinkingLevel } from "@baton/core";
import { t } from "../i18n";
import { RuntimeCLIBadge, RuntimeStatus } from "../runtimes/runtime-display";

export const thinkingLabels = {
  "": "agentDefault",
  off: "agentThinkingOff",
  minimal: "agentThinkingMinimal",
  low: "agentThinkingLow",
  medium: "agentThinkingMedium",
  high: "agentThinkingHigh",
  xhigh: "agentThinkingXhigh",
  max: "agentThinkingMax",
} as const satisfies Record<ThinkingLevel, Parameters<typeof t>[0]>;

export const thinkingLevels = Object.keys(thinkingLabels) as ThinkingLevel[];

export function thinkingLabel(value: string) {
  const level = thinkingLevels.find(level => level === value);
  return t(level === undefined ? "agentThinkingUnknown" : thinkingLabels[level]);
}

export function canManageAgents(role: string) {
  return role === "owner" || role === "admin";
}

/** `cli` adds the engine badge: `kind` for dense lists, `full` to include the reported version. */
export function AgentRuntime({ runtimeId, runtimes, cli }: {
  runtimeId: Agent["runtimeId"];
  runtimes?: readonly Runtime[];
  cli?: "kind" | "full";
}) {
  if (!runtimeId) return <span className="text-muted">{t("agentNoRuntime")}</span>;
  if (runtimes === undefined) return <code className="wrap-anywhere">{runtimeId}</code>;
  const runtime = runtimes.find(item => item.id === runtimeId);
  if (!runtime) return <span className="text-muted">{t("agentRuntimeUnavailable")}</span>;
  return (
    <span className="flex flex-wrap items-center gap-2">
      <span className="wrap-anywhere">{runtime.machineName}</span>
      {cli && <RuntimeCLIBadge cliKind={runtime.cliKind} version={cli === "full" ? runtime.cliVersion : undefined} />}
      <RuntimeStatus online={runtime.online} />
    </span>
  );
}
