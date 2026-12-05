import { z } from "zod";
import type { StorageAdapter } from "../platform/storage";

// An unfinished agent builder conversation is saved per member and workspace, so closing the builder does
// not lose it. The builder clears it once the agent is created or the member discards it.

export interface AgentBuilderScope {
  userId: string;
  workspaceId: string;
}

const MAX_SAVED_TURNS = 50;

const starterSchema = z.object({ label: z.string(), prompt: z.string() });

const savedTurnSchema = z.object({
  role: z.enum(["user", "assistant"]),
  text: z.string(),
  /** The draft name an assistant turn produced, shown when the reply was empty. */
  name: z.string().optional(),
});

const savedDraftSchema = z.object({
  name: z.string(),
  description: z.string(),
  instructions: z.string(),
  model: z.string(),
  visibility: z.enum(["workspace", "members", "private"]).default("workspace").catch("private"),
  sharedUserIds: z.array(z.uuid()).optional(),
  conversationStarters: z.array(starterSchema),
  /** Skills the latest reply suggested. */
  suggestedSkillIds: z.array(z.string()),
});

const sessionSchema = z.object({
  runtimeId: z.string(),
  turns: z.array(savedTurnSchema),
  draft: savedDraftSchema.nullable(),
  /** Skills selected for binding. */
  skillIds: z.array(z.string()),
  /** Whether the workspace's default skills were added to the selection once. */
  skillDefaultsApplied: z.boolean(),
  savedAt: z.iso.datetime({ offset: true }),
});

const storedSchema = z.object({ version: z.literal(1), session: sessionSchema });

export type AgentBuilderSession = z.infer<typeof sessionSchema>;
export type AgentBuilderDraft = z.infer<typeof savedDraftSchema>;
export type AgentBuilderSessionTurn = z.infer<typeof savedTurnSchema>;

export function agentBuilderStorageKey({ userId, workspaceId }: AgentBuilderScope): string {
  return `baton:agent-builder:${userId}:${workspaceId}`;
}

/** Returns the saved session, or null when there is none or it cannot be read. */
export function readAgentBuilderSession(storage: StorageAdapter, scope: AgentBuilderScope): AgentBuilderSession | null {
  try {
    const raw = storage.getItem(agentBuilderStorageKey(scope));
    if (!raw) return null;
    const parsed = storedSchema.safeParse(JSON.parse(raw));
    return parsed.success ? parsed.data.session : null;
  } catch {
    return null;
  }
}

/** Saves the session with its latest turns. Saving is best effort when storage is full or unavailable. */
export function writeAgentBuilderSession(storage: StorageAdapter, scope: AgentBuilderScope, session: AgentBuilderSession): void {
  try {
    const stored = { version: 1, session: { ...session, turns: session.turns.slice(-MAX_SAVED_TURNS) } };
    storage.setItem(agentBuilderStorageKey(scope), JSON.stringify(stored));
  } catch {
    // The builder keeps working with the session in memory.
  }
}

export function clearAgentBuilderSession(storage: StorageAdapter, scope: AgentBuilderScope): void {
  try {
    storage.removeItem(agentBuilderStorageKey(scope));
  } catch {
    // Nothing to clean up when storage is unavailable.
  }
}
