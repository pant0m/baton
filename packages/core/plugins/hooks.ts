export type PluginHookCommand = { event: string; name: string; command: string };
export type PluginHookInstruction = { event: string; text: string; requiresCheck: boolean };
export type PluginHookSummary = { commands: PluginHookCommand[]; instructions: PluginHookInstruction[] };

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);
const text = (value: unknown) => typeof value === "string" ? value.trim() : "";

function hookEntries(value: unknown): Record<string, unknown>[] {
  const items = Array.isArray(value) ? value : isRecord(value) ? [value] : [];
  return items.filter(isRecord).flatMap(item => Array.isArray(item.hooks) ? item.hooks.filter(isRecord) : [item]);
}

// Mirrors how the executor reads hooks: an entry with a command runs it, and a
// check without a command only requires that some project check passes.
export function summarizePluginHooks(hooksJson: Record<string, unknown>): PluginHookSummary {
  const root = isRecord(hooksJson.hooks) ? hooksJson.hooks : hooksJson;
  const summary: PluginHookSummary = { commands: [], instructions: [] };
  for (const [event, value] of Object.entries(root)) {
    for (const entry of hookEntries(value)) {
      const type = text(entry.type).toLowerCase();
      const command = text(entry.command);
      if (command && (type === "" || type === "command" || type === "check")) {
        summary.commands.push({ event, name: text(entry.name), command });
      } else if (type === "check") {
        summary.instructions.push({ event, text: text(entry.prompt) || text(entry.description) || text(entry.name), requiresCheck: true });
      } else if (type === "prompt" && text(entry.prompt)) {
        summary.instructions.push({ event, text: text(entry.prompt), requiresCheck: false });
      }
    }
  }
  return summary;
}
