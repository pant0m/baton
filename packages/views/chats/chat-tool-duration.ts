import type { ChatStreamTool } from "@baton/core";

export function chatToolDurationMs({ end, durationMs }: Pick<ChatStreamTool, "end" | "durationMs">) {
  // Event timestamps record when the adapter observed the events, even if both arrived together.
  if (end && durationMs !== undefined && Number.isFinite(durationMs) && durationMs > 0) return durationMs;
}
