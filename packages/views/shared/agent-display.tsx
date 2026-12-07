import type { Agent, AgentWorkload, Runtime, RuntimeModelList, ThinkingLevel } from "@baton/core";
import { t, type MessageKey } from "../i18n";
import { RuntimeCLIBadge, RuntimeStatus } from "./runtime-display";
import { findById } from "./actor-directory";

export const thinkingLabels = {
  "": "agentDefault",
  off: "agentThinkingOff",
  minimal: "agentThinkingMinimal",
  low: "agentThinkingLow",
  medium: "agentThinkingMedium",
  high: "agentThinkingHigh",
  xhigh: "agentThinkingXhigh",
  max: "agentThinkingMax",
} as const satisfies Record<ThinkingLevel, MessageKey>;

export const thinkingLevels = Object.keys(thinkingLabels) as ThinkingLevel[];

/** Levels the chosen model accepts; an empty model means the runtime's default model. Empty when unknown. */
export function modelThinkingLevels(list: Pick<RuntimeModelList, "defaultModel" | "models"> | undefined, model: string): readonly string[] {
  const id = model.trim() || list?.defaultModel || "";
  if (!list || !id) return [];
  const listed = list.models.find(item => item.id === id) ?? list.models.find(item => item.modelId === id);
  return listed?.thinkingLevels ?? [];
}

/** Thinking options for a model: every level when it does not say, and a saved level stays visible. */
export function thinkingOptions(supported: readonly string[], current: string): ThinkingLevel[] {
  if (supported.length === 0) return thinkingLevels;
  return thinkingLevels.filter(level => level === "" || level === current || supported.includes(level));
}

export function thinkingLabel(value: string) {
  const level = thinkingLevels.find(level => level === value);
  return t(level === undefined ? "agentThinkingUnknown" : thinkingLabels[level]);
}

export function canManageAgents(role: string) {
  return role === "owner" || role === "admin";
}

export function agentRuntimeStatus(agent: Agent, runtime?: Runtime, workload?: AgentWorkload, hasActiveRun = false) {
  const online = agent.runtimeId ? runtime?.online ?? workload?.online : false;
  if (online === undefined) return;
  if (!online) return "offline";
  return hasActiveRun || workload?.running ? "busy" : "online";
}

/** `cli` adds the engine badge: `kind` for dense lists, `full` to include the reported version. */
export function AgentRuntime({ runtimeId, runtimes, cli }: {
  runtimeId: Agent["runtimeId"];
  runtimes?: readonly Runtime[];
  cli?: "kind" | "full";
}) {
  if (!runtimeId) return <span className="text-muted">{t("agentNoRuntime")}</span>;
  if (runtimes === undefined) return <span className="text-muted">{t("agentRuntimeUnavailable")}</span>;
  const runtime = findById(runtimes, runtimeId);
  if (!runtime) return <span className="text-muted">{t("agentRuntimeNotShared")}</span>;
  return (
    <span className="flex flex-wrap items-center gap-2">
      <span className="wrap-anywhere">{runtime.machineName}</span>
      {cli && <RuntimeCLIBadge cliKind={runtime.cliKind} version={cli === "full" ? runtime.cliVersion : undefined} />}
      <RuntimeStatus online={runtime.online} />
    </span>
  );
}
