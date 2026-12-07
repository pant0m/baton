import type { ChatMessage, Run } from "@baton/core";

/**
 * The messages the conversation shows. A message still waiting in the queue is listed only in the queued
 * messages bar; once its run leaves the queue it appears here in its turn order.
 */
export function transcriptMessages(messages: readonly ChatMessage[], queuedRuns: readonly Pick<Run, "id">[]): ChatMessage[] {
  if (!queuedRuns.length) return [...messages];
  const queued = new Set(queuedRuns.map(run => run.id));
  return messages.filter(message => message.role === "assistant" || message.runId === null || !queued.has(message.runId));
}
